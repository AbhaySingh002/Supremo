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

// browserDialog is /browser: what the browser's state is, and what the user
// can do about it. While a setup runs, choice is nil and progress is shown.
type browserDialog struct {
	status api.Browser
	choice *components.Choice
	action string // the running action
	cancel context.CancelFunc
}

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
	// browserQuestion is the ID of the question the agent asks when it first
	// needs the browser.
	browserQuestion = "browser"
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

// browserChoice offers what makes sense for the browser's state.
func browserChoice(status api.Browser) *components.Choice {
	size := "about 70 MB"
	if status.Size > 0 {
		size = fmt.Sprintf("%d MB", status.Size/1_000_000)
	}
	leave := components.Option{ID: closeBrowser, Label: "Close"}
	get := func(label string) components.Option {
		return components.Option{ID: api.BrowserInstall, Label: strings.TrimSpace(label + " " + status.Latest), Note: size}
	}
	keep := components.Option{ID: api.BrowserOff, Label: "No, keep Supremo as it is"}
	if status.Choice == "off" {
		keep.ID = closeBrowser // already so
	}
	const about = "Obscura is a small open-source browser. With it, Supremo can open pages that need JavaScript, click, and fill in forms. It asks you before it changes anything on a page."
	switch {
	case status.Choice == "on" && status.Installed:
		choice := &components.Choice{Title: "Browser: Obscura " + status.Version + " is ready", Body: "Ask Supremo to open or use a web page, and it will."}
		switch {
		case status.Upgrade:
			choice.Options = append(choice.Options, get("Yes, upgrade to"))
		case status.Latest != "":
			choice.Body += " This is the newest version."
		}
		choice.Options = append(choice.Options, leave, components.Option{ID: api.BrowserOff, Label: "Turn it off"})
		if status.Managed {
			choice.Options = append(choice.Options, components.Option{ID: api.BrowserRemove, Label: "Remove it from this computer"})
		}
		return choice
	case status.Installed:
		choice := &components.Choice{Title: "Let Supremo use a web browser?", Body: about + "\n\nObscura " + status.Version + " is already on this computer."}
		choice.Options = append(choice.Options, components.Option{ID: api.BrowserUse, Label: "Yes, use it", Note: "nothing to download"})
		if status.Upgrade {
			choice.Options = append(choice.Options, get("Yes, download the newest"))
		}
		choice.Options = append(choice.Options, keep)
		return choice
	case !status.Supported:
		return &components.Choice{Title: "No browser for this computer", Body: "Obscura has no version for this system, so Supremo keeps reading pages the simple way.", Options: []components.Option{leave}}
	}
	return &components.Choice{Title: "Add a web browser to Supremo?", Body: about + "\n\nIt is downloaded from Obscura's GitHub page into Supremo's own folder, and you can remove it any time.",
		Options: []components.Option{get("Yes, download"), keep}}
}

func (m Model) updateBrowser(msg tea.Msg) (Model, tea.Cmd) {
	switch msg := msg.(type) {
	case browserStatusMsg:
		m.catalogBusy = false
		if m.browser == nil {
			return m, nil
		}
		if msg.err != nil {
			focus := m.closeSurface()
			m.hint = "Could not check the browser: " + msg.err.Error()
			return m, focus
		}
		m.browser.status, m.browser.choice = msg.status, browserChoice(msg.status)
	case browserProgressMsg:
		if m.browser != nil && m.browser.action != "" {
			m.browser.status = msg.status
			return m, pollBrowserCmd(m.ctx, m.client)
		}
		if m.browserSetup && m.active != nil {
			// The agent asked, the user agreed, and the run is waiting for it.
			switch {
			case msg.status.Phase != "":
				m.activityText = browserProgressText(msg.status)
			case msg.status.Choice == "on":
				m.browserSetup, m.activityText = false, "Opening the page"
				return m, nil
			}
			return m, pollBrowserCmd(m.ctx, m.client)
		}
		m.browserSetup = false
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
		switch msg.action {
		case api.BrowserInstall, api.BrowserUse:
			m.appendEntry(entryStatus, "Browser ready: Obscura "+msg.status.Version+". Ask Supremo to open a web page.")
		case api.BrowserRemove:
			m.appendEntry(entryStatus, "The browser was removed. /browser adds it again.")
		case api.BrowserOff:
			m.hint = "No browser. /browser adds one any time."
		}
		return m, focus
	}
	return m, nil
}

func (m Model) updateBrowserKey(msg tea.KeyPressMsg) (Model, tea.Cmd) {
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

// runBrowser carries out the picked answer.
func (m Model) runBrowser(action string) (Model, tea.Cmd) {
	switch action {
	case "":
		return m, nil
	case closeBrowser:
		return m, m.closeSurface()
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
	return "Setting up the browser"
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
