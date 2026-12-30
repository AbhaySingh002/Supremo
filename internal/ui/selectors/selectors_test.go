package selectors_test

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/AbhaySingh002/supremo/internal/ui/selectors"
)

func TestCommandMenuFiltersAndNavigatesIndependently(t *testing.T) {
	menu := selectors.NewCommandMenu([]selectors.Command{
		{Name: "/plan", Description: "Draft a plan"},
		{Name: "/provider", Description: "Choose a provider"},
		{Name: "/help", Description: "Show help"},
	})

	menu.SetQuery("/pla")
	if len(menu.Items()) != 1 {
		t.Fatalf("expected 1 match for /pla, got %d", len(menu.Items()))
	}
	selected, ok := menu.Selected()
	if !ok || selected.Name != "/plan" {
		t.Fatalf("expected /plan selected, got %+v", selected)
	}

	menu.SetQuery("/")
	menu, _ = menu.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	selected, ok = menu.Selected()
	if !ok || selected.Name != "/provider" {
		t.Fatalf("expected /provider selected after down arrow, got %+v", selected)
	}

	menu.SetQuery("/")
	selected, ok = menu.Selected()
	if !ok || selected.Name != "/plan" {
		t.Fatalf("expected query reset to select first match, got %+v", selected)
	}

	menu.SetSize(40, 6)
	if view := menu.View(); !strings.Contains(view, "/plan") {
		t.Fatalf("expected resized view to contain /plan, got:\n%s", view)
	}
}

func TestProviderSelectorWorksAsAnEmbeddedModel(t *testing.T) {
	selector := selectors.NewProviderSelector([]selectors.Option{
		{ID: "gemini", Name: "Google Gemini", Description: "Gemini models", Active: true},
		{ID: "openai", Name: "OpenAI", Description: "GPT models"},
	})

	selector, _ = selector.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	selected, ok := selector.Selected()
	if !ok || selected.ID != "openai" {
		t.Fatalf("expected OpenAI selected after down arrow, got %+v", selected)
	}

	selector, cmd := selector.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("expected selection command")
	}
	msg := cmd()
	selectedMsg, ok := msg.(selectors.SelectedMsg)
	if !ok || selectedMsg.Option.ID != "openai" {
		t.Fatalf("expected ProviderSelectedMsg for openai, got %#v", msg)
	}

	selector.SetSize(16, 4)
	view := selector.View()
	for _, line := range strings.Split(view, "\n") {
		if width := lipgloss.Width(line); width > 16 {
			t.Fatalf("compact line width %d exceeds target width 16 in line %q", width, line)
		}
	}
}

func TestProviderSelectorClearsFilterBeforeDismissing(t *testing.T) {
	selector := selectors.NewProviderSelector([]selectors.Option{{ID: "mistral", Name: "Mistral", Description: "Mistral Conversations"}})
	selector, _ = selector.Update(tea.KeyPressMsg{Code: '/', Text: "/"})
	selector, _ = selector.Update(tea.KeyPressMsg{Code: 'x', Text: "x"})
	selector, cmd := selector.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	if cmd != nil {
		t.Fatal("expected escape while filtered to clear filter rather than emitting dismissed message")
	}
}

func TestModelSelectorUsesTheSameRadioListInteraction(t *testing.T) {
	models := []selectors.Option{
		{ID: "gpt-4.1", Name: "GPT-4.1", Description: "Flagship model", Active: true},
		{ID: "gpt-4.1-mini", Name: "GPT-4.1 Mini", Description: "Fast model"},
	}
	selector := selectors.NewModelSelector(models)
	selector, _ = selector.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	selected, ok := selector.Selected()
	if !ok || selected.ID != "gpt-4.1-mini" {
		t.Fatalf("expected mini model selected, got %+v", selected)
	}

	selector, cmd := selector.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("expected selection command")
	}
	msg := cmd()
	selectedMsg, ok := msg.(selectors.SelectedMsg)
	if !ok || selectedMsg.Option.ID != "gpt-4.1-mini" {
		t.Fatalf("expected ModelSelectedMsg, got %#v", msg)
	}

	selector, cmd = selector.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	if cmd == nil {
		t.Fatal("expected dismissal command on unfiltered escape")
	}
	msg = cmd()
	if _, ok := msg.(selectors.DismissedMsg); !ok {
		t.Fatalf("expected DismissedMsg, got %#v", msg)
	}
}

