package client

import (
	"fmt"
	"log"
	"math"
	"os"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	uv "github.com/charmbracelet/ultraviolet"
	"go.mitchellh.com/libghostty"

	"ysun.co/trex/internal/command"
	"ysun.co/trex/internal/hosts"
	"ysun.co/trex/internal/keys"
	"ysun.co/trex/internal/options"
	"ysun.co/trex/internal/render"
	"ysun.co/trex/internal/status"
)

// tmux's formats, measured from tmux 3.8: literal text, with ## for #, #,
// for a comma and #} for a brace; styles (#[...]), left for internal/status
// to draw; the short names (#S); and #{...} holding a variable, an option,
// or one of these, several modifiers going together with a ; between them:
//
//   - #{?cond,a,b} and its chain #{?c1,a,c2,b,...,else}, a condition
//     being a variable's name or a format;
//   - #{||:a,b,...}, #{&&:a,b,...}, #{!:a}, #{!!:a}, #{==:a,b}, #{<:a,b}
//     and their like, #{m/ri:pattern,string} and #{e|+|f|2:a,b};
//   - #{E:x} and #{T:x}: x's value expanded again, with the time for T;
//   - #{W:all,current}: all for each window, current for the current one;
//   - #{=n:x}, #{=/n/mark:x}, #{pn:x}: cut or padded to n columns;
//   - #{s/pattern/text/flags:x}, #{b:x}, #{d:x}, #{l:x}, #{n:x}, #{w:x},
//     #{q/h:x}: substituted, base name, directory, literal, length, width,
//     #s doubled.
//
// What trex doesn't have expands to nothing, as an unknown variable does in
// tmux, and is said once in show-messages. #(...) is never run.

// format is an expansion about a pane and its window.
type format struct {
	c     *Client // nil for a %if judged before there is one
	run   *formatRun
	block string
	win   int    // an index into the view's windows, -1 for none
	last  string // loop_last_flag, "" outside a loop
	timed bool   // an option's text has the time put in
	style bool   // inside #[...], where #D is no short name
	depth int
}

// formatRun is what one expansion shares.
type formatRun struct {
	model *status.Model // made when first needed
	now   time.Time
	clock bool // the time was used, so the result changes by itself
	items int  // #{...}s expanded so far
}

// maxFormatDepth and maxFormatItems bound an expansion: an option that
// names itself never ends, and one that does twice doubles the work at
// each level.
const (
	maxFormatDepth = 100
	maxFormatItems = 50_000
	// maxFormatPad is the most columns #{p:...} pads to.
	maxFormatPad = 4096
)

// shortNames are the variables behind tmux's short formats.
var shortNames = map[byte]string{
	'D': "pane_id", 'F': "window_flags", 'H': "host", 'h': "host_short", 'I': "window_index",
	'P': "pane_index", 'S': "session_name", 'T': "pane_title", 'W': "window_name",
}

// newFormat is an expansion about block and its window, or trex's window
// for a block not in the view.
func (c *Client) newFormat(block string) format {
	f := format{c: c, run: &formatRun{now: time.Now()}, block: block, win: -1}
	if c != nil && c.sessionState != nil {
		f.run.now = c.now()
		win := c.win
		if w := c.windowOf(block); w != nil {
			win = w.WindowID
		}
		f.win = windowIndex(c.view.Windows, win)
	}
	return f
}

// formatTrue reports whether s is true about block, as tmux's if-shell -F
// judges it: its expansion is neither empty nor starts with 0.
func (c *Client) formatTrue(s, block string) bool {
	v := c.newFormat(block).expand(s)
	return v != "" && v[0] != '0'
}

// expandText is s expanded about block, with the time and without styles: a
// message, or a prompt's words.
func (c *Client) expandText(s, block string) string {
	if !strings.ContainsAny(s, "#%") {
		return s
	}
	f := c.newFormat(block)
	f.timed = true
	return status.Plain(f.option(s))
}

