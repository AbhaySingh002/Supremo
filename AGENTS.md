# Repository instructions for coding agents

This file is the single source of technical instructions for AI coding agents modifying Supremo. It applies to the entire repository.

Supremo is a terminal coding agent in Go: a Bubble Tea v2 interface (`internal/ui`) talks through `api.Client` to a backend that runs one agent per chat.

## Find your way: read little, read right

1. Find your task in [Which files for which task](#which-files-for-which-task). Open only that row's files, and its doc if you need the why
2. In a file over 500 lines, search for the symbol with `rg -n` and read that range, not the whole file
3. Follow callers with `rg -n 'Symbol\('` instead of opening neighbouring packages
4. If the task crosses layers, use the matching list in [Steps for common changes](#steps-for-common-changes)

Trust the code over any document, and fix the document in the same change when they disagree.

### Which document answers what

| Question | Read |
| --- | --- |
| Which package owns this? What happens when a user does X? | [PROJECT.md](PROJECT.md): package table, scenario paths, invariants |
| How do I build, log, debug, or release? | [DEVELOPMENT.md](DEVELOPMENT.md) |
| What does a command or key do for the user? | [COMMANDS.md](COMMANDS.md) |
| How is a turn run, and in which order is it persisted? | [docs/architecture/agent-core.md](docs/architecture/agent-core.md) |
| How are services created and wired at startup? | [docs/architecture/runtime-composition.md](docs/architecture/runtime-composition.md) |
| What does the model see? How is a long chat shortened? | [docs/architecture/session-context.md](docs/architecture/session-context.md) |
| How are tools offered, approved, and run in parallel? | [docs/architecture/tooling-and-scheduler.md](docs/architecture/tooling-and-scheduler.md) |
| How do subagents work? | [docs/architecture/multi-agent.md](docs/architecture/multi-agent.md) |
| How do I design a good terminal interface? | The `tui-tux-design` skill, if you have it |

### How a prompt travels

```text
internal/ui/update.go submitInput -> client.go submitPromptCmd -> api.Client
  -> internal/backend/runs.go SubmitPrompt (queued, durable) -> execute
  -> internal/agent/runtime_manager.go RunAccepted -> driver.go runTurn -> runStep -> completeStep
       request:  context_builder.go -> internal/context/compiler.go Prepare
       provider: loop.go completeWithRetry -> internal/providers
       tools:    driver.go finishTools -> agent.go executeAll -> internal/tools/manager.go Execute
  -> events in internal/state (format: internal/sessionlog/events.go)
  -> internal/backend/events.go Subscribe -> internal/ui/client.go applyAPIEvent -> screen
```

### Which files for which task

Paths are below `internal/` unless they start with `cmd/`. Tests sit beside the code.

**Interface**

| Task | Open first |
| --- | --- |
| Keys and what they do | `ui/keys.go`, then `updateKey` and `updateComposerKey` in `ui/update.go` |
| Screen layout, dialogs, cursor | `ui/view.go` (`screen`, `bottomRows`, `dialogView`), `ui/model.go` (`surfaceKind`, `openSurface`, `layout`) |
| Top bar, start screen, brain | `ui/header.go`, `ui/components/brain.go` |
| Line under the prompt, help text | `ui/status_bar.go` |
| Scrolling and what is drawn when | `ui/feed.go` |
| One message, answer, or thought | `ui/transcript.go`, `ui/rendering/markdown.go` |
| One tool row: verb, target, output | `ui/tool_activity.go` |
| Folded steps, quiet view | `ui/steps.go` |
| Code changes in colour, `/diff` | `ui/diff.go`, `ui/rendering/highlight.go` |
| Panels beside the chat | `ui/side.go` (`/btw`), `ui/changes.go` (`/changes`) |
| Search in the chat | `ui/find.go` |
| Prompt editor, `@` mentions | `ui/composer_input.go`, `ui/context.go`, `ui/composer/` |
| Permission question, other questions | `ui/approval/approval_model.go`, `ui/plan/decision_model.go` |
| Messages sent during a run | `ui/steer.go` |
| Streaming text | `ui/stream.go` |
| Chat, provider, and model pickers; API key | `ui/overlay.go`, `ui/providers.go`, `ui/credential.go`, `ui/selectors/` |
| Mouse | `ui/mouse.go` |
| Error wording | `ui/errors.go` |
| Colours and styles | `ui/theme/theme.go`, `ui/rendering/styles.go` |
| Backend events and requests | `ui/client.go` (`applyAPIEvent`, `updateEvent`) |
| Slash commands | `commands/commands.go`, `localCommand` in `ui/update.go`, `ui/command.go` |

**Agent and context**

| Task | Open first |
| --- | --- |
| Turn and step order, stopping, resuming | `agent/driver.go` |
| Provider call, retry, chat name, side answers | `agent/loop.go`, `runtime/retry.go` |
| Order and parallel running of tool calls | `executeAll` to `commitOne` in `agent/agent.go` |
| "Keep going?" and stuck runs | `agent/limits.go` |
| Messages added to a running turn | `agent/inbox.go` |
| Context too full: pruning, summaries | `agent/pressure.go`, `agent/pruner.go`, `agent/compaction.go`, `agent/token_meter.go` |
| What goes into a request | `context/compiler.go` (`candidates`, `selectForDecision`, `render`), `agent/context_builder.go` |
| Exact bytes and digest of a request | `agent/request_envelope.go` |
| System prompt and tool guidance | `prompts/templates/`, `prompts/compiler.go` |
| Chats and their visible history | `agent/session.go`, `agent/surface.go`, `agent/durable_memory.go` |
| One agent per chat, shutdown | `agent/runtime_manager.go` |
| Subagents | `agent/subagent.go`, `tools/subagent/tools.go` |
| Plan Mode | `capabilities/plan/`, `hostexec/readonly.go`, `stepContext` in `agent/driver.go` |
| Repeated calls, reused reads | `capabilities/repeat/`, `capabilities/observation/` |

**Backend, storage, providers, tools**

| Task | Open first |
| --- | --- |
| Frontend contract: methods, DTOs, event names | `api/types.go` |
| Runs: submit, queue, cancel, steer, recover | `backend/runs.go` |
| Chats, models, diff, health, events, answers | `backend/sessions.go`, `backend/frontend.go`, `backend/events.go`, `backend/interactions.go` |
| `supremo serve` | `transport/http/server.go` |
| Event types, replay, crash repair | `sessionlog/events.go` (`IsKnownType`, `Replay`, `RepairTail`) |
| Store, journal on disk, artifacts | `state/store.go`, `state/journal.go`, `state/domain.go` |
| One provider's protocol | `providers/<name>.go`; `openai.go` also serves groq, nvidia, and custom endpoints |
| Provider list, active provider, model limits | `providers/registry.go`, `providers/manager.go`, `providers/metadata.go` |
| Streaming events, error classes | `providers/stream.go`, `providers/provider.go`, `providers/http.go` |
| May this tool run? Approval modes | `tools/manager.go` (`Execute`), `tools/execution.go`, `tools/reach.go` |
| Tool metadata and which tools are offered | `tools/registry.go`, `app/tools.go` |
| Reading, editing, and searching files | `tools/filesystem/`; the stale-write checks are in `safety.go` |
| Running commands | `tools/terminal/execute_command.go`, `hostexec/shell.go`, `hostexec/output.go` |
| Web pages, search, Obscura | `tools/web/`, `tools/browser/browser.go`, `browser/` |
| Workspace trust, log redaction | `security/trust.go`, `security/dialog.go`, `logging/redact.go` |
| Startup, wiring, shutdown | `app/app.go` |
| CLI flags, one-shot runs, `supremo update` | `cmd/supremo/main.go`, `cmd/supremo/browser.go`, `selfupdate/selfupdate.go` |

Releases: `VERSION`, `.goreleaser.yaml`, `.github/workflows/ci.yml`, and the install scripts in `scripts/`.

### Steps for common changes

- **Slash command:** add a `Kind` and a `cmd(...)` in `internal/commands/commands.go` and its name in `commands_test.go`. If it only changes the screen, handle it in `localCommand` and list it in `backendIntent` (`internal/ui/command.go`); otherwise handle it in `executeCommandCmd`. To allow it during a run, add it to `submitWhileRunning`. Document it in COMMANDS.md
- **Tool:** implement `tools.Tool` in a package below `internal/tools`, then register it with full `ToolMetadata` in `internal/app/tools.go`. For its row in the chat, extend `toolFamilyFor`, `toolVerbs`, and `toolTarget` in `internal/ui/tool_activity.go`. Do not name tools in prompt templates; the registry describes them
- **Provider:** an OpenAI-compatible API needs only an entry in `RegisterBuiltins` (`internal/providers/registry.go`). Any other needs an adapter that passes `provider_contract_test.go`
- **`api.Client` method:** `internal/api/types.go`, then `internal/backend`, then a `case` in `dispatch` (`internal/transport/http/server.go`), then a `tea.Cmd` in `internal/ui/client.go`. Keep JSON fields additive
- **Event the interface must show:** `internal/sessionlog/events.go` (constant, payload, `IsKnownType`, `validatePayload`), the constant in `internal/api/types.go`, `frontendEvent` in `internal/backend/events.go`, `applyAPIEvent` in `internal/ui/client.go`; add it to `runScopedEvent` if it belongs to a run
- **New store mutation:** call `journalLocked` before changing memory and add its replay case in `applyRecordLocked` (`internal/state/journal.go`)

## How to write code here

**Where it goes.** Put code in the package that owns the behaviour and in the file whose topic it is. Start a new file when a topic has state or keys of its own, as `find.go`, `changes.go`, and `limits.go` do, and name it after the topic. Avoid `utils.go` and packages with one caller.

**How it looks.**
- One function does one job. Return early instead of nesting, and keep the normal path at the left edge
- Plain names from the domain: `showMatch`, `queuedMessage`, `workDone`. No `Manager` or `Helper` for something that is a function
- Comments say why, or what a caller must know. Do not repeat the code. Exported names get a doc comment
- A shortcut with a known limit says so: `// shortcut: <limit>; <when to do it properly>`
- Wrap errors with what was being done: `fmt.Errorf("list models: %w", err)`. Pass `ctx` first and honour it
- Wire new services in `internal/app`. No globals and no `init()` registration
- Interface state lives in a small struct inside `Model` (`findBar`, `changesPanel`) with its methods beside it

**When to write a helper.**
- Look first: `rg -n '^func .*<word>' internal`. Most text, path, and result handling exists already (table below)
- The same few lines in a second place: move them into one function, call it from both, and delete the copies
- Used once: leave the code where it is, unless a name makes a hard step clear or a test needs it
- Keep it unexported in the package that uses it. Share it only when a second package needs it, in the lowest package both may import
- Pass values in and return values. A helper with a boolean that switches what it does is two helpers
- Many similar cases: use a table (a map or slice of structs) as `toolVerbs`, `registerBuiltinTools`, and the command list do, not another `if`

| Need | Use |
| --- | --- |
| Fit, wrap, indent, or measure text | `components.Truncate`, `Wrap`, `Hang`, `SplitLine`, `Width`, `Join` |
| Box, menu row, text input | `components.Card`, `MenuRow`, `NewTextInput` |
| Counts, times, sizes, short paths | `countOf`, `formatDuration`, `formatTokens`, `prettyPath` in `internal/ui` |
| Clean untrusted text, read tool arguments or events | `cleanText`, `safeText`, `parseToolArgs`, `decodeEvent` in `internal/ui` |
| Keys by name | `keyIs` in `internal/ui` |
| Markdown, coloured code, coloured changes | `rendering.RenderMarkdownContent`, `rendering.HighlightLines`, `renderDiff` |
| Write a file safely, make an ID | `storage.WriteFileAtomic`, `storage.NewID` |
| Tool input, path, and result | `tools.ParseInput`, `tools.ValidateAndResolvePath`, `tools.BuildToolResult` |
| Change a workspace file | `filesystem.ResolveTarget`, `filesystem.ValidateAndExecuteMutation` |
| Quote, split, or run a command | `hostexec.QuoteArgs`, `hostexec.SplitWords`, `hostexec.Run` |
| Provider HTTP, or one whole answer | `doJSON`, `doJSONStream`, `providers.Answer` |
| Record an event; final write after a cancel | `sessionlog.New`, `sessionlog.Append`; `terminalContext` in `internal/agent` |
| Backend errors | `apiError`, `mapStateError` in `internal/backend` |
| Log in debug builds | `logging.Info`, `logging.Warn`, `logging.Error` |

**Tests.** Name the behaviour (`TestChangesAppearBesideTheChat`), drive the real path, and use a table for many inputs. One good test per behaviour.

## Easy to get wrong

- Charm libraries are v2 at `charm.land/...`. The `github.com/charmbracelet/bubbletea` and `lipgloss` paths are v1; check an API with `go doc` before using it
- `internal/ui/dependency_test.go` fails when the interface imports a backend package
- `Update` and `View` must not block: I/O belongs in a `tea.Cmd`. `topRows`, `screen`, and `textWidth` run on every frame
- Changing the chat's width, styles, or folding needs `resetFeed`; rows already drawn are not drawn again by themselves
- Live rows and rows rebuilt from history must look the same: both go through `finishTool` and `stepLines`, and tests compare them
- Measure text in terminal cells (`components.Width`), never with `len`, and give every symbol a plain fallback (`styles.Glyph`)
- Text that changes between steps belongs in the prompt's `Reminder`, not in the system text, or prompt caching stops working
- `hostexec.ValidateReadOnlyCommand` decides what runs without asking. Every loosening needs a test for a disguised write
- Tests that open a workspace store must close it with `state.CloseWorkspace`. Set `SUPREMO_DATA_DIR` to a temporary folder when running the program by hand
- In the interface tests, start from `newUITest` (`internal/ui/model_test_helpers_test.go`); in agent tests, from `agent_test_helpers_test.go`

## Work from evidence

1. Read the request and inspect the full code path before editing
2. Check `git status --short` and preserve unrelated or pre-existing changes
3. Search with `rg` or `rg --files`; inspect every caller of shared code you change
4. Reuse an existing helper, standard-library feature, platform feature, or installed dependency before adding code
5. Fix the root cause at the narrowest shared boundary
6. Implement the smallest complete change, then run the smallest relevant check

Do not add speculative abstractions, plugin systems, dependencies, compatibility layers, or configuration switches. Add one only when the task requires it and the existing contracts cannot express the behavior.

## Preserve architecture boundaries

- `internal/app` is the composition root. Register providers, tools, hooks, runtimes, subagents, and the backend there
- `internal/api` owns the transport-neutral frontend contract and event data transfer objects (DTOs)
- `internal/backend` owns durable run admission, idempotency, snapshots, interactions, recovery, and subscriptions
- `internal/ui` is a frontend. It may depend on `internal/api` and UI packages, but must not import agent, state, provider, tool, repository, context, or backend implementation packages
- `internal/agent` owns turn and step lifecycles, request pressure recovery, tool-result ordering, session runtimes, and subagent orchestration
- `internal/context` prepares provider-neutral requests without writes; commit manifests only for requests that will be sent
- `internal/state` and `internal/sessionlog` own in-memory storage, typed events, replay, projections, and temporary artifacts
- `internal/providers` adapts provider protocols. It must not own agent-loop policy or durable messages
- `internal/tools` owns tool metadata, policy, approvals, checkpoints, and execution. Filesystem compare-and-swap (CAS) checks remain in filesystem tools
- `internal/security` owns workspace trust state, persistent decision storage, and restricted-mode policy gating
- `internal/hostexec` owns AST-based shell parsing, word splitting, command validation, and shell quoting

Interactive frontends must use `api.Client`. The legacy `app.AgentAPI` exists only for one-shot CLI behavior and focused tests. Do not add new frontend calls to concrete agents.

## Protect durable behavior

- Persist lifecycle gates before calling a provider or tool; fail closed when required persistence fails
- Keep message rows, projections, and model-surface events atomic
- Preserve provider-visible tool-call and tool-result pairs during pruning, compaction, cancellation, and recovery
- Build request digests from the frozen provider-visible envelope, excluding trace identifiers and timestamps
- Advance context state only at durable objective and tool-observation boundaries
- Keep one mutable runtime per session; share only workspace-wide services
- Treat `ParallelSafe` as false unless a tool is proven reentrant; dispatch safe bodies concurrently but commit results in model order
- Keep subagent identity, queueing, scope, lineage, and terminal results durable; never widen inherited authority
- Preserve existing sessions and API version 1 wire behavior unless the task explicitly changes compatibility

## Make safe changes

- Never expose credentials through DTOs, events, logs, errors, command history, or rendered output
- Validate inputs at trust boundaries and preserve cancellation with `context.Context`
- Wrap errors with operation context; retain both causes with `errors.Join` when terminal persistence also fails
- Preserve filesystem path locking, atomic writes, read hashes, and stale-write diagnostics
- Do not use destructive Git commands, overwrite unrelated work, or reformat untouched files
- Do not add a dependency without explaining why the current modules cannot support the change
- Keep production builds free of debug logging and keep log redaction intact
- Do not coerce interactive Bubble Tea widgets (e.g., `bubbles/tree`, `bubbles/table`) for static string-formatting helpers where simple string slices or `strings.Join` already express the output cleanly
- When refactoring styling or text manipulation to library helpers (such as `lipgloss.StyleRanges`), verify with `go doc -src` whether offsets are byte, rune, or cell-width based before replacing string-building loops

## Test in proportion to risk

Run focused tests while editing, then validate the affected boundary:

```sh
go test ./internal/package_name
go test -race ./internal/concurrent_package
```

Before handing off a repository-wide or cross-package change, run:

```sh
go test ./...
go vet ./...
go build ./cmd/supremo
```

Run `make precommit` for concurrency, storage, provider, release, or broad UI changes. Apply `gofmt` to changed Go files. Add one focused regression test for non-trivial logic; avoid duplicate fixtures and tests that assert implementation details. Update terminal render fixtures only when the requested visual behavior changes.

## Finish cleanly

Confirm that documentation and examples match the implemented behavior, no stale filename references remain, and `git diff --check` passes. Report changed files, validation commands, and any unresolved risk. Do not commit unless the user asks.
