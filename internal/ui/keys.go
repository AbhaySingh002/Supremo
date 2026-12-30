package ui

import "charm.land/bubbles/v2/key"

// KeyMap groups the bindings of the root model. Dialogs own their own keys.
type KeyMap struct {
	Composer   ComposerKeyMap
	Transcript ViewerKeyMap
	Viewer     ViewerKeyMap
}

// ComposerKeyMap defines keybindings for the prompt editor.
type ComposerKeyMap struct {
	Submit     key.Binding
	Newline    key.Binding
	Complete   key.Binding
	Transcript key.Binding
	Plans      key.Binding
	ToggleMode key.Binding
	Redraw     key.Binding
	History    key.Binding
	Suspend    key.Binding
	Help       key.Binding
}

// ViewerKeyMap defines keybindings for the full-screen readers.
type ViewerKeyMap struct {
	Up     key.Binding
	Down   key.Binding
	PgUp   key.Binding
	PgDown key.Binding
	Top    key.Binding
	Bottom key.Binding
	Close  key.Binding
}

// ShortHelp lists the bindings shown in a reader's footer.
func (k ViewerKeyMap) ShortHelp() []key.Binding {
	return []key.Binding{k.Up, k.Down, k.PgUp, k.PgDown, k.Close}
}

func newKeyMap() KeyMap {
	viewer := ViewerKeyMap{
		Up:     key.NewBinding(key.WithKeys("up", "k"), key.WithHelp("↑", "up")),
		Down:   key.NewBinding(key.WithKeys("down", "j"), key.WithHelp("↓", "down")),
		PgUp:   key.NewBinding(key.WithKeys("pgup", "ctrl+u", "b"), key.WithHelp("pgup", "page up")),
		PgDown: key.NewBinding(key.WithKeys("pgdown", "ctrl+d", "space", "f"), key.WithHelp("pgdn", "page down")),
		Top:    key.NewBinding(key.WithKeys("home", "g"), key.WithHelp("home", "top")),
		Bottom: key.NewBinding(key.WithKeys("end", "G"), key.WithHelp("end", "bottom")),
		Close:  key.NewBinding(key.WithKeys("esc", "q", "ctrl+c"), key.WithHelp("esc", "close")),
	}
	transcript := viewer
	transcript.Close = key.NewBinding(key.WithKeys("ctrl+o", "esc", "q", "ctrl+c"), key.WithHelp("ctrl+o", "back"))
	return KeyMap{
		Composer: ComposerKeyMap{
			Submit: key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "send")),
			// Terminals name the modified Enter keys differently.
			Newline: key.NewBinding(key.WithKeys("shift+enter", "alt+enter", "ctrl+enter", "super+enter", "meta+enter", "ctrl+j"), key.WithHelp("ctrl+j", "new line")),

			Complete:   key.NewBinding(key.WithKeys("tab"), key.WithHelp("tab", "complete")),
			Transcript: key.NewBinding(key.WithKeys("ctrl+o"), key.WithHelp("ctrl+o", "transcript")),
			Plans:      key.NewBinding(key.WithKeys("ctrl+p"), key.WithHelp("ctrl+p", "plan mode")),
			ToggleMode: key.NewBinding(key.WithKeys("shift+tab"), key.WithHelp("shift+tab", "approval mode")),
			Redraw:     key.NewBinding(key.WithKeys("ctrl+l"), key.WithHelp("ctrl+l", "redraw")),
			History:    key.NewBinding(key.WithKeys("ctrl+r"), key.WithHelp("ctrl+r", "history")),
			Suspend:    key.NewBinding(key.WithKeys("ctrl+z"), key.WithHelp("ctrl+z", "suspend")),
			Help:       key.NewBinding(key.WithKeys("f1"), key.WithHelp("F1", "help")),
		},
		Transcript: transcript,
		Viewer:     viewer,
	}
}