func runFast(cmd tea.Cmd) tea.Msg {
	if cmd == nil {
		return nil
	}
	ch := make(chan tea.Msg, 1)
	go func() {
		ch <- cmd()
	}()
	select {
	case msg := <-ch:
		return msg
	case <-time.After(20 * time.Millisecond):
		return nil
	}
}

func updateSelector(s selectors.Selector, msg tea.Msg) (selectors.Selector, tea.Cmd) {
	updated, cmd := s.Update(msg)
	s = updated
	if cmd != nil {
		res := runFast(cmd)
		if batch, ok := res.(tea.BatchMsg); ok {
			for _, c := range batch {
				if c != nil {
					subMsg := runFast(c)
					if subMsg != nil {
						subUpdated, _ := s.Update(subMsg)
						s = subUpdated
					}
				}
			}
		} else if res != nil {
			subUpdated, _ := s.Update(res)
			s = subUpdated
		}
	}
	return s, cmd
}

func TestModelSelectorFilterNavigationAndSelection(t *testing.T) {
	models := []selectors.Option{
		{ID: "gpt-4.1", Name: "GPT-4.1", Description: "Flagship model"},
		{ID: "claude-3-7-sonnet", Name: "Claude 3.7 Sonnet", Description: "Anthropic model"},
		{ID: "claude-3-5-haiku", Name: "Claude 3.5 Haiku", Description: "Fast Anthropic model"},
	}
	selector := selectors.NewModelSelector(models)

	// Start filtering with '/' and type 'claude'
	selector, _ = updateSelector(selector, tea.KeyPressMsg{Code: '/', Text: "/"})
	for _, char := range "claude" {
		selector, _ = updateSelector(selector, tea.KeyPressMsg{Code: rune(char), Text: string(char)})
	}

	// Verify first filtered item is highlighted
	selected, ok := selector.Selected()
	if !ok || selected.ID != "claude-3-7-sonnet" {
		t.Fatalf("expected claude-3-7-sonnet selected first, got %+v", selected)
	}

	// Down arrow navigates to next item
	selector, _ = updateSelector(selector, tea.KeyPressMsg{Code: tea.KeyDown})
	selected, ok = selector.Selected()
	if !ok || selected.ID != "claude-3-5-haiku" {
		t.Fatalf("expected claude-3-5-haiku selected after down arrow, got %+v", selected)
	}

	// Hit Enter to select while filtering
	_, cmd := selector.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("expected Enter while filtering to emit selection command")
	}
	msg := cmd()
	selectedMsg, ok := msg.(selectors.SelectedMsg)
	if !ok || selectedMsg.Option.ID != "claude-3-5-haiku" {
		t.Fatalf("expected claude-3-5-haiku selected, got %#v", msg)
	}
}

func TestModelSelectorGroupedProviderView(t *testing.T) {
	models := []selectors.Option{
		{ID: "gpt-4o", GroupID: "openai", Group: "OpenAI", Name: "GPT-4o", Description: "128k", Active: true},
		{ID: "o3-mini", GroupID: "openai", Group: "OpenAI", Name: "o3-mini", Description: "200k"},
		{ID: "nemotron-3.5", GroupID: "opencode-zen", Group: "OpenCode Zen", Name: "Nemotron 3.5 Lightning Free", Description: "Free"},
	}
	selector := selectors.NewModelSelector(models)
	selector.SetSize(80, 24)

	view := selector.View()
	if !strings.Contains(view, "Search") {
		t.Fatalf("expected search prompt 'Search', got:\n%s", view)
	}
	if !strings.Contains(view, "esc") {
		t.Fatalf("expected 'esc' key hint, got:\n%s", view)
	}
	if !strings.Contains(view, "OpenAI") {
		t.Fatalf("expected provider section header 'OpenAI', got:\n%s", view)
	}
	if !strings.Contains(view, "OpenCode Zen") {
		t.Fatalf("expected provider section header 'OpenCode Zen', got:\n%s", view)
	}
	if !strings.Contains(view, "Nemotron 3.5 Lightning Free") {
		t.Fatalf("expected model name 'Nemotron 3.5 Lightning Free', got:\n%s", view)
	}
	if !strings.Contains(view, "128k") {
		t.Fatalf("expected context length tag '128k', got:\n%s", view)
	}
}

