package subagent

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/AbhaySingh002/supremo/internal/agent"
	"github.com/AbhaySingh002/supremo/internal/tools"
)

type Start struct{ Manager *agent.SubagentManager }

func (*Start) Name() string { return "subagent" }
func (*Start) Description() string {
	return "Delegates a self-contained task to a child agent with its own fresh context, so broad searches and side investigations do not fill yours. " +
		"Write prompt as a complete brief (the child does not see this conversation) and ask for a concise report with file:line references. " +
		"Use scope local_read for research and execution only for work that must change files. " +
		"By default the call waits and returns the child's report; several delegations in one step run in parallel. Set run_in_background to keep working and collect the report later with wait_agent."
}
func (*Start) Capabilities() tools.CapabilitySet { return tools.CapabilityUseNetwork }
func (*Start) Schema() any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"label":             map[string]any{"type": "string", "description": "Short durable label for the child"},
			"prompt":            map[string]any{"type": "string", "description": "Complete standalone task; the child does not inherit parent conversation history"},
			"scope":             map[string]any{"type": "string", "enum": []string{"local_read", "execution"}},
			"run_in_background": map[string]any{"type": "boolean", "description": "Return immediately and collect the report later with wait_agent. Default false: wait and return the child's report."},
		},
		"required": []string{"label", "prompt", "scope"},
	}
}
func (t *Start) Execute(ctx context.Context, input any) (*tools.ToolResult, error) {
	if t == nil || t.Manager == nil {
		return nil, errors.New("subagent manager is unavailable")
	}
	var args struct {
		Label           string `json:"label"`
		Prompt          string `json:"prompt"`
		Scope           string `json:"scope"`
		RunInBackground *bool  `json:"run_in_background,omitempty"`
	}
	if err := tools.ParseInput(input, &args); err != nil {
		return nil, err
	}
	// Blocking is the model-facing default: polling wait_agent costs the parent
	// extra steps, and parallel delegations already run concurrently.
	background := args.RunInBackground != nil && *args.RunInBackground
	run, err := t.Manager.Start(ctx, agent.SubagentRequest{
		ParentSessionID: callerSession(ctx), Label: args.Label, Prompt: args.Prompt,
		Scope: agent.SubagentScope(args.Scope), RunInBackground: &background,
	})
	if err != nil {
		return nil, err
	}
	if background {
		return tools.BuildSerializedToolResult(true, "started subagent "+run.AgentID+"; collect its report with wait_agent", run), nil
	}
	// The report is the message; data carries identity only, so the output is
	// not shown to the model twice.
	data := map[string]any{"agent_id": run.AgentID, "status": run.Status}
	if run.Error != "" {
		data["error"] = run.Error
	}
	return tools.BuildToolResult(run.Status == "completed", run.Output, data), nil
}

type List struct{ Manager *agent.SubagentManager }

func (*List) Name() string { return "list_agents" }
func (*List) Description() string {
	return "List direct child agents or the complete descendant tree with durable identity and live status."
}
func (*List) Capabilities() tools.CapabilitySet { return tools.CapabilityReadWorkspace }
func (*List) Schema() any {
	return map[string]any{"type": "object", "properties": map[string]any{"scope": map[string]any{"type": "string", "enum": []string{"children", "descendants"}}}}
}
func (t *List) Execute(ctx context.Context, input any) (*tools.ToolResult, error) {
	var args struct {
		Scope string `json:"scope,omitempty"`
	}
	if err := tools.ParseInput(input, &args); err != nil {
		return nil, err
	}
	items, err := t.Manager.List(ctx, callerSession(ctx), args.Scope == "descendants")
	if err != nil {
		return nil, err
	}
	return tools.BuildSerializedToolResult(true, "listed child agents", items), nil
}

type Send struct{ Manager *agent.SubagentManager }

