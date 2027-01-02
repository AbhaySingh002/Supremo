package ui

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"charm.land/bubbles/v2/help"
	"charm.land/bubbles/v2/list"
	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/textarea"
	"charm.land/bubbles/v2/textinput"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"

	"github.com/AbhaySingh002/supremo/internal/api"
	"github.com/AbhaySingh002/supremo/internal/commands"
	"github.com/AbhaySingh002/supremo/internal/ui/approval"
	"github.com/AbhaySingh002/supremo/internal/ui/components"
	"github.com/AbhaySingh002/supremo/internal/ui/composer"
	"github.com/AbhaySingh002/supremo/internal/ui/plan"
	"github.com/AbhaySingh002/supremo/internal/ui/rendering"
	"github.com/AbhaySingh002/supremo/internal/ui/selectors"
	"github.com/AbhaySingh002/supremo/internal/ui/theme"
)

type taskKind int

const (
	taskAgent taskKind = iota
	taskCommand
	taskShell
)

type activeTask struct {
	id      int
	ctx     context.Context
	cancel  context.CancelFunc
	kind    taskKind
	runID   string
	started time.Time
	first   int // where its rows start in the conversation
}

// InterruptMsg is sent by the CLI signal bridge so terminal signals use the
// same orderly task-cancellation path as Ctrl+C.
type InterruptMsg struct{ Terminate bool }

type workspaceState struct {
	branch  string
	changed int
	ready   bool
	err     string
}

// surfaceKind names the dialog that currently owns input, if any.
type surfaceKind int

const (
	surfaceNone surfaceKind = iota
	surfaceSessions
	surfaceSideQuestion
	surfaceKrypton
	surfaceProvider
	surfaceModel
	surfaceCredential
	surfacePlanQuestion
	surfaceApproval
	surfaceDiff
	surfaceHelp
	surfaceBrowser
	surfaceFind
	surfaceChanges
)

// Options contains frontend-host behavior that cannot travel over the backend
// API. Clipboard, shell execution, and export remain package-local.
type Options struct {
	Context        context.Context
	Purge          func(context.Context) error
	Version        string
	Debug          bool
	Trusted        bool
	PickSession    bool // open the session picker once connected
	TrustWorkspace func() error
	Temporary      bool // chats are not saved: another Supremo has this folder open
}

const (
	composerPlaceholder = `Ask anything, or try "explain this project"`
	planPlaceholder     = "Describe what you want to plan"
)

// transcriptModel owns the conversation and the pane that shows it.
type transcriptModel struct {
	entries  []transcriptEntry
	settled  int  // leading entries that can no longer change
	dirty    bool // entries changed since the pane was refreshed
	deltas   deltaBuffer
	feed     feedPane
	feedRows int // height of the pane at the last refresh
}

// composerModel owns the prompt editor, its history, and its menus.
type composerModel struct {
	input          textarea.Model
	inputOffset    int
	inputHistory   []string
	historyIndex   int
	historyDraft   string
	historyQuery   string
	queue          []queuedMessage // what the user added during the active run
	steering       bool            // a message is on its way to the run
	planDraft      bool
	palette        selectors.CommandMenu
	paletteOpen    bool
	mentionMenu    list.Model
	mentionOpen    bool
	mentionQuery   string
	mentionCatalog []composer.MentionItem
}

// surfaceState holds the single active dialog.
type surfaceState struct {
	surface            surfaceKind
	selector           *selectors.Selector
	credential         *credentialSetup
	approval           *approval.ApprovalModel
	planQuestion       *plan.PlanQuestionModel
	browser            *browserDialog
	pendingInteraction string
	overlayInput       textinput.Model
	overlayError       string
	side               sidePanel
	changes            changesPanel
	find               findBar
	diffViewport       viewport.Model
	diffSummary        string
	diffText           string
}

// Model is Supremo's root Bubble Tea model.
type Model struct {
	transcriptModel
	composerModel
	surfaceState

	client       api.Client
	registry     *commands.Registry
	ctx          context.Context
	purge        func(context.Context) error
	workspace    string
	subscription api.EventStream
	cursor       int64
	sessionEpoch int
	resync       bool // the next snapshot repairs a gap instead of opening a chat
	refreshing   bool // a session reload is in flight
	refreshAgain bool
	pickSession  bool
	used         bool // the open chat has received a prompt
	providers    []api.Provider
	modelCatalog []api.Provider
	catalogBusy  bool
	catalogNote  string

	session          api.Session
	provider         string
	modelName        string
	providerEndpoint string
	credentialReady  bool
	inputTokens      int
	outputTokens     int
	contextLimit     int

	active       *activeTask
	foreignRun   bool // the active run was started by another client
	cancelling   bool
	activityText string // what the active run is doing right now
	retryAttempt int
	agents       []api.Agent
	todos        []api.TodoItem
	undecided    *api.Browser // the web question still to be asked
	nextTaskID   int

	quitting     bool
	quitWhenIdle bool
	exitArmed    time.Time // first Ctrl+C or Ctrl+D of a quit
	lastTyped    time.Time // last edit of the prompt
	hint         string    // one-line notice, cleared by the next key press

	width, height   int
	spinner         spinner.Model
	spinnerTicking  bool
	brain           brainView
	terminalFocused bool
	keys            KeyMap
	help            help.Model
	styles          rendering.Styles
	workspaceInfo   workspaceState
	version         string
	debug           bool
	trusted         bool
	trustWorkspace  func() error
	temporary       bool
	executable      string // for resuming this chat
}

