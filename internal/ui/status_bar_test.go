package ui

import (
	"context"
	"strings"
	"testing"

	"github.com/AbhaySingh002/supremo/internal/api"
	"github.com/AbhaySingh002/supremo/internal/ui/plan"
	"github.com/AbhaySingh002/supremo/internal/ui/rendering"
)

func TestResponsiveHeaderBreakpoints(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	model := newTestModel(api.Session{ID: "responsive"}, ctx, cancel)
	model.workspaceInfo = workspaceState{branch: "main", changed: 3, ready: true}
	model.credentialReady = true
	model.inputTokens = 12000
	model.outputTokens = 4000
	model.contextLimit = 128000

	// 1. Narrow screen (< 60)
	model.width = 50
	narrowHeader := model.HeaderView()
	if !strings.Contains(narrowHeader, "SUPREMO") {
		t.Fatalf("expected title in narrow header:\n%s", narrowHeader)
	}

	// 2. The header carries workspace state; usage moved to the footer.
	model.width = 80
	wideHeader := model.HeaderView()
	if !strings.Contains(wideHeader, "main · 3 changed") || strings.Contains(wideHeader, "16k / 128k") {
		t.Fatalf("wide header should show workspace state and no token usage:\n%s", wideHeader)
	}
	model.provider, model.modelName = "openai", "gpt-test"
	model.width = 120
	footer := model.FooterView()
	if !strings.Contains(footer, "16k / 128k") || !strings.Contains(footer, "gpt-test") {
		t.Fatalf("footer should show model and token usage:\n%s", footer)
	}

	// 3. At narrow widths the model name is dropped before the hints.
	model.width = 50
	narrowFooter := model.FooterView()
	if strings.Contains(narrowFooter, "gpt-test") || !strings.Contains(narrowFooter, "help") {
		t.Fatalf("narrow footer should keep hints and drop the model:\n%s", narrowFooter)
	}
}

func TestHeaderActivePhaseIndicator(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	sess := api.Session{ID: "header-active"}
	model := newTestModel(sess, ctx, cancel)
	model.width = 100

	// Idle state: no Running indicator
	idleHeader := model.HeaderView()
	if strings.Contains(idleHeader, "Running") || strings.Contains(idleHeader, "Working") {
		t.Fatalf("idle header must not contain Running/Working indicator:\n%s", idleHeader)
	}

	// Active running state
	model.active = &activeTask{id: 1, ctx: ctx, cancel: cancel, kind: taskAgent}
	activeHeader := model.HeaderView()
	if !strings.Contains(activeHeader, "Running") {
		t.Fatalf("active header must contain Running heartbeat:\n%s", activeHeader)
	}
	if strings.Contains(activeHeader, "Working") {
		t.Fatalf("header must not contain Working:\n%s", activeHeader)
	}

	// Plan phase state
	model.phase = "planning"
	planHeader := model.HeaderView()
	if !strings.Contains(planHeader, "Planning…") {
		t.Fatalf("planning header must contain Planning…:\n%s", planHeader)
	}

	// Reconnecting state with attempt counter
	model.reconnecting = true
	model.retryAttempt = 1
	retryHeader := model.HeaderView()
	if !strings.Contains(retryHeader, "Reconnecting… (1)") {
		t.Fatalf("retry header must contain Reconnecting… (1):\n%s", retryHeader)
	}

	// Reconnecting state without counter
	model.retryAttempt = 0
	retryHeaderNoCount := model.HeaderView()
	if !strings.Contains(retryHeaderNoCount, "Reconnecting…") {
		t.Fatalf("retry header must contain Reconnecting…:\n%s", retryHeaderNoCount)
	}
}

func TestTokenSummaryFormat(t *testing.T) {
	if got := tokenSummary(1200, 0, 128000); got != "1.2k / 128k (1%)" {
		t.Fatalf("expected %q, got %q", "1.2k / 128k (1%)", got)
	}
	if got := tokenSummary(12000, 4000, 128000); got != "16k / 128k (13%)" {
		t.Fatalf("expected %q, got %q", "16k / 128k (13%)", got)
	}
	if got := tokenSummary(450, 0, 128000); got != "450 / 128k (0%)" {
		t.Fatalf("expected %q, got %q", "450 / 128k (0%)", got)
	}
	if got := tokenSummary(1200, 0, 0); got != "1.2k / ?" {
		t.Fatalf("expected %q, got %q", "1.2k / ?", got)
	}
}

