package client

import (
	"fmt"
	"log"
	"math"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/RESPRiT/trex/internal/options"
	"github.com/RESPRiT/trex/internal/render"
	"github.com/RESPRiT/trex/internal/status"
)

// Expanding formats for show: the status line's (status-format) and
// display-message's. It is condParser's grammar with what a condition
// refuses: styles (#[...], left for internal/status to draw), the short
// names (#S), every option and the variables below, the time (strftime's
// %H), and
//
//   - #{E:x} and #{T:x}: x's value expanded again, with the time for T;
//   - #{W:all,current}: all for each window, current for the current one;
//   - #{=n:x}, #{=/n/mark:x}, #{pn:x}: cut or padded to n columns;
//   - #{s/pattern/text/flags:x}, #{b:x}, #{d:x}, #{l:x}, #{n:x}, #{w:x},
//     #{q/h:x}: substituted, base name, directory, literal, length, width,
//     #s doubled;
//   - #{<:a,b} and its like, and #{e|+|f|2:a,b}: comparison, arithmetic.
//
// Several go together with a ; between them. What trex doesn't have
// expands to nothing, as an unknown variable does in tmux, and is said once
// in show-messages. #(...) is never run. Measured from tmux 3.8, as
// condFormat is.

// barFormat is the state of such an expansion, nil in a condParser that
// judges a condition.
type barFormat struct {
	m     *status.Model
	timed bool   // text read from an option has the time put in
	win   int    // the window formats are about, an index into the view's, -1 for none
	last  string // loop_last_flag, "" outside a loop
	depth int
	run   *barRun
}

// barRun is what one expansion shares.
type barRun struct {
	now   time.Time
	items int  // #{...}s expanded so far (maxBarItems)
	bytes int  // and how much text they gave (maxBarBytes)
	clock bool // the time was used, so the result changes by itself
	live  bool // and so was what isn't in a barKey, so it may change at any time
	note  func(string)
	text  string // the result
}

const (
	// maxBarItems and maxBarBytes bound an expansion: an option that names
	// itself twice would otherwise double the work at each of maxCondDepth
	// levels.
	maxBarItems = 50_000
	maxBarBytes = 4 << 20
	// maxBarPad is the most columns #{p:...} pads to.
	maxBarPad = 4096
)

// shortNames are the variables behind tmux's short formats.
var shortNames = map[byte]string{
	'D': "pane_id", 'F': "window_flags", 'H': "host", 'h': "host_short", 'I': "window_index",
	'P': "pane_index", 'S': "session_name", 'T': "pane_title", 'W': "window_name",
}

// expandBar is s expanded for trex's window as m has it, styles left in.
func (c *Client) expandBar(s string, m *status.Model) *barRun {
	return c.expandShown(s, m, c.win, c.focusedBlock(), c.noteBar)
}

// expandShown is s expanded for a window and a pane of it, note told of
// what is left out.
func (c *Client) expandShown(s string, m *status.Model, win, block string, note func(string)) *barRun {
	run := &barRun{now: c.now(), note: note}
	bar := barFormat{m: m, timed: true, win: windowIndex(c.view.Windows, win), run: run}
	p := &condParser{c: c, block: block, bar: &bar}
	text, err := p.nested(bar, p.block, s, true)
	if err != nil {
		note(err.Error())
	}
	run.text = text
	return run
}

// expandText is s expanded for block's pane and window, trex's own for one
// not in the view, without styles: a message, or a prompt's words.
func (c *Client) expandText(s, block string) string {
	if !strings.ContainsAny(s, "#%") {
		return s
	}
	win := c.win
	if w := c.windowOf(block); w != nil {
		win = w.WindowID
	}
	m := c.windowsModel()
	return status.Plain(c.expandShown(s, &m, win, block, func(s string) { log.Printf("format: %s", s) }).text)
}

// noteBar says msg, what trex leaves out of the status line, in
// show-messages and the log, the first time only.
func (c *Client) noteBar(msg string) {
	if c.bar.noted[msg] || len(c.bar.noted) >= maxBarNotes {
		return
	}
	if c.bar.noted == nil {
		c.bar.noted = map[string]bool{}
	}
	c.bar.noted[msg] = true
	c.addConfigMessages([]confMsg{{text: "status line: " + msg, skip: true}})
}

