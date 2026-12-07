package pick

import (
	"fmt"
	"math"
)

// Color is one pixel as the page shows and copies it. The three notations
// share one owner here: the page never recomputes a colour from another.
type Color struct {
	R, G, B uint8
	H, S, L int
}

// NewColor builds the display form of one 8-bit sRGB pixel.
func NewColor(r, g, b uint8) Color {
	h, s, l := rgbToHSL(r, g, b)
	return Color{R: r, G: g, B: b, H: h, S: s, L: l}
}

// Hex is the uppercase #RRGGBB text the copy button writes.
func (c Color) Hex() string {
	return fmt.Sprintf("#%02X%02X%02X", c.R, c.G, c.B)
}

// RGB is the CSS rgb() form.
func (c Color) RGB() string {
	return fmt.Sprintf("rgb(%d, %d, %d)", c.R, c.G, c.B)
}

// HSL is the CSS hsl() form, with whole-number percentages.
func (c Color) HSL() string {
	return fmt.Sprintf("hsl(%d, %d%%, %d%%)", c.H, c.S, c.L)
}

// rgbToHSL is the standard sRGB to HSL conversion, returning hue in degrees
// (0–359), saturation and lightness in whole percent.
func rgbToHSL(r8, g8, b8 uint8) (int, int, int) {
	r := float64(r8) / 255
	g := float64(g8) / 255
	b := float64(b8) / 255
	max := math.Max(r, math.Max(g, b))
	min := math.Min(r, math.Min(g, b))
	l := (max + min) / 2

	var h, s float64
	if max != min {
		delta := max - min
		if l > 0.5 {
			s = delta / (2 - max - min)
		} else {
			s = delta / (max + min)
		}
		switch max {
		case r:
			h = (g - b) / delta
			if g < b {
				h += 6
			}
		case g:
			h = (b-r)/delta + 2
		default:
			h = (r-g)/delta + 4
		}
		h *= 60
	}
	return int(math.Round(h)) % 360, int(math.Round(s * 100)), int(math.Round(l * 100))
}
