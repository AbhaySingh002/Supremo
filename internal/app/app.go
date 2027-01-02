package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/AbhaySingh002/supremo/internal/agent"
	"github.com/AbhaySingh002/supremo/internal/backend"
	"github.com/AbhaySingh002/supremo/internal/browser"
	contextcompiler "github.com/AbhaySingh002/supremo/internal/context"
	interactionbroker "github.com/AbhaySingh002/supremo/internal/interaction"
	"github.com/AbhaySingh002/supremo/internal/interaction/questions"
	"github.com/AbhaySingh002/supremo/internal/logging"
	"github.com/AbhaySingh002/supremo/internal/parser/models"
	"github.com/AbhaySingh002/supremo/internal/providers"
	"github.com/AbhaySingh002/supremo/internal/security"
	"github.com/AbhaySingh002/supremo/internal/state"
	"github.com/AbhaySingh002/supremo/internal/tools"
)

// AgentAPI preserves the legacy one-shot CLI and focused agent tests. Stateful
// frontends use api.Client through App.Backend instead.
type AgentAPI interface {
	Run(context.Context, *agent.Session, string) (string, error)
	AnswerSideQuestion(context.Context, string, string) (string, error)
	SetProgress(func(agent.ProgressEvent))
	ApprovePendingTool() bool
	ApprovePendingToolWithInput(any) bool
	DenyPendingTool(string) bool
	SetPlanMode(context.Context, *agent.Session, bool) error
	ClearMemory(context.Context, string) error
	ReadAllTranscript(context.Context, string) ([]models.Message, error)

	DeleteSession(context.Context, string, string) error
	SetDebug(bool)
	Debug() bool
}

type ToolActivityAPI interface {
	Recent() []tools.Activity
}

var _ AgentAPI = (*agent.Agent)(nil)
var _ AgentAPI = (*agent.RuntimeManager)(nil)

// App is the composition root that holds the high-level initialized dependencies.
type App struct {
	Agent           AgentAPI
	Runtimes        *agent.RuntimeManager
	Subagents       *agent.SubagentManager
	ProviderManager *providers.Manager
	Registry        *tools.Registry
	ToolManager     ToolActivityAPI
	QuestionService *questions.Service
	State           *state.Store
	Context         *contextcompiler.Compiler
	Backend         *backend.Service
	Browser         *browser.Manager
	Workspace       string
	Trusted         bool
	Temporary       bool // another Supremo has this folder's history open; chats here are not saved

	contextBuilder *agent.RealContextBuilder
}

// New constructs the application, initializing and wiring together all subsystems.
func New() (*App, error) {
	return NewWithRuntimeOverrides(providers.RuntimeOverrides{})
}

