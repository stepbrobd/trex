package client

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/RESPRiT/trex/internal/keys"
	"github.com/RESPRiT/trex/internal/render"
	"github.com/RESPRiT/trex/internal/rex"
	"github.com/RESPRiT/trex/internal/status"
)

// barCase is a status line as tmux drew it (scripts/genstatus.go).
type barCase struct {
	Name    string
	Width   int
	Config  []string
	Windows []struct {
		Name                       string
		Active, Last, Bell, Zoomed bool
	}
	Time int64
	Row  []struct{ Text, Style string }
}

// barClient is a client w columns wide whose session s1 has these windows,
// one pane each, after config's lines ran.
func barClient(t testing.TB, bc *barCase) *Client {
	t.Helper()
	c, err := newClient(Options{Mouse: true}) // tmux's default
	if err != nil {
		t.Fatal(err)
	}
	c.setLink(newFakeLink(), "me")
	v := &rex.View{Revision: 1, Label: "s1"}
	for i, w := range bc.Windows {
		id, block := fmt.Sprintf("w%d", i), fmt.Sprintf("b%d", i)
		rw := rex.Window{WindowID: id, Label: w.Name, FocusedBlockID: block, Layers: []rex.Layer{{
			Kind: "tiled", Layout: &rex.Node{BlockID: block}, Blocks: []rex.Block{{BlockID: block, Owner: "me"}},
		}}}
		if w.Zoomed {
			rw.TiledZoomedBlockID = block
		}
		if w.Active {
			v.ActiveWindowID = id
		}
		v.Windows = append(v.Windows, rw)
	}
	c.setSession(newSessionState("sess", v))
	for i, w := range bc.Windows {
		c.panes[fmt.Sprintf("b%d", i)] = &paneState{}
		c.bells[fmt.Sprintf("w%d", i)] = w.Bell
	}
	c.r = &fakeScreen{}
	c.w, c.h = bc.Width, 5
	c.applyView()
	for i, w := range bc.Windows {
		if w.Last {
			c.track.windows = []string{fmt.Sprintf("w%d", i)}
		}
	}
	c.bar.now = func() time.Time { return time.Unix(bc.Time, 0).UTC() }
	for _, l := range bc.Config {
		if err := runCmd(c, SrcPrompt, l); err != nil {
			t.Fatalf("%s: %v", l, err)
		}
	}
	c.message = ""
	return c
}

// barCell is a cell as the recordings have it. What a blank's foreground
// and most attributes are can't be seen, and tmux doesn't always send them.
func barCell(text, style string) string {
	if text == " " && !strings.Contains(style, "underscore") && !strings.Contains(style, "reverse") && !strings.Contains(style, "strikethrough") && !strings.Contains(style, "overline") {
		style = strings.Join(slices.DeleteFunc(strings.Split(style, ","), func(w string) bool { return !strings.HasPrefix(w, "bg=") }), ",")
	}
	return text + "{" + style + "}"
}

func colourName(c render.Color) string {
	switch c.Kind {
	case render.ColorPalette:
		return strconv.Itoa(int(c.V))
	case render.ColorRGB:
		return fmt.Sprintf("#%06x", c.V)
	}
	return ""
}

func styleName(st render.Style) string {
	var w []string
	if n := colourName(st.Fg); n != "" {
		w = append(w, "fg="+n)
	}
	if n := colourName(st.Bg); n != "" {
		w = append(w, "bg="+n)
	}
	for _, a := range []string{"bold", "dim", "italics", "underscore", "blink", "reverse", "hidden", "strikethrough", "overline"} {
		if st.Attrs&styleAttrs[a] != 0 {
			w = append(w, a)
		}
	}
	return strings.Join(w, ",")
}

// barRow is row y of f as barCells, a wide character's second left out.
func barRow(f *render.Frame, y int) []string {
	var out []string
	for x := range f.W {
		if c := f.At(x, y); c.Width != 0 {
			out = append(out, barCell(c.Text, styleName(c.Style)))
		}
	}
	return out
}

