package status

import (
	"iter"
	"strings"

	"ysun.co/trex/internal/lineedit"
	"ysun.co/trex/internal/render"
)

// Format is a row's format, expanded but for its styles: #[...] colour the
// text, align it, make the window list and name what a click hits. How it
// is drawn was measured from tmux 3.8.
type Format struct {
	Text string
	// Word applies one word of a style that isn't about the row's layout
	// (a colour or an attribute, lower case) to st, or reports false for
	// one it doesn't know.
	Word func(st *render.Style, word string) bool
}

// MessageStyle is how a message or an alert is drawn: over the row,
// covering only its own text unless Fill is set, as tmux draws it.
type MessageStyle struct {
	Style render.Style
	Fill  *render.Color // the background of the rest of the row
	Align string        // align=, "" for left
}

// Indent is where in total columns a text w wide begins.
func (s MessageStyle) Indent(w, total int) int {
	switch aligns[s.Align] {
	case atCentre, atAbsolute:
		return max(total-w, 0) / 2
	case atRight:
		return max(total-w, 0)
	}
	return 0
}

// Range is the columns from Start up to End (not included) that a style
// named with range=: Kind is left, right, window, pane, session, user or
// control, and Arg what follows its |, for a window its number.
type Range struct {
	Kind, Arg  string
	Start, End int
}

// Flags is w's flags in tmux 3.8's order (measured: "!-Z", "*Z"): '!' for
// a bell, '*' for the active window, '-' for the last, 'Z' for a zoomed
// window; the active window never shows '!' or '-'.
//
// TODO: tmux's '#' (activity), '~' (silence) and 'M' (marked pane) have
// no counterpart in trex yet.
func (w Window) Flags() string {
	var s string
	switch {
	case w.Active:
		s = "*"
	case w.Bell && w.Last:
		s = "!-"
	case w.Bell:
		s = "!"
	case w.Last:
		s = "-"
	}
	if w.Zoomed {
		s += "Z"
	}
	return s
}

// Draw draws m across row y of f, and nowhere else, and returns what is
// where on it, left to right; nothing while a message shows.
func Draw(f *render.Frame, y int, m Model) []Range {
	if y < 0 || y >= f.H || f.W <= 0 {
		return nil
	}
	d := formatter{word: m.Format.Word, base: m.Style, def: m.Style, cur: m.Style, focus: -1}
	d.read(m.Format.Text)
	rs := d.draw(f, y)
	st := m.MessageStyle.Style
	if m.Message == "" {
		alert := pickAlert(m.Alert, f.W, true)
		if alert == "" {
			return rs
		}
		l := line{f: f, y: y, x: f.W - widthUpTo(alert, f.W), end: f.W}
		rs = append(cutRanges(rs, l.x), Range{Kind: "right", Start: l.x, End: f.W})
		l.text(alert, st)
		return rs
	}
	if c := m.MessageStyle.Fill; c != nil {
		f.Fill(0, y, f.W, 1, render.Cell{Text: " ", Width: 1, Style: render.Style{Bg: *c}})
	}
	msg := Clip(m.Message, f.W)
	if a := pickAlert(m.Alert, f.W, false); a != "" {
		msg = a + " " + msg
	}
	l := line{f: f, y: y, x: m.MessageStyle.Indent(widthUpTo(msg, f.W), f.W), end: f.W}
	l.text(msg, st)
	return nil
}

// cutRanges is a copy of rs without the columns from end on.
func cutRanges(rs []Range, end int) []Range {
	out := make([]Range, 0, len(rs)+1)
	for _, r := range rs {
		if r.End = min(r.End, end); r.Start < r.End {
			out = append(out, r)
		}
	}
	return out
}

// piece is a part of an expanded format: a style's words, or text.
type piece struct {
	raw     string // as written
	text    string // what shows of it, "" for a style
	words   string // a style's, between its brackets
	isStyle bool
	open    bool // a style that never ends, with all that follows it
}

