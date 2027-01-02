package rendering_test

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/AbhaySingh002/supremo/internal/ui/rendering"
	"github.com/AbhaySingh002/supremo/internal/ui/theme"
)

func TestGlamourRendererCacheReuse(t *testing.T) {
	rendering.ClearGlamourCache()

	r1, err := rendering.CachedGlamourRenderer(80, 76)
	if err != nil {
		t.Fatalf("failed to create glamour renderer: %v", err)
	}

	r2, err := rendering.CachedGlamourRenderer(80, 76)
	if err != nil {
		t.Fatalf("failed to retrieve glamour renderer: %v", err)
	}

	// Pointers should be identical (cached instance)
	if r1 != r2 {
		t.Fatal("expected CachedGlamourRenderer to return the same instance for identical dimensions")
	}

	// Different width creates new entry
	r3, err := rendering.CachedGlamourRenderer(100, 96)
	if err != nil {
		t.Fatalf("failed to create second glamour renderer: %v", err)
	}
	if r1 == r3 {
		t.Fatal("expected different renderer instance for different width")
	}
}

func TestRenderMarkdownContentWithTermtexMath(t *testing.T) {
	input := "The time complexity is $O(n \\log n)$ and $N \\le 500$."
	rendered, err := rendering.RenderMarkdownContent(input, 80, 80)
	if err != nil {
		t.Fatalf("RenderMarkdownContent failed: %v", err)
	}
	plain := ansi.Strip(rendered)
	// termtex should expand LaTeX math and glamour formats it
	if !strings.Contains(plain, "O(n") || !strings.Contains(plain, "500") {
		t.Fatalf("expected rendered math output, got:\n%s", plain)
	}
	// Raw delimiters $...$ should have been processed by termtex
	if strings.Contains(plain, "$O(n \\log n)$") {
		t.Fatalf("expected $...$ to be rendered by termtex, got raw text:\n%s", plain)
	}
}
func TestRenderMarkdownMalformedMath(t *testing.T) {
	// Incomplete streaming math or broken LaTeX delimiters
	malformed := "Streaming chunk with unclosed math $O(n \\log and more text"
	rendered, err := rendering.RenderMarkdownContent(malformed, 80, 80)
	if err != nil {
		t.Fatalf("expected graceful rendering on malformed math, got error: %v", err)
	}
	if !strings.Contains(rendered, "Streaming chunk") {
		t.Fatalf("expected preserved content, got:\n%s", rendered)
	}
}