func (*Send) Name() string { return "send_message" }
func (*Send) Description() string {
	return "Queue a message as the next FIFO turn for a direct child agent. This returns acceptance, not the child reply."
}
func (*Send) Capabilities() tools.CapabilitySet { return tools.CapabilityUseNetwork }
func (*Send) Schema() any {
	return map[string]any{"type": "object", "properties": map[string]any{
		"agent_id": map[string]any{"type": "string"}, "message": map[string]any{"type": "string"},
	}, "required": []string{"agent_id", "message"}}
}
func (t *Send) Execute(ctx context.Context, input any) (*tools.ToolResult, error) {
	var args struct {
		AgentID string `json:"agent_id"`
		Message string `json:"message"`
	}
	if err := tools.ParseInput(input, &args); err != nil {
		return nil, err
	}
	run, err := t.Manager.Send(ctx, callerSession(ctx), args.AgentID, args.Message)
	if err != nil {
		return nil, err
	}
	return tools.BuildSerializedToolResult(true, "message queued for subagent "+args.AgentID, run), nil
}

type Wait struct{ Manager *agent.SubagentManager }

func (*Wait) Name() string { return "wait_agent" }
func (*Wait) Description() string {
	return "Wait for a direct child's queued run, or read its latest durable result when already settled."
}
func (*Wait) Capabilities() tools.CapabilitySet { return tools.CapabilityUseNetwork }

// Default and maximum time wait_agent blocks before reporting that the child
// is still running, so a slow child cannot hold the parent's turn forever.
const (
	defaultWaitTimeout = 5 * time.Minute
	maxWaitTimeout     = 30 * time.Minute
)

func (*Wait) Schema() any {
	return map[string]any{"type": "object", "properties": map[string]any{
		"agent_id": map[string]any{"type": "string"}, "message_id": map[string]any{"type": "string"},
		"timeout_seconds": map[string]any{"type": "integer", "description": "How long to wait before returning while the child is still running (default 300, max 1800)"},
	}, "required": []string{"agent_id"}}
}
func (t *Wait) Execute(ctx context.Context, input any) (*tools.ToolResult, error) {
	var args struct {
		AgentID        string `json:"agent_id"`
		MessageID      string `json:"message_id,omitempty"`
		TimeoutSeconds int    `json:"timeout_seconds,omitempty"`
	}
	if err := tools.ParseInput(input, &args); err != nil {
		return nil, err
	}
	timeout := defaultWaitTimeout
	if args.TimeoutSeconds > 0 {
		timeout = min(time.Duration(args.TimeoutSeconds)*time.Second, maxWaitTimeout)
	}
	waitCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	run, err := t.Manager.Wait(waitCtx, callerSession(ctx), args.AgentID, args.MessageID)
	if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
		return tools.BuildToolResult(true, fmt.Sprintf("Subagent %s is still running after %s. Call wait_agent again to keep waiting, or interrupt_agent to stop it.", args.AgentID, timeout), map[string]any{"agent_id": args.AgentID, "status": "running"}), nil
	}
	if err != nil {
		return nil, err
	}
	return tools.BuildSerializedToolResult(true, run.Output, run), nil
}

type Interrupt struct{ Manager *agent.SubagentManager }

func (*Interrupt) Name() string { return "interrupt_agent" }
func (*Interrupt) Description() string {
	return "Interrupt a descendant agent's current turn without deleting its durable session or later queued work."
}
func (*Interrupt) Capabilities() tools.CapabilitySet { return tools.CapabilityUseNetwork }
func (*Interrupt) Schema() any {
	return map[string]any{"type": "object", "properties": map[string]any{"agent_id": map[string]any{"type": "string"}}, "required": []string{"agent_id"}}
}
func (t *Interrupt) Execute(ctx context.Context, input any) (*tools.ToolResult, error) {
	var args struct {
		AgentID string `json:"agent_id"`
	}
	if err := tools.ParseInput(input, &args); err != nil {
		return nil, err
	}
	if err := t.Manager.Interrupt(ctx, callerSession(ctx), args.AgentID); err != nil {
		return nil, err
	}
	return tools.BuildSerializedToolResult(true, "interrupt requested for subagent "+args.AgentID, map[string]any{"agent_id": args.AgentID}), nil
}

func callerSession(ctx context.Context) string {
	return tools.ProgressScopeFromContext(ctx).SessionID
}
