package client

import (
	"bytes"
	"os"
	"strings"
	"testing"
	"time"

	"ysun.co/trex/internal/render"
)

// exampleStyle is a status-style that colours the bar by whether this
// client's terminal is in a user option's list.
const exampleStyle = `set -g status-style "bg=#{?#{m:* #{client_tty} *,#{@remote-clients}},colour114,colour117},fg=colour232"`

// Formats give what tmux 3.8 gives for them, each
// result measured with display-message -p on a private server (client_tty
// empty there, as for a client tmux has no terminal for).
func TestFormatMeasured(t *testing.T) {
	c, _ := testClient(t, "")
	type row struct{ s, want string }
	check := func(rows []row) {
		t.Helper()
		for _, r := range rows {
			if got := c.newFormat("b0").expand(r.s); got != r.want {
				t.Errorf("%q: %q, want %q (tmux)", r.s, got, r.want)
			}
		}
	}
	check([]row{
		{"#{client_tty}x", "x"},
		{"#{?client_tty,T,F}", "F"},
		{"#{m:*,#{client_tty}}", "1"},
		{"#{@remote-clients}", ""},
		{"#{@nosuch}", ""},
		{"a#{@nosuch}b", "ab"},
		{"#{?#{m:* #{client_tty} *,#{@remote-clients}},colour114,colour117}", "colour117"},
		// Escapes, and a # that is itself.
		{"x#,y", "x,y"},
		{"##", "#"},
		{"x#}y", "x}y"},
		{"#0 #9 #a #z #. #漢 #-", "#0 #9 #a #z #. #漢 #-"},
		{"#A #B #C #E #G #Z #b #c #d #e #f #y", "#A #B #C #E #G #Z #b #c #d #e #f #y"},
		// Comparison: the second argument runs to the }.
		{"#{==:a,a}", "1"}, {"#{==:a,b}", "0"}, {"#{!=:a,b}", "1"}, {"#{!=:a,a}", "0"},
		{"#{==:,}", "1"}, {"#{==:a,a,b}", "0"}, {"#{!=:a,a,b}", "1"},
		{"#{==:a#,b,a#,b}", "1"}, {"#{==:a,b,c}", "0"},
		// Boolean operators.
		{"#{&&:1,1}", "1"}, {"#{&&:1,0}", "0"}, {"#{&&:1,}", "0"}, {"#{&&:1,1,1}", "1"},
		{"#{&&:1,1,0}", "0"}, {"#{||:0,0}", "0"}, {"#{||:0,1}", "1"}, {"#{||:0,0,1}", "1"},
		{"#{||:,}", "0"}, {"#{&&:1}", "1"}, {"#{&&:}", "0"}, {"#{||:1}", "1"}, {"#{&&:1,1#,1}", "1"},
		{"#{!:1}", "0"}, {"#{!:0}", "1"}, {"#{!:}", "1"}, {"#{!:abc}", "0"}, {"#{!!:abc}", "1"},
		{"#{!:1,0}", "0"},
		{"#{?#{&&:1,#{==:a,a}},y,n}", "y"},
		// fnmatch.
		{"#{m:a*,abc}", "1"}, {"#{m:A*,abc}", "0"}, {"#{m/i:A*,abc}", "1"},
		{"#{m:a?c,abc}", "1"}, {"#{m:a?c,abbc}", "0"},
		{"#{m:[ab]c,bc}", "1"}, {"#{m:[!ab]c,bc}", "0"}, {"#{m:[!ab]c,xc}", "1"}, {"#{m:[^ab]c,xc}", "1"},
		{`#{m:a\*c,a*c}`, "1"}, {`#{m:a\*c,abc}`, "0"}, {`#{m:\a,a}`, "1"},
		{"#{m:*,}", "1"}, {"#{m:,}", "1"}, {"#{m:abc,abc}", "1"}, {"#{m:ab,abc}", "0"},
		{"#{m:a/b,a/b}", "1"}, {"#{m:a*,a/b}", "1"}, {"#{m:.b,.b}", "1"}, {"#{m:*b,.b}", "1"},
		{"#{m:*/*,a/b/c}", "1"}, {"#{m:a*c,a/c}", "1"},
		{"#{m:[a-c]x,bx}", "1"}, {"#{m:[z-a]x,bx}", "0"},
		{"#{m:[[:digit:]]x,5x}", "1"}, {"#{m:[[:upper:]]x,Ax}", "1"}, {"#{m:[[:foo:]]x,ax}", "0"},
		{"#{m/i:[A-C]x,bx}", "1"},
		{"#{m:[]]x,]x}", "1"}, {"#{m:[!]]x,ax}", "1"}, {`#{m:[\]]x,]x}`, "1"},
		{`#{m:[a\-z]x,-x}`, "1"}, {`#{m:[a\-z]x,bx}`, "0"}, {"#{m:[a-]x,-x}", "1"},
		{"#{m:é?,éa}", "1"}, {"#{m:?,é}", "1"}, {"#{m:a##b,a#b}", "1"},
		{"#{m:a#,b,a#,b}", "1"}, {"#{m:a#,*,a,b}", "1"},
		{"#{m:a,b,c}", "0"}, {"#{m:a*,abc,x}", "1"}, {"#{m:*c,abc,x}", "0"}, {"#{m:abc,abc,x}", "0"},
		{"#{m:#{?#{==:a,a},a*,b*},abc}", "1"},
		// Regular expressions.
		{"#{m/r:^a.c$,abc}", "1"}, {"#{m/r:B,abc}", "0"}, {"#{m/ri:B,abc}", "1"}, {"#{m/ir:B,abc}", "1"},
		{"#{m/ri:^B,abc}", "0"}, {"#{m/r:a|b,b}", "1"}, {"#{m/r:^(a|b)+$,abba}", "1"},
		// Conditionals.
		{"#{?,yes,no}", "no"},
		{"#{?@unset,yes,no}", "no"},
		{"#{?#{==:a,a},y,n}", "y"}, {"#{?#{==:a,b},y,n}", "n"},
		{"#{?#{==:a,a},y}", "y"}, {"#{?#{==:a,b},y}", ""},
		{"#{?#{==:a,a},x#{?#{==:a,a},{,}y,z}", "x{y"},
		{"#{?#{==:a,a},a#,b,c}", "a,b"}, {"#{?#{==:a,b},a#,b,c}", "c"},
		{"#{?#{==:a,a},a#}b,c}", "a}b"}, {"#{?#{==:a,a},a}b,c}", "ab,c}"}, {"#{?#{==:a,a},a{b,c}", "a{b"},
		{"#{?#{==:a,b},a,#{==:a,a},b,c}", "b"}, {"#{?#{==:a,b},a,#{==:a,b},b,c}", "c"},
		{"#{?#{==:a,a},#{?#{==:b,b},in1,in2},out}", "in1"},
		{"#{?#{==:a,a},(,)}", "("},
		{"#{?#{==:a,a},a##b,c}", "a#b"},
		{"#{?#{==:a,a},,c}", ""}, {"#{?#{==:a,b},b,}", ""},
		{"#{?#{==:a,b}x,y,n}", "y"}, {"#{?x#{==:a,b},y,n}", "y"},
		// What means nothing.
		{"#{?1,yes,no}", "no"}, // the variable 1
		{"#{?1,#(echo hi),no}", "no"}, {"#{nosuchvar}", ""}, {"#{?nosuchvar,yes,no}", "no"},
		{"#{m:[,[}", "0"}, {"#{m:a[b,a[b}", "0"}, {"#{m/r:(,x}", "0"}, {"#{m:abc}", ""}, {"#{==:a}", ""},
		{"#{?#{==:a,a}}", "1"}, {"#{E:@nosuch}", ""}, {"#{m/x:a*,abc}", "1"}, {"#{?0,a,b}", "b"},
		{"#{?#{==:a,a},a,#{nosuchvar}}", "a"}, {"#S", "work"}, {"#{session_name}", "work"},
		// Unterminated: what came before stands.
		{"a#{?#{==:a,a},b,c", "a"}, {"a#{==:a,a", "a"},
	})
	mustRun(t, c, "set -g @flag 1", "set -g @n '#{session_name}'")
	check([]row{
		{"#{?@flag,yes,no}", "yes"}, {"#{?#{@flag},yes,no}", "yes"}, {"#{==:#{@flag},1}", "1"},
		{"#{?#{==:#{@flag},1},colour114,colour117}", "colour114"},
		{"#{@n}", "#{session_name}"}, // a user option's value isn't expanded
		{"#{?#{@n},y,n}", "y"},
		{"#{?#{==:a,a},#{@n},c}", "#{session_name}"},
	})
	mustRun(t, c, "set -g @remote-clients ' /dev/ttys999 '")
	check([]row{
		{"#{@remote-clients}", " /dev/ttys999 "},
		{"#{m:* /dev/ttys999 *,#{@remote-clients}}", "1"},
		{"#{m:*/ttys999 *,#{@remote-clients}}", "1"},
		{"#{m:* /dev/ttys998 *,#{@remote-clients}}", "0"},
	})
	mustRun(t, c, "set -g @remote-clients ' /dev/ttys001 /dev/ttys002 '")
	check([]row{{"#{m:* /dev/ttys002 *,#{@remote-clients}}", "1"}})
	// A condition's truth: false only for "" and "0".
	for v, want := range map[string]string{"0": "F F 1 0 0", "00": "T T 0 1 1", "": "F F 1 0 0",
		" ": "T T 0 1 1", "x": "T T 0 1 1", "01": "T T 0 1 1", "1": "T T 0 1 1"} {
		mustRun(t, c, "set -g @v '"+v+"'")
		check([]row{{"#{?@v,T,F} #{?#{@v},T,F} #{!:#{@v}} #{&&:#{@v},1} #{||:#{@v},0}", want}})
	}
}

