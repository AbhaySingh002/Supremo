package ui

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/AbhaySingh002/supremo/internal/api"
)

// browserClient plays the backend's part of a browser setup.
type browserClient struct {
	api.Client
	status api.Browser
	action string
	err    error
}

func (c *browserClient) BrowserStatus(context.Context, api.BrowserStatusRequest) (api.Browser, error) {
	return c.status, nil
}

func (c *browserClient) ConfigureBrowser(_ context.Context, request api.ConfigureBrowserRequest) (api.Browser, error) {
	c.action = request.Action
	return api.Browser{Choice: "on", Installed: true, Version: "v0.3.0"}, c.err
}

func openBrowserDialog(t *testing.T, client *browserClient) *uiTest {
	t.Helper()
	u := newUITest(t, 100, 36)
	u.m.client = client
	u.m.input.SetValue("/browser")
	u.key("enter")
	u.want("while checking", u.view(), "Checking the browser")
	u.send(browserStatusCmd(context.Background(), client)())
	return u
}

// finish runs the setup command of the answer just given.
func (u *uiTest) finish(cmd tea.Cmd) {
	u.Helper()
	for _, part := range cmd().(tea.BatchMsg) {
		if msg, ok := part().(browserDoneMsg); ok {
			u.send(msg)
			return
		}
	}
	u.Fatal("no setup was started")
}

func TestBrowserDialogOffersYesAndNo(t *testing.T) {
	client := &browserClient{status: api.Browser{Supported: true, Latest: "v0.3.0", Size: 68_300_000}}
	u := openBrowserDialog(t, client)
	u.want("dialog", u.view(), "Add a web browser", "❯ 1. Yes, download v0.3.0", "68 MB", "2. No, keep Supremo as it is")
	u.key("down")
	u.want("dialog", u.view(), "❯ 2. No")
	u.key("up")
	m, cmd := u.m.update(tea.KeyPressMsg{Code: tea.KeyEnter})
	u.m = m
	u.send(browserProgressMsg{status: api.Browser{Phase: "downloading", Done: 34_000_000, Total: 68_000_000}})
	u.want("progress", u.view(), "Downloading the browser 50%", "34 of 68 MB")
	u.finish(cmd)
	if client.action != api.BrowserInstall || u.m.surface != surfaceNone {
		t.Fatalf("action %q surface %v", client.action, u.m.surface)
	}
	u.want("chat", u.chat(), "Browser ready: Obscura v0.3.0")
}

func TestBrowserDialogAnswersToAClick(t *testing.T) {
	client := &browserClient{status: api.Browser{Supported: true, Latest: "v0.3.0"}}
	u := openBrowserDialog(t, client)
	for y, row := range u.rows() {
		if strings.Contains(row, "2. No, keep") {
			m, cmd := u.m.update(tea.MouseClickMsg{X: 30, Y: y, Button: tea.MouseLeft})
			u.m = m
			u.finish(cmd)
		}
	}
	if client.action != api.BrowserOff || u.m.surface != surfaceNone {
		t.Fatalf("action %q surface %v", client.action, u.m.surface)
	}
	u.want("status line", u.view(), "/browser adds one any time")
}

func TestBrowserDialogFitsTheState(t *testing.T) {
	for name, test := range map[string]struct {
		status        api.Browser
		want, without []string
	}{
		"own copy":      {api.Browser{Supported: true, Installed: true, Version: "v0.2.9", Latest: "v0.3.0", Upgrade: true}, []string{"already on this computer", "Yes, use it", "Yes, download the newest v0.3.0", "No, keep"}, []string{"Remove"}},
		"ready":         {api.Browser{Supported: true, Installed: true, Managed: true, Choice: "on", Version: "v0.3.0", Latest: "v0.3.0"}, []string{"v0.3.0 is ready", "This is the newest", "Turn it off", "Remove it"}, []string{"upgrade"}},
		"upgrade":       {api.Browser{Supported: true, Installed: true, Managed: true, Choice: "on", Version: "v0.2.9", Latest: "v0.3.0", Upgrade: true}, []string{"Yes, upgrade to v0.3.0", "Remove it"}, nil},
		"offline":       {api.Browser{Supported: true}, []string{"Yes, download", "about 70 MB"}, nil},
		"no build here": {api.Browser{}, []string{"No browser for this computer", "Close"}, []string{"Yes"}},
	} {
		u := openBrowserDialog(t, &browserClient{status: test.status})
		u.want(name, u.view(), test.want...)
		u.reject(name, u.view(), test.without...)
	}
}

