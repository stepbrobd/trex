package client

import (
	"image/color"
	"reflect"
	"slices"
	"strings"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"

	"ysun.co/trex/internal/layout"
	"ysun.co/trex/internal/render"
)

func pal(n uint32) render.Color { return render.Color{Kind: render.ColorPalette, V: n} }

func theme(name string) render.Color {
	col, _ := render.ParseColor("theme" + name)
	return col
}

// status-bg and status-fg, unless default, win over status-style's
// colours whichever was set last (tmux 3.8, measured); none set is nil.
func TestStatusStyleInterplay(t *testing.T) {
	c, _ := testClient(t, "")
	if c.statusStyle() != statusDefault {
		t.Fatalf("nothing set: %+v", c.statusStyle())
	}
	steps := []struct {
		line string
		want render.Style
	}{
		{"set -g status-bg red", render.Style{Fg: theme("black"), Bg: pal(1)}},
		{"set -g status-style bg=yellow", render.Style{Bg: pal(1)}},
		{"set -g status-bg default", render.Style{Bg: pal(3)}},
		{"set -g status-fg colour33", render.Style{Fg: pal(33), Bg: pal(3)}},
		{"set -g status-style fg=#ff0000,bg=yellow,bold", render.Style{Fg: pal(33), Bg: pal(3), Attrs: render.AttrBold}},
		{"set -gu status-fg", render.Style{Fg: render.Color{Kind: render.ColorRGB, V: 0xff0000}, Bg: pal(3), Attrs: render.AttrBold}},
	}
	for _, s := range steps {
		mustRun(t, c, s.line)
		if c.statusStyle() != s.want {
			t.Errorf("%s: %+v, want %+v", s.line, c.statusStyle(), s.want)
		}
		if m := c.statusModel(); m.Style != c.statusStyle() {
			t.Errorf("%s: the model's style isn't it", s.line)
		}
	}
	mustRun(t, c, "set -gu status-style")
	if c.statusStyle() != statusDefault {
		t.Errorf("all unset: %+v", c.statusStyle())
	}
}

// The theme's colours are the dark-theme-* options', or light-theme-*'s on a
// terminal that says it is light, or the terminal's own.
func TestTheme(t *testing.T) {
	c, _ := testClient(t, "")
	rgb := func(v uint32) render.Color { return render.Color{Kind: render.ColorRGB, V: v} }
	check := func(what string, black, green render.Color) {
		t.Helper()
		if c.theme[0] != black || c.theme[4] != green {
			t.Errorf("%s: %+v", what, c.theme)
		}
	}
	check("default", rgb(0x0d0d0d), rgb(0x9acd32))
	mustRun(t, c, "set -s dark-theme-black '#2e3440'")
	check("dark-theme-black", rgb(0x2e3440), rgb(0x9acd32))
	c.handleInput(uv.BackgroundColorEvent{Color: color.White})
	check("a light background", rgb(0x1a1a1a), rgb(0x2e8b57))
	mustRun(t, c, "set -s theme dark")
	check("theme dark", rgb(0x2e3440), rgb(0x9acd32))
	mustRun(t, c, "set -s theme terminal")
	check("theme terminal", pal(0), pal(2))
}

// status off gives the panes the status row; a message and the prompt
// take it back over the panes while they show; the pending prefix
// doesn't show. status-position top puts the row at the top, the panes,
// help and the viewer under it.
func TestStatusRow(t *testing.T) {
	c, _ := testClient(t, "ctrl+b")
	addDrawer(t, c)
	if a := c.lay.Area; a != (layout.Rect{W: 40, H: 9}) || c.statusRow() != 9 {
		t.Fatalf("default: area %+v, row %d", a, c.statusRow())
	}
	mustRun(t, c, "set -g status off")
	if a := c.lay.Area; a != (layout.Rect{W: 40, H: 10}) || c.statusRow() != -1 || c.lay.Panes[0].Rect.H != 10 {
		t.Fatalf("off: area %+v, row %d, panes %+v", a, c.statusRow(), c.lay.Panes)
	}
	rows := frameRows(t, c)
	if strings.Contains(rows[9], "[work]") {
		t.Errorf("off: row 9 %q", rows[9])
	}
	press(c, "ctrl+b")
	if rows := frameRows(t, c); strings.Contains(rows[9], "^B") || strings.Contains(rows[9], "C-b") {
		t.Errorf("off: the prefix shows: %q", rows[9])
	}
	press(c, "Escape")
	c.flash("hello")
	if rows := frameRows(t, c); !strings.HasPrefix(rows[9], "Hello") {
		t.Errorf("off: message row %q", rows[9])
	}
	c.message = ""
	openPrompt(t, c, "command-prompt")
	if rows := frameRows(t, c); !strings.HasPrefix(rows[9], ":") {
		t.Errorf("off: prompt row %q", rows[9])
	}
	press(c, "Escape")

	mustRun(t, c, "set -g status on", "set -g status-position top")
	if a := c.lay.Area; a != (layout.Rect{Y: 1, W: 40, H: 9}) || c.lay.Panes[0].Rect.Y != 1 {
		t.Fatalf("top: area %+v, panes %+v", a, c.lay.Panes)
	}
	rows = frameRows(t, c)
	if !strings.HasPrefix(rows[0], "[work] 0:one*") || strings.Contains(rows[9], "[work]") {
		t.Errorf("top: rows 0 %q, 9 %q", rows[0], rows[9])
	}
	c.flash("hello")
	if rows := frameRows(t, c); !strings.HasPrefix(rows[0], "Hello") {
		t.Errorf("top: message row %q", rows[0])
	}
	c.message = ""
	openPrompt(t, c, "command-prompt")
	if rows := frameRows(t, c); !strings.HasPrefix(rows[0], ":") {
		t.Errorf("top: prompt row %q", rows[0])
	}
	press(c, "Escape")
	mustRun(t, c, "list-keys -N")
	rows = frameRows(t, c)
	if !strings.HasPrefix(rows[0], "[work]") || !strings.HasSuffix(strings.TrimRight(rows[1], " "), "]") {
		t.Errorf("top: help rows 0 %q, 1 %q", rows[0], rows[1])
	}
	press(c, "q")

	mustRun(t, c, "set -g status-position top", "set -g status off")
	c.flash("hi")
	if rows := frameRows(t, c); !strings.HasPrefix(rows[0], "Hi") {
		t.Errorf("off and top: message row %q", rows[0])
	}
}

