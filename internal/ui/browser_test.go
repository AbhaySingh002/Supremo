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
	"github.com/AbhaySingh002/supremo/internal/ui/plan"
)

// browserClient plays the backend's part of a browser setup.
type browserClient struct {
	api.Client
	status api.Browser
	after  api.Browser // the state once an action is done
	action string
	err    error
}

func (c *browserClient) BrowserStatus(context.Context, api.BrowserStatusRequest) (api.Browser, error) {
	return c.status, nil
}

func (c *browserClient) ConfigureBrowser(_ context.Context, request api.ConfigureBrowserRequest) (api.Browser, error) {
	c.action = request.Action
	return c.after, c.err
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

func TestTheQuestionIsAskedOnceAtTheStart(t *testing.T) {
	fresh := api.Browser{Supported: true}
	for name, test := range map[string]struct {
		status api.Browser
		asks   bool
	}{
		"new user":        {fresh, true},
		"own copy":        {api.Browser{Supported: true, Installed: true, Version: "v0.2.9"}, true},
		"said yes":        {api.Browser{Supported: true, Installed: true, Choice: "on"}, false},
		"said no":         {api.Browser{Supported: true, Choice: "off"}, false},
		"no build for it": {api.Browser{}, false},
	} {
		if msg := checkBrowserChoiceCmd(context.Background(), &browserClient{status: test.status})(); (msg != nil) != test.asks {
			t.Errorf("%s: %#v", name, msg)
		}
	}

	client := &browserClient{status: fresh}
	u := newUITest(t, 100, 36)
	u.m.client = client
	ask := func() (Model, tea.Cmd) {
		m, cmd := u.m.Update(browserUndecidedMsg{status: fresh})
		return m.(Model), cmd
	}
	u.m.input.SetValue("already typing")
	if m, _ := ask(); m.surface != surfaceNone || m.undecided != nil {
		t.Fatal("the question interrupted the user")
	}
	u.m.input.SetValue("")
	u.m, _ = ask()
	u.want("question", u.view(), "Add Obscura to Supremo?", "❯ 1. Yes, download it", "about 70 MB", "2. No, use the normal web reader", "/browser download")
	u.key("down")
	u.send(browserStatusMsg{status: api.Browser{Supported: true, Latest: "v0.3.0", Size: 68_300_000}})
	u.want("question", u.view(), "68 MB", "❯ 2. No")
	m, cmd := u.m.update(tea.KeyPressMsg{Code: tea.KeyEscape})
	u.m = m
	client.after = api.Browser{Supported: true, Choice: "off"}
	u.finish(cmd)
	if client.action != api.BrowserOff || u.m.surface != surfaceNone {
		t.Fatalf("closing it gave %q", client.action)
	}
	u.want("chat", u.chat(), "normal reader", "/browser download adds Obscura")
}

func TestSayingYesDownloadsWithProgress(t *testing.T) {
	client := &browserClient{status: api.Browser{Supported: true, Latest: "v0.3.0", Size: 68_300_000}, after: api.Browser{Choice: "on", Installed: true, Version: "v0.3.0"}}
	u := openBrowserDialog(t, client)
	m, cmd := u.m.update(tea.KeyPressMsg{Code: tea.KeyEnter})
	u.m = m
	u.send(browserProgressMsg{status: api.Browser{Phase: "downloading", Done: 34_000_000, Total: 68_000_000}})
	u.want("progress", u.view(), "Downloading the browser 50%", "34 of 68 MB")
	u.finish(cmd)
	if client.action != api.BrowserInstall || u.m.surface != surfaceNone {
		t.Fatalf("action %q surface %v", client.action, u.m.surface)
	}
	u.want("chat", u.chat(), "opens pages in Obscura v0.3.0")
}

func TestBrowserMenuFitsTheState(t *testing.T) {
	for name, test := range map[string]struct {
		status        api.Browser
		want, without []string
	}{
		"obscura, own":     {api.Browser{Supported: true, Installed: true, Choice: "on", Version: "v0.2.9", Latest: "v0.3.0", Upgrade: true}, []string{"on, with Obscura v0.2.9", "❯ 1. Close", "Upgrade to Obscura v0.3.0", "Stop using Obscura", "Turn web access off"}, []string{"Remove"}},
		"obscura, managed": {api.Browser{Supported: true, Installed: true, Managed: true, Choice: "on", Version: "v0.3.0"}, []string{"Remove Obscura from this computer"}, []string{"Upgrade"}},
		"normal":           {api.Browser{Supported: true, Choice: "off", Latest: "v0.3.0"}, []string{"on, with the normal reader", "Download Obscura v0.3.0", "Turn web access off"}, []string{"Stop using", "Remove"}},
		"off":              {api.Browser{Supported: true, Installed: true, Choice: "on", WebOff: true, Version: "v0.3.0"}, []string{"Web access is off", "Turn web access on", "with Obscura v0.3.0"}, []string{"Turn web access off"}},
		"no build here":    {api.Browser{}, []string{"no version for this system", "Turn web access off"}, []string{"Download"}},
	} {
		u := openBrowserDialog(t, &browserClient{status: test.status})
		u.want(name, u.view(), test.want...)
		u.reject(name, u.view(), test.without...)
	}
}

func TestBrowserWordsAndClicks(t *testing.T) {
	yes := api.Browser{Supported: true, Installed: true, Choice: "on", Version: "v0.3.0"}
	off := yes
	off.WebOff = true
	client := &browserClient{status: yes, after: off}
	u := openBrowserDialog(t, client)
	for y, row := range u.rows() {
		if strings.Contains(row, "Turn web access off") {
			m, cmd := u.m.update(tea.MouseClickMsg{X: 30, Y: y, Button: tea.MouseLeft})
			u.m = m
			u.finish(cmd)
		}
	}
	if client.action != api.WebOff {
		t.Fatalf("the click gave %q", client.action)
	}
	u.want("chat", u.chat(), "Web access is off", "/browser on")

	client.after = yes
	u.m.input.SetValue("/browser on")
	m, cmd := u.m.update(tea.KeyPressMsg{Code: tea.KeyEnter})
	u.m = m
	u.finish(cmd)
	if client.action != api.WebOn {
		t.Fatalf("/browser on gave %q", client.action)
	}
	u.want("chat", u.chat(), "opens pages in Obscura v0.3.0")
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

func TestAgentQuestionsAnswerToAClick(t *testing.T) {
	u := newUITest(t, 100, 40)
	u.startRun()
	data, _ := json.Marshal(api.QuestionRequest{Questions: []api.Question{{ID: "db", Header: "Database", Question: "Which one?",
		Options: []api.QuestionOption{{Label: "Postgres"}, {Label: "SQLite"}}}}})
	u.event(api.EventInteractionRequest, api.InteractionEvent{InteractionID: "i", RunID: "run", Kind: "question", Data: data})
	u.want("question", u.view(), "DATABASE", "❯ 1. Postgres")
	for y, row := range u.rows() {
		if strings.Contains(row, "2. SQLite") {
			m, answer := u.m.update(tea.MouseClickMsg{X: 20, Y: y, Button: tea.MouseLeft})
			u.m = m
			if done, ok := answer().(plan.PlanDecisionCompletedMsg); !ok || done.Answers["db"] != "SQLite" {
				t.Fatalf("the click gave %#v", done)
			}
			return
		}
	}
	t.Fatal("no second option")
}

func TestBrowserStepsReadNaturally(t *testing.T) {
	m := newUITest(t, 100, 30).m
	for _, test := range []struct{ tool, arguments, output, want string }{
		{"browser_open", `{"url":"https://example.com/"}`, "Navigated", "✓ Opened https://example.com/"},
		{"browser_open", `{"url":"https://example.com/"}`, "Not opened: the user chose not to add a browser.", "· not opened"},
		{"web_fetch", `{"url":"https://example.com/"}`, "Web content fetched", "✓ Fetched https://example.com/"},
		{"web_fetch", `{"url":"https://example.com/"}`, "Opened in Obscura: Navigated", "· with Obscura"},
		{"web_fetch", `{"url":"https://example.com/"}`, "fetched. The page gave little text. If", "· little text"},
		{"web_search", `{"query":"India news"}`, "Found", "✓ Searched the web India news"},
		{"browser_read", `{"show":"controls"}`, "Read", "✓ Read the open page"},
		{"browser_act", `{"action":"click","ref":"e1-1","name":"Learn more","site":"example.com"}`, "Clicked", `✓ Clicked "Learn more" on example.com`},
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
