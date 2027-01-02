package backend

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AbhaySingh002/supremo/internal/agent"
	"github.com/AbhaySingh002/supremo/internal/api"
	"github.com/AbhaySingh002/supremo/internal/sessionlog"
	"github.com/AbhaySingh002/supremo/internal/state"
)

// lifecycleService runs the real worker with no agent runtime: every run ends
// as failed, which is all these lifecycle tests need.
func lifecycleService(t *testing.T) (*Service, string) {
	t.Helper()
	store, root := backendTestStore(t)
	ctx, cancel := context.WithCancel(context.Background())
	service := &Service{workspace: root, store: store, started: true, ctx: ctx, cancel: cancel,
		workers: make(map[string]bool), active: make(map[string]activeRun)}
	t.Cleanup(func() {
		cancel()
		service.wg.Wait()
	})
	return service, root
}

func waitForRunEnd(t *testing.T, service *Service, runID string) sessionlog.RunEndPayload {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, _, end, err := service.findRun(context.Background(), "chat", runID); err == nil && end != nil {
			return *end
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("run %s never ended", runID)
	return sessionlog.RunEndPayload{}
}

// A prompt submitted while the worker is going idle must still run.
func TestQueuedRunsNeverStrandWhenWorkerGoesIdle(t *testing.T) {
	service, _ := lifecycleService(t)
	var runIDs []string
	for i := 0; i < 200; i++ {
		receipt, err := service.SubmitPrompt(context.Background(), api.SubmitPromptRequest{
			SessionID: "chat", Prompt: "hello", IdempotencyKey: fmt.Sprintf("stress-%d", i),
		})
		if err != nil {
			t.Fatal(err)
		}
		runIDs = append(runIDs, receipt.RunID)
		if i%7 == 0 {
			time.Sleep(time.Millisecond) // let the worker drain and head for exit
		}
	}
	for _, runID := range runIDs {
		waitForRunEnd(t, service, runID)
	}
	sessions, err := service.ListSessions(context.Background())
	if err != nil || len(sessions) != 1 || sessions[0].MessageCount != len(runIDs) {
		t.Fatalf("session list = %#v, %v; want %d messages", sessions, err, len(runIDs))
	}
}

// Cancelling a queued run races the worker starting it. Each run must end
// exactly once, and a run must never start after it was ended.
func TestCancelRacingStartEndsEachRunOnce(t *testing.T) {
	service, _ := lifecycleService(t)
	for i := 0; i < 50; i++ {
		receipt, err := service.SubmitPrompt(context.Background(), api.SubmitPromptRequest{
			SessionID: "chat", Prompt: "hello", IdempotencyKey: fmt.Sprintf("cancel-%d", i),
		})
		if err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = service.CancelRun(context.Background(), api.CancelRunRequest{SessionID: "chat", RunID: receipt.RunID})
		}()
		wg.Wait()
		waitForRunEnd(t, service, receipt.RunID)
	}

	records, err := sessionlog.Load(context.Background(), service.store, "chat")
	if err != nil {
		t.Fatal(err)
	}
	ends := map[string]int{}
	ended := map[string]bool{}
	for _, record := range records {
		switch record.Type {
		case sessionlog.EventRunStart:
			runID := record.Data.(sessionlog.RunStartPayload).RunID
			if ended[runID] {
				t.Fatalf("run %s started after it ended", runID)
			}
		case sessionlog.EventRunEnd:
			runID := record.Data.(sessionlog.RunEndPayload).RunID
			ends[runID]++
			ended[runID] = true
		}
	}
	for runID, count := range ends {
		if count != 1 {
			t.Fatalf("run %s has %d run/end events", runID, count)
		}
	}
}

// A panic while executing a run fails that run instead of the process, and
// the session keeps working.
func TestPanickingRunFailsWithoutStoppingTheWorker(t *testing.T) {
	service, root := lifecycleService(t)
	session, err := agent.NewSession(root)
	if err != nil {
		t.Fatal(err)
	}
	service.runtimes = agent.NewRuntimeManager(func(string) (*agent.Agent, error) { panic("boom") })
	submit := func(key string) string {
		receipt, err := service.SubmitPrompt(context.Background(), api.SubmitPromptRequest{SessionID: session.ID, Prompt: "hello", IdempotencyKey: key})
		if err != nil {
			t.Fatal(err)
		}
		return receipt.RunID
	}
	waitEnd := func(runID string) sessionlog.RunEndPayload {
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			if _, _, end, err := service.findRun(context.Background(), session.ID, runID); err == nil && end != nil {
				return *end
			}
			time.Sleep(2 * time.Millisecond)
		}
		t.Fatalf("run %s never ended", runID)
		return sessionlog.RunEndPayload{}
	}
	for _, key := range []string{"first", "second"} {
		end := waitEnd(submit(key))
		if end.Status != "failed" || !strings.Contains(end.Error, "internal error") {
			t.Fatalf("%s run end = %+v, want failed with internal error", key, end)
		}
	}
}

// A run in flight when the process dies is closed by recovery on the next
// start, now that the event log is durable.
func TestRecoveryAfterRestartClosesInterruptedRun(t *testing.T) {
	ctx := context.Background()
	root, dataDir := t.TempDir(), t.TempDir()
	open := func() *Service {
		store, err := state.OpenDurable(root, dataDir)
		if err != nil {
			t.Fatal(err)
		}
		return &Service{workspace: root, store: store, ctx: ctx, workers: make(map[string]bool), active: make(map[string]activeRun)}
	}
	first := open()
	session := agent.Session{ID: "chat", Name: "Chat", CreatedAt: time.Now().UTC(), Status: "active"}
	data, _ := json.Marshal(session)
	if _, err := first.store.SaveSession(ctx, state.SessionInput{ID: session.ID, Name: session.Name, CreatedAt: session.CreatedAt, Status: session.Status, Data: data}); err != nil {
		t.Fatal(err)
	}
	meta := sessionlog.EventMeta{CorrelationID: "run-1", CausationID: "message-1"}
	if _, err := first.appendRecord(ctx, "chat", sessionlog.EventRunQueued, sessionlog.RunQueuedPayload{RunID: "run-1", MessageID: "message-1", Content: "hello", RequestDigest: "d"}, meta); err != nil {
		t.Fatal(err)
	}
	if _, err := first.appendRecord(ctx, "chat", sessionlog.EventRunStart, sessionlog.RunStartPayload{RunID: "run-1", MessageID: "message-1"}, meta); err != nil {
		t.Fatal(err)
	}
	if err := state.CloseWorkspace(root); err != nil { // the process dies mid-run
		t.Fatal(err)
	}

	second := open()
	t.Cleanup(func() { _ = state.CloseWorkspace(root) })
	if _, err := second.store.Session(ctx, "chat"); err != nil {
		t.Fatalf("session lost across restart: %v", err)
	}
	if err := second.recoverRuns(ctx); err != nil {
		t.Fatal(err)
	}
	_, started, end, err := second.findRun(ctx, "chat", "run-1")
	if err != nil || !started || end == nil || !end.Recovered {
		t.Fatalf("interrupted run after restart: started=%v end=%+v err=%v", started, end, err)
	}
}

func TestOnlyTheRunItWasWrittenForGetsAMessage(t *testing.T) {
	service, _ := lifecycleService(t)
	for _, runID := range []string{"", "an older run"} {
		result, err := service.SteerRun(context.Background(), api.SteerRunRequest{SessionID: "chat", RunID: runID, Message: "hello"})
		if result.Accepted || (err == nil) != (runID != "") {
			t.Errorf("run %q: %+v, %v", runID, result, err)
		}
	}
}
