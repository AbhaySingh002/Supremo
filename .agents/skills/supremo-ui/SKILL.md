---
name: supremo-ui
description: Change Supremo's interactive terminal frontend in internal/ui (Bubble Tea v2 root Model, Update/View, api.Client commands and event projection, transcript entries and render cache, streaming coalescing, tool rows and batches, overlays/surfaces for approvals, plan questions, sessions, providers, models, credentials, diff, and help, composer with @mentions and history, status bar, keymaps, theme, markdown rendering) plus internal/commands (slash-command registry and intents). Use for any TUI feature, visual change, key binding, slash command, or rendering or performance bug in Supremo. Pair with the generic tui-tux-design skill for Charm-ecosystem guidance.
---

# Supremo TUI frontend

Load `supremo-project` first. For general Bubble Tea, Lip Gloss, Bubbles, and Glamour practice, also load `tui-tux-design` (in this skills folder). This skill covers Supremo-specific structure and contracts.

## Stack (pinned in go.mod, Charm v2 module paths)

`charm.land/bubbletea/v2`, `charm.land/bubbles/v2`, `charm.land/lipgloss/v2`, `charm.land/glamour/v2`, `github.com/charmbracelet/x/ansi`, `github.com/lrstanley/bubblezone` (mouse zones), `github.com/doug/termtex`. Never import `github.com/charmbracelet/bubbletea` or `github.com/charmbracelet/lipgloss` v1 paths. They are present only as indirect dependencies. Check APIs with `go doc charm.land/<module>/<pkg> <Symbol>` before using them.

## Boundary (enforced by a test)

`internal/ui/dependency_test.go` fails if production UI code imports `internal/agent`, `app`, `backend`, `context`, `interaction`, `providers`, `repository`, `sessionlog`, `state`, or `tools`. Allowed imports are `internal/api`, `internal/commands`, `internal/hostexec` (shell quoting in approvals), and `internal/ui/*`. Everything the UI needs from the backend must exist on `api.Client` or in an `api.Event`. If it does not, extend the contract first (see `supremo-backend-service`).

Host-only behavior (shutdown, purge, trust, clipboard, shell, export) arrives through `ui.Options` or stays in `internal/ui/terminal`.

## Files

| Path | Role |
| --- | --- |
| `model.go` | `Model` = `chatModel` (composer, feed viewport, entries, streaming, palette, mentions) + `activityModel` (phase, activity rail, agents, todos, reconnect) + `surfaceState` (one active overlay, focus restore, queued approvals); `Options`; `New` |
| `update.go` | `Update` message switch, `updateKey`, `submitInput`, `applyProgress`, tool-entry bookkeeping, mouse selection, clipboard, approval-mode cycling |
| `view.go` | `View() tea.View` (window title, terminal progress bar, native cursor), body, composer, help |
| `client.go` | `tea.Cmd` wrappers around `api.Client` (`initializeClientCmd`, `waitClientEventCmd`, `submitPromptCmd`, `cancelRunCmd`, `respondInteractionCmd`, ...), `applySnapshot`, `applyAPIEvent`, `idempotencyKey` |
| `events.go` | `progressFromAPI`: `api.Event` to internal `progressEvent` (stream, thought, tool, approval, phase, checklist, ...) |
| `command.go` | `executeCommandCmd`: `commands.Intent` to API calls (`/trust`, `/clear`, `/reset`, `/session`, `/plan`, `/model`, `/provider`, `/context`, `/diff`, ...) |
| `tool_activity.go`, `activity.go`, `diff.go`, `artifact.go`, `context.go`, `errors.go`, `status_bar.go`, `overlay.go`, `credential.go`, `keys.go` | Tool rows and batches, activity rail, diffs, artifact viewer, context status, error text, footer, overlays, masked credential input, `KeyMap` (Composer, Feed, PlanDraft, PlanQuestion, Approval, Selector, Overlay, Viewer, Streaming) |
| `approval/`, `plan/`, `selectors/`, `composer/`, `components/`, `rendering/`, `theme/`, `terminal/` | Approval dialog, plan decision model, command menu and provider/model selectors, mention projection and layout, cards/pretty/todos/tool widgets, markdown (cached Glamour renderers per width), highlighting and `Styles`, "Ink + Signal" `Theme` tokens (honors `NO_COLOR`), clipboard and shell |
| `internal/commands/commands.go` | Slash-command `Registry`, `Command`, `Kind`, and parsed `Intent` |

## Data flow

```text
Init -> initializeClientCmd: Initialize + GetSession snapshot + Subscribe(after cursor)
     -> clientReadyMsg -> applyInitialize/applySnapshot -> waitClientEventCmd loop
clientEventMsg:
  drop if epoch != sessionEpoch        (stale stream from a previous session)
  RESYNC_REQUIRED -> close stream, sessionEpoch++, re-initialize
  drop if cursor <= m.cursor            (duplicate)
  drop if other session, or a run-scoped event for another run
  applyAPIEvent -> progressFromAPI -> applyProgress -> transcript/activity/overlays
user input -> submitInput -> slash command ? executeCommandCmd : submitPromptCmd(idempotency key)
```

