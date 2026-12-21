---
name: supremo-project
description: Entry point for any change to the Supremo Go coding-agent repository (module github.com/AbhaySingh002/supremo). Use first for every Supremo task to learn the layer map, package ownership, global durability and safety invariants, validation commands, and which component skill to load next (UI, backend service, agent core, context compiler, state/sessionlog, providers, tools, security, composition root). Trigger on any mention of Supremo, internal/<package> paths, cmd/supremo, sessions, runs, turns, tools, providers, or the TUI in this repo.
---

# Supremo project skill

Supremo is a terminal coding agent written in Go 1.26 with a Bubble Tea v2 TUI. This skill is the map. Load it first, then load the component skill for the package you will change. `AGENTS.md`, `PROJECT.md`, `DEVELOPMENT.md`, and `docs/architecture/*.md` are the authoritative project documents; this skill condenses them and records facts verified in code that the docs get wrong.

## Layer map

```text
interactive TUI (internal/ui) ──> api.Client ──> backend.Service ─┐
HTTP/SSE client ──> transport/http ──> backend.Service ───────────┤
backend.Service ──> agent.SubagentManager ────────────────────────┤
one-shot CLI ──> app.AgentAPI (legacy) ───────────────────────────┤
                                                                   v
                                                  agent.RuntimeManager
                                      one *agent.Agent per session (+ child sessions)
                                                                   |
               context.Compiler  |  providers.Manager  |  tools.Manager (+ runtime.HookSet)
                                                                   |
                         state.Store  +  sessionlog records  +  temporary artifacts
```

## Which skill to load

| You are changing | Load |
| --- | --- |
| `internal/ui/**`, slash-command UX, rendering, keys, themes | `supremo-ui` |
| `internal/api`, `internal/backend`, `internal/transport/http`, `internal/interaction/**` | `supremo-backend-service` |
| `internal/agent` turn/step loop, scheduler, pressure, compaction, runtimes, subagents | `supremo-agent-core` |
| `internal/context`, `internal/prompts`, `internal/parser`, `internal/protocol` | `supremo-context-compiler` |
| `internal/state`, `internal/sessionlog`, `internal/storage` | `supremo-state-sessionlog` |
| `internal/providers` | `supremo-providers` |
| `internal/tools/**`, `internal/hostexec`, `internal/capabilities/**`, `internal/runtime` | `supremo-tools` |
| `internal/security`, `internal/logging`, trust and restricted mode, redaction | `supremo-security` |
| `internal/app`, `cmd/supremo`, registering a provider/tool/hook, startup and shutdown | `supremo-composition` |

A change that crosses packages needs every relevant skill. Most features touch at least `supremo-composition` (registration) plus the owning package.

## Package ownership (enforced boundaries)

- `internal/app` is the only composition root. Register providers, tools, hooks, runtimes, subagents, and the backend there. There is deliberately no plugin loader.
- `internal/api` owns the transport-neutral, versioned (`api.Version = 1`) frontend contract and event DTOs.
- `internal/backend` owns run admission, idempotency, snapshots, interactions, recovery, and subscriptions.
- `internal/ui` may import `internal/api`, `internal/commands`, `internal/hostexec`, and its own subpackages only. `internal/ui/dependency_test.go` fails the build if it imports agent, app, backend, context, interaction, providers, repository, sessionlog, state, or tools.
- `internal/agent` owns turn and step lifecycles, pressure recovery, tool-result ordering, runtimes, and subagent orchestration.
- `internal/context` prepares provider-neutral requests and performs no writes during `Prepare`; `Commit` happens only for requests that will be sent.
- `internal/providers` adapts wire protocols. No loop policy, no durable messages.
- `internal/tools` owns metadata, policy, approvals, and execution. Filesystem CAS stays in `internal/tools/filesystem`.

Interactive frontends use `api.Client`. `app.AgentAPI` exists only for the one-shot CLI and focused tests: never add new frontend calls to concrete agents.

