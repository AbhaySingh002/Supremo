package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/AbhaySingh002/supremo/internal/api"
	"github.com/AbhaySingh002/supremo/internal/browser"
	"github.com/AbhaySingh002/supremo/internal/state"
	"github.com/AbhaySingh002/supremo/internal/ui/components"
)

// browserAction recognises `supremo browser [action]`. Anything else that
// starts with the word is an ordinary prompt.
func browserAction(args []string) (string, bool) {
	if len(args) == 0 || args[0] != "browser" || len(args) > 2 {
		return "", false
	}
	if len(args) == 1 {
		return "status", true
	}
	switch args[1] {
	case "status", "setup", "on", "off", "download", "upgrade", "remove":
		return args[1], true
	case "install": // v2.2.0's name
		return "download", true
	case "update":
		return "upgrade", true
	}
	return "", false
}

func runBrowser(action string) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return manageBrowser(ctx, browser.New(state.DataDir()), action, os.Stdout, isTerminal(os.Stdout))
}

func manageBrowser(ctx context.Context, manager *browser.Manager, action string, out io.Writer, live bool) error {
	switch action {
	case "setup":
		return askAboutBrowser(ctx, manager, indented{out})
	case "on", "off":
		if err := manager.SetWeb(action == "on"); err != nil {
			return err
		}
		return printWebAccess(manager.Status(), out)
	case "remove":
		if err := manager.Remove(); err != nil {
			return err
		}
		fmt.Fprintln(out, "Removed the browser that Supremo downloaded.")
		return printWebAccess(manager.Status(), out)
	case "status":
		return printBrowserStatus(ctx, manager, out)
	}

	before := manager.Status()
	if err := manager.Supported(); err != nil {
		return err
	}
	status, err := setupBrowser(ctx, manager, out, live)
	if err != nil {
		return err
	}
	switch {
	case before.Managed && before.Version == status.Version:
		fmt.Fprintf(out, "Obscura %s is ready, and it is the newest version.\n", status.Version)
	case before.Managed:
		fmt.Fprintf(out, "Upgraded Obscura %s -> %s\n", before.Version, status.Version)
	default:
		fmt.Fprintf(out, "Obscura %s is ready. Ask Supremo to open a web page.\n", status.Version)
	}
	return nil
}

// setupBrowser downloads the newest Obscura, with a progress bar when live.
func setupBrowser(ctx context.Context, manager *browser.Manager, out io.Writer, live bool) (browser.Status, error) {
	done, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		if live {
			showBrowserProgress(manager, out, done)
			fmt.Fprint(out, "\r\033[K") // also clears an indent
		}
	}()
	status, err := manager.Setup(ctx)
	close(done)
	<-stopped
	return status, err
}

// updateBrowser is the part of `supremo update` about Obscura. It returns the
// newer version it found, which is installed unless checkOnly is set. A copy
// the user installed is only reported, and one that is not in use is left
// alone, because setting it up would also turn it on.
func updateBrowser(ctx context.Context, manager *browser.Manager, checkOnly bool, steps stepPrinter) (string, error) {
	status := manager.Status()
	if !status.Ready() {
		return "", nil
	}
	steps.progress("Looking for a newer Obscura", 0, 0)
	lookup, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	release, err := manager.Latest(lookup)
	if err != nil {
		return "", err
	}
	switch {
	case !status.Upgradable(release.Version):
		steps.info("Obscura  ", status.Version+", the newest")
		return "", nil
	case !status.Managed:
		steps.info("Obscura  ", status.Version+", installed by you. For "+release.Version+": supremo browser upgrade")
		return "", nil
	}
	steps.info("Obscura  ", status.Version+", newest "+release.Version)
	if checkOnly {
		return release.Version, nil
	}
	if status, err = setupBrowser(ctx, manager, steps.out, steps.live); err != nil {
		return "", err
	}
	steps.done("Obscura downloaded, checked and installed")
	return status.Version, nil
}

func showBrowserProgress(manager *browser.Manager, out io.Writer, done <-chan struct{}) {
	steps := newStepPrinter(out, true)
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-done:
			return
		case <-ticker.C:
			switch progress := manager.Progress(); {
			case progress.Phase == browser.Downloading && progress.Total > 0:
				steps.progress("Downloading Obscura", progress.Done, progress.Total)
			case progress.Phase != browser.Idle:
				steps.progress("Setting up Obscura", 0, 0)
			}
		}
	}
}