func barText(cells []string) string {
	var b strings.Builder
	for _, c := range cells {
		b.WriteString(c[:strings.LastIndexByte(c, '{')])
	}
	return b.String()
}

func barCases(t testing.TB) []barCase {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "bar", "tmux.json"))
	if err != nil {
		t.Fatal(err)
	}
	var file struct{ Cases []barCase }
	if err := json.Unmarshal(b, &file); err != nil {
		t.Fatal(err)
	}
	return file.Cases
}

// The status line is tmux 3.8's, cell by cell, text and style.
func TestBarTmux(t *testing.T) {
	cs := barCases(t)
	if len(cs) < 100 {
		t.Fatalf("%d cases", len(cs))
	}
	for i := range cs {
		bc := &cs[i]
		t.Run(bc.Name, func(t *testing.T) {
			c := barClient(t, bc)
			f, err := c.frame()
			if err != nil {
				t.Fatal(err)
			}
			var want []string
			for _, r := range bc.Row {
				for _, ch := range r.Text {
					want = append(want, barCell(string(ch), r.Style))
				}
			}
			got := barRow(f, c.barRow())
			for len(want) < len(got) && got[len(want)] == " {}" {
				want = append(want, " {}") // capture-pane leaves out cells never drawn
			}
			if slices.Equal(got, want) {
				return
			}
			t.Errorf("\n got %q\nwant %q (tmux)", barText(got), barText(want))
			for x := range max(len(got), len(want)) {
				if x >= len(got) || x >= len(want) || got[x] != want[x] {
					t.Errorf("from cell %d:\n got %s\nwant %s (tmux)", x, strings.Join(got[min(x, len(got)):min(x+4, len(got))], " "), strings.Join(want[min(x, len(want)):min(x+4, len(want))], " "))
					break
				}
			}
		})
	}
}

// With none of the formats' options set the line is trex's own; setting
// one, or unsetting it again, switches.
func TestBarSwitch(t *testing.T) {
	c, _ := testClient(t, "")
	row := func() string {
		f, err := c.frame()
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimRight(barText(barRow(f, c.barRow())), " ")
	}
	own := row()
	if !strings.HasPrefix(own, "[work] 0:one*") {
		t.Fatalf("trex's own line: %q", own)
	}
	mustRun(t, c, "set -g status-style fg=red", "set -g status-interval 5", "set -g message-style fg=red")
	if got := row(); got != own {
		t.Errorf("with only a style: %q, want %q", got, own)
	}
	mustRun(t, c, "set -g status-right ''", "set -g status-left '<#S>'")
	if got := row(); !strings.HasPrefix(got, "<work>0:one*") {
		t.Errorf("with status-left: %q", got)
	}
	mustRun(t, c, "set -gu status-left", "set -gu status-right")
	if got := row(); got != own {
		t.Errorf("unset again: %q, want %q", got, own)
	}
}

// A click finds what is drawn under it.
func TestBarHit(t *testing.T) {
	c, _ := testClient(t, "")
	mustRun(t, c, "set -g base-index 3", "set -g status-left 'LL'", "set -g status-right 'RR'", "set -g window-status-separator '|'", "set -g status-justify centre")
	if _, err := c.frame(); err != nil {
		t.Fatal(err)
	}
	y := c.barRow()
	f, _ := c.frame()
	text := barText(barRow(f, y))
	for _, tc := range []struct {
		at     string
		window int
		place  string
	}{{"LL", -1, keys.LocStatusLeft}, {"RR", -1, keys.LocStatusRight}, {"3:one", 0, keys.LocStatus}, {"4:zsh", 1, keys.LocStatus}, {"|", -1, keys.LocStatusDefault}} {
		x := strings.Index(text, tc.at)
		if x < 0 {
			t.Fatalf("no %q in %q", tc.at, text)
		}
		if h := c.hit(x, y); h.Kind != hitStatus || h.Window != tc.window || h.Place != tc.place {
			t.Errorf("on %q: %+v, want window %d at %s", tc.at, h, tc.window, tc.place)
		}
	}
	if h := c.hit(3, y); h.Place != keys.LocStatusDefault {
		t.Errorf("on the fill: %+v", h)
	}
}

