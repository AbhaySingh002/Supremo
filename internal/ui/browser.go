package ui

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/AbhaySingh002/supremo/internal/api"
	"github.com/AbhaySingh002/supremo/internal/ui/components"
)

// browserDialog is /browser: how Supremo uses the web, and what the user can
// change about it. While a change runs, choice is nil and progress is shown.
type browserDialog struct {
	status  api.Browser
	welcome bool // the question asked once, before any choice was made
	choice  *components.Choice
	action  string // the running action
	cancel  context.CancelFunc
}

// browserUndecidedMsg says at the start that the user has not chosen yet.
type browserUndecidedMsg struct{ status api.Browser }

type browserStatusMsg struct {
	status api.Browser
	err    error
}

type browserProgressMsg struct{ status api.Browser }

type browserDoneMsg struct {
	action string
	status api.Browser
	err    error
}

const (
	browserPoll  = 250 * time.Millisecond
	closeBrowser = "close"
)

func (m *Model) openBrowser() tea.Cmd {
	m.openSurface(surfaceBrowser)
	m.browser = &browserDialog{}
	m.catalogBusy = true
	return browserStatusCmd(m.ctx, m.client)
}

func browserStatusCmd(ctx context.Context, client api.Client) tea.Cmd {
	return func() tea.Msg {
		if client == nil {
			return browserStatusMsg{err: errBackendUnavailable}
		}
		status, err := client.BrowserStatus(ctx, api.BrowserStatusRequest{CheckLatest: true})
		return browserStatusMsg{status: status, err: err}
	}
}

func pollBrowserCmd(ctx context.Context, client api.Client) tea.Cmd {
	return tea.Tick(browserPoll, func(time.Time) tea.Msg {
		if client == nil {
			return browserProgressMsg{}
		}
		status, _ := client.BrowserStatus(ctx, api.BrowserStatusRequest{})
		return browserProgressMsg{status: status}
	})
}

// checkBrowserChoiceCmd looks, without the network, whether the user still has
// to choose. Nobody is asked for a browser that this computer cannot have.
func checkBrowserChoiceCmd(ctx context.Context, client api.Client) tea.Cmd {
	return func() tea.Msg {
		if client == nil {
			return nil
		}
		status, err := client.BrowserStatus(ctx, api.BrowserStatusRequest{})
		if err != nil || status.Choice != "" || !status.Supported && !status.Installed {
			return nil
		}
		return browserUndecidedMsg{status: status}
	}
}

// welcomeBrowser asks the one-time question as soon as nothing is in the way:
// not over another dialog, and not once the user has begun to work.
func (m *Model) welcomeBrowser() tea.Cmd {
	if m.undecided == nil || m.surface != surfaceNone {
		return nil
	}
	status := *m.undecided
	m.undecided = nil
	if m.active != nil || m.input.Value() != "" {
		return nil
	}
	m.openSurface(surfaceBrowser)
	m.browser = &browserDialog{status: status, welcome: true, choice: components.BrowserQuestion(status.Installed, status.Version, status.Size)}
	return browserStatusCmd(m.ctx, m.client) // fills in the download size
}

// browserChoice is the /browser menu: what is in use, and what can change.
func browserChoice(status api.Browser) *components.Choice {
	if status.Choice == "" && !status.WebOff && (status.Supported || status.Installed) {
		return components.BrowserQuestion(status.Installed, status.Version, status.Size)
	}
	obscura := status.Choice == "on" && status.Installed
	reader := "the normal reader"
	if obscura {
		reader = "Obscura " + status.Version
	}
	if status.WebOff {
		return &components.Choice{Title: "Web access is off", Body: "Supremo cannot search the web or open pages.",
			Options: []components.Option{{ID: api.WebOn, Label: "Turn web access on", Note: "with " + reader}, {ID: closeBrowser, Label: "Close"}}}
	}
	choice := &components.Choice{Title: "Web access is on, with " + reader, Options: []components.Option{{ID: closeBrowser, Label: "Close"}}}
	add := func(id, label, note string) {
		choice.Options = append(choice.Options, components.Option{ID: id, Label: label, Note: note})
	}
	size := components.DownloadSize(status.Size)
	switch {
	case obscura && status.Upgrade:
		add(api.BrowserInstall, "Upgrade to Obscura "+status.Latest, size)
	case obscura:
	case status.Installed:
		add(api.BrowserUse, "Use Obscura "+status.Version, "already on this computer")
	case status.Supported:
		add(api.BrowserInstall, strings.TrimSpace("Download Obscura "+status.Latest), size)
	default:
		choice.Body = "Obscura has no version for this system."
	}
	if obscura {
		add(api.BrowserOff, "Stop using Obscura", "reads pages with the normal reader")
	}
	if status.Managed {
		add(api.BrowserRemove, "Remove Obscura from this computer", "")
	}
	add(api.WebOff, "Turn web access off", "no search, no pages")
	return choice
}