// maxBarNotes is the most different things noteBar says.
const maxBarNotes = 50

// nested expands s with bar's state for block, the time put in first if
// asked. An error is for the whole of s.
func (p *condParser) nested(bar barFormat, block, s string, asOption bool) (string, error) {
	if bar.depth++; bar.depth > maxCondDepth {
		return "", unsupportedf("format nested too deep (more than %d)", maxCondDepth)
	}
	if asOption && bar.timed {
		if t := strftime(s, bar.run.now); t != s {
			s, bar.run.clock = t, true
		}
	}
	q := &condParser{c: p.c, block: block, s: s, bar: &bar, work: p.work}
	out, err := q.text(0, "")
	p.work = q.work
	return out, err
}

// sub expands a part of p's own text.
func (p *condParser) sub(s string) (string, error) {
	if !strings.Contains(s, "#") {
		return s, nil
	}
	return p.nested(*p.bar, p.block, s, false)
}

// formatEnd is where s first has one of stops outside its #{...}s and
// escapes, -1 if it doesn't.
func formatEnd(s, stops string) int {
	depth := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '#' && i+1 < len(s) && strings.IndexByte("{#,}", s[i+1]) >= 0 {
			if i++; s[i] == '{' {
				depth++
			}
			continue
		}
		switch {
		case depth == 0 && strings.IndexByte(stops, s[i]) >= 0:
			return i
		case depth > 0 && s[i] == '}':
			depth--
		}
	}
	return -1
}

// barHash reads what begins with the # at p.i, but for a #{.
func (p *condParser) barHash() string {
	rest := p.s[p.i:]
	n := 1
	for n < len(rest) && rest[n] == '#' {
		n++
	}
	if n < len(rest) && rest[n] == '[' {
		// A style, or an escaped one: internal/status tells them apart.
		p.i += n + 1
		if n%2 == 1 {
			p.styleEnd = len(p.s)
			if j := formatEnd(p.s[p.i:], "]"); j >= 0 {
				p.styleEnd = p.i + j
			}
		}
		return rest[:n+1]
	}
	if len(rest) == 1 {
		p.i++
		return "#"
	}
	switch rest[1] {
	case '#', ',', '}':
		p.i += 2
		return rest[1:2]
	case '(':
		p.i += shellEnd(rest)
		p.bar.run.note("#(...) not run: trex runs no shell command")
		return ""
	}
	if name := shortNames[rest[1]]; name != "" && p.i >= p.styleEnd {
		p.i += 2
		return p.barVar(name)
	}
	p.i++
	return "#"
}

// shellEnd is the length of the #(...) s begins with, the parentheses in
// it counted, or s's if it never ends.
func shellEnd(s string) int {
	depth := 0
	for i := 1; i < len(s); i++ {
		switch s[i] {
		case '(':
			depth++
		case ')':
			if depth--; depth == 0 {
				return i + 1
			}
		}
	}
	return len(s)
}

// skipItem leaves out the item whose inside starts at p.i, for err.
func (p *condParser) skipItem(at int, err error) {
	p.bar.run.note(err.Error())
	if j := formatEnd(p.s[at:], "}"); j >= 0 {
		p.i = at + j + 1
		return
	}
	p.unterminated, p.i = true, len(p.s)
}

// modifier is one of a #{...}'s modifiers, as #{=/3/..:x}'s = with 3 and
// .. for its arguments.
type modifier struct {
	op   string
	args []string
}

// splitModifiers splits a #{...}'s inside into its modifiers and what they
// apply to; none, and all of s, if it doesn't begin with one.
func splitModifiers(s string) ([]modifier, string) {
	var mods []modifier
	for rest := s; ; {
		m, n := readModifier(rest)
		if n == 0 {
			return nil, s
		}
		mods = append(mods, m)
		if rest[n] == ':' {
			return mods, rest[n+1:]
		}
		rest = rest[n+1:]
	}
}

// plainModifiers take no arguments; the letters of argModifiers may.
var plainModifiers = []string{"<=", ">=", "<", ">", "E", "T", "W", "P", "S", "L", "a", "b", "d", "l", "n", "w"}

const argModifiers = "=epsqmtcCNR"