// NewWithRuntimeOverrides constructs the application with process-local provider settings.
func NewWithRuntimeOverrides(overrides providers.RuntimeOverrides) (*App, error) {
	ctx := context.Background()
	workspace, err := os.Getwd()
	if err != nil {
		return nil, fmt.Errorf("find workspace: %w", err)
	}

	// Workspace trust gate: the working directory is untrusted until the user
	// explicitly trusts it. The decision gates repository instruction loading,
	// session state restoration, and tool approval policy. Unreadable trust
	// state or a failed prompt fails closed to restricted mode.
	trusted := false
	if trustManager, err := security.NewTrustManager(security.DefaultTrustDir()); err != nil {
		logging.Warn("workspace trust state unavailable (%v); running restricted", err)
	} else if trusted = trustManager.IsTrusted(workspace); !trusted {
		prompted, err := security.PromptWorkspaceTrust(workspace)
		if err != nil {
			if errors.Is(err, security.ErrCanceled) {
				return nil, err
			}
			logging.Warn("workspace trust prompt failed (%v); running restricted", err)
		} else if prompted {
			if err := trustManager.Trust(workspace); err != nil {
				logging.Warn("could not persist workspace trust (%v)", err)
			}
			trusted = true
		}
	}
	ctx = security.WithWorkspaceTrust(ctx, trusted)

	// Sessions, their event logs, and working state survive restarts: the
	// store journals to the user's data directory, never into the repository.
	store, err := state.OpenDurable(workspace, state.DataDir())
	temporary := errors.Is(err, state.ErrInUse)
	if temporary {
		store, err = state.Open(workspace) // in memory, so the two never share a file
	}
	if err != nil {
		return nil, fmt.Errorf("open workspace state: %w", err)
	}

	// 1. Load/Create configuration using Provider Manager.
	home, _ := os.UserHomeDir()
	configDir := state.DataDir()
	if home != "" {
		if _, err := os.Stat(filepath.Join(configDir, "credentials.json")); errors.Is(err, os.ErrNotExist) {
			legacyConfigDir := filepath.Join(home, ".supremo")
			if _, legErr := os.Stat(filepath.Join(legacyConfigDir, "credentials.json")); legErr == nil {
				configDir = legacyConfigDir
			}
		}
	}

	credStore := providers.NewFileCredentialStore(configDir)
	providerManager, err := buildProviderManager(ctx, configDir, credStore, overrides)
	if err != nil {
		return nil, fmt.Errorf("initialize provider manager: %w", err)
	}

	// 2. Create Tool Registry and Question Service.
	registry := tools.NewRegistry()
	if err := registerBuiltinTools(registry); err != nil {
		return nil, err
	}

	questionService := questions.NewService(nil)
	interactionBroker := interactionbroker.NewBroker(store)
	if err := registerPlanAndInteractionTools(registry, questionService); err != nil {
		return nil, err
	}

	browserManager := browser.New(state.DataDir())
	if err := registerWebTools(registry, browserManager); err != nil {
		return nil, err
	}

	// 5. Initialize the durable transcript.
	transcript, err := agent.NewDurableMemory(workspace)
	if err != nil {
		return nil, fmt.Errorf("open durable transcript: %w", err)
	}

	// 6. Load the fixed prompt templates once.
	compiler := contextcompiler.New(store)
	contextBuilder, err := agent.NewRealContextBuilder(registry, compiler, providerManager.ContextLimit, trusted, security.DefaultTrustDir())
	if err != nil {
		return nil, fmt.Errorf("failed to load prompts: %w", err)
	}

	// 7. Create one mutable runtime per session around shared workspace services.
	runtimes := agent.NewRuntimeManager(func(string) (*agent.Agent, error) {
		toolManager := tools.NewManager(registry)
		toolManager.SetApprovalRecorder(interactionBroker)
		appAgent := agent.NewAgent(
			providerManager,
			toolManager,
			contextBuilder,
			transcript,
			newRuntimeHooks(workspace),
		)
		appAgent.SetQuestions(questionService)
		return appAgent, nil
	})
	subagents, err := agent.NewSubagentManager(workspace, store, runtimes)
	if err != nil {
		return nil, fmt.Errorf("initialize subagent manager: %w", err)
	}
	if err := registerSubagentTools(registry, subagents); err != nil {
		return nil, err
	}
	if err := subagents.Recover(ctx); err != nil {
		return nil, fmt.Errorf("recover subagents: %w", err)
	}
	backendService, err := backend.New(workspace, "dev", store, runtimes, subagents, providerManager, registry, compiler, questionService, interactionBroker)
	if err != nil {
		return nil, fmt.Errorf("initialize backend service: %w", err)
	}

	backendService.SetBrowser(browserManager)

	return &App{
		Browser:         browserManager,
		Agent:           runtimes,
		Runtimes:        runtimes,
		Subagents:       subagents,
		ProviderManager: providerManager,
		Registry:        registry,
		ToolManager:     runtimes,
		QuestionService: questionService,
		State:           store,
		Context:         compiler,
		Backend:         backendService,
		Workspace:       workspace,
		Trusted:         trusted,
		Temporary:       temporary,
		contextBuilder:  contextBuilder,
	}, nil
}

// Close drains session runtimes before releasing workspace state.
func (a *App) Close() error {
	if a == nil {
		return nil
	}
	var backendErr, subagentErr, runtimeErr, stateErr error
	if a.Backend != nil {
		backendErr = a.Backend.Close()
	}
	if a.Subagents != nil {
		subagentErr = a.Subagents.Close()
	}
	if a.Runtimes != nil {
		runtimeErr = a.Runtimes.Close()
	}
	a.Browser.CloseAll()
	if a.Workspace != "" {
		stateErr = state.CloseWorkspace(a.Workspace)
	}
	return errors.Join(backendErr, subagentErr, runtimeErr, stateErr)
}

// TrustWorkspace marks the workspace as trusted in the persistent trust store
// and enables trusted execution for the running application.
func (a *App) TrustWorkspace() error {
	if a == nil || a.Workspace == "" {
		return fmt.Errorf("application workspace unavailable")
	}
	manager, err := security.NewTrustManager(security.DefaultTrustDir())
	if err != nil {
		return fmt.Errorf("open trust store: %w", err)
	}
	if err := manager.Trust(a.Workspace); err != nil {
		return fmt.Errorf("trust workspace: %w", err)
	}
	a.Trusted = true
	if a.contextBuilder != nil {
		a.contextBuilder.SetTrusted(true)
	}
	return nil
}