func (m Model) updateBrowser(msg tea.Msg) (Model, tea.Cmd) {
	switch msg := msg.(type) {
	case browserUndecidedMsg:
		m.undecided = &msg.status
	case browserStatusMsg:
		m.catalogBusy = false
		if m.browser == nil || m.browser.action != "" {
			return m, nil
		}
		if msg.err != nil {
			if m.browser.choice != nil {
				return m, nil // the question stands without the details
			}
			focus := m.closeSurface()
			m.hint = "Could not check the browser: " + msg.err.Error()
			return m, focus
		}
		choice := browserChoice(msg.status)
		if m.browser.choice != nil { // the user may already be choosing
			choice.Cursor = min(m.browser.choice.Cursor, len(choice.Options)-1)
		}
		m.browser.status, m.browser.choice = msg.status, choice
	case browserProgressMsg:
		if m.browser != nil && m.browser.action != "" {
			m.browser.status = msg.status
			return m, pollBrowserCmd(m.ctx, m.client)
		}
	case browserDoneMsg:
		if m.browser == nil {
			return m, nil
		}
		if msg.err != nil {
			m.browser.action, m.browser.choice = "", browserChoice(m.browser.status)
			m.overlayError = msg.err.Error()
			return m, nil
		}
		focus := m.closeSurface()
		text := ""
		switch status := msg.status; {
		case status.WebOff:
			text = "Web access is off: no search and no pages. /browser on brings it back."
		case status.Choice == "":
			m.undecided = &status // the web is on, but with which reader?
			return m, focus
		case status.Choice == "on" && status.Installed:
			text = "Web access is on. Supremo opens pages in Obscura " + status.Version + "."
		case status.Installed:
			text = "Web access is on, with the normal reader. /browser switches to Obscura."
		default:
			text = "Web access is on, with the normal reader. /browser download adds Obscura any time."
		}
		m.appendEntry(entryStatus, text)
		return m, focus
	}
	return m, nil
}

func (m Model) updateBrowserKey(msg tea.KeyPressMsg) (Model, tea.Cmd) {
	if keyIs(msg, "esc") && m.browser != nil && m.browser.welcome && m.browser.choice != nil {
		return m.runBrowser(api.BrowserOff) // closing the question is a No
	}
	if keyIs(msg, "esc") {
		if m.browser != nil && m.browser.cancel != nil {
			m.browser.cancel()
			m.hint = "Stopped. Nothing was changed."
		}
		hint := m.hint
		focus := m.closeSurface()
		m.hint = hint
		return m, focus
	}
	if m.browser == nil || m.browser.choice == nil {
		return m, nil
	}
	return m.runBrowser(m.browser.choice.Update(msg))
}

// browserCommands are the words that may follow /browser.
var browserCommands = map[string]string{"on": api.WebOn, "off": api.WebOff, "download": api.BrowserInstall, "upgrade": api.BrowserInstall, "remove": api.BrowserRemove}

// runBrowser carries out the picked answer.
func (m Model) runBrowser(action string) (Model, tea.Cmd) {
	switch action {
	case "":
		return m, nil
	case closeBrowser:
		return m, m.closeSurface()
	}
	if m.browser == nil {
		m.openSurface(surfaceBrowser)
		m.browser = &browserDialog{}
	}
	ctx, cancel := context.WithCancel(m.ctx)
	m.browser.action, m.browser.choice, m.browser.cancel, m.overlayError = action, nil, cancel, ""
	client := m.client
	return m, tea.Batch(pollBrowserCmd(m.ctx, client), func() tea.Msg {
		defer cancel()
		if client == nil {
			return browserDoneMsg{action: action, err: errBackendUnavailable}
		}
		status, err := client.ConfigureBrowser(ctx, api.ConfigureBrowserRequest{Action: action})
		return browserDoneMsg{action: action, status: status, err: err}
	})
}

func browserProgressText(status api.Browser) string {
	switch status.Phase {
	case "downloading":
		if status.Total > 0 {
			return fmt.Sprintf("Downloading the browser %d%%", status.Done*100/status.Total)
		}
		return "Downloading the browser"
	case "unpacking":
		return "Unpacking the browser"
	case "checking":
		return "Checking the browser"
	}
	return "Getting the web ready"
}

func (m Model) browserView(width int) string {
	if m.browser == nil {
		return ""
	}
	if m.browser.choice != nil {
		return m.browser.choice.View(width)
	}
	status := m.browser.status
	label := "Checking the browser"
	if m.browser.action != "" {
		label = browserProgressText(status)
	}
	lines := []string{m.styles.Accent.Render(m.spinner.View()) + " " + m.styles.Text.Render(label+m.styles.Glyph("…", "..."))}
	if status.Phase == "downloading" && status.Total > 0 {
		cells := min(40, max(10, width-20))
		filled := int(int64(cells) * status.Done / status.Total)
		lines = append(lines, "", m.styles.Accent.Render(strings.Repeat(m.styles.Glyph("█", "#"), filled))+m.styles.Faint.Render(strings.Repeat(m.styles.Glyph("░", "-"), cells-filled))+
			m.styles.Muted.Render(fmt.Sprintf("  %d of %d MB", status.Done/1_000_000, status.Total/1_000_000)))
	}
	if m.browser.action == api.BrowserInstall {
		lines = append(lines, "", m.styles.Muted.Render("esc stop · nothing changes until it is finished"))
	}
	return strings.Join(lines, "\n")
}
