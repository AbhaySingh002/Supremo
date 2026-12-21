---
name: supremo-backend-service
description: Change Supremo's transport-neutral frontend contract and durable orchestration layer, meaning internal/api (api.Client, DTOs, event types, error codes), internal/backend (backend.Service: sessions, run admission, idempotency, per-session FIFO workers, cancellation, snapshots, interactions, recovery, subscriptions), internal/transport/http (loopback JSON-RPC plus SSE), and internal/interaction (approval/question broker, questions service). Use when adding or changing an api.Client method, an RPC method, an event type reaching frontends, run or interaction semantics, reconnect/resync behavior, or `supremo serve`.
---

# Supremo backend service, API contract, and transport

Load `supremo-project` first. This layer sits between every frontend and the agent runtimes.

## Files

| Path | Role |
| --- | --- |
| `internal/api/types.go` | `api.Client` interface, all request/response DTOs, `api.Event`, event type constants, `api.Error` and `ErrorCode`, `Version = 1` |
| `internal/backend/service.go` | `Service` struct, `New` (all dependencies required), `Start` (wires question provider and runs `recoverRuns`), `Close` (cancels workers, waits up to 5s) |
| `internal/backend/sessions.go` | `Initialize`, session CRUD, `GetSession` snapshot |
| `internal/backend/runs.go` | `SubmitPrompt`, `ensureWorker`/`work` FIFO loop, `CancelRun`, `recoverRuns`, `mapStateError` |
| `internal/backend/events.go` | `Subscribe`, `apiEvent` (state.Event to api.Event), `frontendEvent` (sets `Ignorable`) |
| `internal/backend/interactions.go` | `RespondInteraction` for approvals and questions |
| `internal/backend/agents.go` | `StartAgent`, `ListAgents`, `SendAgentMessage`, `WaitAgent`, `InterruptAgent` |
| `internal/backend/frontend.go` | Models, providers, tools, workspace status/diff, health, context status, artifacts, side questions |
| `internal/transport/http/server.go` | `Listen` (loopback only), bearer token auth, `GET /api/v1/health`, `POST /api/v1/rpc`, `GET /api/v1/events` (SSE) |
| `internal/interaction/broker.go` | `Broker`: records `interaction/requested` and `interaction/resolved`, blocks `Ask` until `ResolveQuestion` |
| `internal/interaction/questions/` | `questions.Service` plus `Provider` interface, used by `ask_user_question` and `exit_plan_mode` |

## Run lifecycle

```text
SubmitPrompt(session_id, prompt, idempotency_key)
  ready()? else BUSY (retryable)
  idempotency key "api:v1:run.submit:<key>", looked up with store.EventByIdempotency
     found + same digest     -> same Receipt (no new work)
     found + different digest -> CONFLICT
  append run/message.queued {run_id, message_id, content, request_digest}
  ensureWorker(session)      -> one goroutine per session, drains FIFO
work():
  firstPendingRun -> append run/start -> RuntimeManager.RunAccepted(...)
  -> append run/end {status: completed|failed|cancelled, output, error}
     using context.WithTimeout(context.WithoutCancel(runCtx), 2s)
```

- `requestDigest` is SHA-256 over `{session_id, prompt}`. Agent start digests `{parent, label, prompt, scope}` under key `api:v1:agent.start:<key>` while holding `s.admission`.
- Run lifecycle invariants (`runs.go`): `claimNextRun` appends `run/start` under `s.lifecycle` and registers an `activeRun{runID, cancel}` (a backend-owned run context); the worker releases its slot only after re-checking the queue under `s.mu`, so a concurrent submit is never stranded. `run/start` and `run/end` carry idempotency keys `run.start:<id>` / `run.end:<id>`. `runAccepted` recovers panics into a failed run.
- `CancelRun` (also under `s.lifecycle`): if the run has ended, return the stored result. If it is queued but not started, append a `cancelled` `run/end` directly. If it is active, cancel that run's own context and return status `cancelling`. Otherwise return `CONFLICT`.
- `recoverRuns` (on `Start`): for each non-subagent session, every `run/start` without a `run/end` becomes `completed` if a `turn/end{reason:"completed"}` with that correlation ID exists. Otherwise it becomes `interrupted`, and pending interactions for that run are resolved as `interrupted`. Recovered ends set `Recovered: true`. Then restart workers for sessions with pending queued runs. Never replay an ambiguous run.
- Event metadata: `CorrelationID` = run ID, `CausationID` = message ID (or interaction ID). Propagate it with `sessionlog.WithEventMeta` and `sessionlog.ApplyEventMeta`.