// client_tty is the outer terminal's path.
func TestFormatClientTTY(t *testing.T) {
	c, _ := testClient(t, "")
	c.opts.tty = "/dev/pts/7"
	if got := c.newFormat("").expand("#{client_tty}"); got != "/dev/pts/7" {
		t.Errorf("client_tty: %q", got)
	}
}

// server_host is the server's label or host, with or without a client, and
// a config's %if can test it.
func TestFormatServerHost(t *testing.T) {
	t.Cleanup(func() { SetServerHost("") })
	src := `set -g @style local
%if "#{server_host}"
set -g @style remote
%endif
`
	for _, tc := range []struct{ host, style string }{{"", "local"}, {"moon", "remote"}} {
		SetServerHost(tc.host)
		home := configHome(t, map[string]string{".tmux.conf": src})
		c, _ := configClient(t, Options{}, defaultPaths(home)...)
		if got := c.opt.String("@style"); got != tc.style {
			t.Errorf("host %q: @style = %q, want %q", tc.host, got, tc.style)
		}
		if c.message != "" {
			t.Errorf("host %q: message %q", tc.host, c.message)
		}
		// The status line names the session as trex attach takes it.
		c.view.Label = "work"
		want := "work"
		if tc.host != "" {
			want += "@" + tc.host
		}
		if got := c.statusModel().Session; got != want {
			t.Errorf("host %q: status session %q, want %q", tc.host, got, want)
		}
		var none *Client
		for _, c := range []*Client{c, none} {
			if got := c.newFormat("").expand("#{server_host}"); got != tc.host {
				t.Errorf("server_host: %q, want %q", got, tc.host)
			}
		}
	}
}