// pieces splits an expanded format. A run of #s shows half as many, and
// styles what follows only if an odd one is left before a [.
func pieces(s string) iter.Seq[piece] {
	return func(yield func(piece) bool) {
		for s != "" {
			n := 0
			for n < len(s) && s[n] == '#' {
				n++
			}
			switch {
			case n == 0:
				i := strings.IndexByte(s, '#')
				if i < 0 {
					i = len(s)
				}
				if !yield(piece{raw: s[:i], text: s[:i]}) {
					return
				}
				s = s[i:]
			case n == len(s) || s[n] != '[':
				if !yield(piece{raw: s[:n], text: s[:(n+1)/2]}) {
					return
				}
				s = s[n:]
			case n%2 == 0:
				if !yield(piece{raw: s[:n+1], text: s[:n/2] + "["}) {
					return
				}
				s = s[n+1:]
			default:
				if n > 1 && !yield(piece{raw: s[:n-1], text: s[:n/2]}) {
					return
				}
				s = s[n-1:]
				i := strings.IndexByte(s, ']')
				if i < 0 {
					yield(piece{raw: s, isStyle: true, open: true})
					return
				}
				if !yield(piece{raw: s[:i+1], words: s[2:i], isStyle: true}) {
					return
				}
				s = s[i+1:]
			}
		}
	}
}

// Plain is an expanded format without its styles.
func Plain(s string) string {
	if strings.IndexByte(s, '#') < 0 {
		return s
	}
	var b strings.Builder
	for p := range pieces(s) {
		b.WriteString(p.text)
	}
	return b.String()
}

// Width is how many columns an expanded format takes.
func Width(s string) int {
	w := 0
	for p := range pieces(s) {
		for ch := range lineedit.Chars(p.text) {
			w += lineedit.CellWidth(ch)
		}
	}
	return w
}

// Trim cuts an expanded format to its first n columns, or its last -n, as
// tmux's #{=n:...} does: never inside a character or a style, keeping the
// styles before the cut (after it, those on both sides), with marker put
// at the cut. 0 cuts nothing.
func Trim(s string, n int, marker string) string {
	if n == 0 {
		return s
	}
	w := Width(s)
	if w <= max(n, -n) {
		return s
	}
	var b strings.Builder
	at, from, to := 0, 0, n
	if n < 0 {
		from, to = w+n, w
		b.WriteString(marker)
	}
	for p := range pieces(s) {
		if p.isStyle {
			b.WriteString(p.raw)
			continue
		}
		for ch := range lineedit.Chars(p.text) {
			start := at
			at += lineedit.CellWidth(ch)
			if at > to {
				b.WriteString(marker)
				return b.String()
			}
			switch {
			case start < from:
			case ch == "#":
				b.WriteString("##")
			default:
				b.WriteString(ch)
			}
		}
		if n > 0 && at == to {
			b.WriteString(marker)
			return b.String()
		}
	}
	return b.String()
}

// Pad fills an expanded format with spaces to n columns on its right, or
// to -n on its left, as tmux's #{pn:...} does, which counts the text of
// its styles.
func Pad(s string, n int) string {
	w := widthUpTo(s, max(n, -n))
	if n < 0 {
		return strings.Repeat(" ", max(-n-w, 0)) + s
	}
	return s + strings.Repeat(" ", max(n-w, 0))
}

// Escape makes s show as it is in a format.
func Escape(s string) string { return strings.ReplaceAll(s, "#", "##") }

// region is a part of the row that is laid out on its own.
type region int

const (
	atLeft region = iota
	atCentre
	atRight
	atAbsolute // the middle of the row, whatever is beside it
	afterList
	inList
	markLeft  // what shows where the list is cut on its left
	markRight // and on its right
	regionCount
)

var aligns = map[string]region{"left": atLeft, "centre": atCentre, "right": atRight, "absolute-centre": atAbsolute}

// formatCell is a column of a region. A wide character's second has width 0.
type formatCell struct {
	text  string
	width uint8
	style render.Style
	rng   int // an index into formatter.ranges plus 1, 0 for none
}

// formatter reads a format into regions and lays them out.
type formatter struct {
	word func(*render.Style, string) bool
	// base is the row's style, def what #[default] goes back to (push-default
	// changes it) and cur the current one.
	base, def, cur render.Style
	fill           *render.Color
	align          region
	list           region // the part of the list being read, atLeft for none
	listAlign      region
	listed         bool // a list was read, so what is aligned as it was follows it
	focus          int  // the column of inList where the current window begins, -1 for none
	focusEnd       int
	rng            int
	ranges         []Range
	cells          [regionCount][]formatCell
}