// trex's notices show over the right end, and a click there isn't on what
// they cover.
func TestBarNotices(t *testing.T) {
	c, _ := testClient(t, "")
	mustRun(t, c, "set -g status-right 'a-long-right-side'")
	press(c, "ctrl+b")
	f, err := c.frame()
	if err != nil {
		t.Fatal(err)
	}
	if got := barText(barRow(f, c.barRow())); !strings.HasSuffix(got, "a-long-right C-b ") {
		t.Errorf("prefix pending: %q", got)
	}
	if h := c.hit(c.w-2, c.barRow()); h.Place != keys.LocStatusRight || h.Window != -1 {
		t.Errorf("on the prefix: %+v", h)
	}
}

// A window's name can't restyle the line or name a range, and a control
// character draws nothing.
func TestBarNamesAreText(t *testing.T) {
	c, _ := testClient(t, "")
	mustRun(t, c, "set -g status-left '#{=20:session_name} '", "set -g status-right ''", "set -g status-left-length 30")
	c.view.Label = "#[bg=red]s"
	c.view.Windows[0].Label = "##[range=window|1]#S\a%H"
	f, err := c.frame()
	if err != nil {
		t.Fatal(err)
	}
	got := barText(barRow(f, c.barRow()))
	if !strings.HasPrefix(got, "#[bg=red]s 0:##[range=window|1]#S%H*") {
		t.Errorf("%q", got)
	}
	if f.At(9, c.barRow()).Style != statusDefault {
		t.Errorf("the session's name is styled: %+v", f.At(9, c.barRow()).Style)
	}
	if h := c.hit(15, c.barRow()); h.Window != 0 {
		t.Errorf("on the first window's name: %+v", h)
	}
	// Nor do its last # and the format after it make one.
	c.view.Windows[0].Label = "C#"
	mustRun(t, c, "set -g status-left ''", "setw -g window-status-current-format '#W#[fg=red]x'")
	if f, err = c.frame(); err != nil {
		t.Fatal(err)
	}
	if got := barText(barRow(f, c.barRow())); !strings.HasPrefix(got, "C#x ") {
		t.Errorf("%q", got)
	}
}

// What trex doesn't have is empty, runs nothing and is said once.
func TestBarUnsupported(t *testing.T) {
	c, _ := testClient(t, "")
	marker := filepath.Join(t.TempDir(), "ran")
	mustRun(t, c, "set -g status-format[0] 'a#(touch "+marker+")b#{prefix_highlight}c#{N:x}d#{m/z:a,b}e'")
	for range 3 {
		f, err := c.frame()
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.TrimRight(barText(barRow(f, c.barRow())), " "); got != "abcde" {
			t.Fatalf("%q", got)
		}
	}
	want := []string{
		"status line: #(...) not run: trex runs no shell command",
		"status line: #{prefix_highlight} is empty: trex doesn't have it",
		"status line: unsupported format: #{N:...}",
		"status line: unsupported format: #{m/z:...}",
	}
	if got := msgTexts(c, true); !slices.Equal(got, want) {
		t.Errorf("said\n%s", strings.Join(got, "\n"))
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("the shell command ran")
	}
}

// An option that names itself ends, and soon.
func TestBarBounded(t *testing.T) {
	c, _ := testClient(t, "")
	for _, v := range []string{"#{E:@a}", "#{E:@a}#{E:@a}", "#{W:#{E:@a}#{E:@a}}", "#{=1:#{E:@a}#{T:@a}}x", strings.Repeat("#{=1:", 5000), "#{p999999999:x}", "#{s/(a|b)*/x/:@b}#{E:@a}#{E:@a}"} {
		mustRun(t, c, "set -g @b "+strings.Repeat("ab", 500), "set -g @a '"+v+"'", "set -g status-format[0] '#{E:@a}'")
		start := time.Now()
		if _, err := c.frame(); err != nil {
			t.Fatal(err)
		}
		if d := time.Since(start); d > time.Second {
			t.Errorf("%.40q took %v", v, d)
		}
	}
}

