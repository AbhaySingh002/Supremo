package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"syscall"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/AbhaySingh002/supremo/internal/agent"
	"github.com/AbhaySingh002/supremo/internal/app"
	"github.com/AbhaySingh002/supremo/internal/browser"
	"github.com/AbhaySingh002/supremo/internal/logging"
	"github.com/AbhaySingh002/supremo/internal/providers"
	"github.com/AbhaySingh002/supremo/internal/security"
	"github.com/AbhaySingh002/supremo/internal/selfupdate"
	"github.com/AbhaySingh002/supremo/internal/state"
	httptransport "github.com/AbhaySingh002/supremo/internal/transport/http"
	"github.com/AbhaySingh002/supremo/internal/ui"
)

var version = "dev"

func main() {
	defer logging.Recover("main")
	cleanup := logging.Init(".")
	defer cleanup()

	options, err := parseCLI(os.Args[1:], os.Stdin)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Usage error:", err)
		logging.Error("CLI parse error: %v", err)
		os.Exit(2)
	}
	if options.version {
		fmt.Println("supremo", version)
		return
	}
	if options.help {
		printUsage(os.Stdout)
		return
	}
	if options.browser != "" {
		if err := runBrowser(options.browser); err != nil {
			fmt.Fprintln(os.Stderr, "Browser:", err)
			os.Exit(1)
		}
		return
	}
	if options.update {
		if err := runUpdate(options.check); err != nil {
			fmt.Fprintln(os.Stderr, "Update failed:", err)
			os.Exit(1)
		}
		return
	}

	logging.Info("Supremo startup version=%s debug_flag=%v prompt_len=%d", version, options.debug, len(options.prompt))

	application, err := app.NewWithRuntimeOverrides(options.overrides)
	if err != nil {
		if errors.Is(err, security.ErrCanceled) {
			os.Exit(0)
		}
		fmt.Fprintf(os.Stderr, "Initialization error: %v\n", err)
		logging.Error("Application initialization error: %v", err)
		os.Exit(1)
	}
	defer application.Close()
	if application.Temporary {
		fmt.Fprintln(os.Stderr, "Another Supremo is open in this folder, so chats here are not saved and older ones are not listed.")
	}
	if options.debug {
		application.Agent.SetDebug(true)
	}
	if options.serve {
		if err := runServer(application, options); err != nil {
			fmt.Fprintln(os.Stderr, "Server error:", err)
			logging.Error("Server error: %v", err)
			os.Exit(1)
		}
		return
	}

	session, err := openSession(".", options)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Session error: %v\n", err)
		logging.Error("Session open error: %v", err)
		os.Exit(1)
	}
	logging.Info("Session opened ID=%s", session.ID)

	if options.prompt != "" {
		if err := runOneShot(application, session, options); err != nil {
			fmt.Fprintln(os.Stderr, "Supremo:", err)
			logging.Error("One-shot run error: %v", err)
			_ = application.Close() // os.Exit skips the deferred Close
			os.Exit(1)
		}
		logging.Info("One-shot prompt completed successfully")
		return
	}

	ctx, shutdown := context.WithCancel(context.Background())
	defer shutdown()
	application.Backend.SetVersion(version)
	if err := application.Backend.Start(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "Backend startup error: %v\n", err)
		return
	}
	model := ui.New(application.Backend, application.Workspace, session.ID, ui.Options{
		Context: ctx, Debug: options.debug, Version: version,
		Trusted:     application.Trusted,
		PickSession: options.pick,
		Temporary:   application.Temporary,
		TrustWorkspace: func() error {
			return application.TrustWorkspace()
		},
		Purge: func(context.Context) error {
			if err := application.Close(); err != nil {
				return err
			}
			return app.RemoveWorkspaceState(application.Workspace)
		},
	})
	program := tea.NewProgram(model, tea.WithContext(ctx), tea.WithoutSignalHandler())
	interrupts := make(chan os.Signal, 2)
	signal.Notify(interrupts, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(interrupts)
	go forwardInterrupts(ctx, program, interrupts)
	final, err := program.Run()
	if err != nil && !errors.Is(err, tea.ErrProgramKilled) && !errors.Is(err, context.Canceled) {
		fmt.Fprintf(os.Stderr, "Supremo stopped: %v\n", err)
		logging.Error("TUI program error: %v", err)
	}
	if final, ok := final.(ui.Model); ok {
		if last, used := final.Session(); used && !application.Temporary {
			fmt.Printf("\nResume this chat with: supremo --resume %s\n", last.ID)
		} else if options.session == "" && options.resume == "" && !options.latest && last.ID == session.ID {
			// An unused chat would only clutter the session list.
			if err := application.Backend.DeleteSession(ctx, session.ID); err != nil {
				logging.Warn("could not remove unused session: %v", err)
			}
		}
	}
	logging.Info("Supremo normal shutdown")
}