// New creates the root API-backed frontend model.
func New(client api.Client, workspace, sessionID string, options Options) Model {
	ctx := options.Context
	if ctx == nil {
		ctx = context.Background()
	}
	if strings.TrimSpace(sessionID) == "" {
		sessionID = fmt.Sprintf("ephemeral-%d", time.Now().UnixNano())
	}
	input := textarea.New()
	input.Prompt = ""
	input.Placeholder = composerPlaceholder
	input.ShowLineNumbers = false
	input.SetHeight(1)
	input.SetVirtualCursor(false)
	input.MaxHeight = 0
	keys := newKeyMap()
	input.KeyMap.InsertNewline = keys.Composer.Newline

	registry := commands.NewRegistry()
	var suggestions []selectors.Command
	for _, command := range registry.List() {
		suggestions = append(suggestions, selectors.Command{Name: command.Name, Description: command.Description})
	}
	executable, _ := os.Executable() // empty: the terminal is not told how to resume
	m := Model{
		composerModel: composerModel{
			input:       input,
			palette:     selectors.NewCommandMenu(suggestions),
			mentionMenu: components.NewMenu(nil, 0, 64, 10),
		},
		surfaceState: surfaceState{
			diffViewport: viewport.New(),
			overlayInput: components.NewTextInput("> ", "", 64),
		},
		client:          client,
		registry:        registry,
		ctx:             ctx,
		purge:           options.Purge,
		workspace:       workspace,
		session:         api.Session{ID: sessionID, Name: sessionID, ApprovalMode: "batman", Checklist: true, ProviderRetry: true},
		pickSession:     options.PickSession,
		width:           80,
		height:          24,
		spinner:         spinner.New(),
		brain:           brainView{still: animationsOff(), since: time.Now()},
		keys:            keys,
		help:            help.New(),
		terminalFocused: true,
		version:         options.Version,
		debug:           options.Debug,
		trusted:         options.Trusted,
		trustWorkspace:  options.TrustWorkspace,
		temporary:       options.Temporary,
		executable:      executable,
	}
	m.restyle()
	m.input.Focus()
	m.layout()
	return m
}

// restyle applies the active theme to every component that caches styles.
func (m *Model) restyle() {
	rendering.ClearGlamourCache()
	m.styles = rendering.NewStyles()
	st := m.styles
	input := m.input.Styles()
	input.Focused.Base, input.Focused.CursorLine = st.Text, st.Text
	input.Focused.Text, input.Blurred.Text = st.Text, st.Text
	input.Focused.Placeholder, input.Blurred.Placeholder = st.Muted, st.Muted
	input.Cursor.Blink, input.Cursor.Color = true, nil
	m.input.SetStyles(input)
	components.StyleTextInput(&m.overlayInput)
	components.StyleTextInput(&m.side.input)
	m.renderSideAnswer()
	m.redrawChanges()
	components.StyleTextInput(&m.find.input)
	m.spinner.Spinner = pulse(st.Ascii, m.brain.still)
	m.help.Styles.ShortKey, m.help.Styles.FullKey = st.Text, st.Text
	m.help.Styles.ShortDesc, m.help.Styles.FullDesc = st.Muted, st.Muted
	m.help.Styles.ShortSeparator, m.help.Styles.FullSeparator = st.Muted, st.Muted
	m.help.ShortSeparator = " · "
	m.resetFeed()
	m.dirty = true
}

func (m Model) Init() tea.Cmd {
	return tea.Batch(
		m.input.Focus(),
		tea.RequestBackgroundColor,
		initializeClientCmd(m.ctx, m.client, m.session.ID, m.sessionEpoch),
		checkBrowserChoiceCmd(m.ctx, m.client),
	)
}

// Session returns the chat that was open last, and whether it was ever used.
func (m Model) Session() (session api.Session, used bool) { return m.session, m.used }

