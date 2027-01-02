package state

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func openDurableForTest(t *testing.T, root, dataDir string) *Store {
	t.Helper()
	store, err := OpenDurable(root, dataDir)
	if err != nil {
		t.Fatal(err)
	}
	return store
}

func journalPath(t *testing.T, root, dataDir string) string {
	t.Helper()
	dir, err := WorkspaceDataDir(dataDir, root)
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(dir, journalFile)
}

// Everything the agent and backend rely on survives a restart.
func TestDurableStoreSurvivesRestart(t *testing.T) {
	ctx := context.Background()
	root, dataDir := t.TempDir(), t.TempDir()
	store := openDurableForTest(t, root, dataDir)
	if _, err := store.SaveSession(ctx, SessionInput{ID: "s1", Name: "First", Data: json.RawMessage(`{"id":"s1"}`)}); err != nil {
		t.Fatal(err)
	}
	queued, err := store.AppendEvent(ctx, EventInput{SessionID: "s1", Type: "run/message.queued", IdempotencyKey: "submit-1", Payload: map[string]any{"run_id": "r1"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.AppendEvent(ctx, EventInput{SessionID: "s1", Type: "run/start", Payload: map[string]any{"run_id": "r1"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SaveDocument(ctx, DocumentInput{ID: "objective:s1", Kind: "objective", SessionID: "s1", Payload: json.RawMessage(`{"text":"fix the bug"}`)}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AppendMessage(ctx, MessageInput{SessionID: "s1", Role: "user", Parts: []MessagePartInput{{Kind: "text", Text: "hello"}}}); err != nil {
		t.Fatal(err)
	}
	artifact, err := store.PutArtifact(ctx, ArtifactInput{Data: []byte("artifact body")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.ObserveFile(ctx, FileObservation{Path: "main.go", Data: []byte("package main")}); err != nil {
		t.Fatal(err)
	}
	if err := store.RenameFile(ctx, FileRename{OldPath: "main.go", NewPath: "cmd/main.go"}); err != nil {
		t.Fatal(err)
	}
	if err := store.SetWorkspaceMemory(ctx, "remember this"); err != nil {
		t.Fatal(err)
	}
	cursor, _ := store.Cursor(ctx)
	if err := CloseWorkspace(root); err != nil {
		t.Fatal(err)
	}

	reopened := openDurableForTest(t, root, dataDir)
	t.Cleanup(func() { _ = CloseWorkspace(root) })
	if session, err := reopened.Session(ctx, "s1"); err != nil || session.Name != "First" {
		t.Fatalf("session after restart = %+v, %v", session, err)
	}
	if events, _ := reopened.Events(ctx, EventQuery{SessionID: "s1"}); len(events) != 2 || events[1].Type != "run/start" {
		t.Fatalf("events after restart = %+v", events)
	}
	if again, found, _ := reopened.EventByIdempotency(ctx, "submit-1"); !found || again.Sequence != queued.Sequence {
		t.Fatalf("idempotency index lost across restart: %+v %v", again, found)
	}
	if got, _ := reopened.Cursor(ctx); got != cursor {
		t.Fatalf("cursor = %d, want %d", got, cursor)
	}
	next, err := reopened.AppendEvent(ctx, EventInput{SessionID: "s1", Type: "run/end"})
	if err != nil || next.Sequence != cursor+1 {
		t.Fatalf("sequence did not continue after restart: %d (cursor %d) %v", next.Sequence, cursor, err)
	}
	if doc, err := reopened.Document(ctx, "objective", "objective:s1"); err != nil || !strings.Contains(string(doc.Payload), "fix the bug") {
		t.Fatalf("document after restart = %+v, %v", doc, err)
	}
	if messages, _ := reopened.Messages(ctx, "s1", true); len(messages) != 1 {
		t.Fatalf("messages after restart = %+v", messages)
	}
	if data, err := reopened.ReadArtifact(ctx, artifact.Hash); err != nil || string(data) != "artifact body" {
		t.Fatalf("artifact after restart = %q, %v", data, err)
	}
	if versions, _ := reopened.FileVersions(ctx, "cmd/main.go"); len(versions) != 1 {
		t.Fatalf("file history did not follow the rename: %+v", versions)
	}
	if memory, _ := reopened.WorkspaceMemory(ctx); memory != "remember this" {
		t.Fatalf("workspace memory = %q", memory)
	}
}

// A crash can leave half a line at the end of the journal. It is dropped and
// the store keeps working.
func TestDurableStoreRepairsTornTail(t *testing.T) {
	ctx := context.Background()
	root, dataDir := t.TempDir(), t.TempDir()
	store := openDurableForTest(t, root, dataDir)
	if _, err := store.AppendEvent(ctx, EventInput{SessionID: "s1", Type: "turn/start"}); err != nil {
		t.Fatal(err)
	}
	_ = CloseWorkspace(root)
	path := journalPath(t, root, dataDir)
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.WriteString(`{"k":"event","d":{"sequence":2,"sess`); err != nil {
		t.Fatal(err)
	}
	file.Close()

	reopened := openDurableForTest(t, root, dataDir)
	t.Cleanup(func() { _ = CloseWorkspace(root) })
	if events, _ := reopened.Events(ctx, EventQuery{SessionID: "s1"}); len(events) != 1 {
		t.Fatalf("events after torn tail = %d, want 1", len(events))
	}
	if _, err := reopened.AppendEvent(ctx, EventInput{SessionID: "s1", Type: "turn/end"}); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	if strings.Contains(string(data), `"sess`+"\n") || !strings.HasSuffix(string(data), "\n") {
		t.Fatalf("torn tail was not truncated before appending:\n%s", data)
	}
}

// Corruption before the tail is not silently dropped.
func TestDurableStoreRejectsCorruptJournal(t *testing.T) {
	root, dataDir := t.TempDir(), t.TempDir()
	store := openDurableForTest(t, root, dataDir)
	if _, err := store.AppendEvent(context.Background(), EventInput{SessionID: "s1", Type: "turn/start"}); err != nil {
		t.Fatal(err)
	}
	_ = CloseWorkspace(root)
	path := journalPath(t, root, dataDir)
	data, _ := os.ReadFile(path)
	if err := os.WriteFile(path, append([]byte("not json\n"), data...), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenDurable(root, dataDir); err == nil || !strings.Contains(err.Error(), "corrupt") {
		t.Fatalf("corrupt journal err = %v", err)
	}
}

// Compaction drops superseded document and session versions but keeps state.
func TestDurableStoreCompactsSupersededRecords(t *testing.T) {
	previous := journalCompactMinBytes
	journalCompactMinBytes = 1
	t.Cleanup(func() { journalCompactMinBytes = previous })
	ctx := context.Background()
	root, dataDir := t.TempDir(), t.TempDir()
	store := openDurableForTest(t, root, dataDir)
	for i := 0; i < 200; i++ {
		if _, err := store.SaveDocument(ctx, DocumentInput{ID: "focus", Kind: "working_memory", Payload: json.RawMessage(fmt.Sprintf(`{"step":%d}`, i))}); err != nil {
			t.Fatal(err)
		}
	}
	_ = CloseWorkspace(root)
	path := journalPath(t, root, dataDir)
	before, _ := os.Stat(path)

	reopened := openDurableForTest(t, root, dataDir)
	t.Cleanup(func() { _ = CloseWorkspace(root) })
	after, _ := os.Stat(path)
	if after.Size()*10 > before.Size() {
		t.Fatalf("journal not compacted: %d -> %d bytes", before.Size(), after.Size())
	}
	doc, err := reopened.Document(ctx, "working_memory", "focus")
	if err != nil || !strings.Contains(string(doc.Payload), `"step":199`) || doc.Version != 200 {
		t.Fatalf("latest document lost by compaction: %+v %v", doc, err)
	}
	if _, err := reopened.SaveDocument(ctx, DocumentInput{ID: "focus", Kind: "working_memory", Payload: json.RawMessage(`{"step":200}`)}); err != nil {
		t.Fatalf("append after compaction: %v", err)
	}
}

// A failed journal write fails the operation and leaves memory unchanged.
func TestDurableStoreFailsClosedWhenJournalWriteFails(t *testing.T) {
	ctx := context.Background()
	root, dataDir := t.TempDir(), t.TempDir()
	store := openDurableForTest(t, root, dataDir)
	t.Cleanup(func() { _ = CloseWorkspace(root) })
	_ = store.journal.file.Close() // every later write now fails
	if _, err := store.AppendEvent(ctx, EventInput{SessionID: "s1", Type: "run/start"}); err == nil {
		t.Fatal("append succeeded although the journal write failed")
	}
	if events, _ := store.Events(ctx, EventQuery{SessionID: "s1"}); len(events) != 0 {
		t.Fatalf("event applied in memory without being journaled: %+v", events)
	}
	if _, err := store.SaveSession(ctx, SessionInput{ID: "s1"}); err == nil {
		t.Fatal("session saved although the journal write failed")
	}
	if _, err := store.Session(ctx, "s1"); err == nil {
		t.Fatal("session applied in memory without being journaled")
	}
}

func TestRemoveWorkspaceDataDeletesDurableState(t *testing.T) {
	root, dataDir := t.TempDir(), t.TempDir()
	store := openDurableForTest(t, root, dataDir)
	if _, err := store.SaveSession(context.Background(), SessionInput{ID: "s1"}); err != nil {
		t.Fatal(err)
	}
	_ = CloseWorkspace(root)
	if err := RemoveWorkspaceData(root, dataDir); err != nil {
		t.Fatal(err)
	}
	reopened := openDurableForTest(t, root, dataDir)
	t.Cleanup(func() { _ = CloseWorkspace(root) })
	if _, err := reopened.Session(context.Background(), "s1"); err == nil {
		t.Fatal("purged session came back")
	}
}

func TestAnotherProcessCannotOpenTheHistory(t *testing.T) {
	root, dataDir := t.TempDir(), t.TempDir()
	openDurableForTest(t, root, dataDir)
	clean, _ := canonicalRoot(root)
	repositories.Lock()
	first := repositories.byRoot[clean]
	delete(repositories.byRoot, clean) // what another process knows: nothing
	repositories.Unlock()
	if _, err := OpenDurable(root, dataDir); !errors.Is(err, ErrInUse) {
		t.Fatalf("second open: %v", err)
	}
	if err := RemoveWorkspaceData(root, dataDir); !errors.Is(err, ErrInUse) {
		t.Fatalf("deleting a history in use: %v", err)
	}
	repositories.Lock()
	repositories.byRoot[clean] = first
	repositories.Unlock()
	if err := CloseWorkspace(root); err != nil {
		t.Fatal(err)
	}
	openDurableForTest(t, root, dataDir) // free again
	if err := CloseWorkspace(root); err != nil {
		t.Fatal(err)
	}
}

func TestAFailedWriteLeavesAReadableJournal(t *testing.T) {
	const whole = "{\"whole\":1}\n"
	path := filepath.Join(t.TempDir(), journalFile)
	if err := os.WriteFile(path, []byte(whole+"{\"ha"), 0o600); err != nil {
		t.Fatal(err)
	}
	file, err := os.OpenFile(path, os.O_RDWR|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	j := &journal{path: path, file: file, size: int64(len(whole))}
	full := errors.New("no space left on device")
	if err := j.cut(full); err != full {
		t.Fatal(err)
	}
	if err := j.append([]byte("{}\n"), true); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(path); string(data) != whole+"{}\n" {
		t.Fatalf("journal = %q", data)
	}
	file.Close() // now neither writing nor cutting works
	if err := j.append([]byte("{}\n"), false); err == nil || j.broken == nil {
		t.Fatalf("the journal goes on after half a record: %v", err)
	}
}
