package theme

import (
	"fmt"
	"image/color"
	"math"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
)

func TestDefaultHonorsNoColor(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	design := Default()
	if !design.NoColor {
		t.Fatal("NO_COLOR should select the text-only theme")
	}
	if rendered := design.Base.Foreground(design.Accent).Render("plain"); strings.Contains(rendered, "\x1b[") {
		t.Fatalf("NO_COLOR emitted ANSI styling: %q", rendered)
	}
}

func TestPaletteIsReadableOnBothBackgrounds(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	t.Cleanup(func() { SetLight(false) })
	if got := colorHex(Default().Accent); got != "#E8B84A" {
		t.Fatalf("dark accent = %s", got)
	}
	for _, light := range []bool{false, true} {
		SetLight(light)
		design := Default()
		if _, painted := design.Base.GetBackground().(lipgloss.NoColor); !painted {
			t.Fatal("base style paints the terminal background")
		}
		for name, foreground := range map[string]color.Color{
			"muted": design.Secondary, "dim": design.Dim, "accent": design.Accent, "user": design.User, "plan": design.Plan,
			"info": design.Info, "success": design.Success, "warning": design.Warning, "error": design.Error,
		} {
			if ratio := contrastRatio(foreground, design.Background); ratio < 4.2 {
				t.Errorf("light=%t: %s contrast = %.2f, want >= 4.2", light, name, ratio)
			}
		}
	}
}

func colorHex(value color.Color) string {
	r, g, b, _ := value.RGBA()
	return fmt.Sprintf("#%02X%02X%02X", r>>8, g>>8, b>>8)
}

func contrastRatio(a, b color.Color) float64 {
	x, y := relativeLuminance(a), relativeLuminance(b)
	return (math.Max(x, y) + 0.05) / (math.Min(x, y) + 0.05)
}

func relativeLuminance(value color.Color) float64 {
	r, g, b, _ := value.RGBA()
	linear := func(channel uint32) float64 {
		v := float64(channel) / 65535
		if v <= 0.04045 {
			return v / 12.92
		}
		return math.Pow((v+0.055)/1.055, 2.4)
	}
	return 0.2126*linear(r) + 0.7152*linear(g) + 0.0722*linear(b)
}