// A line that shows the time is drawn again after status-interval; one that
// doesn't isn't.
func TestBarInterval(t *testing.T) {
	c, _ := testClient(t, "")
	draw := func() {
		t.Helper()
		if err := c.draw(); err != nil {
			t.Fatal(err)
		}
	}
	mustRun(t, c, "set -g status-right ''")
	draw()
	if c.bar.timer != nil {
		t.Error("armed with no time shown")
	}
	mustRun(t, c, "set -g status-right '%H:%M'")
	draw()
	if c.bar.timer == nil {
		t.Fatal("not armed")
	}
	mustRun(t, c, "set -g status-interval 0")
	draw()
	if c.bar.timer != nil {
		t.Error("armed with status-interval 0")
	}
}

// A message in message-style covers its own text only, or the row with
// fill=; so does a prompt. Without it the row is trex's yellow.
func TestBarMessageStyle(t *testing.T) {
	c, _ := testClient(t, "")
	red := render.Style{Fg: render.Color{Kind: render.ColorPalette, V: 1}, Bg: render.Color{Kind: render.ColorPalette, V: 4}}
	show := func() (text string, first, last render.Style) {
		t.Helper()
		f, err := c.frame()
		if err != nil {
			t.Fatal(err)
		}
		y := c.barRow()
		return strings.TrimRight(barText(barRow(f, y)), " "), f.At(0, y).Style, f.At(f.W-1, y).Style
	}
	c.flash("hi")
	if text, first, last := show(); text != "hi" || first != stylePrompt || last != stylePrompt {
		t.Errorf("default: %q %+v %+v", text, first, last)
	}
	mustRun(t, c, "set -g message-style fg=red,bg=blue")
	c.flash("hi")
	if text, first, last := show(); text != "hiork] 0:one* 1:zshZ" || first != red || last != statusDefault {
		t.Errorf("over the line: %q %+v %+v", text, first, last)
	}
	mustRun(t, c, "set -g message-style 'fg=red bg=blue fill=green'")
	c.flash("hi")
	if text, first, last := show(); text != "hi" || first != red || last != (render.Style{Bg: render.Color{Kind: render.ColorPalette, V: 2}}) {
		t.Errorf("filled: %q %+v %+v", text, first, last)
	}
	c.message = ""
	mustRun(t, c, "set -g message-style fg=red,bg=blue")
	press(c, "ctrl+b", ":")
	if text, first, last := show(); !strings.HasPrefix(text, ":work] 0:one*") || first != red || last != statusDefault {
		t.Errorf("prompt: %q %+v %+v", text, first, last)
	}
	// Without a status line there is nothing under them.
	mustRun(t, c, "set -g status off")
	if text, _, last := show(); text != ":" || last.Bg != red.Bg {
		t.Errorf("prompt, status off: %q %+v", text, last)
	}
	c.flash("hi")
	if text, _, last := show(); text != "hi" || last.Bg != red.Bg {
		t.Errorf("message over the prompt, status off: %q %+v", text, last)
	}
}

// mode-style goes over what a selected cell has: its attributes stay but
// with noattr, and so does a colour it doesn't name (measured).
func TestModeStyleOver(t *testing.T) {
	c, _ := testClient(t, "")
	pal := func(n uint32) render.Color { return render.Color{Kind: render.ColorPalette, V: n} }
	cell := render.Style{Fg: pal(1), Attrs: render.AttrBold | render.AttrUnderline}
	for _, tc := range []struct {
		set  string
		want render.Style
	}{
		{"", stylePosition},
		{"fg=green,bg=blue", render.Style{Fg: pal(2), Bg: pal(4), Attrs: cell.Attrs}},
		{"fg=green,bg=blue,italics", render.Style{Fg: pal(2), Bg: pal(4), Attrs: cell.Attrs | render.AttrItalic}},
		{"bg=blue", render.Style{Fg: pal(1), Bg: pal(4), Attrs: cell.Attrs}},
		{"noattr,bg=blue", render.Style{Fg: pal(1), Bg: pal(4)}},
		{"none,bg=blue", render.Style{Fg: pal(1), Bg: pal(4), Attrs: cell.Attrs}},
	} {
		if tc.set != "" {
			mustRun(t, c, "set -g mode-style "+tc.set)
		}
		if got := c.modeStyle().over(cell); got != tc.want {
			t.Errorf("%q: %+v, want %+v", tc.set, got, tc.want)
		}
	}
}

