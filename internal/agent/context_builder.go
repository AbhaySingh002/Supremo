package agent

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	contextcompiler "github.com/AbhaySingh002/supremo/internal/context"
	"github.com/AbhaySingh002/supremo/internal/parser/models"
	"github.com/AbhaySingh002/supremo/internal/prompts"
	"github.com/AbhaySingh002/supremo/internal/protocol"
	"github.com/AbhaySingh002/supremo/internal/providers"
	"github.com/AbhaySingh002/supremo/internal/tools"
)

// RealContextBuilder is the production Agent context pipeline backed by Compiler V2.
type RealContextBuilder struct {
	mu           sync.RWMutex
	project      string
	workspace    string
	userDir      string
	registry     *tools.Registry
	contextLimit func() int
	compiler     *contextcompiler.Compiler
}

// NewRealContextBuilder creates the only workspace context pipeline.
// Untrusted workspaces skip repository instruction files entirely so a
// cloned repository cannot seed the system prompt; the user's own file in
// userDir is always loaded.
func NewRealContextBuilder(registry *tools.Registry, compiler *contextcompiler.Compiler, contextLimit func() int, trusted bool, userDir string) (*RealContextBuilder, error) {
	if compiler == nil {
		return nil, fmt.Errorf("context compiler is required")
	}
	if registry == nil {
		return nil, fmt.Errorf("tool registry is required")
	}
	workspace, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	return &RealContextBuilder{
		project:   loadProjectInstructions(workspace, userDir, trusted),
		workspace: workspace, userDir: userDir,
		registry: registry, contextLimit: contextLimit, compiler: compiler,
	}, nil
}

// SetTrusted reloads instructions after the workspace's trust changes, so
// trusting a workspace mid-session picks up its instruction files.
func (cb *RealContextBuilder) SetTrusted(trusted bool) {
	project := loadProjectInstructions(cb.workspace, cb.userDir, trusted)
	cb.mu.Lock()
	cb.project = project
	cb.mu.Unlock()
}

func (cb *RealContextBuilder) projectInstructions() string {
	cb.mu.RLock()
	defer cb.mu.RUnlock()
	return cb.project
}

func (cb *RealContextBuilder) Prepare(ctx context.Context, request ContextRequest) (*PreparedContext, error) {
	if request.Session == nil {
		return nil, fmt.Errorf("context session is required")
	}
	compiled, err := prompts.Compile(request.Profile)
	if err != nil {
		return nil, err
	}
	limit := 0
	if cb.contextLimit != nil {
		limit = cb.contextLimit()
	}
	catalog, err := cb.registry.Catalog()
	if err != nil {
		return nil, err
	}
	history := []models.Message{}
	if request.Session != nil {
		history = request.Session.DeriveMessages()
	}
	mode := contextToolMode(request)
	researchOnly := tools.IsResearchOnly(ctx)
	readOnly := tools.IsReadOnly(ctx) || researchOnly || mode == tools.ToolModeAudit || mode == tools.ToolModeSide
	taskID := request.TaskID
	if taskID == "" {
		taskID = request.Session.ActiveTaskID
	}
	prepared, err := cb.compiler.Prepare(ctx, contextcompiler.Request{
		SessionID: request.Session.ID, TaskID: taskID, Turn: request.Turn, Step: request.Step, Objective: request.Objective,
		OverflowPressure: request.OverflowPressure, Provider: request.Session.Provider, Model: request.Session.Model,
		ContextLimit: limit, Control: compiled.Control, PromptMetadata: compiled.Metadata, ProjectInstructions: cb.projectInstructions(), ToolCatalog: catalog, ToolMode: mode, ToolReadOnly: readOnly, ToolResearchOnly: researchOnly, ToolApprovalMode: request.Session.ApprovalMode, ToolDryRun: request.Session.DryRun, History: history,
	})
	if err != nil {
		return nil, err
	}
	prompt := prepared.Prompt
	if request.Profile == protocol.SideAnswer {
		prompt.ActiveTools = nil
		prompt.ToolDefinitions = nil
		prompt.Metadata.SelectedTools = nil
	}
	if request.Session != nil && request.Session.PlanModeActive() {
		prompt.System = strings.TrimSpace(prompt.System + "\n\n# Plan Mode Policy\n" + prompts.PlanModePolicy)
	}
	if request.Session.Origin == "subagent" {
		prompt.Reminder = strings.TrimSpace(prompt.Reminder + "\n\n" + subagentReportContract)
	}
	if checklist := renderTodoReminder(request.Session.CurrentTodos()); checklist != "" {
		// The checklist rides in the per-step reminder, so it survives
		// compaction and keeps long tasks on track without touching System.
		prompt.Reminder = strings.TrimSpace(prompt.Reminder + "\n\n" + checklist)
	}
	if check := stepCheck(request.Step); check != "" && request.Profile == protocol.Execution {
		prompt.Reminder = strings.TrimSpace(prompt.Reminder + "\n\n" + check)
	}
	return &PreparedContext{Prompt: prompt, commit: func(ctx context.Context) error { return cb.compiler.Commit(ctx, prepared) }}, nil
}