// Clicks and the wheel on the status row hit it at the top; with status
// off that row is the panes'.
func TestStatusRowMouse(t *testing.T) {
	c, rec := mouseClient(t)
	mustRun(t, c, "set -g status-position top")
	redraw(t, c)
	rec.calls = nil
	click(c, 15, 0, left, 0) // "1:zsh" on row 0
	// The switch is trex's alone: w1's pane sized, no call.
	checkCalls(t, "click on 1:zsh at the top", rec.calls, resizeB1)
	if c.win != "w1" {
		t.Errorf("click on 1:zsh at the top shows %s", c.win)
	}
	setWin(c, "w0")
	rec.calls = nil
	c.handleInput(uv.MouseWheelEvent{X: 15, Y: 0, Button: uv.MouseWheelDown})
	checkCalls(t, "wheel on the status row", rec.calls)
	if c.win != "w1" {
		t.Errorf("wheel on the status row shows %s", c.win)
	}
	if h := c.hit(5, 9); h.Kind == hitStatus {
		t.Error("row 9 is the status line with it at the top")
	}

	mustRun(t, c, "set -g status off")
	redraw(t, c)
	for _, y := range []int{0, 9} {
		if h := c.hit(5, y); h.Kind == hitStatus || h.Block == "" {
			t.Errorf("status off: row %d hits %+v", y, h)
		}
	}
}

// What trex doesn't take of an option is a message at the prompt and a skip
// line from a config file.
func TestStatusOptionsSkipped(t *testing.T) {
	want := map[string]string{
		"set -g status 2": "status 2: only one status line",
	}
	c, _ := testClient(t, "")
	for line, msg := range want {
		c.message = ""
		mustRun(t, c, line)
		if c.message != sentence(msg) {
			t.Errorf("%s: message %q, want %q", line, c.message, msg)
		}
		home := configHome(t, map[string]string{".tmux.conf": line + "\n"})
		c2, _ := configClient(t, Options{}, defaultPaths(home)...)
		if got := msgTexts(c2, true); !slices.Equal(got, []string{"~/.tmux.conf:1: " + msg}) {
			t.Errorf("%s: skips %q", line, got)
		}
	}
}

func TestParseStyle(t *testing.T) {
	for in, want := range map[string]cellStyle{
		"bg=red,fg=colour33":                  {Style: render.Style{Fg: pal(33), Bg: pal(1)}},
		"fg=#ff8000 bg=brightblue":            {Style: render.Style{Fg: render.Color{Kind: render.ColorRGB, V: 0xff8000}, Bg: pal(12)}},
		"bg=themelightgrey":                   {Style: render.Style{Bg: theme("lightgrey")}},
		"bg=red,bold,reverse,nobold":          {Style: render.Style{Bg: pal(1), Attrs: render.AttrInverse}},
		"fg=red,default":                      {},
		"bg=red,align=centre,noalign,list=on": {Style: render.Style{Bg: pal(1)}, align: "centre"},
		"curly-underscore,acs":                {Style: render.Style{Attrs: render.AttrUnderline}},
		"noattr,fill=red,us=red,bold":         {Style: render.Style{Attrs: render.AttrBold}, noattr: true, fill: new(pal(1))},
	} {
		if got, ok := parseStyle(in); !ok || !reflect.DeepEqual(got, want) {
			t.Errorf("%q: %+v, %v; want %+v", in, got, ok, want)
		}
	}
	for _, in := range []string{"bg=red,#{session_name}", "bg=#fff", "fg=colour256", "bg=notacolour,bold", "bg=bright-red"} {
		if got, ok := parseStyle(in); ok {
			t.Errorf("%q: %+v", in, got)
		}
	}
}