- The composer clears only after the backend accepts the prompt (`promptAcceptedMsg`). Retries reuse the same idempotency key.
- Approvals and questions arrive as `interaction/requested`. The UI opens `surfaceApproval` or `surfacePlanQuestion` and answers with `RespondInteraction`. A second approval that arrives while one is visible waits in `queuedApprovals`.
- Cancel (Ctrl+C or `InterruptMsg`) goes through `cancelOrQuit`: cancel the active run through the API first, quit when idle, and use a termination deadline for SIGTERM.

## Rendering rules

- `Update` must stay fast and side-effect free. Do I/O only inside `tea.Cmd`s. Never call `api.Client` synchronously from `Update` or `View`.
- Transcript entries cache their render per width (`rendered`, `renderedWidth`, `dirty`). Invalidate on resize or content change only. `TestHistoricalRenderedCacheAvoidsRerendering` and `TestWindowResizeInvalidatesRenderCache` guard this.
- Streaming text is buffered and flushed on a tick (`streamFlushMsg`). It must flush before tool rows and on cancellation, with no text loss (see `TestStream*` in `rendering_test.go`).
- Tool calls in one model step render as a batch in model order and collapse for the next turn.
- Measure width with `ansi`/`lipgloss` cell width, not `len`. Unicode and emoji truncation is tested.
- Every glyph needs a `NO_COLOR` or ASCII fallback (`styles.Ascii`, `TestNoColor*`).
- Use `theme` and `rendering.Styles` tokens; do not add raw hex colors in feature code.
- Per AGENTS.md, do not use interactive Bubbles widgets for static string formatting. Before replacing string loops with helpers such as `lipgloss.StyleRanges`, check with `go doc -src` whether offsets are byte, rune, or cell based.
- **Every transcript renderer bounds its own width.** Use `Style.Width(...)`, `ansi.Wrap`, or `ansi.Truncate` against `contentWidth()`. The feed viewport does not soft-wrap: `SoftWrap` was measured at about 3x streaming cost, because `AtBottom` rewraps the whole transcript. An unbounded line runs off the right edge (the old expanded-thought bug). `TestThoughtLinesStayWithinContentWidth` checks renderer output directly, because a viewport view would hide the overflow.

## Transcript grammar (Claude Code style, fullscreen)

```text
You
explain the auth flow

Supremo
  ✻ Thought for 4.2s · ctrl+o transcript      collapsed reasoning (newest thought carries the hint)
  ✓ Read    internal/auth/routes.go   0.1s    tool row: state badge is the status dot
  ✓ Tools   Read 2 files                       batch row
  ⎿ ✓ Read  a.go                               nested rows and details hang under a ⎿ connector
    ✓ Read  b.go

Answer text, rendered markdown.
```

- **Spacing has one rule:** `blockSeparator`. Activity rows (thought, intent/status, unopened tool) stack on consecutive lines; everything else, including opened tool rows, gets a blank line. Both the full rebuild and the cached `historyPrefix` streaming path use it, so the layout does not jump when an answer finishes streaming.
- **Reasoning** (`renderThought`) has three states. While live (`entry.streaming` and a run is active) it shows a spinner, `Thinking… 3s`, and the newest `thoughtPreviewLines` (3) lines, plain-wrapped. When finished and collapsed it is one line, `✻ Thought for Ns`. When opened or in transcript mode it is markdown rendered and then stripped to dim text under a `│` rule. `entry.streaming` (receiving deltas) is distinct from `entry.expanded` (the reader's choice). `stripReasoningTags` removes `<thought>`, `<thinking>`, and `<status>`.
- Reasoning deltas are coalesced like answer text (`appendThoughtChunk`/`flushThought` on the shared `streamFlushMsg` tick). `applyProgress` flushes buffered reasoning before any other event renders.
- **Keys:** Ctrl+O toggles `transcriptMode` (every thought and tool expanded, `toolExpanded`, batch collapse ignored). Esc leaves transcript mode before it stops a run. Ctrl+J is only a newline. Never give a key two meanings that depend on composer content.
- **Chrome:** the header holds identity, `RESTRICTED`, workspace path, `branch · changes`, and live state (phase spinner, plan badge, key needed, dry-run, debug). The footer holds key hints on the left and `provider · model  usage` on the right (`footerWithStatus`), dropping the model, then the usage, before truncating hints. The approval mode lives on the composer's status line only.

## Recipe: add a slash command

1. Add a `Kind` and a `cmd(...)` or `alias(...)` entry with argument validation in `internal/commands/commands.go`. Add a test in `commands_test.go`.
2. Handle the intent in `executeCommandCmd` (`internal/ui/command.go`) using `api.Client` only, returning a `commandResultMsg`.
3. If it opens UI, add a `surfaceKind` and route keys through the relevant `KeyMap` so `help` shows it.

## Recipe: render a new backend event

1. Make sure the backend marks it as a frontend event (`backend.frontendEvent`) and that a DTO exists in `internal/api`.
2. Map it in `progressFromAPI` or handle it in `applyAPIEvent`. If it belongs to a run, add it to `runScopedEvent`.
3. Add a test that feeds the `api.Event` through `Update` and asserts on the projected state or the `View` string.

## Tests

```sh
go test ./internal/ui/... ./internal/commands
go test -race ./internal/ui
make precommit       # for broad UI changes
```

Fakes for `api.Client` live in `client_contract_test.go` and `model_test_helpers_test.go`; extend them rather than writing new ones. View assertions are inline strings in `rendering_test.go`, `components_test.go`, and `status_bar_test.go`. Change expected output only when the requested visual behavior changes.