// expandText is s expanded for c's window as the status line would.
func expandText(c *Client, s string) string {
	m := status.Model{Session: c.view.Label, Base: c.windowNumbers().shown(0)}
	for i := range c.view.Windows {
		w := &c.view.Windows[i]
		m.Windows = append(m.Windows, status.Window{Label: c.windowLabel(w), Active: w.WindowID == c.win, Last: i == 2})
	}
	return c.expandBar(s, &m).text
}

// Formats as tmux 3.8 expands them, measured with display-message -p in a
// session named probe with windows one, two (current) and three (last).
func TestBarFormatMeasured(t *testing.T) {
	bc := &barCase{Width: 80, Time: time.Date(2026, 12, 25, 13, 5, 0, 0, time.UTC).Unix()}
	for _, n := range []string{"one", "two", "three"} {
		bc.Windows = append(bc.Windows, struct {
			Name                       string
			Active, Last, Bell, Zoomed bool
		}{Name: n, Active: n == "two"})
	}
	c := barClient(t, bc)
	c.view.Label = "probe"
	mustRun(t, c, "set -g status-left '#[fg=red,bold]#S #[default]x'", "set -g @nested '#{@inner}'", "set -g @inner '%H'", "set -g @style '#[fg=red]ab#[fg=blue]cd'",
		"set -g @wide 日本語", "set -g @hash 'a##b##[c'", "set -g @pct 100%", "set -g @path /a/b/c.txt", "set -g @long '#[fg=red]abcdef#[fg=blue]ghi#[bg=green]'", "set -g @d a,b")
	for _, r := range [][2]string{
		{"#{status-justify}", "left"}, {"#{status-left}", "#[fg=red,bold]#S #[default]x"}, {"#{E:status-left}", "#[fg=red,bold]probe #[default]x"},
		{"#{E:@nested}", "%H"}, {"#{E:@nosuch}", ""}, {"#{T:@inner}", "13"}, {"#{E:@inner}", "13"}, {"#{E;E:@nested}", "%H"},
		{"#{status-left-length}", "10"}, {"#{window-status-separator}|", " |"}, {"#{mouse}", "1"}, {"#{synchronize-panes}", "0"}, {"#{E:status-format[9]}|", "|"},
		// Cutting and padding.
		{"#{=3:session_name}", "pro"}, {"#{=-3:session_name}", "obe"}, {"#{=/3:session_name}", "pro"}, {"#{=/3/..:session_name}", "pro.."}, {"#{=/-3/..:session_name}", "..obe"},
		{"#{=|3|..:session_name}", "pro.."}, {"#{=3:@style}", "#[fg=red]ab#[fg=blue]c"}, {"#{=-3:@style}", "#[fg=red]b#[fg=blue]cd"}, {"#{T;=/3:@style}", "#[fg=red]ab#[fg=blue]c"},
		{"#{=/3;E:@style}", "#[fg=red]ab#[fg=blue]c"}, {"#{=0:session_name}|", "probe|"}, {"#{=99:session_name}", "probe"}, {"#{=3:@wide}|", "日|"}, {"#{=4:@wide}|", "日本|"}, {"#{=-3:@wide}|", "語|"},
		{"#{=3:@hash}|", "a##b|"}, {"#{p8:session_name}|", "probe   |"}, {"#{p-8:session_name}|", "   probe|"}, {"#{p2:session_name}|", "probe|"}, {"#{p-5:@style}|", "#[fg=red]ab#[fg=blue]cd|"}, {"#{=3;p6:session_name}|", "pro   |"},
		{"#{=/#{status-left-length}:session_name}", "probe"}, {"#{=3:@long}", "#[fg=red]abc"}, {"#{=-3:@long}", "#[fg=red]#[fg=blue]ghi#[bg=green]"},
		{"#{=/-3/..:@long}", "..#[fg=red]#[fg=blue]ghi#[bg=green]"}, {"#{w:@long}", "9"}, {"#{n:@long}", "39"}, {"#{=abc}|", "|"}, {"#{=3;l:abcdef}", "abc"},
		// Escapes and styles.
		{"##[fg=red]a", "##[fg=red]a"}, {"###[fg=red]a", "###[fg=red]a"}, {"##S", "#S"}, {"###S", "#probe"}, {"##{x}", "#{x}"}, {"##", "#"}, {"a##", "a#"}, {"####", "##"},
		{"#[fg=#{?1,red,blue}]a", "#[fg=blue]a"}, {"#[fg=#ff0000,bg=blue]a", "#[fg=#ff0000,bg=blue]a"}, {"#[fg=#D70000]#I", "#[fg=#D70000]1"},
		{"#{?#{==:a,a},#[fg=red]x,y}", "#[fg=red]x"}, {"#{?#{==:a,a},#[fg=red#,bg=blue]x,y}", "#[fg=red,bg=blue]x"}, {"#{?#{==:a,a},#[fg=red,bg=blue]x,y}", "#[fg=red"},
		{"#{@hash}", "a##b##[c"}, {"#{E:@hash}", "a#b##[c"}, {"#{l:#S}", "#S"}, {"#{l:a#}b}", "a}b"}, {"#[unterminated", "#[unterminated"},
		// Time.
		{"%H", "13"}, {"%%", "%"}, {"%", "%"}, {"#{@pct}", "100%"}, {"#{T:@pct}|", "100%|"}, {"%H#{@inner}", "13%H"},
		// Windows.
		{"#{W:#I,[#I]}", "0[1]2"}, {"#{W:#I:#W#F }", "0:one 1:two* 2:three- "}, {"#{W:#I#{?loop_last_flag,,|},[#I]#{?loop_last_flag,,|}}", "0|[1]|2"},
		{"#{W:#{window_index}#{window_last_flag}#{window_bell_flag}#{window_active} }", "0000 1001 2100 "}, {"#{W:a#,b,c#,d}", "a,bc,da,b"},
		{"#{W:#{window_start_flag}#{window_end_flag}#{window_flags}#{window_raw_flags} }", "10 00** 01-- "}, {"#{W:}|", "|"}, {"#{W:x", ""}, {"#{loop_last_flag}|", "|"},
		{"#S #I #W #F #P", "probe 1 two * 0"}, {"#{session_windows}", "3"}, {"#{window_panes}", "1"},
		// Strings and numbers.
		{"#{b:@path}", "c.txt"}, {"#{d:@path}", "/a/b"}, {"#{b:#{d:@path}}", "/a/b"}, {"#{b:d:@path}", ""}, {"#{n:session_name}", "5"}, {"#{w:@wide}", "6"}, {"#{n:@wide}", "9"},
		{"#{s/o/0/:session_name}", "pr0be"}, {"#{s/a|b/X/:session_name}", "proXe"}, {`#{s/(r)(o)/\2\1/:session_name}`, "porbe"}, {"#{s/O/0/i:session_name}", "pr0be"}, {`#{s/b/[\0]/:session_name}`, "pro[b]e"}, {"#{s|/|_|:@path}", "_a_b_c.txt"},
		{"#{s/[/x/:session_name}", "probe"}, {"#{=2;s/r/X/:session_name}", "pX"}, {"#{b;=1:@path}", "c"}, {"#{=1;b:@path}", "c"},
		{"#{<:a,b}", "1"}, {"#{>:a,b}", "0"}, {"#{<=:a,a}", "1"}, {"#{>=:a,b}", "0"}, {"#{<:10,9}", "1"},
		{"#{e|+:1,2}", "3"}, {"#{e|-:5,3}", "2"}, {"#{e|*:2,3}", "6"}, {"#{e|/:7,2}", "3"}, {"#{e|/:-7,2}", "-3"}, {"#{e|m:7,2}", "1"}, {"#{e|m:-7,3}", "-1"}, {"#{e|>:10,9}", "1"}, {"#{e|==:07,7}", "1"},
		{"#{e|+|f|2:1,2}", "3.00"}, {"#{e|/|f:7,2}", "3.50"}, {"#{e|*|f|3:1.5,2}", "3.000"}, {"#{e|+:a,1}|", "|"}, {"#{e|+:1}|", "|"},
		{"#{q/h:@style}", "##[fg=red]ab##[fg=blue]cd"}, {"#{?#{==:#{@d},a#,b},y,n}", "y"},
		// What isn't there.
		{"#{nosuch}|#{?nosuch,a,b}", "|b"}, {"#{x:y}|", "|"}, {"#{:x}|", "|"}, {"#{}|", "|"}, {"#(echo a(b)c)d", "d"}, {"#{session_name}#{", "probe"}, {"a#{b", "a"}, {"#{=1:#S}|", "|"}, {"#{E:a#{@inner}}", "a13"},
	} {
		if got := expandText(c, r[0]); got != r[1] {
			t.Errorf("%s: %q, want %q (tmux)", r[0], got, r[1])
		}
	}
}

