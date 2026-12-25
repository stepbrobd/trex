// Package status draws the status line from a tmux format (status-format),
// expanded but for its styles, and a message over it, as tmux's status.c
// and format-draw.c do.
//
// Text is laid out by display width, a character (grapheme cluster) at a
// time with lineedit's widths, so a wide character takes two cells and is
// never cut in half at the row's edge.
package status

import (
	"unicode/utf8"

	"github.com/clipperhouse/displaywidth"

	"github.com/RESPRiT/trex/internal/lineedit"
	"github.com/RESPRiT/trex/internal/render"
)

// Window is one entry in the window list. Its number is its position
// plus Model.Base.
type Window struct {
	Label  string
	Active bool
	Bell   bool // a bell rang in it since it was last active
	Last   bool // the last window, current before the active one
	Zoomed bool // a pane of it is zoomed (tmux's window_zoomed_flag)
}

// Model is what the status line shows.
type Model struct {
	Session string
	Windows []Window
	// Base is the number shown for the first window (base-index); the
	// others follow it in order.
	Base int
	// Message, if set, is drawn over the row, in MessageStyle.
	Message      string
	MessageStyle MessageStyle
	// Alert, if set, is a warning that wins over everything else on the
	// row, in its forms from the longest to the shortest (the last can be
	// as short as "!"). The longest form that fits shows, never cut: ahead
	// of a message, else at the row's right end.
	Alert []string
	// Style is the row's style (status-style).
	Style render.Style
	// Format is the row's format.
	Format Format
}

// pickAlert is the longest of forms that fits in w cells: with a space on
// each side if padded and they fit, else bare; or "" if none fits.
func pickAlert(forms []string, w int, padded bool) string {
	for _, a := range forms {
		if a == "" {
			continue
		}
		if padded && widthUpTo(a, w)+2 <= w {
			return " " + a + " "
		}
		if widthUpTo(a, w) <= w {
			return a
		}
	}
	return ""
}

// clipBytes is the least Clip keeps of a string: more than any row needs
// in practice.
const clipBytes = 1024

// Clip is s cut to what a row w cells wide can show of it: clipBytes
// bytes, or 16 per cell if that is more (a cell holds a character of up
// to 17 code points, but rarely more than a few bytes). Text past that is
// never read, so a huge name costs no more to draw than a long one.
//
// The cut falls between characters (grapheme clusters, split as lineedit
// splits them), so no joiner or half a flag is left dangling at the end,
// unless the first character alone is longer than the limit: then it is
// cut inside, between code points. Finding the boundary reads at most
// twice the limit. Bytes that aren't valid UTF-8 are characters of their
// own, so a run of them is cut where the limit falls.
func Clip(s string, w int) string {
	n := max(clipBytes, 16*w)
	if len(s) <= n {
		return s
	}
	n = runeCut(s, n)
	// The last character starting before n, and where the character
	// there really ends: segment from its start, reading no further than
	// n bytes past it.
	last := 0
	for g, at := displaywidth.StringGraphemes(s[:n]), 0; g.Next(); {
		last, at = at, at+len(g.Value())
	}
	if last == 0 {
		return s[:n] // one character, longer than the limit
	}
	g := displaywidth.StringGraphemes(s[last:min(len(s), last+n)])
	if g.Next() && last+len(g.Value()) > n {
		return s[:last] // the cut fell inside it: leave it out
	}
	return s[:n]
}

// runeCut is where to cut s, n bytes in: n, or the start of the code
// point n falls inside. It looks back at most utf8.UTFMax-1 bytes, so a
// run of stray continuation bytes (invalid UTF-8, each shown as U+FFFD)
// is cut at n rather than erased.
func runeCut(s string, n int) int {
	for i := n; i > 0 && i > n-utf8.UTFMax; i-- {
		if utf8.RuneStart(s[i]) {
			if r, size := utf8.DecodeRuneInString(s[i:]); (r != utf8.RuneError || size > 1) && i+size > n {
				return i
			}
			return n
		}
	}
	return n
}

// widthUpTo is s's width, or more than limit if that is larger: it reads
// no further than limit cells' worth of s.
func widthUpTo(s string, limit int) int {
	w := 0
	for ch := range lineedit.Chars(s) {
		if w += lineedit.CellWidth(ch); w > limit {
			break
		}
	}
	return w
}

// line draws text along part of a row, from x up to end.
type line struct {
	f      *render.Frame
	y      int
	x, end int  // the next column, and the column after the last
	cut    bool // the line is full, or something didn't fit: draw nothing more
}

// text draws s at l.x in style st, a character at a time in
// lineedit.CellWidth cells. At the first character that doesn't fit
// before l.end it stops, and so does every later call, so a wide
// character is never half drawn and nothing follows a cut. It reads only
// as many characters of s as fit.
func (l *line) text(s string, st render.Style) {
	if l.cut {
		return
	}
	for ch := range lineedit.Chars(s) {
		if !l.put(ch, st) {
			return
		}
	}
}

// put draws one character at l.x if it fits, and reports whether more
// may follow. A control character shows as its picture, ^X.
func (l *line) put(ch string, st render.Style) bool {
	cw := lineedit.CellWidth(ch)
	if l.cut || l.x+cw > l.end {
		l.cut = true
		return false
	}
	set(l.f, l.x, l.y, ch, cw, st)
	l.x += cw
	if l.x >= l.end {
		l.cut = true // full: stop reading
		return false
	}
	return true
}

// set draws character ch, cw cells wide, at (x, y) in style st. A control
// character shows as its picture, ^X.
func set(f *render.Frame, x, y int, ch string, cw int, st render.Style) {
	if pic := lineedit.Picture(ch); pic != ch {
		f.Set(x, y, render.Cell{Text: pic[:1], Width: 1, Style: st})
		f.Set(x+1, y, render.Cell{Text: pic[1:], Width: 1, Style: st})
		return
	}
	f.Set(x, y, render.Cell{Text: ch, Width: uint8(cw), Style: st})
}
