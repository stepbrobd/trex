package client

import (
	"bytes"
	"strings"
	"testing"

	"github.com/RESPRiT/trex/internal/layout"
	"github.com/RESPRiT/trex/internal/render"
)

// exampleBorders are a plain border colour and an active one chosen by
// whether this client's terminal is in a user option's list.
var exampleBorders = []string{
	`set -g pane-border-style "fg=colour240"`,
	`set -g pane-active-border-style "fg=#{?#{m:* #{client_tty} *,#{@remote-clients}},colour114,colour117}"`,
}

// threePanes lays window w0 out as b0 | (b2 over b3), b2 focused, so the
// borders have cells in both styles.
func threePanes(t *testing.T, c *Client) {
	t.Helper()
	addDrawer(t, c)
	c.view.Windows[0].FocusedBlockID = "b2"
	setLayout(t, c, ptr(split("s0", "horizontal", 0.5, leaf("b0"), split("s1", "vertical", 0.5, leaf("b2"), leaf("b3")))), "b0", "b2", "b3")
}

func ptr[T any](v T) *T { return &v }

// checkBorders checks every tiled border cell of f: in active where it
// is the focused pane's (layout's ActiveBorder, tmux's rule), else in
// normal; and that both occur.
func checkBorders(t *testing.T, c *Client, f *render.Frame, normal, active render.Style) {
	t.Helper()
	var focus layout.Rect
	for _, lp := range c.lay.Panes {
		if lp.BlockID == c.view.Windows[0].FocusedBlockID {
			focus = lp.Rect
		}
	}
	seen := map[bool]int{}
	a := c.lay.Area
	for y := a.Y; y < a.Y+a.H; y++ {
		for x := a.X; x < a.X+a.W; x++ {
			if !c.lay.IsBorder(x, y) {
				continue
			}
			on := c.lay.ActiveBorder(focus, x, y, true)
			want := map[bool]render.Style{false: normal, true: active}[on]
			if got := f.At(x, y).Style; got != want {
				t.Fatalf("border (%d,%d): %+v, want %+v", x, y, got, want)
			}
			seen[on]++
		}
	}
	if seen[false] == 0 || seen[true] == 0 {
		t.Fatalf("border cells by active: %v", seen)
	}
}