// readModifier reads the modifier s begins with, up to the ; or : after
// it, and that one's index: 0 if s begins with none.
func readModifier(s string) (modifier, int) {
	for _, op := range plainModifiers {
		if n := len(op); len(s) > n && strings.HasPrefix(s, op) && (s[n] == ':' || s[n] == ';') {
			return modifier{op: op}, n
		}
	}
	if len(s) < 2 || strings.IndexByte(argModifiers, s[0]) < 0 {
		return modifier{}, 0
	}
	m, i := modifier{op: s[:1]}, 1
	switch ch := s[1]; {
	case ch == ':', ch == ';':
		return m, 1
	case ch == '-', ch >= '0' && ch <= '9', ch >= 'a' && ch <= 'z', ch >= 'A' && ch <= 'Z':
		j := formatEnd(s[i:], ":;")
		if j < 0 {
			return modifier{}, 0
		}
		m.args = []string{s[i : i+j]}
		return m, i + j
	default:
		for s[i] == ch {
			i++
			j := formatEnd(s[i:], string(ch)+":;")
			if j < 0 {
				return modifier{}, 0
			}
			m.args = append(m.args, s[i:i+j])
			i += j
		}
		return m, i
	}
}

// barItem expands the #{...} whose inside starts at p.i, one that isn't
// among those item reads itself.
func (p *condParser) barItem() (string, error) {
	j := formatEnd(p.s[p.i:], "}")
	if j < 0 {
		p.unterminated, p.i = true, len(p.s)
		return "", nil
	}
	in := p.s[p.i : p.i+j]
	p.i += j + 1
	mods, name := splitModifiers(in)
	for k := range mods {
		for i, a := range mods[k].args {
			v, err := p.sub(a)
			if err != nil {
				return "", err
			}
			mods[k].args[i] = v
		}
	}
	v, err := p.barValue(mods, name)
	if err != nil {
		return "", err
	}
	for _, m := range mods { // substitutions come before cuts, in any order
		if m.op == "s" {
			if v, err = p.substitute(v, m.args); err != nil {
				return "", err
			}
		}
	}
	v = shape(v, mods)
	if p.bar.run.bytes += len(v); p.bar.run.bytes > maxBarBytes {
		return "", fmt.Errorf("format too long (more than %d bytes)", maxBarBytes)
	}
	return v, nil
}

// shape applies the modifiers that depend on how wide v is.
func shape(v string, mods []modifier) string {
	arg := func(m modifier, i int) string {
		if i < len(m.args) {
			return m.args[i]
		}
		return ""
	}
	for _, m := range mods {
		if m.op == "=" {
			if n, err := strconv.Atoi(arg(m, 0)); err == nil {
				v = status.Trim(v, n, arg(m, 1))
			} else {
				v = ""
			}
		}
	}
	for _, m := range mods {
		if n, err := strconv.Atoi(arg(m, 0)); m.op == "p" && err == nil {
			v = status.Pad(v, max(min(n, maxBarPad), -maxBarPad))
		}
	}
	for _, m := range mods {
		switch m.op {
		case "n":
			return strconv.Itoa(len(v))
		case "w":
			return strconv.Itoa(status.Width(v))
		}
	}
	return v
}

// barValue is name's value under the modifiers that say what to look up or
// how to read it.
func (p *condParser) barValue(mods []modifier, name string) (string, error) {
	var expand, timed, literal, windows, base, dir, double bool
	for _, m := range mods {
		switch m.op {
		case "E":
			expand = true
		case "T":
			expand, timed = true, true
		case "l":
			literal = true
		case "W":
			windows = true
		case "b":
			base = true
		case "d":
			dir = true
		case "=", "p", "s", "n", "w":
		case "q":
			if len(m.args) != 1 || m.args[0] != "h" && m.args[0] != "e" {
				return "", unsupportedf("unsupported format: #{q:...}")
			}
			double = true
		case "<", ">", "<=", ">=", "e":
			return p.compute(m, name)
		default:
			return "", unsupportedf("unsupported format: #{%s:...}", m.op)
		}
	}
	switch {
	case literal:
		return unescape(name), nil
	case windows:
		return p.eachWindow(name)
	}
	var v string
	var err error
	if strings.Contains(name, "#{") {
		if v, err = p.sub(name); err != nil {
			return "", err
		}
	} else {
		v = p.barVar(name)
		if base && v != "" {
			v = path.Base(v)
		}
		if dir && v != "" {
			v = path.Dir(v)
		}
		if double {
			v = strings.ReplaceAll(v, "#", "##")
		}
	}
	if !expand {
		return v, nil
	}
	bar := *p.bar
	bar.timed = bar.timed || timed
	return p.nested(bar, p.block, v, true)
}

