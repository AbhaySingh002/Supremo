---
name: supremo-agent-core
description: Change Supremo's agent runtime in internal/agent, covering the Turn/Step state machine (driver.go, loop.go), provider calls and retries, request freezing and digests, context-pressure recovery (pruning and compaction), the bounded parallel tool scheduler, the session surface and Session persistence, working memory, RuntimeManager (one Agent per session, progress fan-out, approvals, cancellation), and SubagentManager (durable child sessions, scopes, FIFO queue, recovery). Use for any edit under internal/agent or when debugging turn ordering, stuck or duplicated tool results, compaction loops, cancellation, or subagent lineage.
---

# Supremo agent core

Load `supremo-project` first. `internal/agent` is the only package that may advance a Turn, finish a Step, or order tool results. Read `docs/architecture/agent-core.md`, `session-context.md`, `tooling-and-scheduler.md`, and `multi-agent.md` before large changes.

## File map

| File | Owns |
| --- | --- |
| `agent.go` | `Agent` struct, `NewAgent`, approvals passthrough, the tool scheduler (`executeAll`, `executeGroup`, `prepareOne`, `dispatchPrepared`, `commitOne`, `synthesizeRemaining`), `maxParallelTools: 4` |
| `driver.go` | `runTurn`, `runStep`, `completeStep`, `finishTools`, `finishTurn`, `repairAndFold`, `terminalContext`, `stepContext` (Plan Mode), `validatePressureResult`, `maxConsecutiveToolFailures = 5` |
| `loop.go` | `Run`, `RunAccepted`, `AnswerSideQuestion`, `completeWithRetry`, `parseCompletion`, session naming |
| `inbox.go` | Steering and follow-up messages claimed at Step boundaries |
| `request_envelope.go` | `freezeProviderRequest`: deep-copy, compact and sort tool schemas, strip metadata, canonical JSON, SHA-256 digests |
| `token_meter.go` | `TokenMeter`, `EstimateTokens`, `EstimateMessageTokens` |
| `pressure.go`, `pruner.go`, `compaction.go` | `RealContextPressureManager` (`DefaultThresholdRatio = 0.80`), `ToolResultPruner` (`PruneThresholdChars = 8192`), `CompactionEngine`, `SelectCompactionRange`, `balanceToolBoundary` |
| `context_builder.go` | `RealContextBuilder` adapts `context.Compiler`; reads `SUPREMO.md` or else `AGENTS.md` once at construction, only when trusted |
| `session.go`, `surface.go` | `Session` JSON (saved through the store), plan-mode flag (`json:"-"`, folded from events: read it from the live session or `tools.IsResearchOnly`, never from stored JSON), `AttachSurface`, incremental `PullSurface`, `DeriveMessages` |
| `durable_memory.go`, `transcript.go` | `DurableMemory` (`TranscriptStore`): appends messages and harness events to `state.Store`, legacy import |
| `state_recorder.go` | Tool lifecycle to durable observations and workspace snapshots |
| `working_memory.go`, `observation.go`, `todo.go` | Structured focus, evidence, and failures; tool observations; todo state |
| `runtime_manager.go` | `RuntimeManager`: `For`, `RunAccepted`, `CancelSession`, `ResolveApprovalSession`, `SubscribeProgress`, `Release`, `Close` (5s drain) |
| `subagent.go` | `SubagentManager`: `Start`, `SendIdempotent`, `Wait`, `List`, `Interrupt`, `Recover`, per-child worker |
| `events.go`, `turn_logging.go`, `stream_diagnostics.go` | `ProgressEvent` kinds, debug-only turn logs |

## Canonical turn

```text
runTurn: name session if needed -> persist provider/model on Session -> syncSessionSurface
  -> repairAndFold (sessionlog.RepairTail) -> turn/start -> user/message -> recordObjective
  loop runStep:
    step/start -> claim inbox -> completeStep:
        Prepare (compiler, read-only) -> freeze + measure exact envelope
        -> pressured? prune/compact durable surface, rebuild (max 3 passes, each must
           advance surface generation AND reduce tokens, else ErrContextNotConverging)
        -> Commit manifest -> persist request/context (+request/header) -> provider call with retry
        -> provider context overflow: same reduction path, then retry
    -> persist assistant/message -> tool calls? finishTools : stepComplete
    step/end (terminal write, reason completed|continued|blocked|error)
  -> turn/end (reason completed|blocked|aborted|error)
```