type cliOptions struct {
	serve     bool
	listen    string
	version   bool
	help      bool
	update    bool
	browser   string // the action of `supremo browser`
	check     bool   // with update: report a newer release without installing it
	debug     bool
	prompt    string
	session   string
	resume    string
	latest    bool // continue the most recent chat
	pick      bool // choose the chat to resume from a list
	plan      bool
	approve   bool
	overrides providers.RuntimeOverrides
}

func parseCLI(args []string, stdin *os.File) (cliOptions, error) {
	if len(args) == 1 && args[0] == "version" {
		return cliOptions{version: true}, nil
	}
	if len(args) > 0 && args[0] == "update" {
		updateFlags := flag.NewFlagSet("supremo update", flag.ContinueOnError)
		updateFlags.SetOutput(io.Discard)
		options := cliOptions{update: true}
		updateFlags.BoolVar(&options.check, "check", false, "only report whether a newer release exists")
		if err := updateFlags.Parse(args[1:]); err != nil {
			return cliOptions{}, err
		}
		if updateFlags.NArg() > 0 {
			return cliOptions{}, errors.New("update accepts only --check")
		}
		return options, nil
	}
	if action, ok := browserAction(args); ok {
		return cliOptions{browser: action}, nil
	}
	options := cliOptions{listen: "127.0.0.1:0"}
	if len(args) > 0 && args[0] == "serve" {
		options.serve = true
		args = args[1:]
	}
	flags := flag.NewFlagSet("supremo", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.BoolVar(&options.version, "version", false, "print version")
	flags.BoolVar(&options.help, "help", false, "show help")
	flags.BoolVar(&options.update, "update", false, "update to the latest release")
	flags.BoolVar(&options.debug, "debug", false, "enable diagnostics")
	flags.StringVar(&options.listen, "listen", options.listen, "loopback server address")
	flags.StringVar(&options.prompt, "prompt", "", "run one prompt and print the response")
	flags.StringVar(&options.prompt, "p", "", "run one prompt and print the response")
	flags.StringVar(&options.session, "session", "", "explicit session ID; creates it when absent")
	flags.StringVar(&options.resume, "resume", "", "resume a chat by ID, or pick one when no ID is given")
	flags.StringVar(&options.resume, "r", "", "resume a chat by ID, or pick one when no ID is given")
	flags.BoolVar(&options.latest, "continue", false, "continue the most recent chat")
	flags.BoolVar(&options.latest, "c", false, "continue the most recent chat")
	flags.BoolVar(&options.plan, "plan", false, "research and prepare a durable plan in one-shot mode")
	flags.BoolVar(&options.approve, "approve", false, "allow tools in one-shot mode")
	flags.StringVar(&options.overrides.Provider, "provider", "", "provider for this run")
	flags.StringVar(&options.overrides.Model, "model", "", "model for this run")
	flags.StringVar(&options.overrides.Endpoint, "endpoint", "", "endpoint for this run")
	flags.StringVar(&options.overrides.APIKey, "api-key", "", "API key for this run")
	args, options.pick = splitBareResume(args)
	if err := flags.Parse(args); err != nil {
		return cliOptions{}, err
	}
	if options.version || options.help {
		return options, nil
	}
	if options.update {
		if len(args) != 1 {
			return cliOptions{}, errors.New("--update takes no other flags or arguments; use supremo update --check to only check")
		}
		return options, nil
	}
	selected := 0
	for _, chosen := range []bool{options.session != "", options.resume != "", options.latest, options.pick} {
		if chosen {
			selected++
		}
	}
	if selected > 1 {
		return cliOptions{}, errors.New("use only one of --session, --resume, or --continue")
	}
	if options.serve && (selected > 0 || options.plan || options.approve || options.prompt != "" || len(flags.Args()) > 0) {
		return cliOptions{}, errors.New("serve accepts only --listen, --debug, and runtime configuration flags")
	}
	if options.prompt != "" && len(flags.Args()) > 0 {
		return cliOptions{}, errors.New("use either --prompt or positional prompt text")
	}
	if options.prompt == "" && len(flags.Args()) > 0 {
		options.prompt = strings.Join(flags.Args(), " ")
	}
	if !options.serve && options.prompt == "" && !isTerminal(stdin) {
		data, err := io.ReadAll(io.LimitReader(stdin, 1<<20))
		if err != nil {
			return cliOptions{}, fmt.Errorf("read stdin: %w", err)
		}
		options.prompt = strings.TrimSpace(string(data))
		if options.prompt == "" {
			return cliOptions{}, errors.New("stdin did not contain a prompt")
		}
	}
	if options.pick && options.prompt != "" {
		return cliOptions{}, errors.New("--resume needs a session ID when a prompt is given")
	}
	applyEnvironmentOverrides(&options)
	return options, nil
}

// splitBareResume removes a trailing or valueless --resume, which asks for the
// chat picker, since the flag package requires a value.
func splitBareResume(args []string) ([]string, bool) {
	for i, arg := range args {
		if arg != "--resume" && arg != "-resume" && arg != "-r" && arg != "--r" {
			continue
		}
		if i == len(args)-1 || strings.HasPrefix(args[i+1], "-") {
			return append(append([]string(nil), args[:i]...), args[i+1:]...), true
		}
	}
	return args, false
}

func openSession(root string, options cliOptions) (*agent.Session, error) {
	if options.resume != "" {
		return agent.LoadSession(root, options.resume)
	}
	if options.session != "" {
		return agent.LoadOrCreateSession(root, options.session)
	}
	if options.latest {
		return latestSession(root)
	}
	return agent.NewSession(root)
}

// latestSession loads the chat with the newest activity. Chats that never
// received a prompt still need a name and are skipped.
func latestSession(root string) (*agent.Session, error) {
	sessions, err := agent.ListSessions(root)
	if err != nil {
		return nil, err
	}
	var latest *agent.Session
	for i := range sessions {
		candidate := &sessions[i]
		if candidate.NeedsName || candidate.Origin == "subagent" {
			continue
		}
		if latest == nil || candidate.UpdatedAt.After(latest.UpdatedAt) {
			latest = candidate
		}
	}
	if latest == nil {
		return nil, errors.New("no earlier chat in this workspace")
	}
	return agent.LoadSession(root, latest.ID)
}

func isTerminal(file *os.File) bool {
	info, err := file.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

func applyEnvironmentOverrides(options *cliOptions) {
	if options.overrides.Provider == "" {
		options.overrides.Provider = os.Getenv("SUPREMO_PROVIDER")
	}
	if options.overrides.Model == "" {
		options.overrides.Model = os.Getenv("SUPREMO_MODEL")
	}
	if options.overrides.Endpoint == "" {
		options.overrides.Endpoint = os.Getenv("SUPREMO_ENDPOINT")
	}
	if options.overrides.APIKey == "" {
		options.overrides.APIKey = os.Getenv("SUPREMO_API_KEY")
	}
}

func runOneShot(application *app.App, session *agent.Session, options cliOptions) error {
	// Ctrl+C or SIGTERM cancels the run, which stops its child processes.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// One-shot runs never wait on an invisible confirmation. Without --approve,
	// reads may proceed but every mutating tool is reported as a dry run.
	// An untrusted workspace is read-only whatever the mode.
	session.NeedsName = false
	session.ApprovalMode = "superman"
	session.DryRun = !options.approve
	if options.plan {
		if err := application.Agent.SetPlanMode(ctx, session, true); err != nil {
			return err
		}
	}
	response, err := application.Agent.Run(ctx, session, options.prompt)
	if err != nil {
		return err
	}
	fmt.Fprintln(os.Stdout, response)
	return nil
}

func runServer(application *app.App, options cliOptions) error {
	application.Backend.SetVersion(version)
	server, err := httptransport.Listen(options.listen, "", version, application.Backend)
	if err != nil {
		return err
	}
	defer server.Close()
	if err := application.Backend.Start(context.Background()); err != nil {
		return err
	}
	startup := map[string]any{"url": server.URL(), "token": server.Token(), "pid": os.Getpid(), "version": version}
	if err := json.NewEncoder(os.Stdout).Encode(startup); err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return server.Serve(ctx)
}

func runUpdate(checkOnly bool) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	lipgloss.EnableLegacyWindowsANSI(os.Stdout)
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("locate current binary: %w", err)
	}
	return update(ctx, selfupdate.Updater{
		Repository: selfupdate.DefaultRepository,
		Current:    version,
		Executable: exe,
		GOOS:       runtime.GOOS,
		GOARCH:     runtime.GOARCH,
		Verify:     selfupdate.VerifyVersion,
	}, browser.New(state.DataDir()), checkOnly, newStepPrinter(os.Stdout, isTerminal(os.Stdout)))
}