// unescape is #{l:...}'s text: #, and #} without their #.
func unescape(s string) string {
	return strings.NewReplacer("##", "#", "#,", ",", "#}", "}").Replace(s)
}

// eachWindow expands #{W:all,current} for each window of the view.
func (p *condParser) eachWindow(s string) (string, error) {
	all, current := s, s
	if j := formatEnd(s, ","); j >= 0 {
		all, current = s[:j], s[j+1:]
	}
	var b strings.Builder
	for i := range p.c.view.Windows {
		bar := *p.bar
		bar.win, bar.last = i, boolString(i == len(p.c.view.Windows)-1)
		f := all
		if p.bar.m.Windows[i].Active {
			f = current
		}
		v, err := p.nested(bar, p.c.view.Windows[i].FocusedBlockID, f, false)
		if err != nil {
			return "", err
		}
		b.WriteString(v)
	}
	return b.String(), nil
}

// substitute is #{s/pattern/text/flags:...}: every match of a regular
// expression in v replaced, \1 to \9 in text being its groups and \0 all
// of it.
func (p *condParser) substitute(v string, args []string) (string, error) {
	if len(args) < 2 {
		return "", unsupportedf("#{s/...} takes a pattern and a replacement")
	}
	fold := len(args) > 2 && strings.Contains(args[2], "i")
	re, err := regexCompile(args[0], len(v), fold, &p.work)
	if err != nil {
		return v, nil // tmux leaves the value as it is
	}
	text := strings.ReplaceAll(args[1], "$", "$$")
	for n := range 10 {
		d := strconv.Itoa(n)
		text = strings.ReplaceAll(text, `\`+d, "${"+d+"}")
	}
	return re.ReplaceAllString(v, text), nil
}

// compute is a comparison of two strings (#{<:a,b}) or an operation on two
// numbers (#{e|op|flags|digits:a,b}), "" for what aren't numbers.
func (p *condParser) compute(m modifier, s string) (string, error) {
	j := formatEnd(s, ",")
	if j < 0 {
		return "", nil
	}
	a, err := p.sub(s[:j])
	if err != nil {
		return "", err
	}
	b, err := p.sub(s[j+1:])
	if err != nil {
		return "", err
	}
	switch m.op {
	case "<":
		return boolString(a < b), nil
	case ">":
		return boolString(a > b), nil
	case "<=":
		return boolString(a <= b), nil
	case ">=":
		return boolString(a >= b), nil
	}
	return arithmetic(m.args, a, b), nil
}

func arithmetic(args []string, a, b string) string {
	x, errX := strconv.ParseFloat(a, 64)
	y, errY := strconv.ParseFloat(b, 64)
	if errX != nil || errY != nil || len(args) == 0 {
		return ""
	}
	digits, whole := 0, true
	if len(args) > 1 && strings.Contains(args[1], "f") {
		digits, whole = 2, false
	}
	if len(args) > 2 {
		n, err := strconv.Atoi(args[2])
		if err != nil {
			return ""
		}
		digits = max(min(n, 20), 0)
	}
	if whole {
		x, y = math.Trunc(x), math.Trunc(y)
	}
	var r float64
	switch args[0] {
	case "+":
		r = x + y
	case "-":
		r = x - y
	case "*":
		r = x * y
	case "/":
		r = x / y
	case "m", "%":
		r = math.Mod(x, y)
	case "==":
		return boolString(x == y)
	case "!=":
		return boolString(x != y)
	case "<":
		return boolString(x < y)
	case ">":
		return boolString(x > y)
	case "<=":
		return boolString(x <= y)
	case ">=":
		return boolString(x >= y)
	default:
		return ""
	}
	if math.IsNaN(r) || math.IsInf(r, 0) {
		return "" // tmux gives a meaningless number for a division by zero
	}
	if whole {
		r = math.Trunc(r)
	}
	return strconv.FormatFloat(r+0, 'f', digits, 64)
}

// barVar is a variable's or an option's value, "" and a note for one trex
// doesn't have. What programs and other clients name (sessions, windows,
// panes) is escaped: unlike in tmux, a name can't restyle the row.
func (p *condParser) barVar(name string) string {
	c, bar := p.c, p.bar
	if name == "" {
		return ""
	}
	if userOption(name) {
		return c.opt.String(name)
	}
	if bar.win >= 0 && bar.win < len(bar.m.Windows) {
		if v, ok := p.windowVar(name); ok {
			return v
		}
	}
	switch name {
	case "session_name":
		return status.Escape(status.Clip(bar.m.Session, c.w))
	case "session_windows":
		return strconv.Itoa(len(c.view.Windows))
	case "client_width":
		return strconv.Itoa(c.w)
	case "client_height":
		return strconv.Itoa(c.h)
	case "client_prefix":
		return boolString(c.table == "prefix")
	case "client_key_table":
		return c.table
	case "client_tty":
		return c.opts.tty
	case "server_host":
		return serverHost
	case "loop_last_flag":
		return bar.last
	case "host", "host_short":
		return c.condVar(name, p.block)
	case "pane_in_mode", "pane_floating_flag", "alternate_on", "mouse_any_flag", "pane_id", "pane_index", "pane_title", "pane_current_command":
		bar.run.live = true
	}
	switch name {
	case "pane_in_mode", "pane_floating_flag", "alternate_on", "mouse_any_flag":
		return c.condVar(name, p.block)
	case "pane_id":
		return p.block
	case "pane_index":
		if w := c.windowOf(p.block); w != nil {
			if i := slices.Index(paneOrder(w), p.block); i >= 0 {
				return strconv.Itoa(c.paneNumbers().shown(i))
			}
		}
		return ""
	case "pane_title":
		if pn := c.pane(p.block); pn != nil {
			if t, err := pn.Term.Title(); err == nil {
				return status.Escape(status.Clip(render.TitleText(t), c.w))
			}
		}
		return ""
	case "pane_current_command":
		return status.Escape(status.Clip(c.procName(p.block), c.w))
	case "window_bigger", "window_offset_x", "window_offset_y", "pane_synchronized", "session_many_attached":
		return "0"
	}
	if v, ok := c.optionVar(name); ok {
		return v
	}
	bar.run.note("#{" + shorten(name) + "} is empty: trex doesn't have it")
	return ""
}

// windowVar is one of the variables about the window formats are about.
func (p *condParser) windowVar(name string) (string, bool) {
	i, m := p.bar.win, p.bar.m
	s := &m.Windows[i]
	switch name {
	case "window_index":
		return strconv.Itoa(m.Base + i), true
	case "window_name":
		return status.Escape(status.Clip(s.Label, p.c.w)), true
	case "window_id":
		p.bar.run.live = true
		return p.c.view.Windows[i].WindowID, true
	case "window_flags", "window_raw_flags":
		return s.Flags(), true
	case "window_active":
		return boolString(s.Active), true
	case "window_last_flag":
		return boolString(s.Last && !s.Active), true
	case "window_bell_flag":
		return boolString(s.Bell && !s.Active), true
	case "window_zoomed_flag":
		return boolString(s.Zoomed), true
	case "window_start_flag":
		return boolString(i == 0), true
	case "window_end_flag":
		return boolString(i == len(m.Windows)-1), true
	case "window_activity_flag", "window_silence_flag", "window_marked_flag":
		return "0", true // trex has none of these
	case "window_panes":
		p.bar.run.live = true
		return strconv.Itoa(len(paneOrder(&p.c.view.Windows[i]))), true
	}
	return "", false
}

// optionVar is an option's value as a variable: a flag's as 1 or 0, an
// array's elements with spaces between them, or one of them (name[0]).
func (c *Client) optionVar(name string) (string, bool) {
	name, index, indexed := strings.Cut(name, "[")
	d, err := options.Lookup(name)
	if err != nil || d.Name != name || indexed && !d.Array {
		return "", false
	}
	switch {
	case indexed:
		n, err := strconv.ParseUint(strings.TrimSuffix(index, "]"), 10, 32)
		if err != nil {
			return "", false
		}
		for _, e := range c.opt.Elems(name) {
			if e.Index == n {
				return e.Value, true
			}
		}
		return "", true
	case d.Array:
		return strings.Join(c.opt.Array(name), " "), true
	case d.Type == options.Flag:
		return boolString(c.opt.Flag(name)), true
	}
	return c.opt.String(name), true
}
