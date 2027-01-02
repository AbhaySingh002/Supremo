<p align="center">
  <a href="https://supremocode.vercel.app">
    <picture>
      <source media="(prefers-color-scheme: dark)" srcset="docs/media/logo-dark.svg">
      <img src="docs/media/logo-light.svg" alt="Supremo" width="440">
    </picture>
  </a>
</p>

<p align="center">A coding agent for your terminal. It reads your code, makes the change, runs the tests,<br>and asks before anything risky.</p>

<p align="center">
  <a href="https://github.com/AbhaySingh002/Supremo/releases/latest"><img src="https://img.shields.io/github/v/release/AbhaySingh002/Supremo?style=flat-square&label=release&color=E5A93C" alt="Latest release"></a>
  <a href="go.mod"><img src="https://img.shields.io/github/go-mod/go-version/AbhaySingh002/Supremo?style=flat-square&logo=go&logoColor=white&label=Go&color=00ADD8" alt="Go version"></a>
  <a href="https://github.com/AbhaySingh002/Supremo/actions/workflows/ci.yml"><img src="https://img.shields.io/github/actions/workflow/status/AbhaySingh002/Supremo/ci.yml?branch=main&style=flat-square&label=tests" alt="Test status"></a>
  <a href="#install"><img src="https://img.shields.io/badge/platform-macOS%20%7C%20Linux%20%7C%20Windows-555?style=flat-square" alt="Works on macOS, Linux, and Windows"></a>
  <img src="https://img.shields.io/badge/telemetry-none-10B981?style=flat-square" alt="No telemetry">
</p>

<p align="center">
  <a href="docs/media/supremo.mp4">
    <picture>
      <source type="image/avif" srcset="docs/media/supremo.avif">
      <img src="docs/media/supremo.webp" alt="Supremo finds a rounding bug, shows the change beside the chat, asks to run the tests, and reports that they pass" width="100%">
    </picture>
  </a>
</p>



## Install

#### macOS & Linux &nbsp; ![macOS](https://img.shields.io/badge/-macOS-black?style=flat-square&logo=apple&logoColor=white) ![Linux](https://img.shields.io/badge/-Linux-FCC624?style=flat-square&logo=linux&logoColor=black)

```sh
curl -fsSL https://supremocode.vercel.app/install.sh | sh
```

#### Windows &nbsp; ![Windows](https://img.shields.io/badge/-Windows-0078D6?style=flat-square&logo=windows&logoColor=white) ![PowerShell](https://img.shields.io/badge/-PowerShell-5391FE?style=flat-square&logo=powershell&logoColor=white)

```powershell
irm https://supremocode.vercel.app/install.ps1 | iex
```

Then open it in your project:

```sh
cd your-project
supremo
```

Type `/provider` to connect a model, then say what you want done.

Supremo works with Anthropic, OpenAI, Google Gemini, Mistral, OpenRouter, Groq, NVIDIA NIM, and any OpenAI-compatible server, including one on your own computer.

## See what it does

<img src="docs/media/changes.webp" alt="The chat on the left, and the changed lines of checkout/total.go in red and green on the right" width="100%">

**Every change, as it happens.** What Supremo edits appears beside the chat, and the exact words that changed stand out. `/diff` shows everything that is not committed yet.

<img src="docs/media/ask.webp" alt="Supremo asks: Run this command? go test ./... with the choices allow once, allow for this session, edit, and deny" width="100%">

**You have the last word.** Before a risky step you see the exact command. Allow it once, allow it for the session, change it, or say no.

**More it can do**

- **Plan first.** In Plan Mode it only reads and researches, and you approve the plan before anything changes
- **Listen while it works.** Write a message during a run and it reads it at its next step. `/btw` answers a side question without interrupting
- **Use the web.** It searches and reads pages. Add the small [Obscura](https://github.com/h4ckf0r0day/obscura) browser and it can also click and fill in forms
- **Pick up where you left off.** `supremo --continue` opens your last chat, `/find` searches the one you are in
- **Run without the interface.** `supremo --prompt "summarize the changes"` works in scripts, and `supremo serve` offers a local API

## Decide how much it may do

| Mode | What runs without asking | Turn it on |
| --- | --- | --- |
| **Ask risky** (default) | Reading, and ordinary file edits | `/batman` |
| **Ask changes** | Reading only | `/strict` |
| **Auto-approve** | Everything | `/superman` |
| **Plan Mode** | Reading and research; changes are blocked | `Ctrl+T` |

`Shift+Tab` switches between the first three. In a folder you have not trusted yet, Supremo can only read.

Your chats are kept on your computer, and Supremo sends no usage data. The model you choose receives what it needs to answer, such as your messages and the files it reads.

## Learn more

- [Commands and shortcuts](COMMANDS.md)
- [How Supremo is built](PROJECT.md)
- [Development and releases](DEVELOPMENT.md)
- [Guide for coding agents](AGENTS.md)

Update with `supremo update`. To build it yourself with Go 1.26 or newer:

```sh
git clone https://github.com/AbhaySingh002/Supremo.git
cd Supremo && make build
```