func TestFailedOrStoppedSetupKeepsTheUserInCharge(t *testing.T) {
	client := &browserClient{status: api.Browser{Supported: true, Latest: "v0.3.0"}, err: errors.New("no space left on disk")}
	u := openBrowserDialog(t, client)
	m, cmd := u.m.update(tea.KeyPressMsg{Code: 'y', Text: "y"})
	u.m = m
	u.finish(cmd)
	u.want("dialog", u.view(), "no space left on disk", "1. Yes, download")
	u.m, _ = u.m.update(tea.KeyPressMsg{Code: 'y', Text: "y"})
	u.key("esc")
	if u.m.surface != surfaceNone {
		t.Fatal("esc did not leave the setup")
	}
	u.want("status line", u.view(), "Nothing was changed")
	u.send(browserDoneMsg{action: api.BrowserInstall, err: context.Canceled}) // arrives late
	u.reject("chat", u.view(), "canceled")
}

func TestTheAgentsQuestionTakesArrowsAndClicks(t *testing.T) {
	u := newUITest(t, 100, 40)
	u.m.client = &browserClient{status: api.Browser{Phase: "downloading", Done: 10, Total: 40}}
	u.startRun()
	data, _ := json.Marshal(api.QuestionRequest{Questions: []api.Question{{ID: browserQuestion, Header: "Browser", Question: "This page needs a real browser. Add Obscura to Supremo?",
		Options: []api.QuestionOption{{Label: "Yes, download it", Description: "68 MB"}, {Label: "No, keep Supremo as it is"}}}}})
	u.event(api.EventInteractionRequest, api.InteractionEvent{InteractionID: "i", RunID: "run", Kind: "question", Data: data})
	u.want("question", u.view(), "BROWSER", "❯ 1. Yes, download it", "2. No, keep Supremo")
	u.reject("question", u.view(), "PLAN DECISION")
	var answer tea.Cmd
	for y, row := range u.rows() {
		if strings.Contains(row, "1. Yes, download it") {
			u.m, answer = u.m.update(tea.MouseClickMsg{X: 20, Y: y, Button: tea.MouseLeft})
		}
	}
	if answer == nil {
		t.Fatal("the click was ignored")
	}
	u.send(answer())
	if u.m.surface != surfaceNone || !u.m.browserSetup {
		t.Fatalf("surface %v setup %t", u.m.surface, u.m.browserSetup)
	}
	u.send(browserProgressMsg{status: api.Browser{Phase: "downloading", Done: 10, Total: 40}})
	u.want("while downloading", u.view(), "Downloading the browser 25%")
	u.send(browserProgressMsg{status: api.Browser{Choice: "on", Installed: true}})
	u.want("afterwards", u.view(), "Opening the page")
}

func TestBrowserStepsReadNaturally(t *testing.T) {
	m := newUITest(t, 100, 30).m
	for _, test := range []struct{ tool, arguments, output, want string }{
		{"browser_open", `{"url":"https://example.com/"}`, "Navigated", "✓ Open https://example.com/"},
		{"browser_open", `{"url":"https://example.com/"}`, "Not opened: the user chose not to add a browser.", "· not opened"},
		{"browser_read", `{"show":"controls"}`, "Read", "✓ Read the open page"},
		{"browser_act", `{"action":"click","ref":"e1-1","name":"Learn more","site":"example.com"}`, "Clicked", `✓ Click "Learn more" on example.com`},
		{"browser_act", `{"action":"fill","ref":"e1-1","name":"City","value":"Pune","site":"example.com"}`, "Filled", `✓ Fill Pune into "City" on example.com`},
	} {
		entry := transcriptEntry{kind: entryTool, tool: test.tool, arguments: test.arguments, toolStatus: "completed", summary: toolSummary(toolFamilyFor(test.tool), test.arguments, test.output)}
		if row := ansi.Strip(m.renderTool(entry, false)); !strings.Contains(row, test.want) {
			t.Errorf("row %q, want %q", row, test.want)
		}
	}
}

func TestReadingTheOpenPageIsNotAnotherPage(t *testing.T) {
	m := newUITest(t, 100, 30).m
	page := transcriptEntry{kind: entryTool, tool: "browser_open", arguments: `{"url":"https://example.com/"}`, toolStatus: "completed"}
	again := transcriptEntry{kind: entryTool, tool: "browser_read", arguments: `{}`, toolStatus: "completed"}
	for want, entries := range map[string][]transcriptEntry{
		"✓ Looked up 1 page, read the page once · https://example.com/": {page, again},
		"✓ Read the page 2 times":                                       {again, again},
	} {
		m.entries = entries
		if row := ansi.Strip(m.foldedStep(0, len(entries))); row != want {
			t.Errorf("row %q, want %q", row, want)
		}
	}
}
