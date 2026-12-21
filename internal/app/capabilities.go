package app

import (
	"context"

	"github.com/AbhaySingh002/supremo/internal/capabilities/observation"
	"github.com/AbhaySingh002/supremo/internal/capabilities/plan"
	"github.com/AbhaySingh002/supremo/internal/capabilities/repeat"
	"github.com/AbhaySingh002/supremo/internal/runtime"
	"github.com/AbhaySingh002/supremo/internal/tools"
)

func newRuntimeHooks(workspace string) *runtime.HookSet {
	hooks := runtime.NewHookSet()
	repeatCapability := repeat.New(repeat.Config{})
	hooks.AddAfterTool(repeatCapability)
	hooks.AddUserInput(repeatCapability)
	observationCapability := observation.New(workspace)
	hooks.AddBeforeTool(observationCapability)
	hooks.AddAfterTool(observationCapability)
	// The step context carries the Plan Mode boundary the agent evaluated for
	// this step; tools.Manager enforces the same boundary independently.
	planGuard := plan.NewGuard(func(ctx context.Context, _ string) bool {
		return tools.IsResearchOnly(ctx)
	})
	hooks.AddBeforeTool(planGuard)
	return hooks
}
