package pick

import "testing"

func TestColorNotations(t *testing.T) {
	cases := []struct {
		r, g, b       uint8
		hex, rgb, hsl string
		h, s, l       int
	}{
		{255, 0, 0, "#FF0000", "rgb(255, 0, 0)", "hsl(0, 100%, 50%)", 0, 100, 50},
		{0, 255, 0, "#00FF00", "rgb(0, 255, 0)", "hsl(120, 100%, 50%)", 120, 100, 50},
		{0, 0, 255, "#0000FF", "rgb(0, 0, 255)", "hsl(240, 100%, 50%)", 240, 100, 50},
		{255, 255, 255, "#FFFFFF", "rgb(255, 255, 255)", "hsl(0, 0%, 100%)", 0, 0, 100},
		{0, 0, 0, "#000000", "rgb(0, 0, 0)", "hsl(0, 0%, 0%)", 0, 0, 0},
		{128, 128, 128, "#808080", "rgb(128, 128, 128)", "hsl(0, 0%, 50%)", 0, 0, 50},
		{166, 93, 46, "#A65D2E", "rgb(166, 93, 46)", "hsl(24, 57%, 42%)", 24, 57, 42},
	}
	for _, test := range cases {
		color := NewColor(test.r, test.g, test.b)
		if color.Hex() != test.hex || color.RGB() != test.rgb || color.HSL() != test.hsl {
			t.Errorf("NewColor(%d,%d,%d) = %s / %s / %s; want %s / %s / %s",
				test.r, test.g, test.b,
				color.Hex(), color.RGB(), color.HSL(),
				test.hex, test.rgb, test.hsl)
		}
		if color.H != test.h || color.S != test.s || color.L != test.l {
			t.Errorf("NewColor(%d,%d,%d) hsl = %d,%d,%d; want %d,%d,%d",
				test.r, test.g, test.b, color.H, color.S, color.L, test.h, test.s, test.l)
		}
	}
}

func TestHexIsUppercase(t *testing.T) {
	if got := NewColor(0xab, 0xcd, 0xef).Hex(); got != "#ABCDEF" {
		t.Fatalf("Hex = %q", got)
	}
}