func update(ctx context.Context, updater selfupdate.Updater, manager *browser.Manager, checkOnly bool, steps stepPrinter) error {
	steps.title("Update")
	steps.info("Installed", updater.Current)
	steps.progress("Looking for a newer version", 0, 0)
	updater.Report = func(event selfupdate.Event) {
		switch event.Stage {
		case selfupdate.Found:
			steps.info("Newest   ", event.Name)
		case selfupdate.Downloading:
			steps.progress("Downloading", event.Done, event.Total)
		case selfupdate.Downloaded:
			steps.done("Downloaded " + event.Name + steps.styles.Dim.Render("  "+megabytes(event.Done)))
			steps.progress("Checking the download", 0, 0)
		case selfupdate.Checked:
			steps.done("Checksum verified")
			steps.progress("Installing", 0, 0)
		case selfupdate.Installed:
			steps.done("Installed to " + updater.Executable)
		}
	}
	result, err := updater.Run(ctx, checkOnly)
	if err != nil {
		steps.clear()
		if ctx.Err() != nil {
			return fmt.Errorf("stopped; %s is still installed", updater.Current)
		}
		return err
	}
	var newer []string
	if result.Available() {
		newer = append(newer, "Supremo "+result.Latest)
	}
	obscura, err := updateBrowser(ctx, manager, checkOnly, steps)
	if err != nil {
		steps.clear()
		if ctx.Err() != nil {
			return errors.New("stopped; Obscura was left as it was")
		}
		// Supremo itself is fine, so this is no reason to fail.
		steps.print(steps.styles.Warning.Render("! Obscura was left as it was: " + err.Error()))
	}
	if obscura != "" {
		newer = append(newer, "Obscura "+obscura)
	}
	steps.print("")
	switch names := strings.Join(newer, " and "); {
	case names == "":
		steps.done(steps.styles.Title.Render("You have the newest Supremo."))
	case checkOnly:
		steps.print(steps.styles.Title.Render("Available: "+names+".") + " Get it with: supremo update")
	default:
		steps.done(steps.styles.Title.Render("Updated to " + names + "."))
	}
	if result.Updated {
		steps.print(steps.styles.Dim.Render("  What's new: " + updater.Repository + "/releases/tag/" + result.Latest))
	}
	steps.print("")
	return nil
}

