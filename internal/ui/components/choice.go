package components

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/AbhaySingh002/supremo/internal/ui/theme"
)

// Option is one answer to a Choice.
type Option struct {
	ID    string
	Label string
	Note  string
}

// Choice asks one question with a few answers. It is answered with the arrow
// keys and Enter, a number, or a click; y and n jump to the first answer that
// starts with yes or no.
type Choice struct {
	Title   string
	Body    string
	Options []Option
	Cursor  int
	NoMouse bool // drawn where clicks do not arrive
}

// Update moves the cursor. It returns the chosen option's ID once there is one.
func (c *Choice) Update(msg tea.KeyPressMsg) (picked string) {
	name := msg.String()
	switch name {
	case "up", "k", "left", "shift+tab":
		c.Cursor = (c.Cursor + len(c.Options) - 1) % len(c.Options)
		return ""
	case "down", "j", "right", "tab":
		c.Cursor = (c.Cursor + 1) % len(c.Options)
		return ""
	case "enter", "space":
		return c.Options[c.Cursor].ID
	case "y", "n":
		word := map[string]string{"y": "yes", "n": "no"}[name]
		for i, option := range c.Options {
			if strings.HasPrefix(strings.ToLower(option.Label), word) {
				c.Cursor = i
				return option.ID
			}
		}
		return ""
	}
	if len(name) == 1 && name[0] >= '1' && int(name[0]-'1') < len(c.Options) {
		c.Cursor = int(name[0] - '1')
		return c.Options[c.Cursor].ID
	}
	return ""
}

func (c Choice) row(index int) string { return fmt.Sprintf("%d. %s", index+1, c.Options[index].Label) }

// Click answers with the option drawn on a clicked line of plain text.
func (c *Choice) Click(line string) (picked string) {
	for i := range c.Options {
		if strings.Contains(line, c.row(i)) {
			c.Cursor = i
			return c.Options[i].ID
		}
	}
	return ""
}

// View draws the question width cells wide.
func (c Choice) View(width int) string {
	design := theme.Default()
	quiet := design.Base.Foreground(design.Secondary)
	lines := []string{design.Base.Bold(true).Render(Wrap(c.Title, width))}
	if c.Body != "" {
		lines = append(lines, "", quiet.Render(Wrap(c.Body, width)))
	}
	lines = append(lines, "")
	for i, option := range c.Options {
		lines = append(lines, MenuRow(c.row(i), option.Note, false, i == c.Cursor, width))
	}
	help := "↑↓ select · enter confirm · or click · esc close"
	if c.NoMouse {
		help = "↑↓ select · enter confirm"
	}
	return strings.Join(append(lines, "", quiet.Render(Truncate(help, width))), "\n")
}

// BrowserQuestion asks whether Supremo should use Obscura. The installer and
// the first start ask it in the same words.
func BrowserQuestion(installed bool, version string, size int64) *Choice {
	yes := Option{ID: "install", Label: "Yes, download it", Note: DownloadSize(size)}
	if installed {
		yes = Option{ID: "use", Label: "Yes, use it", Note: strings.TrimSpace(version + " is already on this computer")}
	}
	return &Choice{
		Title:   "Add Obscura to Supremo?",
		Body:    "A small open-source web browser. With it, Supremo reads any web page, even ones that need JavaScript, and can click and fill in forms for you.",
		Options: []Option{yes, {ID: "off", Label: "No, use the normal web reader", Note: "add it later with /browser download"}},
	}
}

// DownloadSize words a size in bytes, or a guess when it is not known.
func DownloadSize(size int64) string {
	if size <= 0 {
		return "about 70 MB"
	}
	return fmt.Sprintf("%d MB", size/1_000_000)
}