// display-message expands what the status line does, for its target.
func TestDisplayFormatsShown(t *testing.T) {
	c, _ := testClient(t, "")
	c.bar.now = func() time.Time { return time.Date(2026, 12, 25, 13, 5, 0, 0, time.UTC) }
	for s, want := range map[string]string{
		"display 'synchronize-panes: #{?pane_synchronized,on,off}'":           "synchronize-panes: off",
		"display '#{session_name}:#{window_name} #[fg=red]x#[default] %H:%M'": "work:one x 13:05",
		"display -t :1 '#W #{window_index} #{?window_active,here,there}'":     "zsh 1 there",
		"display -l '#{session_name}'":                                        "#{session_name}",
		"display '#{nosuch}a#(ls)b ##[x]'":                                    "ab #[x]",
	} {
		c.message = ""
		mustRun(t, c, s)
		if c.message != want {
			t.Errorf("%s: %q, want %q", s, c.message, want)
		}
	}
	c.view.Windows[0].Label = "a##b#"
	if mustRun(t, c, "display '#W|#{=4:window_name}'"); c.message != "a##b#|a##b" {
		t.Errorf("a name with #: %q", c.message)
	}
}

// strftime's conversions, as date(1) gives them for these times.
func TestStrftime(t *testing.T) {
	a := time.Date(2026, 1, 4, 0, 7, 9, 0, time.UTC) // a Sunday
	b := time.Date(2024, 12, 30, 15, 0, 0, 0, time.FixedZone("CET", 3600))
	for _, tc := range []struct {
		t       time.Time
		s, want string
	}{
		{a, "%Y-%m-%d %H:%M:%S", "2026-01-04 00:07:09"}, {a, "%a %A %b %B %h", "Sun Sunday Jan January Jan"}, {a, "%e|%k|%l|%I|%p|%j|%y|%C", " 4| 0|12|12|AM|004|26|20"},
		{a, "%U %W %V %G %g %u %w", "01 00 01 2026 26 7 0"}, {a, "%D %F %R %T %r", "01/04/26 2026-01-04 00:07 00:07:09 12:07:09 AM"}, {a, "%c", "Sun Jan  4 00:07:09 2026"},
		{b, "%U %W %V %G %g %u %w", "52 53 01 2025 25 1 1"}, {b, "%s %z %Z %l %P", "1735567200 +0100 CET  3 pm"}, {b, "%Ey %Od %n%t%%", "24 30 \n\t%"},
		{b, "100% %", "100% %"}, {b, "%Q %E", "%Q %E"},
	} {
		if got := strftime(tc.s, tc.t); got != tc.want {
			t.Errorf("%q: %q, want %q", tc.s, got, tc.want)
		}
	}
}

