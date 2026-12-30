package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/AbhaySingh002/supremo/internal/browser"
	"github.com/AbhaySingh002/supremo/internal/state"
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
	case "status", "install", "upgrade", "off", "remove":
		return args[1], true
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
	case "off":
		if err := manager.TurnOff(); err != nil {
			return err
		}
		fmt.Fprintln(out, "Supremo will not use a browser. Turn it on again with: supremo browser install")
		return nil
	case "remove":
		if err := manager.Remove(); err != nil {
			return err
		}
		fmt.Fprintln(out, "Removed the browser that Supremo downloaded.")
		return nil
	case "status":
		return printBrowserStatus(ctx, manager, out)
	}

	before := manager.Status()
	if err := manager.Supported(); err != nil {
		return err
	}
	done, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		if live {
			showBrowserProgress(manager, out, done)
			fmt.Fprint(out, "\r\033[K")
		}
	}()
	status, err := manager.Setup(ctx)
	close(done)
	<-stopped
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

func showBrowserProgress(manager *browser.Manager, out io.Writer, done <-chan struct{}) {
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-done:
			return
		case <-ticker.C:
			switch progress := manager.Progress(); {
			case progress.Phase == browser.Downloading && progress.Total > 0:
				fmt.Fprintf(out, "\r\033[KDownloading Obscura  %3d%%  %d of %d MB", progress.Done*100/progress.Total, progress.Done/1_000_000, progress.Total/1_000_000)
			case progress.Phase != browser.Idle:
				fmt.Fprintf(out, "\r\033[KSetting up Obscura (%s)", progress.Phase)
			}
		}
	}
}

func printBrowserStatus(ctx context.Context, manager *browser.Manager, out io.Writer) error {
	status := manager.Status()
	owner := "installed by you"
	if status.Managed {
		owner = "installed by Supremo"
	}
	switch {
	case status.Ready():
		fmt.Fprintf(out, "Browser: on, Obscura %s (%s)\n", status.Version, owner)
	case status.Path != "":
		fmt.Fprintf(out, "Browser: off, but Obscura %s is on this computer (%s)\n", status.Version, owner)
	default:
		fmt.Fprintln(out, "Browser: not installed")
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
	case !status.Ready():
		fmt.Fprintf(out, "Newest version: %s. Add it with: supremo browser install\n", release.Version)
	default:
		fmt.Fprintf(out, "Newest version: %s\n", release.Version)
	}
	return nil
}

func valueOrDash(value string) string {
	if value == "" {
		return "-"
	}
	return value
}