## Subscriptions and reconnect

- `Subscribe` calls `store.SubscribeEvents(query, buffer 256, maxReplay 2000)`. If more than 2000 events would replay, or a subscriber's buffer overflows during live delivery, the result is `state.ErrResyncRequired`, mapped to `RESYNC_REQUIRED`. The client must reload with `GetSession` and resubscribe from the snapshot cursor.
- Delivery order: `durable.Initial`, then live durable events interleaved with ephemeral progress. Only `agent.ProgressThought` is forwarded, as a non-durable `assistant/chunk` with `reasoning_delta`.
- `apiEvent` unwraps the sessionlog envelope `{"data": ...}`, synthesizes `CompletedMessage` or `ToolResult` for message rows, maps session events to `SessionMetadata` (never credentials), and lifts `run_id`, `message_id`, `turn`, `step`, `call_id` into top-level fields.
- `Ignorable` = `!frontendEvent(type)`. When you add a sessionlog event type that frontends must render, add it to `frontendEvent` and to the constants in `api/types.go`.

## Interactions

- Approvals: `tools.Manager` calls the `ApprovalRecorder` (the broker) to record `interaction/requested`. The client calls `RespondInteraction`, and the backend calls `runtimes.ResolveApprovalSession(session, interactionID, resolution)`. The resolution belongs to that session only.
- Questions: `questions.Service` uses the broker as its `Provider` once `Start` has run. `Broker.Ask` records the request and blocks. `RespondInteraction` calls `ResolveQuestion`.
- Responding twice with identical data is a no-op. Different data returns `CONFLICT`. Unknown IDs return `NOT_FOUND`.

## HTTP transport rules

- `Listen` rejects non-loopback addresses. The Host header must be the listener address, `127.0.0.1:<port>`, or `localhost:<port>`. Every route except health requires `Authorization: Bearer <token>` (`NewToken` generates it).
- RPC methods are dispatched by name in `Server.dispatch`: `initialize`, `session.{list,create,get,update,delete,clear,reset}`, `side.answer`, `artifact.get`, `model.list`, `provider.{configure,delete,refresh,usage}`, `config.reload`, `tool.{list,activity}`, `workspace.{status,diff,health,initialize}`, `context.status`, `run.{submit,cancel}`, `interaction.respond`, `agent.{start,list,send,wait,interrupt}`.
- Params decode strictly (`decodeParams` plus `ensureEOF`). Errors are normalized to `api.Error`.
- The SSE cursor comes from `Last-Event-ID` or the `after_cursor` query parameter. `session_id` filters the stream.

## Recipe: add a client operation

1. Add DTOs and the method to `api.Client` in `internal/api/types.go`. Keep JSON tags stable and snake_case. Additive fields only, using `omitempty`.
2. Implement it on `*backend.Service`. Start with `s.ready()`, trim and validate inputs, return `apiError(code, msg, retryable)`, and map store errors with `mapStateError`.
3. Add a `case` in `transport/http` `dispatch` using the `call[P,R]` helper.
4. Test fakes such as `behaviorClient` (`internal/ui/client_contract_test.go`) and `sessionTestClient` embed `api.Client`, so they still compile, but an unimplemented method panics when called. Implement the new method on any fake whose tests exercise it (`rg -n 'api.Client' internal --glob '*_test.go'`).
5. Wire the UI through a `tea.Cmd` in `internal/ui/client.go` (see `supremo-ui`).

## Pitfalls

- Never return provider credentials in `InitializeResult`, `Provider`, or errors. `publicEndpoint` strips secrets from endpoints.
- Mutating operations that a client may retry need an idempotency key plus a request digest, and must return `CONFLICT` on mismatch.
- Do not call concrete agents from the UI or from transport code. Go through `Service`.
- Shutdown order is owned by `app.Close`: backend, then subagents, then runtimes, then state.

## Tests

```sh
go test -race ./internal/backend ./internal/transport/http ./internal/interaction/...
go test ./internal/ui                   # client_contract_test.go keeps the api.Client fake in sync
```
