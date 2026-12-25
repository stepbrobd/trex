package client

import (
	"strconv"
	"time"

	"ysun.co/trex/internal/status"
)

// The status line is status-format's first line, whose default puts
// together status-left, status-right, status-justify and window-status-*.
// One is drawn every status-interval if it shows the time.
//
// TODO: status-format's lines after the first aren't drawn.

// barState is what the status line's formats keep between frames.
type barState struct {
	timed bool             // the last expansion used the time
	timer *timer           // redraws after status-interval, nil unless armed
	now   func() time.Time // the clock, nil for time.Now
}

func (c *Client) now() time.Time {
	if c.bar.now != nil {
		return c.bar.now()
	}
	return time.Now()
}

// barText is the status line's format expanded for m.
func (c *Client) barText(m *status.Model) string {
	f := c.newFormat(c.focused())
	f.run.model, f.timed = m, true
	line, _ := f.optionVar("status-format[0]")
	text := f.option(line)
	c.bar.timed = f.run.clock
	return text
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

// messageStyle is message-style, for messages and prompts.
func (c *Client) messageStyle() status.MessageStyle {
	s := c.style("message-style")
	if s.fill == nil && !c.statusOn() {
		s.fill = &s.Bg // no status line for the rest of the row to show
	}
	return status.MessageStyle{Style: s.Style, Fill: s.fill, Align: s.align}
}

// barRange is where column x is on the status line: the window whose range
// it is in, or -1, and the key tables' location there.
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
