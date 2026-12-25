package client

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/RESPRiT/trex/internal/render"
	"github.com/RESPRiT/trex/internal/status"
)

// The status line drawn from tmux's format. While none of barOptions is
// set trex draws its own line (status.Draw). Once one is, it draws what
// tmux would: status-format's first line, whose default puts together
// status-left, status-right, status-justify and window-status-*, so any of
// them, or a whole status-format, looks as it does in tmux. A frame expands
// the formats (barformat.go) only if something they read may have changed
// (barKept), and one is drawn every status-interval if they show the time.
// trex's own notices (the pending prefix, "reconnecting…", the focus alert)
// are drawn over the right end.

// barOptions are the options that make trex draw tmux's status line.
var barOptions = []string{
	"status-format", "status-justify",
	"status-left", "status-left-length", "status-left-style",
	"status-right", "status-right-length", "status-right-style",
	"window-status-format", "window-status-current-format", "window-status-separator",
	"window-status-style", "window-status-current-style", "window-status-last-style",
	"window-status-bell-style", "window-status-activity-style",
}

// barState is what the status line's formats keep between frames.
type barState struct {
	noted map[string]bool // what noteBar said
	timed bool            // the last expansion used the time
	timer *timer          // redraws after status-interval, nil unless armed
	kept  barKept
	now   func() time.Time // the clock, nil for time.Now
}

// barKept is the last expansion, good for as long as what it was made from
// is the same: key and windows, or nothing if it read something else
// (barFormat.live).
type barKept struct {
	key     barKey
	windows []status.Window
	live    bool
	text    string
}

// barKey is what a line that isn't live depends on, with the windows. The
// second bounds how old the time and the host's name in it get.
type barKey struct {
	options, second     uint64
	w, h, base          int
	win, table, session string
}

func (c *Client) now() time.Time {
	if c.bar.now != nil {
		return c.bar.now()
	}
	return time.Now()
}

// barFormatted reports whether the status line is drawn from tmux's
// format.
func (c *Client) barFormatted() bool { return slices.ContainsFunc(barOptions, c.opt.IsSet) }

// barFormat is the status line's format expanded for m, nil while trex
// draws its own line.
func (c *Client) barFormat(m *status.Model) *status.Format {
	k := &c.bar.kept
	key := barKey{c.opt.Rev(), uint64(c.now().Unix()), c.w, c.h, m.Base, c.win, c.table, m.Session}
	if k.live || k.key != key || !slices.Equal(k.windows, m.Windows) {
		if !c.barFormatted() {
			c.bar.timed = false
			return nil
		}
		line, _ := c.optionVar("status-format[0]")
		run := c.expandBar(line, m)
		k.key, k.windows, k.live, k.text = key, m.Windows, run.live, run.text
		c.bar.timed = run.clock
	}
	return &status.Format{Text: k.text, Word: applyBarStyle}
}

// armBarTimer has the status line drawn again after status-interval, if it
// shows the time and isn't waiting already.
func (c *Client) armBarTimer() {
	s := c.opt.Number("status-interval")
	if !c.bar.timed || c.bar.timer != nil || s <= 0 {
		return
	}
	c.bar.timer = c.after(time.Duration(s)*time.Second, func() {
		c.bar.timer = nil
		c.dirty = c.dirty || c.bar.timed
	})
}

// barTimerChanged applies a new status-interval.
func (c *Client) barTimerChanged() {
	c.bar.timer.Stop()
	c.bar.timer = nil
}

// messageStyle is message-style for messages and prompts, nil while it
// isn't set: trex's default then, which fills the row.
func (c *Client) messageStyle() *status.MessageStyle {
	c.liveStyleOpt(&c.messageOpt)
	if c.messageOpt.cur == nil {
		return nil
	}
	ms := &status.MessageStyle{Style: *c.messageOpt.cur, Fill: c.messageOpt.fill}
	if ms.Fill == nil && !c.statusOn() {
		ms.Fill = &ms.Style.Bg // no status line for the rest of the row to show
	}
	return ms
}

// promptStyle is the prompt's style, and the background of the rest of its
// row, nil to leave the row as it is.
func (c *Client) promptStyle() (st render.Style, rest *render.Color) {
	if ms := c.messageStyle(); ms != nil {
		return ms.Style, ms.Fill
	}
	return stylePrompt, &stylePrompt.Bg
}

// cutFill splits message-style's value into its fill= colour, nil for
// none or one trex can't draw, and the rest.
func cutFill(v string) (string, *render.Color) {
	var fill *render.Color
	words := strings.FieldsFunc(v, func(r rune) bool { return r == ',' || r == ' ' })
	rest := slices.DeleteFunc(words, func(w string) bool {
		name, ok := strings.CutPrefix(w, "fill=")
		if !ok {
			return false
		}
		col, ok := parseColour(name)
		if ok {
			fill = &col
		}
		return ok
	})
	return strings.Join(rest, ","), fill
}

// modeStyle is mode-style, for what copy mode selects and its position.
func (c *Client) modeStyle() modeStyle {
	c.liveStyleOpt(&c.modeOpt)
	if c.modeOpt.cur == nil {
		return modeStyle{styleSelection, true}
	}
	v := c.opt.String("mode-style")
	return modeStyle{*c.modeOpt.cur, strings.Contains(v, "noattr")}
}

// modeStyle is a style put over cells that have their own: a colour it
// doesn't name stays the cell's, and so do the cell's attributes unless
// plain (measured: tmux's default mode-style has noattr).
type modeStyle struct {
	render.Style
	plain bool
}

func (m modeStyle) over(st render.Style) render.Style {
	if m.Fg.Kind != render.ColorDefault {
		st.Fg = m.Fg
	}
	if m.Bg.Kind != render.ColorDefault {
		st.Bg = m.Bg
	}
	if m.plain {
		st.Attrs = 0
	}
	st.Attrs |= m.Attrs
	return st
}

// barRange is where the pointer is on a status line drawn from a format:
// the window whose range is under column x, or -1, and the key tables'
// location there.
func (c *Client) barRange(x int) (window int, kind string) {
	for _, r := range c.mouse.ranges {
		if x < r.Start || x >= r.End {
			continue
		}
		if r.Kind != "window" {
			return -1, r.Kind
		}
		n, err := strconv.Atoi(r.Arg)
		if i := n - c.windowNumbers().shown(0); err == nil && i >= 0 && i < len(c.view.Windows) {
			return i, r.Kind
		}
		break
	}
	return -1, ""
}