func printUsage(output io.Writer) {
	fmt.Fprintln(output, "Usage: supremo [flags] [prompt]")
	fmt.Fprintln(output, "       echo 'prompt' | supremo [flags]")
	fmt.Fprintln(output, "       supremo serve [--listen 127.0.0.1:0]")
	fmt.Fprintln(output, "       supremo update [--check]")
	fmt.Fprintln(output, "       supremo browser [status|setup|on|off|download|upgrade|remove]")
	fmt.Fprintln(output, "\nChats: --continue/-c (most recent), --resume/-r [id] (pick one, or open it by ID), --session <id>")
	fmt.Fprintln(output, "One-shot flags: --prompt/-p, --plan, --approve; combine with --continue or --resume <id>")
	fmt.Fprintln(output, "Runtime configuration: --provider, --model, --endpoint, --api-key")
	fmt.Fprintln(output, "Precedence: flags > SUPREMO_PROVIDER/MODEL/ENDPOINT/API_KEY > saved configuration > defaults.")
	fmt.Fprintln(output, "Without --approve, mutating actions are dry-run only. --plan performs research and prepares a plan; it never executes it.")
}

type messageSender interface{ Send(tea.Msg) }

func forwardInterrupts(ctx context.Context, program messageSender, interrupts <-chan os.Signal) {
	for {
		select {
		case <-ctx.Done():
			return
		case sig, ok := <-interrupts:
			if !ok {
				return
			}
			program.Send(ui.InterruptMsg{Terminate: sig == syscall.SIGTERM})
		}
	}
}
