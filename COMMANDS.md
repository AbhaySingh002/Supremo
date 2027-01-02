# Use Supremo commands

This reference covers the command-line interface (CLI), interactive slash commands, local TUI actions, and keyboard controls. Run `/help` inside the TUI for the command catalog built into the current binary.

## Start Supremo from the shell

| Command | Action |
| --- | --- |
| `supremo` | Open the interactive TUI in the current directory |
| `supremo "prompt"` | Run one prompt and print the response |
| `supremo --prompt "prompt"` or `supremo -p "prompt"` | Run one explicit prompt |
| `echo "prompt" \| supremo` | Read a prompt from standard input |
| `supremo --session session_id --prompt "prompt"` | Load or create a named session |
| `supremo --resume session_id --prompt "prompt"` | Resume an existing session |
| `supremo --plan --prompt "objective"` | Research and save a plan without executing it |
| `supremo --approve --prompt "task"` | Permit mutating tools during a one-shot run |
| `supremo serve --listen 127.0.0.1:0` | Start the authenticated loopback API server |
| `supremo update` or `supremo --update` | Install the latest release over the current binary, and upgrade the Obscura that Supremo downloaded |
| `supremo update --check` | Report whether a newer release of Supremo or Obscura exists without installing it |
| `supremo browser` | Show whether web access is on, which reader is used, and the newest Obscura release |
| `supremo browser on` or `off` | Turn all web access (search and pages) on or off |
| `supremo browser download` or `upgrade` | Download the Obscura browser, or replace it with the newest release, and use it |
| `supremo browser remove` | Delete the downloaded browser and use the normal reader |
| `supremo browser setup` | Ask the one-time browser question; the install scripts run this |
| `supremo --version` or `supremo version` | Print the version |
| `supremo --help` | Print CLI usage |

`update` downloads the latest published GitHub release for your platform, verifies it against the release's `checksums.txt`, and runs the new binary's `--version` before replacing the current one; any failure leaves the current binary in place. It works only for release builds (installed with the install script or a release archive). Builds from source or `go install` report a development version and must be updated the same way they were installed.

