package render

import (
	"strings"
	"testing"
)

func TestParseColor(t *testing.T) {
	for s, want := range map[string]Color{
		"default": {}, "Terminal": {},
		"red": {ColorPalette, 1}, "brightRed": {ColorPalette, 9}, "7": {ColorPalette, 7}, "90": {ColorPalette, 8}, "97": {ColorPalette, 15},
		"colour255": {ColorPalette, 255}, "Color1": {ColorPalette, 1}, "#FF8000": {ColorRGB, 0xff8000},
		"themeblack": {ColorTheme, 0}, "themelightgrey": {ColorTheme, 2}, "thememagenta": {ColorTheme, 9},
		"orange": {ColorRGB, 0xffa500}, "AliceBlue": {ColorRGB, 0xf0f8ff}, "light grey": {ColorRGB, 0xd3d3d3}, "SlateBlue1": {ColorRGB, 0x836fff},
		"grey": {ColorRGB, 0xbebebe}, "gray5": {ColorRGB, 0x0d0d0d}, "grey70": {ColorRGB, 0xb3b3b3}, "gray100": {ColorRGB, 0xffffff},
	} {
		if got, ok := ParseColor(s); !ok || got != want {
			t.Errorf("%q: %+v, %v, want %+v", s, got, ok, want)
		}
	}
	for _, s := range []string{"", "#fff", "#ff00001", "bright-red", "-1", "8", "89", "98", "colour256", "colour", "gray101", "themeorange", "notacolour"} {
		if got, ok := ParseColor(s); ok {
			t.Errorf("%q: %+v", s, got)
		}
	}
}

// A theme's colours are written as the frame's theme has them, and a frame
// with another theme repaints.
func TestThemeColors(t *testing.T) {
	var out strings.Builder
	r := New(&out)
	draw := func(c Color) string {
		f := NewFrame(1, 1)
		f.Theme[4] = c
		f.Set(0, 0, Cell{Text: "x", Width: 1, Style: Style{Fg: Color{Kind: ColorTheme, V: 4}}})
		out.Reset()
		if err := r.Draw(f); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	if s := draw(Color{Kind: ColorPalette, V: 2}); !strings.Contains(s, ";32mx") {
		t.Errorf("green: %q", s)
	}
	if s := draw(Color{Kind: ColorPalette, V: 3}); !strings.Contains(s, ";33mx") {
		t.Errorf("another theme: %q", s)
	}
}