// read lays s's text out by region. With a style that never ends there is
// none, as in tmux.
func (d *formatter) read(s string) {
	for p := range pieces(s) {
		if p.open {
			d.cells = [regionCount][]formatCell{}
			return
		}
		if p.isStyle {
			d.style(p.words)
			continue
		}
		r := d.region()
		for ch := range lineedit.Chars(p.text) {
			if lineedit.Picture(ch) != ch {
				continue // a control character: tmux draws nothing for one
			}
			cw := lineedit.CellWidth(ch)
			d.cells[r] = append(d.cells[r], formatCell{ch, uint8(cw), d.cur, d.rng})
			if cw == 2 {
				d.cells[r] = append(d.cells[r], formatCell{"", 0, d.cur, d.rng})
			}
		}
	}
}

// region is where text goes now.
func (d *formatter) region() region {
	switch {
	case d.list != atLeft:
		return d.list
	case d.listed && d.align == d.listAlign:
		return afterList
	}
	return d.align
}

// style applies a style's words, all or, if one isn't known, none.
func (d *formatter) style(words string) {
	n := *d
	focus, list := false, false
	for w := range strings.FieldsFuncSeq(words, func(r rune) bool { return r == ',' || r == ' ' || r == '\n' }) {
		lw := strings.ToLower(w)
		k, v, _ := strings.Cut(lw, "=")
		ok := true
		switch {
		case lw == "default":
			n.cur = n.def
		case lw == "fg=default":
			n.cur.Fg = n.def.Fg
		case lw == "bg=default":
			n.cur.Bg = n.def.Bg
		case lw == "push-default":
			n.def = d.cur
		case lw == "pop-default":
			n.def = n.base
		case lw == "set-default":
			n.def, n.base = d.cur, d.cur
		case lw == "noalign":
			n.align = atLeft
		case k == "align":
			n.align, ok = aligns[v]
		case lw == "nolist", lw == "list=on", lw == "list=focus", lw == "list=left-marker", lw == "list=right-marker":
			n.list, focus, list = lists[lw], lw == "list=focus", true
		case lw == "norange":
			n.rng = 0
		case k == "range":
			kind, arg, _ := strings.Cut(w[len("range="):], "|")
			if kind = strings.ToLower(kind); !ranges[kind] {
				ok = false
				break
			}
			n.ranges = append(n.ranges, Range{Kind: kind, Arg: arg})
			n.rng = len(n.ranges)
		case k == "fill":
			var st render.Style
			ok = d.word(&st, "bg="+v)
			n.fill = &st.Bg
		default:
			ok = d.word(&n.cur, lw)
		}
		if !ok {
			return
		}
	}
	if n.list != atLeft {
		n.listed, n.listAlign = true, n.align
	}
	switch at := len(d.cells[inList]); {
	case focus && n.focus < 0:
		n.focus, n.focusEnd = at, -1
	case list && !focus && n.focus >= 0 && n.focusEnd < 0:
		n.focusEnd = at
	}
	*d = n
}

var (
	lists  = map[string]region{"nolist": atLeft, "list=on": inList, "list=focus": inList, "list=left-marker": markLeft, "list=right-marker": markRight}
	ranges = map[string]bool{"left": true, "right": true, "window": true, "pane": true, "session": true, "user": true, "control": true}
)

// rowDrawer copies regions onto row y, remembering which range each column
// is of.
type rowDrawer struct {
	f     *render.Frame
	y     int
	owner []int
}

// put copies n of cells, from the from'th on, to column x. A wide
// character only half of which falls inside shows blank.
func (r *rowDrawer) put(x int, cells []formatCell, from, n int) {
	for i, c := range cells[from : from+n] {
		if x+i < 0 || x+i >= r.f.W {
			continue
		}
		r.owner[x+i] = c.rng
		switch {
		case c.width == 0 && i > 0:
			continue // drawn with its character
		case c.width == 0, c.width == 2 && i == n-1:
			c.text, c.width = " ", 1
		}
		r.f.Set(x+i, r.y, render.Cell{Text: c.text, Width: c.width, Style: c.style})
	}
}

