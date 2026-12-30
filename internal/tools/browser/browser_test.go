package browser

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AbhaySingh002/supremo/internal/browser"
	"github.com/AbhaySingh002/supremo/internal/tools"
	"github.com/AbhaySingh002/supremo/internal/tools/web"
)

// installed is a manager that finds a stand-in browser on the computer. The
// stand-in answers every call with the arguments it got.
func installed(t *testing.T) *browser.Manager {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in browser is a shell script")
	}
	path := filepath.Join(t.TempDir(), "obscura")
	script := `#!/bin/sh
if [ "$1" = --version ]; then echo obscura 0.3.0; exit; fi
while read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p'); [ -n "$id" ] || continue
  said=$(printf '%s' "$line" | sed 's/.*"params"://; s/[\\"]//g')
  case "$line" in *browser_snapshot*) said='URL: https://example.com/\nref=e1-2 button \"Buy now\" role=button\nref=e9-9 a \"Broken\" role=link';; esac
  case "$line" in *e9-9*) bad=true;; *) bad=false;; esac
  printf '%s\n' '{"jsonrpc":"2.0","id":'$id',"result":{"isError":'$bad',"content":[{"type":"text","text":"'"$said"'"}]}}'
done
`
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	manager := browser.New(t.TempDir())
	manager.Find = func() (string, error) { return path, nil }
	manager.CallTimeout = 10 * time.Second
	t.Cleanup(manager.CloseAll)
	return manager
}