## Global invariants (break none of these)

1. Persist lifecycle gates (`turn/start`, `step/start`, `tool/call`, request records) before calling a provider or tool. Fail closed if the write fails.
2. Terminal writes (`step/end`, `turn/end`, tool results, `run/end`) use a fresh two-second context derived with `context.WithoutCancel`, so cancellation cannot erase the outcome. Join both errors with `errors.Join` when work and terminal persistence both fail.
3. Every assistant tool call gets exactly one model-visible `tool/result`, including cancellation and restart repair. Never separate a call from its results during pruning or compaction.
4. Message rows, projections, and model-surface events commit atomically (`state.Store.AppendMessage` writes the message and its events under one lock).
5. Request digests cover only the frozen provider-visible envelope; exclude trace IDs and timestamps.
6. One mutable runtime per session. Share only workspace-wide services.
7. `ParallelSafe` is false unless a tool is proven reentrant. Safe bodies may overlap (max 4), but results commit in model order.
8. Subagent identity, queue, scope, lineage, and results are durable. Children never widen inherited authority.
9. Credentials never appear in DTOs, events, logs, errors, command history, or rendered output.
10. Preserve API version 1 wire behavior and existing sessions unless the task explicitly changes compatibility.

## Facts verified in code (docs may disagree)

- `state.Store` is in memory and per process (see the comment on `Store` in `internal/state/store.go`). "Durable" means committed to the in-process event log before side effects. Session metadata is the only per-session file: `<workspace>/.sessions/<id>.state.json`, written with `storage.WriteFileAtomic`. Restart recovery code exists and must stay correct, but the event log itself does not outlive the process.
- The Plan Mode read-only command validator is `terminal.ValidateReadOnlyCommand` in `internal/tools/terminal/validate.go`. It uses `internal/hostexec` helpers (`BaseCommandName`, `WordString`, `QuoteArgs`), but `hostexec` itself contains no `ValidateReadOnlyCommand` despite what `docs/architecture/runtime-composition.md` says.
- Registered tools (see `internal/app/tools.go`): `read_file`, `write_file`, `replace_in_file`, `rename_file`, `delete_file`, `execute_command`, `web_fetch`, `web_search`, `todo_write`, `ask_user_question`, `exit_plan_mode`, `subagent`, `list_agents`, `send_message`, `wait_agent`, `interrupt_agent`. There are no `glob` or `grep` tools, although the docs name them as examples.
- Built-in providers: gemini, openai, anthropic, openrouter, groq, nvidia, mistral, openai-compatible.

## Working rules (from AGENTS.md)

1. Read the full code path before editing. Run `git status --short` and keep unrelated changes.
2. Search with `rg`; inspect every caller of shared code you change.
3. Reuse existing helpers, the standard library, or an installed dependency before writing new code. Do not add speculative abstractions, configuration switches, compatibility layers, or dependencies.
4. Fix the root cause at the narrowest shared boundary, with the smallest complete change.
5. Wrap errors with operation context. Preserve `context.Context` cancellation.
6. Never use destructive Git commands. Do not reformat untouched files. Do not commit unless asked.

## Validation

```sh
gofmt -l <changed files>          # must print nothing
go test ./internal/<package>
go test -race ./internal/<concurrent package>   # agent, backend, state, tools, transport/http
# repository-wide or cross-package changes:
go test ./... && go vet ./... && go build ./cmd/supremo
# concurrency, storage, provider, release, or broad UI changes:
make precommit                     # fmt, vet (+debug tag), race tests (+debug tag), both builds
git diff --check
```

Debug builds (`make dev`, `-tags debug`) write redacted logs to `<project>/.supremo-dev/logs/supremo-debug.log`. Release builds compile logging out through `//go:build !debug`. Never add logging that bypasses `internal/logging`.

## Finishing

Confirm that docs and examples still match the behavior, no stale filename references remain, and `git diff --check` passes. Report changed files, the validation commands you ran with their results, and any unresolved risk.