// stepCheck asks a long-running request, now and then, whether it is still
// moving. It rides in the per-step reminder, so it costs no cached prefix and
// never accumulates in the history.
func stepCheck(step int) string {
	const first, every = 10, 5
	if step < first || (step-first)%every != 0 {
		return ""
	}
	return fmt.Sprintf("Step %d of this request. If what you have already settles it, finish now. "+
		"Otherwise continue with the one action that moves it forward most, and drop side work the user did not ask for.", step)
}

func (cb *RealContextBuilder) RecordObjective(ctx context.Context, sessionID, taskID, objective string) error {
	return cb.compiler.RecordObjective(ctx, sessionID, taskID, objective)
}

func (cb *RealContextBuilder) RecordUsage(ctx context.Context, prompt *models.Prompt, usage providers.Usage) error {
	if prompt == nil {
		return nil
	}
	return cb.compiler.RecordUsage(ctx, prompt.ManifestID, usage.InputTokens, usage.OutputTokens)
}

func (cb *RealContextBuilder) ObserveTool(ctx context.Context, sessionID, taskID string, observation ToolObservation) error {
	return cb.compiler.ObserveTool(ctx, sessionID, taskID, contextcompiler.ToolObservation{Name: observation.Name, Status: observation.Status, Success: observation.Success, ArtifactID: observation.ArtifactID})
}

// projectInstructionFiles are read from the workspace root of a trusted
// workspace. Every file that exists is loaded, so a repository written for
// another agent (AGENTS.md, CLAUDE.md) still guides Supremo.
var projectInstructionFiles = []string{"SUPREMO.md", "AGENTS.md", "CLAUDE.md"}

const maxProjectInstructionBytes = 64 << 10

// loadProjectInstructions combines the user's personal SUPREMO.md with the
// workspace instruction files, labelling each source and skipping duplicate
// content (such as AGENTS.md symlinked to CLAUDE.md).
// subagentReportContract asks a child agent for a condensed result: its parent
// sees only the child's final message, so it should be a report, not a log.
const subagentReportContract = "# report contract\nYou are a subagent working for a parent agent. When you finish, reply with a concise report (about 1,500 tokens at most): what you found or changed, with file:line references, and any open questions. Your final message is the only thing the parent sees."

func loadProjectInstructions(workspace, userDir string, trusted bool) string {
	type source struct{ label, path string }
	var sources []source
	if userDir != "" {
		sources = append(sources, source{"your personal instructions (" + filepath.Join(userDir, "SUPREMO.md") + ")", filepath.Join(userDir, "SUPREMO.md")})
	}
	if trusted && workspace != "" {
		for _, name := range projectInstructionFiles {
			sources = append(sources, source{name, filepath.Join(workspace, name)})
		}
	}
	seen := map[string]bool{}
	var parts []string
	remaining := maxProjectInstructionBytes
	for _, src := range sources {
		data, err := os.ReadFile(src.path)
		if err != nil {
			continue
		}
		content := strings.TrimSpace(string(data))
		if content == "" || seen[content] {
			continue
		}
		seen[content] = true
		if len(content) > remaining {
			cut := remaining
			for cut > 0 && (content[cut]&0xC0) == 0x80 {
				cut--
			}
			content = content[:cut] + "\n[… truncated: instruction files are limited to 64 KiB]"
		}
		remaining -= len(content)
		parts = append(parts, "From "+src.label+":\n"+content)
		if remaining <= 0 {
			break
		}
	}
	return strings.Join(parts, "\n\n")
}

func contextToolMode(request ContextRequest) tools.ToolMode {
	if request.Session != nil && request.Session.PlanModeActive() {
		return tools.ToolModePlanning
	}
	if request.Mode != "" {
		return request.Mode
	}
	if request.Profile == protocol.Execution {
		return tools.ToolModeExecution
	}
	return tools.ToolModeNormal
}
