---
name: supremo-state-sessionlog
description: Change Supremo's storage and event-log layer, meaning internal/state (the per-workspace Store, in memory and journaled to disk when opened with OpenDurable, with events, sessions, messages, documents, artifacts, file versions, observations, subscriptions and ErrResyncRequired), internal/sessionlog (typed Record envelope, EventType registry, payload structs, ModelSurface replay, RepairTail crash repair, event metadata), and internal/storage (WriteFileAtomic, NewID). Use when adding an event type or payload, changing replay or surface derivation, idempotency, subscriber fan-out, artifacts, or atomic file writes.
---

# Supremo state, session log, and storage

Load `supremo-project` first. This layer is the source of truth that every other backend package reads.

## Files

| Path | Role |
| --- | --- |
| `internal/state/store.go` | `Store`: process-wide registry keyed by canonical workspace root (`OpenContext`, `CloseWorkspace`), `AppendEvent`, `Events`, `SubscribeEvents`, `AppendMessage`, sessions, `EventByIdempotency`, `Cursor`, `SessionSnapshot` |
| `internal/state/domain.go` | Documents (`SaveDocument`, `Document(s)`), content-addressed artifacts (`PutArtifact`, `ReadArtifact`), file versions (`ObserveFile`, `RenameFile`) |
| `internal/state/observation.go` | Tool-call observations, fingerprints, `LatestFileObservation`, research evidence formatting |
| `internal/state/types.go`, `convert.go` | Repository interfaces (`EventStore`, `SessionStore`, `ArtifactStore`, `ObservationStore`, ...), `ToModelMessages` |
| `internal/state/paths.go` | `DataDir()`: `$SUPREMO_DATA_DIR` or `<UserConfigDir>/supremo` (credentials, config, trust) |
| `internal/sessionlog/events.go` | `EventType` constants, payload structs, `New`, `Append`, `Load`, `Replay`, `RepairTail`, `ModelSurface`, `MessageForEvent`, `WithEventMeta`/`ApplyEventMeta`, `IsKnownType`, `IsSurfaceType` |
| `internal/storage/storage.go` | `WriteFileAtomic` (temp file, fsync, rename, keeps existing permissions), `NewID` (UUIDv4) |

## Storage model (verified)

- `Store` holds state in memory. `OpenDurable(root, dataDir)` (used by the app) journals every mutation to `journal.jsonl` before applying it and replays it on open; see `journal.go`. Every new mutating method must call `s.journalLocked(kind, value, sync)` before changing memory and add a replay case in `applyRecordLocked`. All event writes go through `appendEventsLocked` (journal + `indexEventLocked`, which maintains the per-session and idempotency indexes). Durable artifacts live in the journal's `objects/` directory; `Open` alone uses a temp directory that `CloseWorkspace` removes.
- `OpenContext` returns the same `*Store` for the same canonical root inside one process. Tests that open a workspace must close it with `state.CloseWorkspace(root)`, or later tests will share state.
- `agent.Session.Save` writes the session JSON through `Store.SaveSession`; with a durable store it is journaled like everything else. `ReplayState.Apply` folds one event incrementally and `sessionlog.LoadSince` reads only events after a store sequence; keep both equivalent to a full `Replay`.
- In this codebase "durable" means appended to the event log before any side effect, under the store lock, with ordering by `Event.Sequence`.

## Event log rules

- `AppendEvent` assigns a monotonic `Sequence`. With an `IdempotencyKey`, it returns the existing event instead of appending a duplicate. The backend relies on this for run and agent admission.
- `AppendMessage` writes the message row and its `Event` plus `RelatedEvents` under one lock. This is the atomic "message plus projection plus surface event" commit. Keep related writes in one call; never split them into separate appends.
- `SubscribeEvents(query, buffer, maxReplay)` takes the replay snapshot and registers the subscriber under the same lock, so no event is lost or duplicated between replay and live delivery. When replay exceeds `maxReplay`, or a slow subscriber's buffer fills, the result is `ErrResyncRequired`. Never block the publisher.
- `ErrConflict` signals a session revision conflict; the backend maps it to `CONFLICT`.

## sessionlog records

- `state.Event.Payload` holds a `sessionlog.Record`: `{type, version, data, surface_op, source_event_seqs, message, time, ignorable}`. v2 records order by `state.Event.Sequence`; v1 kept an embedded `seq` for compatibility. Both must still load.
- `New(kind, data)` rejects unknown types (`IsKnownType`) and map payloads (`validatePayload`). Payloads must be typed structs.
- Surface types are `user/message`, `assistant/message`, and `tool/result` (`IsSurfaceType`). `ModelSurface` replays these, plus `SurfaceOp` replacements from pruning and compaction, into the visible conversation. Replacements supersede ranges; they never delete.
- `RepairTail(events)` returns the records needed after a crash: it closes open turns and steps, adds one synthetic result per unresolved tool call, and resolves open `compaction/start` records (recovered-completed if a replacement exists, otherwise an interrupted failure). Callers persist those records through the normal append path.
- `EventMeta{CorrelationID, CausationID, IdempotencyKey}` travels through context (`WithEventMeta`) and is applied to inputs with `ApplyEventMeta`. Run-scoped events use run ID / message ID.

## Recipe: add an event type

1. Add an `EventType` constant and a typed payload struct in `internal/sessionlog/events.go`.
2. Add the type to `IsKnownType`, and give it a `validatePayload` branch.
3. If it changes the model-visible conversation, update `ModelSurface`, `Replay`, and `RepairTail` together, with tests for each.
4. If frontends must see it, mirror the constant in `internal/api/types.go` and add it to `backend.frontendEvent` (see `supremo-backend-service`).
5. Never rename or re-shape an existing type or payload field: existing sessions and API v1 clients decode it.

## Pitfalls

- Holding `s.mu` while calling out (I/O, callbacks, channel sends that can block) deadlocks publishers. `publishCommittedLocked` uses non-blocking sends for that reason.
- Use `storage.WriteFileAtomic` for every file that must not be torn. Do not hand-roll temp-and-rename logic.
- Use `storage.NewID` for IDs; do not add another UUID dependency.

## Tests

`internal/state` has no test files of its own. Its behavior is exercised through agent, backend, and tool tests, so add a focused `store_test.go` when you change store semantics.

```sh
go test -race ./internal/state ./internal/sessionlog ./internal/storage
go test -race ./internal/agent -run 'Surface|Transcript|Compaction'
go test -race ./internal/backend
```

Run `make precommit` for any storage change.