func printBrowserStatus(ctx context.Context, manager *browser.Manager, out io.Writer) error {
	status := manager.Status()
	if err := printWebAccess(status, out); err != nil {
		return err
	}
	switch {
	case status.Managed:
		fmt.Fprintf(out, "Obscura: %s, installed by Supremo\n", status.Version)
	case status.Path != "":
		fmt.Fprintf(out, "Obscura: %s, installed by you\n", status.Version)
	default:
		fmt.Fprintln(out, "Obscura: not installed")
	}
	fmt.Fprintf(out, "Path: %s\n", valueOrDash(status.Path))
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	release, err := manager.Latest(ctx)
	switch {
	case err != nil:
		fmt.Fprintf(out, "Newest version: could not check (%v)\n", err)
	case status.Upgradable(release.Version):
		fmt.Fprintf(out, "Newest version: %s. Get it with: supremo browser upgrade\n", release.Version)
	case status.Path == "":
		fmt.Fprintf(out, "Newest version: %s. Get it with: supremo browser download\n", release.Version)
	default:
		fmt.Fprintf(out, "Newest version: %s\n", release.Version)
	}
	return nil
}

// printWebAccess says in one line how Supremo reaches the web now.
func printWebAccess(status browser.Status, out io.Writer) error {
	line := "Web access: on, with the normal reader"
	switch {
	case status.WebOff:
		line = "Web access: off. Turn it on with: supremo browser on"
	case status.Ready():
		line = "Web access: on, with Obscura " + status.Version
	case status.Choice == browser.Undecided && status.Path != "":
		line += ". Supremo will ask whether to use the Obscura on this computer"
	}
	_, err := fmt.Fprintln(out, line)
	return err
}

// askAboutBrowser asks the one-time question while Supremo is being installed.
// It does nothing for someone who has answered before.
func askAboutBrowser(ctx context.Context, manager *browser.Manager, out io.Writer) error {
	status := manager.Status()
	if status.Choice != browser.Undecided || status.Path == "" && manager.Supported() != nil {
		return nil
	}
	size := int64(0)
	if status.Path == "" {
		lookup, cancel := context.WithTimeout(ctx, 6*time.Second)
		if release, err := manager.Latest(lookup); err == nil {
			size = release.Size
		}
		cancel()
	}
	choice := components.BrowserQuestion(status.Path != "", status.Version, size)
	choice.NoMouse = true
	final, err := tea.NewProgram(browserQuestion{choice: choice}, tea.WithContext(ctx)).Run()
	if err != nil {
		return err
	}
	switch final.(browserQuestion).picked {
	case api.BrowserInstall:
		err := manageBrowser(ctx, manager, "download", out, true)
		if err != nil {
			fmt.Fprintln(out, "Supremo works without it. Try again any time with /browser download")
		}
		return err
	case api.BrowserUse:
		if err := manager.UseInstalled(); err != nil {
			return err
		}
		return printWebAccess(manager.Status(), out)
	case api.BrowserOff:
		if err := manager.Decline(); err != nil {
			return err
		}
		fmt.Fprintln(out, "Supremo will use its normal web reader. To add Obscura later, type /browser download in Supremo")
	}
	return nil // closed without an answer: the first start asks again
}

// indented lines its text up with the installer's own messages.
type indented struct{ out io.Writer }

func (w indented) Write(text []byte) (int, error) {
	if _, err := w.out.Write(append([]byte("  "), text...)); err != nil {
		return 0, err
	}
	return len(text), nil
}

// browserQuestion is the question as a program of its own.
type browserQuestion struct {
	choice *components.Choice
	picked string
	width  int
}

func (q browserQuestion) Init() tea.Cmd { return nil }

func (q browserQuestion) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		q.width = msg.Width
	case tea.KeyPressMsg:
		if name := msg.String(); name == "ctrl+c" || name == "esc" {
			return q, tea.Quit
		}
		if q.picked = q.choice.Update(msg); q.picked != "" {
			return q, tea.Quit
		}
	}
	return q, nil
}

func (q browserQuestion) View() tea.View {
	if q.picked != "" || q.width == 0 {
		return tea.NewView("")
	}
	return tea.NewView("\n" + components.Hang("  ", q.choice.View(min(q.width, 84)-4)) + "\n")
}

func valueOrDash(value string) string {
	if value == "" {
		return "-"
	}
	return value
}
