package components

import (
	"image/color"
	"math"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/AbhaySingh002/supremo/internal/ui/theme"
)

// BrainMood is what the brain drawing shows.
type BrainMood int

const (
	BrainRest     BrainMood = iota // still
	BrainDraw                      // draws itself line by line, then rests
	BrainThink                     // wobbles, with signals running along the folds
	BrainAsk                       // pulses slowly while it waits for the user
	BrainDone                      // still, in the success colour
	BrainTroubled                  // still, in the error colour
)

// BrainDrawSeconds is how long BrainDraw takes.
const BrainDrawSeconds = 2.4

type brainPoint struct{ x, y float64 }

// brainStroke is one line of the drawing on a brainWidth by brainHeight page.
type brainStroke struct {
	points []brainPoint
	kind   strokeKind
	detail bool // left out of small drawings, where it would only blur
}

type strokeKind int

const (
	strokeEdge strokeKind = iota
	strokeFold
	strokeFine
)

const (
	brainWidth  = 104.0
	brainHeight = 86.0
	// smallBrain is the widest drawing that uses the simplified lines.
	smallBrain = 23
)

// brainLobes are the circles whose union is the scalloped outline.
var brainLobes = [][3]float64{
	{16, 42, 11}, {21, 28, 12}, {34, 18, 12}, {49, 14, 12}, {64, 17, 12}, {77, 26, 12}, {85, 40, 11}, {79, 49, 9},
	{50, 37, 24}, {34, 39, 18}, {66, 37, 18},
}

var brainStrokes = []brainStroke{
	{kind: strokeFold, points: curve(20, 51, 30, 52, 40, 48, 50, 45, 60, 40, 66, 34)},
	{kind: strokeFold, points: curve(55, 4, 50, 11, 55, 18, 49, 25, 51, 32, 46, 39)},
	{kind: strokeFold, points: curve(27, 18, 24, 26, 29, 32, 25, 40)},
	{kind: strokeFold, points: curve(94, 34, 85, 32, 80, 38, 72, 37)},
	{kind: strokeFold, detail: true, points: curve(41, 8, 37, 15, 42, 22, 36, 29, 37, 36)},
	{kind: strokeFold, detail: true, points: curve(70, 8, 66, 15, 71, 22, 66, 28)},
	{kind: strokeFold, detail: true, points: curve(34, 58, 43, 59, 53, 55, 62, 50)},
	{kind: strokeFold, detail: true, points: curve(10, 34, 16, 37, 15, 44)},
	{kind: strokeFold, detail: true, points: curve(88, 49, 80, 46, 74, 50, 69, 49)},
	{kind: strokeEdge, points: curve(20, 52, 24, 61, 34, 66, 46, 67, 58, 64, 67, 58)},
	{kind: strokeEdge, points: curve(70, 58, 78, 55, 87, 56, 93, 62, 90, 70, 81, 74, 73, 71, 69, 65, 70, 58)},
	{kind: strokeFine, points: curve(73, 65, 82, 64, 91, 65)},
	{kind: strokeFine, detail: true, points: curve(73, 69, 81, 69, 88, 69)},
	{kind: strokeFine, points: curve(59, 64, 62, 72, 61, 83)},
	{kind: strokeFine, points: curve(68, 66, 69, 74, 70, 83)},
}

// curve joins x, y pairs with a smooth line.
func curve(coordinates ...float64) []brainPoint {
	const steps = 14
	at := func(i int) brainPoint {
		i = min(max(0, i), len(coordinates)/2-1)
		return brainPoint{coordinates[2*i], coordinates[2*i+1]}
	}
	blend := func(a, b, c, d, t float64) float64 {
		return .5 * (2*b + (c-a)*t + (2*a-5*b+4*c-d)*t*t + (3*b-a-3*c+d)*t*t*t)
	}
	var points []brainPoint
	for i := range len(coordinates)/2 - 1 {
		a, b, c, d := at(i-1), at(i), at(i+1), at(i+2)
		for k := range steps {
			t := float64(k) / steps
			points = append(points, brainPoint{blend(a.x, b.x, c.x, d.x, t), blend(a.y, b.y, c.y, d.y, t)})
		}
	}
	return append(points, at(len(coordinates)))
}

