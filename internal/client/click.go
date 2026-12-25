package client

import (
	"time"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/RESPRiT/trex/internal/keys"
)

// clickTime is the most between two presses of a double or triple click,
// tmux's KEYC_CLICK_TIMEOUT.
const clickTime = 300 * time.Millisecond

// clickCount counts the presses of one button on one place, each within
// clickTime of the one before.
type clickCount struct {
	n      int
	button uv.MouseButton
	at     hit
	timer  *timer
}

func (k *clickCount) reset() {
	k.timer.Stop()
	*k = clickCount{}
}

// countClick counts a press that began a gesture. As in tmux, the third
// is a TripleClick at once, and the second a DoubleClick once clickTime
// has passed without a third. Either comes on top of the presses, which
// went where any press goes.
func (c *Client) countClick(me *mouseEvent) {
	k := &c.clicks
	if k.button != me.Button || k.at != me.Hit {
		k.n = 0
	}
	n := k.n + 1
	k.reset()
	if n == 3 {
		c.runClick(keys.TripleClick, me)
		return
	}
	k.n, k.button, k.at = n, me.Button, me.Hit
	k.timer = c.after(clickTime, func() {
		k.reset()
		if n == 2 {
			c.runClick(keys.DoubleClick, me)
		}
	})
}

// runClick runs the binding, if any, for a click of kind whose last press
// was me.
func (c *Client) runClick(kind string, me *mouseEvent) {
	if me.Target != "" && c.windowOf(me.Target) == nil {
		return
	}
	click := *me
	click.Kind = kind
	table := "root"
	if m := c.paneModes[me.Target]; m != nil {
		table = m.Table()
	}
	if b := c.binding(table, click.name()); b != nil {
		c.runMouseBinding(b, &click)
	}
}
