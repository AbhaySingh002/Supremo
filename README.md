<div align="center">

  <a href="https://github.com/AbhaySingh002/Supremo">
    <img src="docs/architecture/supremo-logo.svg" alt="Supremo" width="540" />
  </a>

  <p><strong>Deterministic, local-first agentic coding in your terminal.</strong></p>

  <p>
    <a href="https://github.com/AbhaySingh002/Supremo/releases"><img src="https://img.shields.io/github/v/release/AbhaySingh002/Supremo?style=flat-square&color=E5A93C" alt="Latest Release" /></a>
    <a href="https://go.dev"><img src="https://img.shields.io/badge/Go-1.24+-00ADD8?style=flat-square&logo=go" alt="Go Version" /></a>
    <a href="https://github.com/AbhaySingh002/Supremo/releases"><img src="https://img.shields.io/badge/Platform-macOS%20%7C%20Linux%20%7C%20Windows-lightgrey?style=flat-square" alt="Platform" /></a>
    <a href="PROJECT.md"><img src="https://img.shields.io/badge/Telemetry-Zero%20%2F%20Local--First-10B981?style=flat-square" alt="Zero Telemetry" /></a>
  </p>

</div>

---

### Install

#### macOS & Linux &nbsp; ![macOS](https://img.shields.io/badge/-macOS-black?style=flat-square&logo=apple&logoColor=white) ![Linux](https://img.shields.io/badge/-Linux-FCC624?style=flat-square&logo=linux&logoColor=black)

```sh
curl -fsSL https://supremocode.vercel.app/install.sh | sh
```

#### Windows &nbsp; ![Windows](https://img.shields.io/badge/-Windows-0078D6?style=flat-square&logo=windows&logoColor=white) ![PowerShell](https://img.shields.io/badge/-PowerShell-5391FE?style=flat-square&logo=powershell&logoColor=white)

```powershell
irm https://supremocode.vercel.app/install.ps1 | iex
```

#### Update

```sh
supremo update            # install the latest release
supremo update --check    # only check
```

If you added the Obscura browser, both commands cover it too. A copy of Obscura that you installed yourself is only reported.

Releases before v2.1.9 do not have `supremo update`; run the install command above once.

#### Web browser (optional)