// brainOutline walks the part of each lobe that no other lobe covers.
func brainOutline(t, wobble float64) []brainPoint {
	const steps = 120
	lobes := make([][3]float64, len(brainLobes))
	for i, lobe := range brainLobes {
		n := float64(i)
		lobes[i] = [3]float64{lobe[0] + wobble*math.Sin(t*1.7+n*1.3), lobe[1] + wobble*math.Cos(t*1.4+n*2.1), lobe[2] + .6*wobble*math.Sin(t*2.1+n)}
	}
	var points []brainPoint
	for i, lobe := range lobes {
		for step := range steps {
			sin, cos := math.Sincos(float64(step) / steps * 2 * math.Pi)
			point := brainPoint{lobe[0] + lobe[2]*cos, lobe[1] + lobe[2]*sin}
			covered := false
			for j, other := range lobes {
				dx, dy, r := point.x-other[0], point.y-other[1], other[2]-.2
				if j != i && dx*dx+dy*dy < r*r {
					covered = true
					break
				}
			}
			if !covered {
				points = append(points, point)
			}
		}
	}
	return points
}

// brainCell is one character: its braille dots and how brightly they glow.
type brainCell struct {
	dots   rune
	glow   float64
	signal bool // lit by a passing signal instead of the mood's colour
}

var brailleDots = [4][2]rune{{0x01, 0x08}, {0x02, 0x10}, {0x04, 0x20}, {0x40, 0x80}}

// BrainRows is the height of a drawing that is columns wide.
func BrainRows(columns int) int {
	return int(math.Round(float64(columns) * 2 * brainHeight / brainWidth / 4))
}

// Brain draws a line-art brain in braille dots, columns wide, at t seconds
// into its mood. It returns nil when colours are off, because the plain
// fallback terminals may not have braille either.
func Brain(columns int, mood BrainMood, t float64) []string {
	design := theme.Default()
	if design.NoColor || columns < 8 {
		return nil
	}
	rows := BrainRows(columns)
	cells := make([]brainCell, rows*columns)
	scale := float64(columns*2-1) / brainWidth
	small := columns <= smallBrain
	plot := func(point brainPoint, shift int, glow float64, signal bool) {
		x, y := int(math.Round(point.x*scale))+shift, int(math.Round(point.y*scale))
		if x < 0 || y < 0 || x >= columns*2 || y >= rows*4 {
			return
		}
		cell := &cells[y/4*columns+x/2]
		cell.dots |= brailleDots[y%4][x%2]
		cell.glow = max(cell.glow, glow)
		cell.signal = cell.signal || signal
	}

	wobble, drawn := 0.0, 1.0
	switch mood {
	case BrainThink:
		wobble = 1.2
	case BrainAsk:
		wobble = .45
	case BrainDraw:
		drawn = min(1, t/BrainDrawSeconds)
	}
	trace := func(points []brainPoint, kind strokeKind, index int) {
		visible := int(math.Ceil(float64(len(points)) * drawn))
		for i, point := range points[:visible] {
			glow, signal := map[strokeKind]float64{strokeEdge: .52, strokeFold: .32, strokeFine: .27}[kind], false
			switch {
			case drawn < 1 && i > visible-8:
				glow = 1 // the moving tip of the line
			case mood == BrainAsk:
				glow += .2 * math.Sin(t*2.2)
			case mood == BrainThink && kind == strokeFold:
				behind := math.Mod(t*.55+float64(index)*.37, 1.5) - float64(i)/float64(len(points))
				if behind > 0 && behind < .3 {
					glow, signal = 1-behind*2.2, true
				}
			case mood == BrainThink:
				glow += .2 * math.Sin(t*3+point.x*.09)
			}
			plot(point, 0, glow, signal)
			if kind == strokeEdge && !small {
				inward := 1
				if point.x > brainWidth/2 {
					inward = -1
				}
				plot(point, inward, glow, signal)
			}
		}
	}
	trace(brainOutline(t, wobble), strokeEdge, 0)
	for index, stroke := range brainStrokes {
		if stroke.detail && small {
			continue
		}
		points := stroke.points
		if wobble > 0 {
			points = make([]brainPoint, len(stroke.points))
			for i, p := range stroke.points {
				n := float64(index)
				points[i] = brainPoint{p.x + wobble*math.Sin(t*1.9+p.y*.13+n), p.y + wobble*math.Cos(t*1.5+p.x*.11+n)}
			}
		}
		trace(points, stroke.kind, index)
	}

	hue := map[BrainMood]color.Color{BrainAsk: design.User, BrainDone: design.Success, BrainTroubled: design.Error}[mood]
	if hue == nil {
		hue = design.Accent
	}
	return paintBrain(cells, columns, glowScale(design, hue), glowScale(design, design.Info))
}

