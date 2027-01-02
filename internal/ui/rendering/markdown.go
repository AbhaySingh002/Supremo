package rendering

import (
	"fmt"
	"strings"
	"sync"

	"charm.land/glamour/v2"
	"charm.land/glamour/v2/ansi"
	glamourstyles "charm.land/glamour/v2/styles"
	"charm.land/lipgloss/v2"
	"github.com/doug/termtex"

	"github.com/AbhaySingh002/supremo/internal/ui/components"
	"github.com/AbhaySingh002/supremo/internal/ui/theme"
)

type glamourRendererCache struct {
	mu        sync.RWMutex
	renderers map[string]*glamour.TermRenderer
}

var globalGlamourCache = &glamourRendererCache{
	renderers: make(map[string]*glamour.TermRenderer),
}

// CachedGlamourRenderer returns a reusable glamour TermRenderer for the given
// width and word-wrap configuration, avoiding expensive parser/theme allocations.
func CachedGlamourRenderer(width, wordWrap int) (*glamour.TermRenderer, error) {
	key := fmt.Sprintf("%d:%d", width, wordWrap)
	globalGlamourCache.mu.RLock()
	if r, ok := globalGlamourCache.renderers[key]; ok {
		globalGlamourCache.mu.RUnlock()
		return r, nil
	}
	globalGlamourCache.mu.RUnlock()

	globalGlamourCache.mu.Lock()
	defer globalGlamourCache.mu.Unlock()
	if r, ok := globalGlamourCache.renderers[key]; ok {
		return r, nil
	}

	renderer, err := glamour.NewTermRenderer(
		glamour.WithStyles(supremoMarkdownStyle()),
		glamour.WithWordWrap(wordWrap),
		glamour.WithChromaFormatter("terminal16m"), // Bubble Tea reduces it to what the terminal can show
	)
	if err != nil {
		return nil, err
	}
	globalGlamourCache.renderers[key] = renderer
	return renderer, nil
}

func supremoMarkdownStyle() ansi.StyleConfig {
	style := glamourstyles.DarkStyleConfig

	// tone picks the shade that stays readable on the terminal's background.
	tone := func(light, dark string) string {
		if theme.Light() {
			return light
		}
		return dark
	}
	strongColor := tone("#7A5200", "#F5D77F")
	h1Color := tone("#8A6100", "#E8B84A")
	h2Color := tone("#0B6E9E", "#38BDF8")
	h3Color := tone("#6D5BC0", "#A99BE0")
	h4Color := tone("#2E7D4F", "#70C991")
	h5Color := tone("#A8532B", "#F0A986")
	h6Color := tone("#5B6270", "#94A3B8")
	codeColor := tone("#A34E12", "#E29A61")
	hrColor := tone("#B4BAC4", "#5A6475")
	bulletColor, linkCol, quoteBarColor := h2Color, h2Color, h1Color

	bold := true
	italic := true
	notBold := false
	margin := uint(0)

	style.Document.Margin = &margin
	// Body text keeps the terminal's own foreground colour.
	style.Document.Color, style.Document.BlockPrefix, style.Document.BlockSuffix = nil, "", ""
	style.Paragraph.Color = nil

	style.Strong.Bold = &bold
	style.Strong.Color = &strongColor

	// Headings: clean left-aligned typography without artificial pseudo-borders or pipes
	style.Heading.Bold = &bold
	style.Heading.Color = nil

	style.H1.Color = &h1Color
	style.H1.Bold = &bold
	style.H1.Prefix = ""
	style.H1.Suffix = ""
	style.H1.BackgroundColor = nil

	style.H2.Color = &h2Color
	style.H2.Bold = &bold
	style.H2.Prefix = ""
	style.H2.Suffix = ""
	style.H2.BackgroundColor = nil

	style.H3.Color = &h3Color
	style.H3.Bold = &bold
	style.H3.Prefix = ""
	style.H3.Suffix = ""
	style.H3.BackgroundColor = nil

	style.H4.Color = &h4Color
	style.H4.Bold = &bold
	style.H4.Prefix = ""
	style.H4.Suffix = ""
	style.H4.BackgroundColor = nil

	style.H5.Color = &h5Color
	style.H5.Bold = &bold
	style.H5.Prefix = ""
	style.H5.Suffix = ""
	style.H5.BackgroundColor = nil

	style.H6.Color = &h6Color
	style.H6.Bold = &notBold
	style.H6.Italic = &italic
	style.H6.Prefix = ""
	style.H6.Suffix = ""
	style.H6.BackgroundColor = nil

	// Definition lists
	style.DefinitionTerm.Bold = &bold
	style.DefinitionTerm.Color = &strongColor

	// Inline code: warm orange text with visible surface pill and padding
	style.Code.Color = &codeColor
	style.Code.BackgroundColor = nil
	style.Code.Prefix, style.Code.Suffix = "", ""

	// Code blocks with syntax highlighting
	style.CodeBlock.Margin = &margin
	style.CodeBlock.Theme = codeTheme()
	style.CodeBlock.Chroma = nil // the base style's own colours would win over the theme

	// Horizontal Rule: subtle smooth line
	style.HorizontalRule.Color = &hrColor
	style.HorizontalRule.Format = "\n────────────────────────────────────────\n"

	// Lists
	style.Item.Color = &bulletColor
	style.Item.BlockPrefix = "• "
	style.Enumeration.Color = &h2Color

	// Blockquote: vertical gold bar
	style.BlockQuote.Color = &quoteBarColor
	style.BlockQuote.Italic = &italic
	style.BlockQuote.IndentToken = func() *string { s := "▌ "; return &s }()

	// Links
	style.Link.Color = &linkCol
	style.LinkText.Color = &linkCol
	style.LinkText.Bold = &bold

	// Tables: this colour is the cells' text, not the borders, so it stays the
	// terminal's own.
	style.Table.Color = nil
	quiet := lipgloss.NewStyle().Foreground(lipgloss.Color(hrColor))
	line := func(symbol string) *string { symbol = quiet.Render(symbol); return &symbol }
	style.Table.CenterSeparator, style.Table.ColumnSeparator, style.Table.RowSeparator = line("┼"), line("│"), line("─")

	return style
}

// ClearGlamourCache invalidates cached renderers when theme or profile changes.
func ClearGlamourCache() {
	globalGlamourCache.mu.Lock()
	defer globalGlamourCache.mu.Unlock()
	globalGlamourCache.renderers = make(map[string]*glamour.TermRenderer)
}

// RenderMarkdownContent renders markdown through the termtex -> glamour pipeline.
func RenderMarkdownContent(content string, width, wordWrap int) (string, error) {
	if strings.Contains(content, "$") {
		content = safeExpandMath(content)
	}
	renderer, err := CachedGlamourRenderer(width, wordWrap)
	if err != nil {
		return content, err
	}
	rendered, err := renderer.Render(content)
	if err != nil {
		return content, err
	}
	return components.TrimLines(components.Wrap(rendered, width)), nil
}

func safeExpandMath(content string) (expanded string) {
	defer func() {
		if r := recover(); r != nil {
			expanded = content
		}
	}()
	return termtex.Expand(content, termtex.Style{})
}
