---
name: supremo-composition
description: Change how Supremo is assembled and started, covering internal/app (the composition root App, NewWithRuntimeOverrides, registerBuiltinTools/registerSubagentTools/registerPlanAndInteractionTools, buildProviderManager, newRuntimeHooks, Close ordering, TrustWorkspace, RemoveWorkspaceState) and cmd/supremo (CLI flags, TUI startup, one-shot --prompt mode through app.AgentAPI, `supremo serve` loopback server, signal forwarding, version injection). Use when registering a new provider, tool, hook, or service; changing startup, shutdown, or CLI flags; or wiring a new dependency into backend.Service or the RuntimeManager factory.
---

# Supremo composition root and CLI

Load `supremo-project` first. `internal/app` is the only place that knows every concrete type. There is deliberately no plugin loader: a new capability means implementing an existing contract and registering it here.

## Files

| Path | Role |
| --- | --- |
| `internal/app/app.go` | `App` struct, `New`, `NewWithRuntimeOverrides`, `Close`, `TrustWorkspace`, `AgentAPI` (legacy interface), `ToolActivityAPI` |
| `internal/app/tools.go` | Tool registration with explicit `ToolMetadata`; helpers `inspectFS`, `writeFS` |
| `internal/app/providers.go` | `buildProviderRegistry` (`providers.RegisterBuiltins`), `buildProviderManager` (Initialize, then `ApplyRuntimeOverrides`) |
| `internal/app/capabilities.go` | `newRuntimeHooks`: repeat guard (AfterTool and UserInput), observation reuse (BeforeTool and AfterTool), plan guard (BeforeTool) |
| `internal/app/purge.go` | `RemoveWorkspaceState(root)` |
| `cmd/supremo/main.go` | `parseCLI`, TUI startup, `runOneShot`, `runServer`, `openSession`, `forwardInterrupts` |

## Construction order (NewWithRuntimeOverrides)

```text
os.Getwd -> trust gate (security.TrustManager, dialog, fail closed) -> ctx WithWorkspaceTrust
-> state.OpenContext(workspace)
-> config dir: state.DataDir(), or legacy ~/.supremo when only it has credentials.json
-> providers: FileCredentialStore -> buildProviderManager(overrides)
-> tools.NewRegistry -> registerBuiltinTools
-> questions.NewService(nil) + interaction.NewBroker(store) -> registerPlanAndInteractionTools
-> agent.NewDurableMemory(workspace)
-> context.New(store) -> agent.NewRealContextBuilder(registry, compiler, pm.ContextLimit, trusted)
-> agent.NewRuntimeManager(factory)   // factory builds per-session: tools.NewManager(registry)
                                       //   + SetApprovalRecorder(broker) + agent.NewAgent(... newRuntimeHooks)
-> agent.NewSubagentManager -> registerSubagentTools -> subagents.Recover(ctx)
-> backend.New(workspace, "dev", store, runtimes, subagents, pm, registry, compiler, questions, broker)
```

Shared per workspace: state store, provider manager, registry, compiler, context builder, transcript, question service, broker. Created per session inside the factory: `tools.Manager` (pending approval, activity), the `Agent`, and the `HookSet` (repeat and observation state). Keep that split. Anything holding session-mutable state belongs inside the factory.

`Close` order: backend, then subagents, then runtimes, then `state.CloseWorkspace`. Errors are joined with `errors.Join`.

## CLI modes (`cmd/supremo/main.go`)

| Invocation | Path |
| --- | --- |
| `supremo` (TTY) | `openSession`, then `Backend.SetVersion(version)`, `Backend.Start(ctx)`, `ui.New(application.Backend, ..., ui.Options{Trusted, TrustWorkspace, Purge, ...})`, then `tea.NewProgram(..., tea.WithoutSignalHandler())`. SIGINT/SIGTERM are forwarded as `ui.InterruptMsg` |
| `supremo -p "..."`, positional text, or piped stdin | One-shot: `application.Agent.Run` (legacy `AgentAPI`). `--plan` and `--approve` apply only here |
| `supremo serve [--listen 127.0.0.1:0]` | `runServer`: `transport/http.Listen` with a fresh token. Rejects session, prompt, plan, and approve flags |
| `--session`, `--resume` | Explicit or resumed session ID |
| `--provider --model --endpoint --api-key` | `providers.RuntimeOverrides` for this process only |
| `--debug` | `Agent.SetDebug(true)`; logs only in `-tags debug` builds |
| `supremo version`, `--version` | Prints `main.version`, injected by `-ldflags "-X main.version=..."` |

## Recipes

**Register a tool.** Add an entry to the right `register*` function in `internal/app/tools.go` with complete `ToolMetadata`. Tools needing a service, such as `SubagentManager` or `questions.Service`, are registered after that service exists. See `supremo-tools` for metadata semantics.

**Register a provider.** Add it in `providers.RegisterBuiltins`, not in `internal/app` (see `supremo-providers`). `internal/app/providers_test.go` asserts the builtins are present.

**Add a hook.** Implement a `runtime.BeforeToolObserver`, `AfterToolObserver`, or `UserInputObserver` in `internal/capabilities/<name>` and add it in `newRuntimeHooks`. Hooks are advisory or policy checks. They may reuse or reject a call and stage the next Step's input, but they must not mutate the model surface or end a turn.

**Add a backend dependency.** Extend `backend.New`'s parameter list and its nil check together, update the call in `app.go`, and update every test that constructs `backend.Service` (`rg -n 'backend.New\(' internal`).

## Rules

- Do not add a second composition path, global singleton, or `init()` registration. Everything is explicit here.
- Frontends receive `api.Client` (`App.Backend`), never `App.Agent` or `App.Runtimes`. `AgentAPI` is reserved for one-shot mode and focused tests.
- Keep startup failures wrapped with context (`fmt.Errorf("initialize X: %w", err)`). Trust failures degrade to restricted mode rather than aborting, except a user cancel.

## Tests

```sh
go test ./internal/app ./cmd/supremo
go build ./cmd/supremo && go build -tags debug ./cmd/supremo
go test ./... && go vet ./...     # composition changes are cross-package by nature
```

`cmd/supremo/main_test.go` covers flag parsing. `main_e2e_test.go` covers signal-to-`InterruptMsg` forwarding and runs the TUI program against an injected terminal.