func TestProviderSelectorCustomEditKey(t *testing.T) {
	selector := selectors.NewProviderSelector([]selectors.Option{
		{ID: "gemini", Name: "Google Gemini", Description: "Gemini models"},
		{ID: "openai-compatible:local", Name: "local (Custom)", Description: "configured", Editable: true, Deletable: true},
	})
	selector.SetSize(80, 24)

	// Navigate to custom provider
	selector, _ = selector.Update(tea.KeyPressMsg{Code: tea.KeyDown})

	view := selector.View()
	if !strings.Contains(view, "e edit") || !strings.Contains(view, "d delete") {
		t.Fatalf("expected custom provider footer to show edit and delete shortcuts, got:\n%s", view)
	}

	// Press 'e' to edit
	selector, cmd := selector.Update(tea.KeyPressMsg{Text: "e", Code: 'e'})
	if cmd == nil {
		t.Fatal("expected command from pressing 'e'")
	}
	msg := cmd()
	editMsg, ok := msg.(selectors.EditMsg)
	if !ok || editMsg.ID != "openai-compatible:local" {
		t.Fatalf("expected ProviderEditMsg for local, got: %#v", msg)
	}
}

func TestProviderSelectorCustomDeleteConfirmation(t *testing.T) {
	selector := selectors.NewProviderSelector([]selectors.Option{
		{ID: "gemini", Name: "Google Gemini", Description: "Gemini models", Active: true},
		{ID: "openai-compatible:local", Name: "local (Custom)", Description: "configured", Editable: true, Deletable: true},
	})
	selector.SetSize(80, 24)

	// Move to custom provider
	selector, _ = selector.Update(tea.KeyPressMsg{Code: tea.KeyDown})

	// Press 'd' to initiate deletion
	selector, cmd := selector.Update(tea.KeyPressMsg{Text: "d", Code: 'd'})
	if cmd != nil {
		t.Fatal("expected no immediate command on 'd', should prompt first")
	}

	view := selector.View()
	if !strings.Contains(view, "Are you sure you want to delete") || !strings.Contains(view, "y/n") {
		t.Fatalf("expected confirmation prompt in view, got:\n%s", view)
	}

	// Press 'y' to confirm
	selector, cmd = selector.Update(tea.KeyPressMsg{Text: "y", Code: 'y'})
	if cmd == nil {
		t.Fatal("expected command after confirming with 'y'")
	}
	msg := cmd()
	delMsg, ok := msg.(selectors.DeleteMsg)
	if !ok || delMsg.Option.ID != "openai-compatible:local" {
		t.Fatalf("expected ProviderDeleteMsg for local, got: %#v", msg)
	}
}

func TestProviderSelectorActiveCustomDeleteBlocked(t *testing.T) {
	selector := selectors.NewProviderSelector([]selectors.Option{
		{ID: "openai-compatible:active", Name: "active (Custom)", Description: "configured", Active: true, Editable: true, Deletable: true},
		{ID: "gemini", Name: "Google Gemini", Description: "Gemini models"},
	})
	selector.SetSize(80, 24)

	// Press 'd' on active custom provider
	selector, cmd := selector.Update(tea.KeyPressMsg{Text: "d", Code: 'd'})
	if cmd != nil {
		t.Fatal("expected no command when trying to delete active provider")
	}

	view := selector.View()
	if !strings.Contains(view, "Cannot delete the active provider") {
		t.Fatalf("expected warning message about active provider, got:\n%s", view)
	}
}