// The example: with the user option unset the bar is colour117 under
// colour232; once the list has this client's terminal it is colour114,
// with status-style not set again; out of the list, colour117 again.
func TestStatusStyleExample(t *testing.T) {
	c, _ := testClient(t, "")
	c.opts.tty = "/dev/pts/7"
	mustRun(t, c, exampleStyle)
	want := func(bg uint32) {
		t.Helper()
		m := c.statusModel()
		if w := (render.Style{Fg: pal(232), Bg: pal(bg)}); m.Style != w {
			t.Errorf("style %+v, want %+v", m.Style, w)
		}
	}
	want(117)
	c.dirty = false
	mustRun(t, c, "set -g @remote-clients ' /dev/pts/3 /dev/pts/7 '")
	if !c.dirty {
		t.Error("setting a user option doesn't redraw")
	}
	want(114)
	mustRun(t, c, "set -g @remote-clients ' /dev/pts/3 '")
	want(117)
	mustRun(t, c, "set -gu @remote-clients")
	want(117)
	if got := msgTexts(c, true); len(got) != 0 {
		t.Errorf("skips: %q", got)
	}
}

// The status row carries the style's background across its full width,
// and the terminal is sent it.
func TestStatusStyleFullWidth(t *testing.T) {
	c, _ := testClient(t, "")
	addDrawer(t, c)
	mustRun(t, c, exampleStyle)
	f, err := c.frame()
	if err != nil {
		t.Fatal(err)
	}
	y := c.statusRow()
	for x := range f.W {
		if cell := f.At(x, y); cell.Style.Bg != pal(117) {
			t.Fatalf("cell %d of the status row: %+v", x, cell)
		}
	}
	var out bytes.Buffer
	if err := render.New(&out).Draw(f); err != nil {
		t.Fatal(err)
	}
	if s := out.String(); !strings.Contains(s, "48;5;117") || !strings.Contains(s, "38;5;232") {
		t.Errorf("the terminal got %q", s)
	}
}