func mustFrame(t *testing.T, c *Client) *render.Frame {
	t.Helper()
	f, err := c.frame()
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// Literal styles: fg, bg and an attribute of each option are drawn (tmux
// 3.8 draws all three, measured); a colour not named is the terminal's
// default; unset again, trex's own colours.
func TestBorderStyleLiteral(t *testing.T) {
	c, _ := testClient(t, "")
	threePanes(t, c)
	checkBorders(t, c, mustFrame(t, c), styleBorder, styleBorderActive)
	mustRun(t, c, `set -g pane-border-style "fg=colour240,bg=colour17,dim"`,
		`setw -g pane-active-border-style "bg=colour22,bold"`)
	checkBorders(t, c, mustFrame(t, c),
		render.Style{Fg: pal(240), Bg: pal(17), Attrs: render.AttrFaint},
		render.Style{Bg: pal(22), Attrs: render.AttrBold})
	mustRun(t, c, "set -g pane-active-border-style fg=#ff0000,reverse")
	checkBorders(t, c, mustFrame(t, c),
		render.Style{Fg: pal(240), Bg: pal(17), Attrs: render.AttrFaint},
		render.Style{Fg: render.Color{Kind: render.ColorRGB, V: 0xff0000}, Attrs: render.AttrInverse})
	mustRun(t, c, "set -gu pane-border-style", "set -gu pane-active-border-style")
	checkBorders(t, c, mustFrame(t, c), styleBorder, styleBorderActive)
	if got := msgTexts(c, true); len(got) != 0 || c.message != "" {
		t.Errorf("skips %q, message %q", got, c.message)
	}
}

// The formatted active style follows the user option it reads, the style
// not set again.
func TestBorderStyleFormatted(t *testing.T) {
	c, _ := testClient(t, "")
	c.opts.tty = "/dev/pts/7"
	threePanes(t, c)
	mustRun(t, c, exampleBorders...)
	checkBorders(t, c, mustFrame(t, c), render.Style{Fg: pal(240)}, render.Style{Fg: pal(117)})
	c.dirty = false
	mustRun(t, c, "set -g @remote-clients ' /dev/pts/3 /dev/pts/7 '")
	if !c.dirty {
		t.Error("setting a user option doesn't redraw")
	}
	checkBorders(t, c, mustFrame(t, c), render.Style{Fg: pal(240)}, render.Style{Fg: pal(114)})
	mustRun(t, c, "set -gu @remote-clients")
	checkBorders(t, c, mustFrame(t, c), render.Style{Fg: pal(240)}, render.Style{Fg: pal(117)})
	if got := msgTexts(c, true); len(got) != 0 {
		t.Errorf("skips %q", got)
	}
}

// A floating layer's box takes the border styles: the active one while
// it holds the focused pane.
func TestBorderStyleFloat(t *testing.T) {
	c, _ := floatClient(t, 40, 14, nil, "")
	mustRun(t, c, `set -g pane-border-style "fg=colour240,bg=colour17"`, `set -g pane-active-border-style "fg=colour114,bold"`)
	f := mustFrame(t, c)
	a, b := c.lay.Floats[0].Outer, c.lay.Floats[1].Outer
	if got := f.At(a.X, a.Y); got.Text != "┌" || got.Style != (render.Style{Fg: pal(114), Attrs: render.AttrBold}) {
		t.Errorf("A's corner %+v, want ┌ in the active style", got)
	}
	if got := f.At(b.X+1, b.Y+b.H-1); got.Style != (render.Style{Fg: pal(240), Bg: pal(17)}) {
		t.Errorf("B's bottom edge %+v, want the plain style", got)
	}
}

// Outside a window another client sized, the outer border takes the
// border styles and the dots the inactive one's, whole.
func TestBorderStyleOutside(t *testing.T) {
	c, _ := outsideClient(t, 40, 12, ownersView("other", "other", "other"), otherSized, "")
	c.view.Windows[0].FocusedBlockID = "b3"
	mustRun(t, c, `set -g pane-border-style "fg=colour240,bg=colour17"`, `set -g pane-active-border-style "fg=colour114,bold"`)
	normal, active := render.Style{Fg: pal(240), Bg: pal(17)}, render.Style{Fg: pal(114), Attrs: render.AttrBold}
	f := mustFrame(t, c)
	for _, tc := range []struct {
		x, y int
		st   render.Style
	}{
		{20, 0, normal}, {20, 5, active}, {15, 6, active}, {5, 6, normal},
		{21, 0, normal}, {39, 10, normal}, // dots
	} {
		if got := f.At(tc.x, tc.y); got.Style != tc.st {
			t.Errorf("(%d,%d) %q: %+v, want %+v", tc.x, tc.y, got.Text, got.Style, tc.st)
		}
	}
}

// A formatted border style whose result is unchanged leaves the frame as
// it was: the second draw writes nothing, even after a user option that
// doesn't change the result is set.
func TestBorderStyleFrameUnchanged(t *testing.T) {
	c, _ := testClient(t, "")
	threePanes(t, c)
	mustRun(t, c, exampleBorders...)
	mustRun(t, c, `set -g status-style "bg=#{?#{@x},colour1,colour2}"`)
	var out bytes.Buffer
	r := render.New(&out)
	if err := r.Draw(mustFrame(t, c)); err != nil {
		t.Fatal(err)
	}
	if out.Len() == 0 {
		t.Fatal("the first draw wrote nothing")
	}
	for _, line := range []string{"", "set -g @other x", "set -g @remote-clients ' /dev/pts/9 '"} {
		if line != "" {
			mustRun(t, c, line)
		}
		out.Reset()
		if err := r.Draw(mustFrame(t, c)); err != nil {
			t.Fatal(err)
		}
		if out.Len() != 0 {
			t.Errorf("after %q the draw wrote %q", line, out.String())
		}
	}
}

// Two panes side by side: the focused one has its part of the line
// between them, as tmux 3.8 colours it (pane-border-indicators colour,
// the default: the left pane the top len/2+1 cells); off gives it the
// whole line, and setting the option redraws.
func TestBorderHalves(t *testing.T) {
	c, _ := testClient(t, "")
	addDrawer(t, c)
	c.w, c.h = 40, 10
	c.applyView()
	col := func() string {
		f := mustFrame(t, c)
		var b strings.Builder
		for y := 0; y < c.lay.Area.H; y++ {
			cell := f.At(20, y)
			switch {
			case cell.Text != "│":
				b.WriteString("?")
			case cell.Style == styleBorderActive:
				b.WriteString("A")
			case cell.Style == styleBorder:
				b.WriteString("n")
			default:
				b.WriteString("?")
			}
		}
		return b.String()
	}
	if c.lay.Area.H != 9 || len(c.lay.Panes) != 2 {
		t.Fatalf("area %+v, %d panes", c.lay.Area, len(c.lay.Panes))
	}
	for _, tc := range []struct{ focus, ind, want string }{
		{"b0", "", "AAAAAnnnn"},
		{"b2", "", "nnnnnAAAA"},
		{"b2", "both", "nnnnnAAAA"},
		{"b2", "off", "AAAAAAAAA"},
		{"b0", "arrows", "AAAAAAAAA"},
		{"b0", "colour", "AAAAAnnnn"},
	} {
		c.view.Windows[0].FocusedBlockID = tc.focus
		if tc.ind != "" {
			c.dirty = false
			mustRun(t, c, "setw -g pane-border-indicators "+tc.ind)
			if !c.dirty {
				t.Errorf("%s: no redraw", tc.ind)
			}
		}
		if got := col(); got != tc.want {
			t.Errorf("%s focused, indicators %q: %s, want %s", tc.focus, tc.ind, got, tc.want)
		}
	}
	if got := msgTexts(c, true); len(got) != 0 {
		t.Errorf("skips %q", got)
	}
}
