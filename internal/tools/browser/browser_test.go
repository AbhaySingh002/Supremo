package browser

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/AbhaySingh002/supremo/internal/browser"
	"github.com/AbhaySingh002/supremo/internal/interaction/questions"
	"github.com/AbhaySingh002/supremo/internal/tools"
)

// person answers the setup question and remembers being asked.
type person struct {
	answer string
	asked  []questions.Question
}

func (p *person) Ask(_ context.Context, request questions.Request) (questions.AnswerSet, error) {
	p.asked = append(p.asked, request.Questions...)
	return questions.AnswerSet{Answers: []questions.Answer{{ID: request.Questions[0].ID, Selected: []string{p.answer}}}}, nil
}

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

func TestTheUserIsAskedOnceAndTheAnswerSticks(t *testing.T) {
	page := map[string]any{"url": "https://example.com/"}
	for _, test := range []struct {
		answer       string
		opens, later bool // the page opens; the tool is still offered afterwards
		asks         int  // questions after opening twice
	}{{yesUse, true, true, 1}, {no, false, false, 1}, {"maybe tomorrow", false, true, 2}} {
		t.Run(test.answer, func(t *testing.T) {
			user := &person{answer: test.answer}
			open := &Open{Browser: installed(t), Questions: questions.NewService(user)}
			for range 2 {
				// Declining is an answer, so it is not reported as an error.
				if result := run(t, open, "chat", page); (result.Success && !strings.HasPrefix(result.Message, "Not opened")) != test.opens {
					t.Fatalf("result = %+v", result)
				}
			}
			if len(user.asked) != test.asks || open.Browser.Offered() != test.later {
				t.Fatalf("asked %d times, offered=%t", len(user.asked), open.Browser.Offered())
			}
			if options := user.asked[0].Options; options[0].Label != yesUse || options[len(options)-1].Label != no {
				t.Fatalf("options = %+v", options)
			}
		})
	}
}

func TestNobodyToAskMeansNoBrowser(t *testing.T) {
	manager := installed(t)
	for name, open := range map[string]*Open{"no questions": {Browser: manager}, "no provider": {Browser: manager, Questions: questions.NewService(nil)}} {
		if result := run(t, open, "chat", map[string]any{"url": "https://example.com/"}); result.Success || manager.Ready() {
			t.Fatalf("%s: %+v", name, result)
		}
	}
}

func TestPagesAreReadAndUsed(t *testing.T) {
	manager := installed(t)
	if err := manager.UseInstalled(); err != nil {
		t.Fatal(err)
	}
	open, read, act := &Open{Browser: manager}, &Read{Browser: manager}, &Act{Browser: manager}
	if result := run(t, read, "chat", nil); result.Success || !strings.Contains(result.Message, "browser_open") {
		t.Fatalf("reading nothing: %+v", result)
	}
	for _, url := range []string{"http://127.0.0.1:8080/", "http://10.0.0.1/", "file:///etc/passwd", "example.com", "https://user:pass@example.com/"} {
		if result := run(t, open, "chat", map[string]any{"url": url}); result.Success {
			t.Errorf("%s was opened", url)
		}
	}
	if result := run(t, open, "chat", map[string]any{"url": "https://example.com/", "max_chars": 999999}); !result.Success || !strings.Contains(result.Message, "untrusted") || !strings.Contains(result.Data["content"].(string), "max_chars:40000") {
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