// The line kept from the last frame is only used while a new one would be
// the same, whatever changes.
func TestBarKept(t *testing.T) {
	cs := barCases(t)
	i := slices.IndexFunc(cs, func(c barCase) bool { return c.Name == "nord flags 100" })
	bc := cs[i]
	c := barClient(t, &bc)
	mustRun(t, c, "set -g @u one", "set -ga status-right ' #{@u}#{?client_prefix,P,}#{client_width}'", "set -g status-right-length 60")
	pane := 0
	row := func() []string {
		t.Helper()
		f, err := c.frame()
		if err != nil {
			t.Fatal(err)
		}
		return barRow(f, c.barRow())
	}
	last := row()
	for _, step := range []struct {
		name string
		do   func()
	}{
		{"nothing", func() {}},
		{"a user option", func() { mustRun(t, c, "set -g @u two") }},
		{"the row's style", func() { mustRun(t, c, "set -g status-style bg=red") }},
		{"a window's name", func() { c.view.Windows[1].Label = "renamed" }},
		{"the session's name", func() { c.view.Label = "other" }},
		{"a bell", func() { c.bells["w0"] = true }},
		{"the last window", func() { c.track.windows = []string{"w0"} }},
		{"the window", func() { c.win = "w1" }},
		{"the prefix", func() { press(c, "ctrl+b") }},
		{"a window gone", func() { c.view.Windows = c.view.Windows[:3] }},
		{"the width", func() { c.w = 90; c.applyView() }},
		{"the time", func() { bc.Time += 3600 }},
		{"what a pane's variable reads", func() { mustRun(t, c, "set -g status-left '#{pane_in_mode}'") }},
		{"the pane's mode", func() { pane++; c.paneModes[c.focusedBlock()] = &fakePaneMode{} }},
		{"unset", func() { mustRun(t, c, "set -g status-left x") }},
	} {
		step.do()
		got := row()
		c.bar.kept = barKept{}
		if want := row(); !slices.Equal(got, want) {
			t.Errorf("%s: kept\n%q, now\n%q", step.name, barText(got), barText(want))
		}
		if changed := !slices.Equal(got, last); changed == (step.name == "nothing") {
			t.Errorf("%s: changed %v\n%q", step.name, changed, barText(got))
		}
		last = got
	}
	if pane != 1 {
		t.Error("the pane's mode wasn't tried")
	}
}

func BenchmarkBar(b *testing.B) {
	cs := barCases(b)
	for _, name := range []string{"nord 120", "nord many 160"} {
		i := slices.IndexFunc(cs, func(c barCase) bool { return c.Name == name })
		b.Run(name, func(b *testing.B) {
			c := barClient(b, &cs[i])
			f := render.NewFrame(c.w, c.h)
			b.ReportAllocs()
			for b.Loop() {
				status.DrawBar(f, 0, c.statusModel())
			}
		})
		b.Run(name+" changed", func(b *testing.B) {
			c := barClient(b, &cs[i])
			f := render.NewFrame(c.w, c.h)
			b.ReportAllocs()
			for b.Loop() {
				c.bar.kept = barKept{}
				status.DrawBar(f, 0, c.statusModel())
			}
		})
	}
	b.Run("own", func(b *testing.B) {
		i := slices.IndexFunc(cs, func(c barCase) bool { return c.Name == "nord many 160" })
		bc := cs[i]
		bc.Config = nil
		c := barClient(b, &bc)
		f := render.NewFrame(c.w, c.h)
		b.ReportAllocs()
		for b.Loop() {
			status.DrawBar(f, 0, c.statusModel())
		}
	})
}