func TestRenderMarkdownModernElements(t *testing.T) {
	rendering.ClearGlamourCache()

	markdown := `# Main Heading

## Sub Heading

### Section Three

#### Section Four

##### Section Five

###### Section Six

---

- First item
- Second item with ` + "`inline_code`" + ` and **bold_keyword**

> Important note
`

	rendered, err := rendering.RenderMarkdownContent(markdown, 80, 80)
	if err != nil {
		t.Fatalf("RenderMarkdownContent failed: %v", err)
	}

	plain := ansi.Strip(rendered)

	// Verify H1, H2, and H3 do NOT have vertical bar / block prefixes
	if strings.Contains(plain, "▌ Main Heading") || strings.Contains(plain, "▎ Main Heading") || strings.Contains(plain, "| Main Heading") {
		t.Fatalf("expected H1 to have no vertical line prefix, got:\n%s", plain)
	}
	if strings.Contains(plain, "▌ Sub Heading") || strings.Contains(plain, "▎ Sub Heading") || strings.Contains(plain, "| Sub Heading") {
		t.Fatalf("expected H2 to have no vertical line prefix, got:\n%s", plain)
	}
	if strings.Contains(plain, "▌ Section Three") || strings.Contains(plain, "▎ Section Three") || strings.Contains(plain, "| Section Three") {
		t.Fatalf("expected H3 to have no vertical line prefix, got:\n%s", plain)
	}

	// Verify content text is present
	if !strings.Contains(plain, "Main Heading") {
		t.Fatalf("expected plain text to contain 'Main Heading', got:\n%s", plain)
	}
	if !strings.Contains(plain, "Sub Heading") {
		t.Fatalf("expected plain text to contain 'Sub Heading', got:\n%s", plain)
	}
	if !strings.Contains(plain, "Section Three") {
		t.Fatalf("expected plain text to contain 'Section Three', got:\n%s", plain)
	}
	if !strings.Contains(plain, "Section Four") {
		t.Fatalf("expected plain text to contain 'Section Four', got:\n%s", plain)
	}
	if !strings.Contains(plain, "Section Five") {
		t.Fatalf("expected plain text to contain 'Section Five', got:\n%s", plain)
	}
	if !strings.Contains(plain, "Section Six") {
		t.Fatalf("expected plain text to contain 'Section Six', got:\n%s", plain)
	}
	if !strings.Contains(plain, "inline_code") {
		t.Fatalf("expected inline code text to be preserved, got:\n%s", plain)
	}
	if !strings.Contains(plain, "bold_keyword") {
		t.Fatalf("expected bold keyword text to be preserved, got:\n%s", plain)
	}

	// Verify H1, H2, H3, H4, H5 color escapes are present
	// H1: #E8B84A -> 232;184;74
	if !strings.Contains(rendered, "232;184;74") {
		t.Fatalf("expected H1 color #E8B84A (232;184;74) in rendered output, got:\n%s", rendered)
	}
	// H2: #38BDF8 -> 56;189;248
	if !strings.Contains(rendered, "56;189;248") {
		t.Fatalf("expected H2 color #38BDF8 (56;189;248) in rendered output, got:\n%s", rendered)
	}
	// H3: #A99BE0 -> 169;155;224
	if !strings.Contains(rendered, "169;155;224") {
		t.Fatalf("expected H3 color #A99BE0 (169;155;224) in rendered output, got:\n%s", rendered)
	}
	// H4: #70C991 -> 112;201;145
	if !strings.Contains(rendered, "112;201;145") {
		t.Fatalf("expected H4 color #70C991 (112;201;145) in rendered output, got:\n%s", rendered)
	}
	// H5: #F0A986 -> 240;169;134
	if !strings.Contains(rendered, "240;169;134") {
		t.Fatalf("expected H5 color #F0A986 (240;169;134) in rendered output, got:\n%s", rendered)
	}

	// Verify Strong (bold) text color shade: #F5D77F -> 245;215;127
	if !strings.Contains(rendered, "245;215;127") {
		t.Fatalf("expected bold color #F5D77F (245;215;127) in rendered output, got:\n%s", rendered)
	}

	// Check smooth horizontal rule
	if !strings.Contains(plain, "────────") {
		t.Fatalf("expected smooth horizontal rule '────', got:\n%s", plain)
	}

	// Check list item bullets
	if !strings.Contains(plain, "•") {
		t.Fatalf("expected list bullet '•', got:\n%s", plain)
	}

	// Check blockquote prefix (blockquotes preserve quotation bar)
	if !strings.Contains(plain, "▌ Important note") {
		t.Fatalf("expected blockquote prefix, got:\n%s", plain)
	}
}

func TestTableTextUsesTheTerminalColour(t *testing.T) {
	rendered, err := rendering.RenderMarkdownContent("| Name | Use |\n|---|---|\n| alpha | first |\n", 60, 60)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(rendered, "\n") {
		if strings.Contains(line, "alpha") && !strings.HasPrefix(line, " alpha  ") {
			t.Fatalf("table text has a colour of its own: %q", line)
		}
	}
}

func TestCodeBlocksUseTheReadableTheme(t *testing.T) {
	defer func() { theme.SetLight(false); rendering.ClearGlamourCache() }()
	for light, keyword := range map[bool]string{false: "38;2;255;123;114", true: "38;2;207;34;46"} {
		theme.SetLight(light)
		rendering.ClearGlamourCache()
		rendered, err := rendering.RenderMarkdownContent("```go\nfunc f() {}\n```", 60, 60)
		if err != nil || !strings.Contains(rendered, keyword) {
			t.Errorf("light=%t: the keyword is not in the theme's colour: %q %v", light, rendered, err)
		}
	}
}