// draw lays the regions out across row y: the left, what follows the list
// and the right at their ends, the list and the middle between them.
// When they don't fit, the middle gives way first, then the list, the
// right and what follows the list, and the left last; the left loses its
// end, the right its beginning and the middle both. An absolutely centred
// list takes no part in that: it covers the others.
//
// Unlike tmux, a list aligned right with no room left for it doesn't take
// the right with it.
func (d *formatter) draw(f *render.Frame, y int) []Range {
	st := d.base
	if d.fill != nil {
		st = render.Style{Bg: *d.fill}
	}
	f.Fill(0, y, f.W, 1, render.Cell{Text: " ", Width: 1, Style: st})
	var w [regionCount]int
	for r := range w {
		w[r] = len(d.cells[r])
	}
	over := w[atLeft] + w[atCentre] + w[atRight] + w[afterList] - f.W
	floats := d.listAlign == atAbsolute
	if floats {
		w[inList] = min(w[inList], f.W)
	} else {
		over += w[inList]
	}
	for _, r := range []region{atCentre, inList, atRight, afterList, atLeft} {
		if over > 0 && (r != inList || !floats) {
			cut := min(over, w[r])
			w[r] -= cut
			over -= cut
		}
	}
	x := [regionCount]int{atRight: f.W - w[atRight], atAbsolute: (f.W - w[atAbsolute]) / 2}
	lo, hi := w[atLeft], x[atRight] // what the middle has
	switch d.listAlign {
	case atRight:
		x[afterList] = hi - w[afterList]
		x[inList] = x[afterList] - w[inList]
		hi = x[inList]
	case atCentre:
		x[inList] = lo + (hi-lo)/2 - w[inList]/2
		x[afterList] = x[inList] + w[inList]
		x[atCentre] = x[inList] - w[atCentre]
	case atAbsolute:
		x[inList] = (f.W - w[inList]) / 2
		x[afterList] = x[inList] + w[inList]
	default:
		x[inList] = lo
		x[afterList] = lo + w[inList]
		lo = x[afterList] + w[afterList]
	}
	if d.listAlign != atCentre || w[inList] == 0 {
		x[atCentre] = lo + (hi-lo)/2 - w[atCentre]/2
	}
	r := rowDrawer{f, y, make([]int, f.W)}
	r.put(0, d.cells[atLeft], 0, w[atLeft])
	r.put(x[atRight], d.cells[atRight], len(d.cells[atRight])-w[atRight], w[atRight])
	r.put(x[atCentre], d.cells[atCentre], (len(d.cells[atCentre])-w[atCentre])/2, w[atCentre])
	r.put(x[afterList], d.cells[afterList], 0, w[afterList])
	d.drawList(&r, x[inList], w[inList])
	r.put(x[atAbsolute], d.cells[atAbsolute], 0, w[atAbsolute])
	return d.spans(r.owner)
}

// drawList draws the window list in the w columns from x: all of it if it
// fits, else the part around the current window, with the markers where it
// goes on, each only if a column is left beside it.
func (d *formatter) drawList(r *rowDrawer, x, w int) {
	cells := d.cells[inList]
	from := 0
	if w < len(cells) {
		if d.focus >= 0 {
			end := d.focusEnd
			if end < 0 {
				end = len(cells)
			}
			from = min(max(d.focus+(end-d.focus)/2-w/2, 0), len(cells)-w)
		}
		if m := d.cells[markLeft]; from > 0 && w > len(m) {
			r.put(x, m, 0, len(m))
			x, w, from = x+len(m), w-len(m), from+len(m)
		}
		if m := d.cells[markRight]; from+w < len(cells) && w > len(m) {
			w -= len(m)
			r.put(x+w, m, 0, len(m))
		}
	}
	r.put(x, cells, from, w)
}

// spans is the ranges as drawn, left to right: one for each run of columns
// of the same range.
func (d *formatter) spans(owner []int) []Range {
	var out []Range
	for x := 0; x < len(owner); {
		end := x + 1
		for end < len(owner) && owner[end] == owner[x] {
			end++
		}
		if o := owner[x]; o > 0 {
			r := d.ranges[o-1]
			r.Start, r.End = x, end
			out = append(out, r)
		}
		x = end
	}
	return out
}
