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

	// 2. Token metrics (>= 80 cols)
	model.width = 80
	wideHeader := model.HeaderView()
	if !strings.Contains(wideHeader, "16k/128k") {
		t.Fatalf("wide header should include token usage:\n%s", wideHeader)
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
