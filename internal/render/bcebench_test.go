package render

import (
	"strings"
	"testing"
)

// BenchmarkPaneDraw draws a 200x60 pane per op as the client does
// (Update, Draw with links, the frame's end): plain text; an empty
// screen, the most cells without text, each of which reads its content
// tag; a screen cleared blue, every cell background-only; and a vim-like
// screen, text with background-only tails.
func BenchmarkPaneDraw(b *testing.B) {
	vim := "\x1b[44m\x1b[2J\x1b[H" + benchLines(benchH, func(y int) string {
		return strings.Repeat("word ", y%30) + "\x1b[K"
	})
	for _, s := range []struct{ name, seq string }{
		{"text", benchLines(benchH, plainLine)},
		{"empty", ""},
		{"blue", "\x1b[44m\x1b[2J"},
		{"vim", vim},
	} {
		b.Run(s.name, func(b *testing.B) {
			d := newDrawer(b)
			p := newBenchPane(b, s.seq, NewFrame(benchW, benchH), 0)
			runBench(b, d, func(int) { p.draw(b, d, "p") })
		})
	}
}

// BenchmarkPaneScroll draws a 200x60 pane per op after a line more of
// output, which makes every row dirty: plain and coloured text.
func BenchmarkPaneScroll(b *testing.B) {
	for _, s := range []struct{ name, line string }{
		{"plain", "\r\n" + strings.Repeat("some text ", benchW/10-1)},
		{"coloured", "\r\n" + strings.Repeat("\x1b[32m│ \x1b[0msome \x1b[1;34mtext\x1b[0m ", benchW/12-1)},
	} {
		b.Run(s.name, func(b *testing.B) {
			d := newDrawer(b)
			p := newBenchPane(b, strings.Repeat(s.line, benchH), NewFrame(benchW, benchH), 0)
			runBench(b, d, func(int) {
				p.term.VTWrite([]byte(s.line))
				p.draw(b, d, "p")
			})
		})
	}
}