The Step status decides what happens next: `stepContinue` loops, `stepBlocked` ends the turn as blocked (pending approval), `stepFatal` ends with error, and completion ends the turn unless the inbox has a next step.

## Tool scheduler (in `agent.go`)

1. Group consecutive calls whose descriptor is `ParallelSafe`. Any other call forms a group of one, which acts as a barrier.
2. `prepareOne` runs in model order: persist `tool/call`, run `BeforeTool` hooks, resolve cached or blocked calls.
3. `dispatchPrepared` runs at most `parallelLimit()` (4) bodies at once within a safe group.
4. `commitOne` runs in model order: persist the result, run `AfterTool` hooks, observe context, then `applyToolControl` (for example, the plan-mode exit requested by `exit_plan_mode`).
5. On cancellation or a stop condition, `synthesizeRemaining` writes causal cancelled results for unstarted calls. Every call still gets exactly one result.
6. After 5 consecutive tool failures with no success in between, the turn aborts instead of looping.

## RuntimeManager and sessions

- `For(sessionID)` returns the same `*Agent` for a session and a fresh one (from the `AgentFactory` in `internal/app`) for others. Never share an `Agent`, a `tools.Manager`, or a pending approval across sessions.
- `begin` combines the caller context with the runtime context. `CancelSession` cancels the active turn. `Close` cancels all runtimes and waits 5s (`ErrRuntimeShutdownTimeout`).
- Progress: `SubscribeProgress(buffer)` fans `ProgressEvent`s out to subscribers (the backend). `routeProgress` tags each event with its session ID.
- Legacy helpers (`ApprovePendingTool`, `DenyPendingTool`) resolve only when exactly one runtime has a pending approval. New code uses `ResolveApprovalSession`.
- Plan Mode is read at each Step through `stepContext`, which sets `tools.WithResearchOnly`. An approved `exit_plan_mode` affects only the following Step.

## Subagents

- `Start` validates parent, label (session-name rules), prompt, and scope (`local_read` by default, or `execution`). It enforces `maxDelegationDepth = 3`, refuses to let a `local_read` parent create an `execution` child, and forces `local_read` in Plan Mode. Children inherit provider, model, approval mode, and dry-run, and can never widen them.
- Creation is idempotent and atomic: the child session, `subagent/descriptor`, and `subagent/message.queued` are written together (`createChildIdempotent`).
- Each child has one FIFO worker: `subagent/run.start`, then the normal child turn, then `subagent/run.end`. Idle runtimes are released and cold-resumed later.
- Lineage rules: only the direct parent may `Send` or `Wait`. Any ancestor may `Interrupt`. Self, sibling, stale, and unknown lineage is rejected (`requireDirectChild`, `isAncestor`).
- `Recover`: a queued message without a start resumes. An unmatched start completes only if child history proves the turn completed. Otherwise it is marked interrupted and never replayed.

## Change rules

- Use `appendHarness` for gate events and `appendTerminalHarness`/`appendTerminalConfigured` for terminal events. Terminal writes use `terminalContext` (2s, `WithoutCancel`).
- When work and its terminal write both fail, return `errors.Join(workErr, fmt.Errorf("persist ...: %w", endErr))`.
- Do not change the provider-visible envelope without updating `request_envelope_test.go`. Digests must stay stable across trace IDs and timestamps.
- Compaction must keep a call and its results on the same side of the cutoff (`balanceToolBoundary`). Reject summaries that are empty, ended by `max_tokens`, not smaller than the range they replace, or generated after that range changed.
- Surface replacement appends events. Never rewrite or delete history.
- Context state advances only at durable objective and tool-observation boundaries.

## Tests

The package has focused suites for each concern, such as `loop_test.go`, `driver_test.go`, `scheduler_test.go`, `pressure_test.go`, `compaction_test.go`, `subagent_test.go`, `runtime_manager_test.go`, `plan_mode_turn_test.go`, `error_resilience_test.go`, and `fs_safety_test.go`. Shared fixtures live in `agent_test_helpers_test.go`; reuse them instead of adding new fakes.

```sh
go test -race ./internal/agent
go test -race ./internal/agent -run 'Scheduler|Subagent|Pressure'
make precommit        # required: this package is concurrency- and storage-sensitive
```