`browser download` fetches [Obscura](https://github.com/h4ckf0r0day/obscura) (Apache-2.0, about 70 MB) from its GitHub release page into Supremo's data folder. The build is chosen for the system: macOS and Linux on Intel or ARM, and Windows (Windows on ARM runs the x86-64 build). The download is checked against the release's `SHA256SUMS` and must run once before it is used; any failure leaves the current state as it was. Linux needs glibc 2.35 or newer.

Runtime flags are `--provider`, `--model`, `--endpoint`, and `--api-key`. They apply only to the current process. `serve` also accepts these flags plus `--listen` and `--debug`.

## Manage conversations

| Command | Action |
| --- | --- |
| `/help` | Show keyboard shortcuts; `Ctrl+P` lists every command |
| `/clear` | Clear the current conversation |
| `/reset` | Reset conversation and agent state |
| `/init` | Record a workspace snapshot and load existing repository instructions |
| `/trust [status]` | View workspace trust status or prompt for trust |
| `/trust allow` | Grant permanent trust to the current workspace |
| `/krypton` | Delete every chat and all Supremo data of this folder after typed confirmation, then exit |
| `/session [list\|current\|new [id]\|switch id]` | Open or manage sessions |
| `/new` | Start a blank session |
| `/delete-session` | Open the session deletion selector |
| `/rename-session name` | Rename the current session (supports quoted names like `"My Project"`) |
| `/copy` | Copy the last assistant response |
| `/export [file]` | Export the current session as Markdown; an existing file is never overwritten |
| `/diff` | Open the workspace diff viewer: every changed file with its code in colour |
| `/changes` | Show or hide the files Supremo changed in this chat beside the chat, newest first |
| `/find [text]` | Find a word in the chat |
| `/quiet` | Turn the quiet view on or off: questions, answers, and one line for the work between them |
| `/browser` | Show how Supremo uses the web and what can be changed |
| `/browser on\|off` | Turn all web access on or off; `on` brings back the reader chosen before |
| `/browser download\|upgrade\|remove` | Add, upgrade, or delete the Obscura browser |
| `/exit` | Exit Supremo |

## Control runs and plans

| Command | Action |
| --- | --- |
| `/plan` | Toggle Plan Mode |
| `/plan objective` | Start a planning turn for an objective |
| `/plan status\|show\|execute\|resume\|cancel` | Inspect or control the active plan |
| `/tasks` | Show the checklist, subagents, messages waiting to be read, and Plan Mode |
| `/ux [status]` | Show checklist and retry preferences |
| `/ux checklist on\|off` | Toggle checklist projection |
| `/ux retry on\|off` | Toggle provider retry preference |
| `/btw [question]` | Ask a quick question beside the chat, even during a run; it is answered from the chat without tools and not added to it. The answer opens in a panel beside the chat, or above the prompt on terminals narrower than 110 columns. `/btw` alone shows the last answer again |
| `/approve` | Approve the pending tool call |
| `/deny [reason]` | Deny the pending tool call |
| `/dry-run` | Toggle dry-run behavior for mutating tools |
| `/mode [strict\|batman\|superman]` | Inspect, cycle, or set approval mode |
| `/strict`, `/batman`, `/superman` | Set an approval mode directly |
| `/cancel` | Cancel the active run or Plan Mode |

## Inspect tools and context

| Command | Action |
| --- | --- |
| `/tools` | List registered tools and effective policies |
| `/activity` | Show recent tool activity |
| `/doctor` or `/debug` | Check workspace, provider, and tool health without a model request |
| `/context` | Show how full the model's context is |
| `/context show` | Also show what fills it |

## Configure providers and models

| Command | Action |
| --- | --- |
| `/provider` | Open the provider selector |
| `/provider custom` | Open setup for a named OpenAI-compatible endpoint |
| `/provider provider_id [endpoint]` | Activate a configured provider or named compatible route |
| `/provider delete name` | Delete a configured custom provider |
| `/auth` | Enter the active provider credential in a masked surface |
| `/endpoint url` | Set the active provider endpoint |
| `/model` | Refresh configured providers and open the unified model picker |
| `/model model_id` | Select a model on the active provider |
| `/models` or `/models refresh` | Open the same model picker |
| `/usage [refresh]` | Show completion usage and available provider account metadata |
| `/config` | Show configuration status |
| `/config reload` | Reload configuration from disk |

Credentials entered through `/auth` are masked and excluded from transcript history. Selecting **Custom** in `/provider` stores a named `openai-compatible:<name>` route after collecting its endpoint, optional API key, and model. Custom routes are retained across provider switches and can be edited with `e` or deleted with `d` in the selector (or via `/provider delete <name>`). Selecting another unconfigured provider opens endpoint and credential setup before model selection.

## Use keyboard controls

| Context | Keys | Action |
| --- | --- | --- |
| Composer | `Enter` | Send text or accept the current surface |
| Composer | `Shift+Enter`, `Alt+Enter`, `Ctrl+J` | Insert a newline |
| Composer | `Tab` | Complete a slash command or workspace mention |
| Composer | `@` | Open file and directory mentions |
| Composer | `/` | Open slash-command completion |
| Composer | `Up`, `Ctrl+R` | Recall or search earlier prompts |
| Composer | `Shift+Tab` | Cycle approval mode |
| Composer | `Ctrl+P` | Open or close the list of every command |
| Composer | `Ctrl+T` | Toggle plan mode |
| Composer | `Ctrl+O` | Show or hide full tool output and reasoning |
| Composer | `Ctrl+F` | Find in the chat; `Enter` or `Up` goes to an older match, `Down` to a newer one |
| Composer | `Ctrl+L` | Redraw the screen |
| Composer | `F1` | Open help |
| Chat | Wheel, `Page Up`, `Page Down` | Scroll |
| Chat | `Ctrl+Home`, `Ctrl+End` | Jump to the first or latest message |
| Chat | Drag | Select and copy text |
| Chat | Click a step | Show or hide its output |
| Plan question | `1` to `9`, arrows, `Enter`, `Space` | Select an option |
| Approval | `y` or `Enter` | Allow the pending action |
| Approval | `n` or `Escape` | Deny the pending action |
| Approval | `e` | Edit and revalidate tool arguments |
| Approval | `a` | Allow for this session: the same kind of action is not asked again, and the dialog says what that covers, such as `go test …`, one website, or exactly this command |
| Selectors and viewers | Arrows, `Page Up`, `Page Down`, `Home`, `End` | Navigate or scroll |
| Any overlay | `Escape` | Close it and restore the prior focus |
Enter `! command` in the composer to run a local host-shell command in the workspace. This is a frontend-local action and is not an agent tool call. Quoted arguments are supported across all slash commands via shell word splitting (e.g., `/rename-session "Phase 2 Refactor"`, `/plan "Implement auth flow"`).

## Workspace trust and restricted mode

On startup in an unindexed or new directory, Supremo prompts with a Claude Code-style workspace trust dialog:
- **Restricted Mode**: Prevents loading untrusted repository instruction files (`SUPREMO.md`, `AGENTS.md`, `CLAUDE.md`) and restricts tool permissions to protect your machine. A `RESTRICTED` badge is displayed in the TUI status bar.
- **Trusted Mode**: Enables full tool access and automatically indexes workspace instructions.
- Supremo asks once, while it is installed or at its first start, whether to add Obscura. The answer is kept in `browser/browser.json` in the data folder. After Yes, `web_fetch` opens every page in Obscura; if Obscura itself fails, that page is read with the normal reader and the chat says so. After No, the normal reader is used, which cannot run JavaScript; the chat marks pages that gave "little text". Web search uses the normal search either way, because search engines answer Obscura with puzzles or wrong results; the pages it finds open in Obscura.
- Commands that only read, such as `ls`, `rg`, or `git diff`, run without asking, in Plan Mode too. Supremo still asks before one reads a file outside the folder or a file that usually holds secrets (`.env`, private keys). A run without `--approve` has nobody to ask, so there these are refused.
- Git is not used in a folder you have not trusted, and programs named in a repository's own git settings (`core.fsmonitor`, hooks) are not started by Supremo.
- Open Supremo twice in one folder and the second window says so: its chats are not saved, so that the two never write to the same history.
- `/browser off` removes the web tools from the model. A shell command that uses the network still asks for approval like any other.
- Opening a page that you named or that a search found needs no approval. Supremo asks before it opens any other address, once per site if you allow the site for the session, because an address could carry data away. Clicking, typing, and going back ask like any other risky action, naming the element and the site, and are refused if the page does not match. Each chat has its own browser process, which receives none of your API keys and closes after ten idle minutes. Local and private addresses stay blocked.
- In the `/btw` panel, `Enter` asks, `↑` `↓` `PgUp` `PgDn` and the mouse wheel scroll, `Tab` or a click moves between the panel and the chat, and `Esc` closes it.
- The changes panel needs a window at least 110 columns wide, and opens by itself at the first edit from 150 columns on. Close it and it stays closed for that chat. It shows the edits of Supremo's file tools in this chat; what shell commands or subagents changed is in `/diff`. `Tab` or a click gives it the keyboard.
- `/find` searches what the chat shows. `Ctrl+O` first brings folded steps and full output into view.
- A message you write during a run is read at the run's next step: after the current answer or command. Until then it waits above the prompt, and `↑` takes it back. What a run has not read when it ends starts the next one.
- Supremo asks whether to go on after every 50 steps or 5 US dollars (for providers that report the cost), and when 8 steps in a row failed completely. `superman` mode is only asked when nothing works. Runs with nobody to ask, such as `--prompt`, stop with an error in that case.
- Of very long command output Supremo keeps the first and the last 512 KiB.
- During a run you can use `/btw`, `/tasks`, `/diff`, `/changes`, `/find`, `/quiet`, `/copy`, `/export`, `/context`, `/usage`, `/tools`, `/activity`, `/doctor`, `/browser`, `/help`, and the approval modes. Other commands wait until the run ends or is stopped.
- Use `/trust` to view trust status or open the dialog, and `/trust allow` to grant trust permanently. Trust decisions are persisted atomically in `~/.supremo/trusted_workspaces.json`.