func run(t *testing.T, tool tools.Tool, chat string, input map[string]any) *tools.ToolResult {
	t.Helper()
	raw, _ := json.Marshal(input)
	result, err := tool.Execute(tools.WithProgressScope(context.Background(), tools.ProgressScope{SessionID: chat}), json.RawMessage(raw))
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func TestPagesAreReadAndUsed(t *testing.T) {
	manager := installed(t)
	if err := manager.UseInstalled(); err != nil {
		t.Fatal(err)
	}
	open, read, act := &Fetch{Browser: manager, Static: (&web.WebFetch{}).Fetch}, &Read{Browser: manager}, &Act{Browser: manager}
	if result := run(t, read, "chat", nil); result.Success || !strings.Contains(result.Message, "web_fetch") {
		t.Fatalf("reading nothing: %+v", result)
	}
	for _, url := range []string{"http://127.0.0.1:8080/", "http://10.0.0.1/", "file:///etc/passwd", "example.com", "https://user:pass@example.com/"} {
		if result := run(t, open, "chat", map[string]any{"url": url}); result.Success {
			t.Errorf("%s was opened", url)
		}
	}
	if result := run(t, open, "chat", map[string]any{"url": "https://example.com/"}); !result.Success || !strings.Contains(result.Message, "untrusted") || !strings.Contains(result.Data["content"].(string), "max_chars:400000") {
		t.Fatalf("open: %+v", result)
	}
	for _, test := range []struct {
		input map[string]any
		want  string // in the message, or empty for a refusal
	}{
		{map[string]any{"action": "click", "ref": "e1-2", "name": "buy now"}, "browser_click"},
		{map[string]any{"action": "fill", "ref": "e1-2", "name": "Buy now", "value": "hi"}, "browser_fill"},
		{map[string]any{"action": "press", "value": "Enter"}, "browser_press_key"},
		{map[string]any{"action": "scroll", "value": "down"}, "browser_scroll"},
		{map[string]any{"action": "back"}, "browser_back"},
		{map[string]any{"action": "click"}, ""},
		{map[string]any{"action": "evaluate", "value": "1"}, ""},
		{map[string]any{"action": "click", "ref": "e9-9", "name": "Broken"}, ""},
		{map[string]any{"action": "click", "ref": "e1-2", "name": "Cancel"}, ""},
		{map[string]any{"action": "click", "ref": "e1-2"}, ""},
		{map[string]any{"action": "click", "ref": "e1-7", "name": "Gone"}, ""},
		{map[string]any{"action": "back", "site": "bank.example"}, ""},
	} {
		if test.input["site"] == nil {
			test.input["site"] = "example.com"
		}
		if result := run(t, act, "chat", test.input); result.Success != (test.want != "") || !strings.Contains(result.Message, test.want) {
			t.Errorf("%v: %+v", test.input, result)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := read.Execute(ctx, json.RawMessage(`{}`)); !errors.Is(err, context.Canceled) {
		t.Fatalf("a stopped run gave %v", err)
	}
}

func TestTheApprovedElementIsFoundAgain(t *testing.T) {
	const page = `URL: https://shop.example/cart
Title: Cart

ref=e7-1 a "Help" role=link
ref=e7-2 button "Remove" role=button
ref=e7-3 button "Remove" role=button
ref=e7-4 input "" role=textbox name="coupon"
Buy now ref=e7-9 button "Pay" role=button
URL: https://elsewhere.example/`
	for _, test := range []struct{ site, ref, name, want string }{
		{"shop.example", "e2-3", "Remove", "e7-3"}, // same place, numbered afresh
		{"shop.example", "e2-8", "help", "e7-1"},   // moved, but the only one
		{"shop.example", "e2-4", "coupon", "e7-4"}, // no label, known by its field name
		{"shop.example", "e2-8", "Remove", ""},     // moved, and there are two
		{"shop.example", "e2-1", "Remove", ""},     // not what the user was shown
		{"shop.example", "e2-9", "Pay", ""},        // page text posing as an element
		{"shop.example", "e2-1", "", ""},
		{"elsewhere.example", "e2-1", "Help", ""},
	} {
		if got, problem := locate(page, test.site, test.ref, test.name); got != test.want || (problem == "") != (test.want != "") {
			t.Errorf("%+v: ref %q, problem %q", test, got, problem)
		}
	}
	if _, problem := locate(page, "SHOP.example", "", ""); problem != "" {
		t.Errorf("an action without an element: %s", problem)
	}
}

func TestPagesAreReadTheWayTheUserChose(t *testing.T) {
	article := tools.BuildToolResult(true, "fetched", map[string]any{"content": "a whole article"})
	thin := tools.BuildToolResult(true, "fetched", map[string]any{"content": "Loading"})
	use, decline := (*browser.Manager).UseInstalled, (*browser.Manager).Decline
	webOff := func(m *browser.Manager) error { return m.SetWeb(false) }
	lose := func(m *browser.Manager) error {
		m.Find = func() (string, error) { return "", os.ErrNotExist }
		return nil
	}
	breakIt := func(m *browser.Manager) error {
		return os.WriteFile(m.Status().Path, []byte("#!/bin/sh\nexit 1\n"), 0o755)
	}
	for name, test := range map[string]struct {
		setup   []func(*browser.Manager) error
		static  *tools.ToolResult
		thin    bool
		ok      bool
		message string // in the result's message
		content string
	}{
		"yes":                   {[]func(*browser.Manager) error{use}, article, false, true, "Opened in Obscura", "browser_markdown"},
		"no":                    {[]func(*browser.Manager) error{decline}, article, false, true, "fetched", "a whole article"},
		"not asked yet":         {nil, article, false, true, "fetched", "a whole article"},
		"no, little text":       {[]func(*browser.Manager) error{decline}, thin, true, true, "do not fill the gaps", "Loading"},
		"yes, but it is gone":   {[]func(*browser.Manager) error{use, lose}, article, false, true, "Obscura could not be used", "a whole article"},
		"yes, but it is broken": {[]func(*browser.Manager) error{use, breakIt}, article, false, true, "Obscura could not be used", "a whole article"},
		"yes, then web off":     {[]func(*browser.Manager) error{use, webOff}, article, false, false, "turned web access off", ""},
		"no, then web off":      {[]func(*browser.Manager) error{decline, webOff}, article, false, false, "turned web access off", ""},
		"yes, web off and on":   {[]func(*browser.Manager) error{use, webOff, func(m *browser.Manager) error { return m.SetWeb(true) }}, article, false, true, "Opened in Obscura", "browser_markdown"},
		"no, web off and on":    {[]func(*browser.Manager) error{decline, webOff, func(m *browser.Manager) error { return m.SetWeb(true) }}, article, false, true, "fetched", "a whole article"},
	} {
		t.Run(name, func(t *testing.T) {
			manager := installed(t)
			for _, step := range test.setup {
				if err := step(manager); err != nil {
					t.Fatal(err)
				}
			}
			fetch := &Fetch{Browser: manager, Static: func(context.Context, any) (*tools.ToolResult, bool, error) {
				copied := *test.static
				return &copied, test.thin, nil
			}}
			var group sync.WaitGroup
			for range 3 { // side by side, as the agent does
				group.Go(func() {
					result, err := fetch.Execute(tools.WithProgressScope(context.Background(), tools.ProgressScope{SessionID: "chat"}), json.RawMessage(`{"url":"https://example.com/"}`))
					if err != nil {
						t.Error(err)
						return
					}
					content, _ := result.Data["content"].(string)
					if result.Success != test.ok || !strings.Contains(result.Message, test.message) || !strings.Contains(content, test.content) {
						t.Errorf("result = %+v", result)
					}
				})
			}
			group.Wait()
		})
	}
}

func TestSearchStopsWhenTheWebIsOff(t *testing.T) {
	manager := installed(t)
	if err := manager.SetWeb(false); err != nil {
		t.Fatal(err)
	}
	if result := run(t, &Search{Browser: manager}, "chat", map[string]any{"query": "news"}); result.Success || !strings.Contains(result.Message, "/browser on") {
		t.Fatalf("result = %+v", result)
	}
}