// beginTask makes a task the active one. endTask must follow: it releases the
// task's context, which would otherwise stay registered for the whole session.
func (m *Model) beginTask(kind taskKind, runID string) *activeTask {
	m.endTask()
	m.nextTaskID++
	ctx, cancel := context.WithCancel(m.ctx)
	m.active = &activeTask{id: m.nextTaskID, ctx: ctx, cancel: cancel, kind: kind, runID: runID, started: time.Now(), first: len(m.entries)}
	m.paletteOpen = false
	return m.active
}

func (m *Model) endTask() {
	if m.active != nil {
		m.active.cancel()
		m.dirty = true // the last step can be folded now
	}
	m.active, m.foreignRun, m.cancelling = nil, false, false
	m.activityText, m.retryAttempt = "", 0
}

func (m *Model) startSpinner() tea.Cmd {
	if m.spinnerTicking {
		return nil
	}
	m.spinnerTicking = true
	return m.spinner.Tick
}

// pulse is the text-sized working icon. Its ticks are the one clock behind
// every animation.
func pulse(ascii, still bool) spinner.Spinner {
	frames := []string{"·", "•", "●", "•"}
	switch {
	case still && ascii:
		return spinner.Spinner{Frames: []string{"*"}, FPS: time.Second}
	case still:
		return spinner.Spinner{Frames: []string{"●"}, FPS: time.Second}
	case ascii:
		return spinner.Line
	}
	const ticksPerFrame = 3
	slow := make([]string, 0, len(frames)*ticksPerFrame)
	for _, frame := range frames {
		for range ticksPerFrame {
			slow = append(slow, frame)
		}
	}
	return spinner.Spinner{Frames: slow, FPS: time.Second / 15}
}

// busy reports whether anything on screen is animated.
func (m Model) busy() bool {
	return m.brainMoving() || m.browser != nil && m.browser.action != "" || m.active != nil || m.side.loading || m.catalogBusy || m.credential != nil && m.credential.loading
}

// openSurface gives a dialog the input focus.
func (m *Model) openSurface(kind surfaceKind) {
	m.surface = kind
	m.paletteOpen = false
	m.overlayError = ""
	m.closeMentionMenu()
	m.input.Blur()
	m.layout()
}

// closeSurface dismisses the active dialog and returns to the composer.
func (m *Model) closeSurface() tea.Cmd {
	if m.credential != nil {
		m.credential.clear()
	}
	m.surface, m.selector, m.credential, m.approval, m.planQuestion, m.browser = surfaceNone, nil, nil, nil, nil, nil
	m.catalogBusy, m.overlayError = false, ""
	m.overlayInput.Reset()
	m.overlayInput.Blur()
	m.diffViewport.SetContent("")
	m.diffText = ""
	m.layout()
	return m.input.Focus()
}

// layout sizes every component for the current terminal.
func (m *Model) layout() {
	m.width, m.height = max(1, m.width), max(1, m.height)
	m.input.SetWidth(max(1, m.composerWidth()-m.composerPromptWidth()))
	m.input.SetHeight(min(m.maxComposerRows(), composerRows(m.input)))
	m.realignComposer()
	menuRows := max(1, min(10, m.height/3))
	m.palette.SetSize(m.textWidth(), min(menuRows, max(1, len(m.palette.Items()))))
	m.mentionMenu.SetSize(m.textWidth(), menuRows)
	m.overlayInput.SetWidth(max(8, m.cardWidth()-6))
	m.help.SetWidth(m.textWidth())
	m.diffViewport.SetWidth(m.textWidth())
	m.diffViewport.SetHeight(max(1, m.height-len(m.topRows())-3))
	m.renderSideAnswer()
	if m.selector != nil {
		m.selector.SetSize(m.cardWidth()-m.styles.Overlay.GetHorizontalFrameSize(), m.cardHeight()-m.styles.Overlay.GetVerticalFrameSize())
	}
}

// cardWidth and cardHeight bound dialogs to a readable size.
func (m Model) cardWidth() int  { return max(12, min(92, m.textWidth())) }
func (m Model) cardHeight() int { return max(3, min(24, m.height-len(m.topRows())-max(2, m.height/6))) }

func (m Model) maxComposerRows() int { return min(10, max(1, m.height/4)) }

// keyIs matches a key by its name. Terminals disagree on whether they report
// text or only a code, so named keys are compared both ways.
func keyIs(msg tea.KeyPressMsg, names ...string) bool {
	codes := map[string]rune{"esc": tea.KeyEsc, "enter": tea.KeyEnter, "up": tea.KeyUp, "down": tea.KeyDown, "tab": tea.KeyTab}
	for _, name := range names {
		if msg.String() == name || msg.Mod == 0 && codes[name] != 0 && msg.Code == codes[name] {
			return true
		}
	}
	return false
}

func applyTheme(msg tea.BackgroundColorMsg) bool { return theme.SetLight(!msg.IsDark()) }
