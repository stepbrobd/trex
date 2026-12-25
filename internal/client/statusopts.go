package client

import (
	"github.com/RESPRiT/trex/internal/layout"
	"github.com/RESPRiT/trex/internal/render"
	"github.com/RESPRiT/trex/internal/rex"
)

// The status line's options (#26, step D): status on or off,
// status-position top or bottom, and the row's colours from status-style,
// status-bg and status-fg. The formats (status-left, window-status-* and
// the like) are in bar.go.
//
// With status off the panes get the row, and nothing shows there but a
// message or the command prompt, which take the row the status line
// would have (barRow), drawn over the panes for as long as they show, as
// tmux 3.8 does (measured); the pending prefix doesn't show.

// statusOn reports whether the status line shows (status: 2 to 5 count as
// on, trex drawing one line).
func (c *Client) statusOn() bool { return c.opt.String("status") != "off" }

// statusTop reports whether the status line is at the top
// (status-position).
func (c *Client) statusTop() bool { return c.opt.String("status-position") == "top" }

// barRow is the row of the status line, or with status off the row it
// would have, which a message or the prompt takes; -1 for no rows.
func (c *Client) barRow() int {
	switch {
	case c.h <= 0:
		return -1
	case c.statusTop():
		return 0
	}
	return c.h - 1
}

// statusRow is the row the status line is drawn on, -1 with status off.
func (c *Client) statusRow() int {
	if !c.statusOn() {
		return -1
	}
	return c.barRow()
}

// paneArea is the screen but the status line's row: where the panes, help
// and the viewer go.
func (c *Client) paneArea() layout.Rect {
	switch {
	case !c.statusOn():
		return layout.Rect{W: c.w, H: c.h}
	case c.statusTop():
		return layout.Rect{Y: 1, W: c.w, H: max(c.h-1, 0)}
	}
	return layout.Rect{W: c.w, H: max(c.h-1, 0)}
}

// windowArea is where win is laid out: the pane area (paneArea), or,
// while another client sizes trex's window smaller (layout.Within), the
// cells of the pane area that window takes, at its top-left. A window
// other than trex's own is taken to fill the pane area.
func (c *Client) windowArea(win *rex.Window) layout.Rect {
	if c.lay != nil && win != nil && c.layWin == win.WindowID && c.lay.Outside() {
		return c.lay.Area
	}
	return c.paneArea()
}

// commandArea is where x's command measures win in cells: the window as
// laid out (windowArea), unless the command takes the panes (takes),
// which gives the window trex's size before the counts apply: then the
// pane area, as tmux has resized the window to its latest client when
// the command runs.
func (x *Ctx) commandArea(win *rex.Window) layout.Rect {
	if x.takes() {
		return x.c.paneArea()
	}
	return x.c.windowArea(win)
}

// takes reports whether x's command, once done, takes the panes shown: it
// is use (a key's or the prompt's, goView) under a window-size whose use
// takes (claimMode), on a live connection.
func (x *Ctx) takes() bool {
	return x.Src.isUse() && x.c.online() && claimMode(claimUse, x.c.winOpt().String("window-size")) == "take"
}

// statusStyle is the status line's style: status-style with status-bg and
// status-fg, unless default, over it, whichever was set last (measured).
func (c *Client) statusStyle() render.Style {
	st := c.style("status-style").Style
	if col, ok := parseColour(c.opt.String("status-bg")); ok && col.Kind != render.ColorDefault {
		st.Bg = col
	}
	if col, ok := parseColour(c.opt.String("status-fg")); ok && col.Kind != render.ColorDefault {
		st.Fg = col
	}
	return st
}