func TestPhaseBadgeIdentity(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	sess := &api.Session{ID: "phase-test"}
	model := newTestModel(*sess, ctx, cancel)

	// 1. Initial chat state
	if badge := model.PhaseBadge(); badge != "" {
		t.Fatalf("expected empty badge in default chat, got %q", badge)
	}

	// 2. Plan draft mode
	model.planDraft = true
	if badge := model.PhaseBadge(); !strings.Contains(badge, "plan mode") {
		t.Fatalf("expected plan mode badge, got %q", badge)
	}
	model.planDraft = false

	// 3. Plan Question mode
	req := api.QuestionRequest{Questions: []api.Question{{ID: "q1", Question: "Q?"}}}
	model.planQuestion = plan.NewPlanQuestionModel(req, rendering.NewStyles(), 80)
	model.surface = surfacePlanQuestion
	if badge := model.PhaseBadge(); !strings.Contains(badge, "plan: decision") {
		t.Fatalf("expected plan: decision badge, got %q", badge)
	}
	model.planQuestion = nil
	model.surface = surfaceNone

	// 4. Session PlanModeActive
	sess.PlanMode = true
	model.session = *sess
	if badge := model.PhaseBadge(); !strings.Contains(badge, "plan mode") {
		t.Fatalf("expected plan mode badge when session is in plan mode, got %q", badge)
	}
}

func TestWorkspaceTrustHeaderAndApprovalView(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	sess := api.Session{ID: "trust-test", ApprovalMode: "batman"}
	model := newTestModel(sess, ctx, cancel)

	// Untrusted by default
	model.trusted = false
	header := model.HeaderView()
	if !strings.Contains(header, "RESTRICTED") {
		t.Fatalf("untrusted workspace must render RESTRICTED badge in header, got:\n%s", header)
	}

	approval := model.ApprovalModeView()
	if !strings.Contains(approval, "RESTRICTED") || !strings.Contains(approval, "/trust") {
		t.Fatalf("untrusted workspace must render RESTRICTED hint in approval line, got:\n%s", approval)
	}

	// /trust command while untrusted reports restricted status
	cmd := executeCommandCmd(ctx, model.client, model.registry, sess, model.trusted, "/trust", 1)
	res := cmd().(commandResultMsg)
	if !strings.Contains(res.output, "RESTRICTED") || res.trustWorkspace {
		t.Fatalf("expected informational restricted message, got %#v", res)
	}

	// /trust allow sets trustWorkspace = true
	cmdAllow := executeCommandCmd(ctx, model.client, model.registry, sess, model.trusted, "/trust allow", 0)
	resAllow := cmdAllow().(commandResultMsg)
	if !resAllow.trustWorkspace {
		t.Fatalf("expected /trust allow to set trustWorkspace=true, got %#v", resAllow)
	}

	// Apply trustWorkspace update to model
	trustCalled := false
	model.trustWorkspace = func() error {
		trustCalled = true
		return nil
	}
	updated, _ := model.Update(resAllow)
	m := updated.(Model)
	if !trustCalled {
		t.Fatal("expected trustWorkspace callback to be invoked")
	}
	if !m.trusted {
		t.Fatal("model must be marked trusted after /trust allow")
	}

	// Trusted workspace no longer displays RESTRICTED badge
	headerTrusted := m.HeaderView()
	if strings.Contains(headerTrusted, "RESTRICTED") {
		t.Fatalf("trusted workspace must not render RESTRICTED in header, got:\n%s", headerTrusted)
	}
	approvalTrusted := m.ApprovalModeView()
	if strings.Contains(approvalTrusted, "RESTRICTED") {
		t.Fatalf("trusted workspace must not render RESTRICTED in approval line, got:\n%s", approvalTrusted)
	}
}