While installing, or the first time you start it, Supremo asks once whether to add [Obscura](https://github.com/h4ckf0r0day/obscura), a small open-source browser (Apache-2.0).

- **Yes:** Supremo opens every web page in Obscura, so it can read pages that need JavaScript, click, and fill in forms.
- **No:** nothing is downloaded, and Supremo reads pages with its normal reader.

| In a chat | In the shell | What it does |
| :--- | :--- | :--- |
| `/browser` | `supremo browser` | Show what is in use and what you can change |
| `/browser off` | `supremo browser off` | Stop all web access: no search, no pages |
| `/browser on` | `supremo browser on` | Bring it back, with the reader you chose |
| `/browser download` | `supremo browser download` | Add Obscura later |
| `/browser upgrade`, `/browser remove` | `supremo browser upgrade`, `remove` | Upgrade or delete it |

<details>
<summary><strong>Build via Go or from Source</strong></summary>
<br />

#### Go 1.24+ &nbsp; ![Go](https://img.shields.io/badge/-Go%201.24+-00ADD8?style=flat-square&logo=go&logoColor=white)

```sh
go install github.com/AbhaySingh002/supremo/cmd/supremo@latest
```

#### From Source &nbsp; ![Source Build](https://img.shields.io/badge/-Source%20Build-E5A93C?style=flat-square&logo=git&logoColor=white)

```sh
git clone https://github.com/AbhaySingh002/Supremo.git && cd Supremo && make build
```

</details>

---

<div align="center">
  <img src="docs/architecture/init.png" alt="Supremo Terminal Canvas" width="100%" />
</div>

---

### Quickstart

```sh
cd /path/to/your/project
supremo
```

1. `/provider` — Connect Anthropic, OpenAI, Mistral, OpenRouter, or local Ollama/vLLM.
2. `/model` — Search and select a model.
3. `/init` — Index workspace and load project rules (`AGENTS.md`, `README.md`).
4. Start coding:
   ```text
   explain the authentication flow and run focused tests
   ```

---

### Key Capabilities

| Capability | Overview |
| :--- | :--- |
| **🔒 Local-First & Zero Telemetry** | Credentials, sessions, and files remain strictly local. Zero tracking. |
| **🔐 Workspace Trust & Restricted Mode** | Claude Code-style interactive trust prompts and restricted execution safeguards for untrusted directories. |
| **📊 Exact Token Accounting** | Live token meter (`0k/1048k`). Precise request envelopes compiled before dispatch. |
| **⚡ Modern Charm v2 TUI** | Powered by `bubbletea/v2`, `lipgloss/v2`, and `bubbles/v2`. Smooth animations and OS task progress bars. |
| **🌐 Web Search & Documentation Fetch** | Built-in DuckDuckGo search (`web_search`) and page reading (`web_fetch`, in Obscura if you added it) with SSRF filtering and NAT64 IPv6 support. |
| **🧿 Optional Real Browser** | Say yes once and Supremo sets up Obscura for macOS, Linux, or Windows, opens every page in it and, with your approval, clicks and fills in forms. |
| **🛡️ Safe by Construction** | CAS filesystem locking, atomic writes, and tiered approval gates (`batman`, `strict`, `superman`, `dry-run`). |
| **🧭 Plan Mode & AST Shell Validation** | Draft architectural plans (<kbd>Ctrl</kbd>+<kbd>T</kbd>) with safe read-only shell commands validated by AST parser (`mvdan.cc/sh/v3/syntax`). |
| **🤖 Isolated Subagents** | Delegate sub-tasks to child agent sessions with scoped authority. |
| **🔌 Headless & API** | Scriptable CLI flags for CI/CD and authenticated loopback HTTP/SSE server. |

---

### Safety Modes

| Mode | Command | Read Actions | Mutating Actions | Best For |
| :--- | :--- | :--- | :--- | :--- |
| **`batman`** *(Default)* | `/batman` | Auto | Prompts confirmation (`y`/`n`/`e`) | Daily pair-programming |
| **`strict`** | `/strict` | Prompts | Prompts confirmation | Sensitive repositories |
| **`superman`** | `/superman` | Auto | Auto | Trusted autonomous scripts |
| **`dry-run`** | `/dry-run` | Auto | Simulated & logged | Pre-execution verification |
| **Plan Mode** | `/plan` | Allowed | Blocked; planning only | Architecture & research |
| **Restricted Mode** | `/trust` | Read-only | Blocked (untrusted dir) | First-time directory safety |

---

### Commands & Shortcuts

#### Slash Commands
| Command | Action |
| :--- | :--- |
| `/provider` | Switch provider or configure credentials |
| `/model` | Search and select models |
| `/plan [goal]` | Toggle Plan Mode or research objective |
| `/trust [allow]` | View or grant workspace trust |
| `/diff` | Interactive workspace diff viewer |
| `/changes` | Show what Supremo changed in this chat beside the chat |
| `/find` | Find a word in the chat (also <kbd>Ctrl</kbd>+<kbd>F</kbd>) |
| `/quiet` | Show only questions, answers, and one line for the work between them |
| `/browser [on\|off]` | Turn web access on or off, or add the Obscura browser |
| `/tasks` | Inspect durable tasks, checklists, and plan state |
| `/resume` / `/session` | Search, switch, or delete earlier chats |
| `/new` | Start a new chat |
| `/btw [question]` | Ask a quick question beside the chat, even during a run |
| `/doctor` / `/debug` | Verify workspace, tool, and provider connectivity |
| `/init` | Index workspace guidelines |

#### Keyboard Shortcuts
| Key | Context | Action |
| :--- | :--- | :--- |
| <kbd>Enter</kbd> | Composer | Send prompt or accept modal |
| <kbd>@</kbd> | Composer | Fuzzy-attach file or directory |
| <kbd>/</kbd> | Composer | Open command palette |
| <kbd>Ctrl</kbd>+<kbd>P</kbd> | Composer | Open or close the list of every command |
| <kbd>Ctrl</kbd>+<kbd>T</kbd> | Composer | Toggle Plan Mode |
| <kbd>Shift</kbd>+<kbd>Tab</kbd> | Composer | Cycle approval modes (`batman` ➔ `superman` ➔ `strict`) |
| <kbd>↑</kbd> / <kbd>Ctrl</kbd>+<kbd>R</kbd> | Composer | Recall or search earlier prompts |
| <kbd>Ctrl</kbd>+<kbd>O</kbd> | Composer | Show or hide full detail: tool output and reasoning |
| Wheel, <kbd>PgUp</kbd> / <kbd>PgDn</kbd> | Chat | Scroll; <kbd>Ctrl</kbd>+<kbd>Home</kbd> / <kbd>Ctrl</kbd>+<kbd>End</kbd> jump to the first or latest message |
| Drag | Chat | Select and copy text |
| Click | Chat | Open a folded step such as "Searched 3 times, read 2 files", or show the output of one row |
| <kbd>Enter</kbd> | Active Run | Send a message; Supremo reads it at its next step |
| <kbd>↑</kbd> | Active Run | Take back a message that it has not read yet |
| <kbd>Esc</kbd> | Global | Stop the run or close the open dialog |
| <kbd>Ctrl</kbd>+<kbd>C</kbd> | Global | Stop the run, clear the prompt, or exit when pressed twice |
| <kbd>Ctrl</kbd>+<kbd>Z</kbd> | Composer | Suspend to the shell (`fg` returns) |

Supremo uses the whole terminal window and gives your previous screen back when you exit. The bar at the top stays in place while the chat scrolls. It shows what the chat is about, the model, and the folder. Its brain moves while Supremo works, turns blue when it needs your permission, and green or red when a run ends. Work that changed files or ran commands ends with one line that sums it up. The corner under the prompt shows how full the model's context is, and turns red when little is left. Set `SUPREMO_ANIMATIONS=off` for a still interface. To use your terminal's own text selection instead, hold <kbd>Fn</kbd> in Terminal.app, <kbd>Option</kbd> in iTerm2, or <kbd>Shift</kbd> in most other terminals while dragging.

#### Continue a chat

```sh
supremo --continue        # reopen the most recent chat in this folder
supremo --resume          # pick a chat from a list
supremo --resume <id>     # open one directly
```

---

### Headless & CI/CD

```sh
# Run one-shot summary
supremo --prompt "summarize changes in this repository"

# Permit mutations in CI
supremo --approve --prompt "run tests and fix failures"

# Pipe diff via stdin
git diff | supremo --prompt "review for performance regressions"

# Start loopback API daemon
supremo serve --listen 127.0.0.1:0
```

---

### Architecture

```text
Interactive TUI (Charm v2)  │  Headless CLI  │  HTTP/SSE API
                           ▼
                    backend.Service
              Durable Runs & Event Streams
                           ▼
                    RuntimeManager
            Session Agents & Child Subagents
                           ▼
   Context Compiler │ Tool Scheduler │ Provider Adapters
```

---

### Documentation

- [PROJECT.md](PROJECT.md) — Architecture & package ownership
- [COMMANDS.md](COMMANDS.md) — CLI, command, and keyboard reference
- [DEVELOPMENT.md](DEVELOPMENT.md) — Debug builds, logging, and release process
- [AGENTS.md](AGENTS.md) — Technical instructions for coding agents

---

<div align="center">
<sub>Built with Go and <a href="https://charm.sh">Charm</a> • <a href="https://github.com/AbhaySingh002/Supremo">AbhaySingh002/Supremo</a></sub>
</div>