// note says msg, what trex leaves out of a format, in show-messages and the
// log, the first time only.
func (f format) note(msg string) {
	switch c := f.c; {
	case c == nil:
		log.Printf("format: %s", msg)
	case !c.formatNotes[msg] && len(c.formatNotes) < maxFormatNotes:
		c.formatNotes[msg] = true
		c.addConfigMessages([]confMsg{{text: "format: " + msg, skip: true}})
	}
}

// maxFormatNotes is the most different things note says.
const maxFormatNotes = 50

func boolString(v bool) string {
	if v {
		return "1"
	}
	return "0"
}

// truth is an operator argument's truth: neither empty nor "0".
func truth(s string) bool { return s != "" && s != "0" }

// option is an option's text expanded, the time put in first if asked.
func (f format) option(s string) string {
	if f.timed {
		if t := strftime(s, f.run.now); t != s {
			s, f.run.clock = t, true
		}
	}
	return f.expand(s)
}

// expand is s expanded. An unterminated #{ ends it: what came before it
// stands.
func (f format) expand(s string) string {
	if strings.IndexByte(s, '#') < 0 {
		return s
	}
	if f.depth++; f.depth > maxFormatDepth {
		f.note("a format is nested too deep")
		return ""
	}
	var b strings.Builder
	for s != "" {
		i := strings.IndexByte(s, '#')
		if i < 0 {
			i = len(s)
		}
		b.WriteString(s[:i])
		if s = s[i:]; s == "" {
			break
		}
		n := 1 // the #s together
		for n < len(s) && s[n] == '#' {
			n++
		}
		switch {
		case n < len(s) && s[n] == '[':
			// A style, or an escaped one: internal/status tells them apart.
			b.WriteString(s[:n+1])
			if s = s[n+1:]; n%2 == 1 {
				end := formatEnd(s, "]")
				if end < 0 {
					end = len(s)
				}
				in := f
				in.style = true
				b.WriteString(in.expand(s[:end]))
				s = s[end:]
			}
		case len(s) == 1:
			b.WriteByte('#')
			s = ""
		case strings.IndexByte("#,}", s[1]) >= 0:
			b.WriteByte(s[1])
			s = s[2:]
		case s[1] == '{':
			end := formatEnd(s[2:], "}")
			if end < 0 {
				return b.String()
			}
			b.WriteString(f.item(s[2 : 2+end]))
			s = s[3+end:]
		case s[1] == '(':
			f.note("#(...) not supported in Trex")
			s = s[shellEnd(s):]
		case shortNames[s[1]] != "" && !f.style:
			b.WriteString(f.variable(shortNames[s[1]]))
			s = s[2:]
		default:
			b.WriteByte('#')
			s = s[1:]
		}
	}
	return b.String()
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

// formatArgs splits an item's text at its commas.
func formatArgs(s string) []string {
	var args []string
	for {
		i := formatEnd(s, ",")
		if i < 0 {
			return append(args, s)
		}
		args = append(args, s[:i])
		s = s[i+1:]
	}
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

// item expands a #{...}'s inside.
func (f format) item(s string) string {
	if f.run.items++; f.run.items > maxFormatItems {
		return ""
	}
	if strings.HasPrefix(s, "?") {
		return f.choose(formatArgs(s[1:]))
	}
	mods, name := splitModifiers(s)
	for k := range mods {
		for i, a := range mods[k].args {
			mods[k].args[i] = f.expand(a)
		}
	}
	v := f.value(mods, name)
	for _, m := range mods { // substitutions come before cuts, in any order
		if m.op == "s" {
			v = substitute(v, m)
		}
	}
	return shape(v, mods)
}

// choose is #{?...}: each condition with its value, then perhaps the value
// for none true.
func (f format) choose(args []string) string {
	for len(args) > 1 {
		cond := args[0]
		if strings.Contains(cond, "#") {
			cond = f.expand(cond)
		} else {
			cond = f.variable(cond)
		}
		if truth(cond) {
			return f.expand(args[1])
		}
		args = args[2:]
	}
	if len(args) == 1 {
		return f.expand(args[0])
	}
	return ""
}

// modifier is one of a #{...}'s modifiers, as #{=/3/..:x}'s = with 3 and
// .. for its arguments.
type modifier struct {
	op   string
	args []string
}

func (m modifier) arg(i int) string {
	if i < len(m.args) {
		return m.args[i]
	}
	return ""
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
var plainModifiers = []string{
	"||", "&&", "!!", "!=", "==", "<=", ">=", "!", "<", ">",
	"E", "T", "W", "P", "S", "L", "a", "b", "d", "l", "n", "w",
}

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

// value is name's value under the modifiers that say what to look up or how
// to read it.
func (f format) value(mods []modifier, name string) string {
	has := map[string]bool{}
	for _, m := range mods {
		switch has[m.op] = true; m.op {
		case "E", "T", "l", "W", "b", "d", "=", "p", "s", "n", "w":
		case "q":
			if a := m.arg(0); a != "h" && a != "e" {
				f.note("#{q:...} not supported in Trex")
				return ""
			}
		case "||", "&&", "!", "!!", "==", "!=", "<", ">", "<=", ">=", "m", "e":
			return f.compute(m, name)
		default:
			f.note("#{" + m.op + ":...} not supported in Trex")
			return ""
		}
	}
	switch {
	case has["l"]:
		return strings.NewReplacer("##", "#", "#,", ",", "#}", "}").Replace(name)
	case has["W"]:
		return f.eachWindow(name)
	}
	var v string
	if strings.Contains(name, "#{") {
		v = f.expand(name)
	} else {
		v = f.variable(name)
		if has["b"] && v != "" {
			v = path.Base(v)
		}
		if has["d"] && v != "" {
			v = path.Dir(v)
		}
		if has["q"] {
			v = strings.ReplaceAll(v, "#", "##")
		}
	}
	if !has["E"] && !has["T"] {
		return v
	}
	f.timed = f.timed || has["T"]
	return f.option(v)
}

// shape applies the modifiers that depend on how wide v is.
func shape(v string, mods []modifier) string {
	for _, m := range mods {
		if m.op == "=" {
			if n, err := strconv.Atoi(m.arg(0)); err == nil {
				v = status.Trim(v, n, m.arg(1))
			} else {
				v = ""
			}
		}
	}
	for _, m := range mods {
		if n, err := strconv.Atoi(m.arg(0)); m.op == "p" && err == nil {
			v = status.Pad(v, max(min(n, maxFormatPad), -maxFormatPad))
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

// eachWindow expands #{W:all,current} for each window of the view.
func (f format) eachWindow(s string) string {
	if f.win < 0 {
		return ""
	}
	all, current := s, s
	if j := formatEnd(s, ","); j >= 0 {
		all, current = s[:j], s[j+1:]
	}
	var b strings.Builder
	ws := f.c.view.Windows
	for i := range ws {
		w := f
		w.win, w.block, w.last = i, ws[i].FocusedBlockID, boolString(i == len(ws)-1)
		if f.windows()[i].Active {
			b.WriteString(w.expand(current))
		} else {
			b.WriteString(w.expand(all))
		}
	}
	return b.String()
}

// substitute is #{s/pattern/text/flags:...}: every match of a regular
// expression in v replaced, \1 to \9 in text being its groups and \0 all of
// it.
func substitute(v string, m modifier) string {
	re, err := formatRegexp(m.arg(0), strings.Contains(m.arg(2), "i"))
	if len(m.args) < 2 || err != nil {
		return v
	}
	text := strings.ReplaceAll(m.arg(1), "$", "$$")
	for n := range 10 {
		d := strconv.Itoa(n)
		text = strings.ReplaceAll(text, `\`+d, "${"+d+"}")
	}
	return re.ReplaceAllString(v, text)
}

func formatRegexp(pat string, fold bool) (*regexp.Regexp, error) {
	if fold {
		pat = "(?i)" + pat
	}
	return regexp.Compile(pat)
}

// compute is an operator's result: on the truth of its arguments, on two
// strings, the second running to the end, or on two numbers.
func (f format) compute(m modifier, s string) string {
	switch m.op {
	case "||", "&&":
		and := m.op == "&&"
		for _, a := range formatArgs(s) {
			if truth(f.expand(a)) != and {
				return boolString(!and)
			}
		}
		return boolString(and)
	case "!", "!!":
		return boolString(truth(f.expand(s)) == (m.op == "!!"))
	}
	j := formatEnd(s, ",")
	if j < 0 {
		return ""
	}
	a, b := f.expand(s[:j]), f.expand(s[j+1:])
	switch m.op {
	case "==":
		return boolString(a == b)
	case "!=":
		return boolString(a != b)
	case "<":
		return boolString(a < b)
	case ">":
		return boolString(a > b)
	case "<=":
		return boolString(a <= b)
	case ">=":
		return boolString(a >= b)
	case "m":
		pat := a
		if !strings.Contains(m.arg(0), "r") {
			pat = globRegexp(a)
		}
		re, err := formatRegexp(pat, strings.Contains(m.arg(0), "i"))
		return boolString(err == nil && re.MatchString(b))
	}
	return arithmetic(m, a, b)
}

// globRegexp is a shell pattern as a regular expression, as tmux's fnmatch
// reads it: * and ? match a / and a leading . too.
func globRegexp(pat string) string {
	var b strings.Builder
	b.WriteString(`(?s)\A`)
	for i := 0; i < len(pat); i++ {
		switch ch := pat[i]; {
		case ch == '*':
			b.WriteString(".*")
		case ch == '?':
			b.WriteByte('.')
		case ch == '[':
			n := bracketLen(pat[i:])
			set := pat[i+1 : i+n]
			if not, ok := strings.CutPrefix(set, "!"); ok {
				set = "^" + not
			}
			b.WriteString("[" + set)
			i += n - 1
		default:
			if ch == '\\' && i+1 < len(pat) {
				i++
			}
			_, n := utf8.DecodeRuneInString(pat[i:])
			b.WriteString(regexp.QuoteMeta(pat[i : i+n]))
			i += n - 1
		}
	}
	return b.String() + `\z`
}

// bracketLen is the length of the bracket expression s begins with, all of
// s if nothing closes it (which then doesn't compile, and matches nothing).
func bracketLen(s string) int {
	i := 1
	if i < len(s) && (s[i] == '!' || s[i] == '^') {
		i++
	}
	if i < len(s) && s[i] == ']' {
		i++
	}
	for ; i < len(s); i++ {
		switch {
		case s[i] == ']':
			return i + 1
		case s[i] == '\\':
			i++
		case strings.HasPrefix(s[i:], "[:"):
			if n := strings.Index(s[i+2:], ":]"); n >= 0 {
				i += n + 3
			}
		}
	}
	return len(s)
}

// arithmetic is #{e|op|flags|digits:a,b}, "" for what aren't numbers.
func arithmetic(m modifier, a, b string) string {
	x, errX := strconv.ParseFloat(a, 64)
	y, errY := strconv.ParseFloat(b, 64)
	if errX != nil || errY != nil {
		return ""
	}
	digits, whole := 0, true
	if strings.Contains(m.arg(1), "f") {
		digits, whole = 2, false
	}
	if len(m.args) > 2 {
		n, err := strconv.Atoi(m.arg(2))
		if err != nil {
			return ""
		}
		digits = max(min(n, 20), 0)
	}
	if whole {
		x, y = math.Trunc(x), math.Trunc(y)
	}
	var r float64
	switch m.arg(0) {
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
		return ""
	}
	if whole {
		r = math.Trunc(r)
	}
	return strconv.FormatFloat(r+0, 'f', digits, 64)
}

// serverHost is #{server_host}. A package variable, as a config's %if is
// judged before there is a client.
var serverHost string

// SetServerHost sets #{server_host}: the label, or host in an address, of
// the server trex attaches to, "" for a local socket. The status line shows
// it after the session's name. Call it before LoadConfig, whose %if reads it.
func SetServerHost(host string) { serverHost = host }

// statusSession is the session's name in the status line: its label, then
// @ and the server's host if it isn't this machine's, as trex attach takes
// it for a host in the list.
//
// TODO: switching servers in place needs the host on the Client, not here.
func statusSession(label string) string {
	if serverHost == "" {
		return label
	}
	return hosts.JoinTarget(label, serverHost)
}

// windows are the windows as the status line has them.
func (f format) windows() []status.Window {
	if f.run.model == nil {
		m := f.c.windowsModel()
		f.run.model = &m
	}
	return f.run.model.Windows
}

// variable is a variable's or an option's value, "" and a note for one trex
// doesn't have. What programs and other clients name (sessions, windows,
// panes) is escaped: unlike in tmux, a name can't restyle the row.
func (f format) variable(name string) string {
	c := f.c
	switch name {
	case "":
		return ""
	case "host", "host_short":
		h, _ := os.Hostname()
		if name == "host_short" {
			h, _, _ = strings.Cut(h, ".")
		}
		return h
	case "server_host":
		return serverHost
	case "version":
		return strings.TrimPrefix(options.TmuxVersion, "tmux ")
	case "loop_last_flag":
		return f.last
	case "window_bigger", "window_offset_x", "window_offset_y", "session_many_attached",
		"window_activity_flag", "window_silence_flag", "window_marked_flag",
		"pane_marked", "pane_modal_flag":
		return "0" // trex has none of these
	case "prompt_flags":
		return ""
	}
	if c == nil {
		f.note("#{" + name + "} is empty: there is no client yet")
		return ""
	}
	if strings.HasPrefix(name, "@") {
		return c.opt.String(name)
	}
	if v, ok := f.sessionVar(name); ok {
		return v
	}
	if v, ok := f.optionVar(name); ok {
		return v
	}
	if !utf8.ValidString(name) || len(name) > maxShownFormat {
		name = "..."
	}
	f.note("#{" + name + "} not supported in Trex")
	return ""
}

// maxShownFormat is the most bytes of an unknown name a note shows.
const maxShownFormat = 200

// sessionVar is one of the variables about the client, its session, the
// format's window or its pane.
func (f format) sessionVar(name string) (string, bool) {
	c := f.c
	switch name {
	case "client_tty":
		return c.opts.tty, true
	case "client_colours":
		if c.opts.Truecolor {
			return "16777216", true
		}
		return "256", true
	case "current_file":
		return c.confFile, true
	case "client_width":
		return strconv.Itoa(c.w), true
	case "client_height":
		return strconv.Itoa(c.h), true
	case "client_prefix":
		return boolString(c.table == "prefix"), true
	case "client_key_table":
		return c.table, true
	}
	if c.sessionState == nil {
		return "", false
	}
	switch name {
	case "session_name":
		return c.shownName(statusSession(c.view.Label)), true
	case "session_windows":
		return strconv.Itoa(len(c.view.Windows)), true
	}
	if v, ok := f.windowVar(name); ok {
		return v, true
	}
	return f.paneVar(name)
}

// shownName is a name programs or other clients chose, for a format.
func (c *Client) shownName(s string) string { return status.Escape(status.Clip(s, c.w)) }

// windowVar is one of the variables about the format's window.
func (f format) windowVar(name string) (string, bool) {
	if f.win < 0 || !strings.HasPrefix(name, "window_") {
		return "", false
	}
	w, s := &f.c.view.Windows[f.win], &f.windows()[f.win]
	switch name {
	case "window_index":
		return strconv.Itoa(f.c.windowNumbers().shown(f.win)), true
	case "window_name":
		return f.c.shownName(s.Label), true
	case "window_id":
		return w.WindowID, true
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
		return boolString(f.win == 0), true
	case "window_end_flag":
		return boolString(f.win == len(f.windows())-1), true
	case "window_panes":
		return strconv.Itoa(len(paneOrder(w))), true
	case "window_program_status":
		return f.c.windowProgramStatus(w), true
	}
	return "", false
}

// paneVar is one of the variables about the format's pane, "" without one.
func (f format) paneVar(name string) (string, bool) {
	c, block := f.c, f.block
	p := c.pane(block)
	switch name {
	case "pane_id":
		return block, true
	case "pane_index":
		if w := c.windowOf(block); w != nil {
			if i := slices.Index(paneOrder(w), block); i >= 0 {
				return strconv.Itoa(c.paneNumbersIn(w.WindowID).shown(i)), true
			}
		}
		return "", true
	case "pane_title":
		if b := c.blockOf(block); b != nil && !isDefaultBlockLabel(b) {
			return c.shownName(b.Label), true
		}
		if p != nil {
			if t, err := p.Term.Title(); err == nil {
				return c.shownName(render.TitleText(t)), true
			}
		}
		return "", true
	case "pane_current_command":
		return c.shownName(c.procName(block)), true
	case "pane_program_status":
		return c.program(c.blockOf(block)).state, true
	case "pane_program_kind":
		return c.program(c.blockOf(block)).kind, true
	case "pane_program_progress":
		return c.program(c.blockOf(block)).progress, true
	case "pane_in_mode":
		if block == "" {
			return "", true
		}
		return boolString(c.paneModes[block] != nil), true
	case "copy_cursor_word":
		if m, ok := c.paneModes[block].(*copyMode); ok && !m.closed {
			return m.v.WordAtCursor(), true
		}
		return "", true
	case "pane_floating_flag":
		if block == "" {
			return "", true
		}
		return boolString(c.isFloating(block)), true
	case "pane_synchronized":
		return boolString(f.options().Flag("synchronize-panes")), true
	case "alternate_on":
		if p == nil {
			return "", true
		}
		s, err := p.Term.ActiveScreen()
		return boolString(err == nil && s == libghostty.ScreenAlternate), true
	case "mouse_any_flag":
		if p == nil {
			return "", true
		}
		// Asked of the oracle (wouldReport) as a left press, which every
		// mode reports, so the flag is on wherever the wheel or a press
		// would reach the program. libghostty's MouseTracking reads the
		// mode bits instead, which stay set for a mode set after reporting
		// was turned off (?1000h ?1002h ?1002l).
		return boolString(c.wouldReport(block, &mouseEvent{Kind: keys.MouseDown, Button: uv.MouseLeft})), true
	}
	return "", false
}

// optionVar is an option's value as a variable: a flag's as 1 or 0, an
// array's elements with spaces between them, or one of them (name[0]).
func (f format) optionVar(name string) (string, bool) {
	opt := f.options()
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
		for _, e := range opt.Elems(name) {
			if e.Index == n {
				return e.Value, true
			}
		}
		return "", true
	case d.Array:
		return strings.Join(opt.Array(name), " "), true
	case d.Type == options.Flag:
		return boolString(opt.Flag(name)), true
	}
	return opt.String(name), true
}

// options are those of the format's window.
func (f format) options() *options.Values {
	if f.win < 0 {
		return f.c.opt
	}
	return f.c.windowOpt(f.c.view.Windows[f.win].WindowID)
}

// unsupported is an error for usage tmux takes and trex refuses, which a
// config skips rather than counts as an error (command.ErrUnsupported).
type unsupported struct{ msg string }

func (e *unsupported) Error() string        { return e.msg }
func (e *unsupported) Is(target error) bool { return target == command.ErrUnsupported }

func unsupportedf(format string, args ...any) error {
	return &unsupported{fmt.Sprintf(format, args...)}
}