// A format reading the focused pane's state is expanded for each frame.
func TestStatusStylePaneState(t *testing.T) {
	c, _ := testClient(t, "")
	mustRun(t, c, `set -g status-style "bg=#{?pane_in_mode,colour1,colour2}"`)
	if m := c.statusModel(); m.Style.Bg != pal(2) {
		t.Errorf("not in a mode: %+v", m.Style)
	}
	c.paneModes["b0"] = &fakePaneMode{table: "copy-mode-vi"}
	if m := c.statusModel(); m.Style.Bg != pal(1) {
		t.Errorf("in a mode: %+v", m.Style)
	}
}

// A formatted status-style reading a user option a later line sets is
// not reported as not applied: from a config file, source-file and the
// prompt.
func TestStatusStyleSetLater(t *testing.T) {
	lines := []string{`set -g status-style "bg=#{@c},fg=colour232"`, "set -g @c colour114"}
	home := configHome(t, map[string]string{".tmux.conf": strings.Join(lines, "\n") + "\n"})
	c, _ := configClient(t, Options{}, defaultPaths(home)...)
	check := func(how string) {
		t.Helper()
		if m := c.statusModel(); m.Style != (render.Style{Fg: pal(232), Bg: pal(114)}) {
			t.Errorf("%s: %+v", how, m.Style)
		}
		if got := msgTexts(c, true); len(got) != 0 {
			t.Errorf("%s: skips %q", how, got)
		}
		if c.message != "" {
			t.Errorf("%s: message %q", how, c.message)
		}
	}
	check("config")
	mustRun(t, c, "set -gu @c", "source-file ~/.tmux.conf")
	check("source-file")
	mustRun(t, c, "set -gu @c")
	mustRun(t, c, lines...)
	check("prompt")
}

// ttyPath finds nothing for what is no terminal.
func TestTTYPathNone(t *testing.T) {
	if p := ttyPath(nil); p != "" {
		t.Errorf("nil: %q", p)
	}
	null, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer null.Close()
	if p := ttyPath(null); p != "" {
		t.Errorf("null device: %q", p)
	}
	f, err := os.CreateTemp(t.TempDir(), "x")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if p := ttyPath(f); p != "" {
		t.Errorf("a file: %q", p)
	}
}

// A style whose formats make none is the default one, as in tmux; a literal
// one is refused when set.
func TestStyleInvalid(t *testing.T) {
	c, _ := testClient(t, "")
	mustRun(t, c, `set -g status-style "bg=#{@nosuch},fg=red"`)
	if st := c.statusStyle(); st != (render.Style{}) {
		t.Errorf("%+v", st)
	}
	for _, v := range []string{"bold,align=nowhere", "bg=bright-red", "nosuch"} {
		if err := runCmd(c, SrcPrompt, "set -g status-style "+v); err == nil || err.Error() != "invalid style: "+v {
			t.Errorf("%s: %v", v, err)
		}
	}
}

// An option that names itself ends, whatever it asks for.
func TestFormatBounded(t *testing.T) {
	c, _ := testClient(t, "")
	mustRun(t, c, "set -g @loop '#{E:@loop}#{E:@loop}'")
	start := time.Now()
	c.newFormat("b0").expand("#{E:@loop}")
	if d := time.Since(start); d > time.Second {
		t.Errorf("took %v", d)
	}
}