// glowLevels keeps the number of distinct colours, and so the number of
// escape sequences per frame, small.
const glowLevels = 10

// glowScale fades hue into the background at one end and away from it at the
// other, which works on dark and light terminals alike.
func glowScale(design theme.Theme, hue color.Color) [glowLevels]lipgloss.Style {
	bright := color.Color(color.White)
	if theme.Light() {
		bright = color.Black
	}
	shades := lipgloss.Blend1D(glowLevels, mix(design.Background, hue, .4), hue, mix(hue, bright, .8))
	var scale [glowLevels]lipgloss.Style
	for i := range scale {
		scale[i] = design.Base.Foreground(shades[i])
	}
	return scale
}

func mix(a, b color.Color, share float64) color.Color {
	ar, ag, ab, _ := a.RGBA()
	br, bg, bb, _ := b.RGBA()
	channel := func(x, y uint32) uint8 { return uint8((float64(x)*(1-share) + float64(y)*share) / 257) }
	return color.RGBA{R: channel(ar, br), G: channel(ag, bg), B: channel(ab, bb), A: 255}
}

func paintBrain(cells []brainCell, columns int, mood, signal [glowLevels]lipgloss.Style) []string {
	lines := make([]string, 0, len(cells)/columns)
	for start := 0; start < len(cells); start += columns {
		var line, run strings.Builder
		var style *lipgloss.Style
		flush := func() {
			if run.Len() > 0 && style != nil {
				line.WriteString(style.Render(run.String()))
			} else {
				line.WriteString(run.String())
			}
			run.Reset()
		}
		for _, cell := range cells[start : start+columns] {
			var next *lipgloss.Style
			if cell.dots != 0 {
				level := min(glowLevels-1, int(max(0, cell.glow)*glowLevels))
				next = &mood[level]
				if cell.signal {
					next = &signal[level]
				}
			}
			if next != style {
				flush()
				style = next
			}
			if cell.dots == 0 {
				run.WriteByte(' ')
			} else {
				run.WriteRune(0x2800 + cell.dots)
			}
		}
		flush()
		lines = append(lines, line.String())
	}
	return lines
}

// Shimmer lets a highlight pass over text, t seconds into the animation.
func Shimmer(text string, base, bright lipgloss.Style, t float64) string {
	runes := []rune(text)
	const reach, pause = 3, 12
	head := int(t*14) % (len(runes) + pause)
	from, to := max(0, min(len(runes), head-reach)), min(len(runes), head)
	return base.Render(string(runes[:from])) + bright.Render(string(runes[from:max(from, to)])) + base.Render(string(runes[max(from, to):]))
}
