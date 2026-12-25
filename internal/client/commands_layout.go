package client

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"ysun.co/trex/internal/command"
	"ysun.co/trex/internal/layout"
	"ysun.co/trex/internal/rex"
)

func init() {
	commands.Register(command.Spec{Name: "select-layout", Alias: "selectl", Flags: "Enpt:", MaxArgs: 1,
		Usage: "[-Enp] [-t target-pane] [layout-name]", ViewChanging: true, Check: checkSelectLayout}, cmdSelectLayout)
	commands.Register(command.Spec{Name: "next-layout", Alias: "nextl", Flags: "t:",
		Usage: "[-t target-window]", ViewChanging: true}, func(x *Ctx, a *command.Args) error { return x.stepLayout(a, 1) })
	commands.Register(command.Spec{Name: "previous-layout", Alias: "prevl", Flags: "t:",
		Usage: "[-t target-window]", ViewChanging: true}, func(x *Ctx, a *command.Args) error { return x.stepLayout(a, -1) })
	commands.Register(command.Spec{Name: "rotate-window", Alias: "rotatew", Flags: "DUZt:",
		Usage: "[-DUZ] [-t target-window]", ViewChanging: true}, cmdRotateWindow)

	bindDefault("prefix", "Space", "next-layout", "Select next layout")
	bindDefault("prefix", "E", "select-layout -E", "Spread panes out evenly")
	for i, name := range []string{"even-horizontal", "even-vertical", "main-horizontal", "main-vertical", "tiled", "main-horizontal-mirrored", "main-vertical-mirrored"} {
		bindDefault("prefix", fmt.Sprintf("M-%d", i+1), "select-layout "+name, "Set the "+name+" layout")
	}
	bindDefault("prefix", "C-o", "rotate-window", "Rotate through the panes")
	bindDefault("prefix", "M-o", "rotate-window -D", "Rotate through the panes in reverse")
}

// windowLayout is the preset layout a window was last given: its place in
// layout.Arrangements, and the window's panes in order as it took them and
// as it put them (a mirrored layout's main pane comes last).
type windowLayout struct {
	index         int
	order, placed []string
}

// findLayout is a preset layout by its name or the start of one.
func findLayout(name string) (int, error) {
	if i := slices.Index(layout.Arrangements, name); i >= 0 {
		return i, nil
	}
	found := -1
	for i, n := range layout.Arrangements {
		if strings.HasPrefix(n, name) {
			if found >= 0 {
				return 0, fmt.Errorf("invalid layout: %s", name)
			}
			found = i
		}
	}
	if found < 0 {
		return 0, fmt.Errorf("invalid layout: %s", name)
	}
	return found, nil
}

func checkSelectLayout(a *command.Args) error {
	if len(a.Positional) == 0 {
		return nil
	}
	_, err := findLayout(a.Positional[0])
	return err
}

// cmdSelectLayout is select-layout: a preset layout by name, the next or
// the previous one, the last one again, or with -E the panes beside the
// target spread out evenly.
//
// TODO: tmux also takes a layout as list-windows writes it.
func cmdSelectLayout(x *Ctx, a *command.Args) error {
	switch {
	case a.Has('n'):
		return x.stepLayout(a, 1)
	case a.Has('p'):
		return x.stepLayout(a, -1)
	}
	block, err := x.Pane(a)
	w := x.c.windowOf(block)
	if err != nil || w == nil {
		return err
	}
	if a.Has('E') {
		lay := x.unzoomed(w)
		tree := lay.Spread(block)
		x.reshape(lay, &tree)
		return nil
	}
	if len(a.Positional) > 0 {
		i, err := findLayout(a.Positional[0])
		if err != nil {
			return err
		}
		x.arrange(w, i)
	} else if last, ok := x.c.layouts[w.WindowID]; ok {
		x.arrange(w, last.index)
	}
	return nil
}

// stepLayout gives -t's window the preset layout by places after its last
// one.
func (x *Ctx) stepLayout(a *command.Args, by int) error {
	w, err := x.Window(a)
	if err != nil || w == nil {
		return err
	}
	i, n := 0, len(layout.Arrangements)
	if last, ok := x.c.layouts[w.WindowID]; ok {
		i = wrap(last.index, by, n)
	} else if by < 0 {
		i = n - 1
	}
	x.arrange(w, i)
	return nil
}

// arrange gives w's tiled panes a preset layout.
func (x *Ctx) arrange(w *rex.Window, i int) {
	c := x.c
	last, panes := c.layouts[w.WindowID], tiledOrder(w)
	// Calls on their way (a key pressed again before the view came) leave
	// the view's tree, and its order, behind what the server has.
	behind := c.focusMoving()
	if slices.Equal(last.placed, panes) || behind && samePanes(last.order, panes) {
		panes = last.order
	}
	if len(panes) < 2 {
		c.layouts[w.WindowID] = windowLayout{index: i}
		return
	}
	lay := x.unzoomed(w)
	tree := layout.Arrange(layout.Arrangements[i], panes, lay.Area, c.windowOpt(w.WindowID).String)
	c.layouts[w.WindowID] = windowLayout{i, panes, layout.Blocks(&tree)}
	if behind {
		x.place(&tree)
	} else {
		x.reshape(lay, &tree)
	}
}

func samePanes(a, b []string) bool {
	return slices.Equal(slices.Sorted(slices.Values(a)), slices.Sorted(slices.Values(b)))
}

// unzoomed ends w's zoom, if any, and is its tiled panes' layout then.
func (x *Ctx) unzoomed(w *rex.Window) *layout.Result {
	x.unzoom(w)
	return x.plainLayout(w)
}

// plainLayout is w's tiled panes' layout without its zoom.
func (x *Ctx) plainLayout(w *rex.Window) *layout.Result {
	plain := *w
	plain.TiledZoomedBlockID = ""
	return layout.Compute(&plain, x.commandArea(w))
}

// TODO: with the window's focus on a floating pane, this names the floating
// layers' zoom, not the layout's: repro: zoom a tiled pane, focus a float,
// resize-pane -t :.0 -R.
func (x *Ctx) unzoom(w *rex.Window) {
	if w.TiledZoomedBlockID != "" {
		x.goView("session.zoom_block", map[string]any{"session_id": x.c.session, "window_id": w.WindowID, "zoom": false})
	}
}

// reshape makes lay's tree into to: by its ratios if that is all that
// differs, else by moving its panes.
func (x *Ctx) reshape(lay *layout.Result, to *rex.Node) {
	targets, ok := lay.Retarget(to)
	if !ok {
		x.place(to)
		return
	}
	for _, t := range targets {
		x.setSplitRatio(t.Border, t.Ratio)
	}
}

// place moves panes, each once, until they are as in n: its first pane
// stays, and the first pane of each split's after side goes beside the
// first of its before side. What hasn't moved yet stays around them and is
// gone at the end.
func (x *Ctx) place(n *rex.Node) {
	s := n.Split
	if s == nil {
		return
	}
	x.goView("session.move_block", map[string]any{
		"session_id": x.c.session, "block_id": layout.Blocks(&s.After)[0], "anchor_block_id": layout.Blocks(&s.Before)[0],
		"direction": s.Direction, "side": "after", "ratio": s.Ratio,
	})
	x.place(&s.Before)
	x.place(&s.After)
}

// cmdRotateWindow moves each tiled pane to the place of the one before it,
// or with -D after it. The place that was active stays active.
func cmdRotateWindow(x *Ctx, a *command.Args) error {
	w, err := x.Window(a)
	if err != nil || w == nil {
		return err
	}
	panes := tiledOrder(w)
	if len(panes) < 2 {
		return nil
	}
	if !a.Has('Z') {
		x.unzoom(w)
	}
	active := slices.Index(panes, w.FocusedBlockID)
	if a.Has('D') {
		slices.Reverse(panes)
	}
	for _, b := range panes[1:] {
		x.goViewAsserted("session.swap_blocks", map[string]any{"session_id": x.c.session, "block_id": panes[0], "other_block_id": b}, nil)
	}
	if active >= 0 && w.WindowID == x.c.win {
		if a.Has('D') {
			active = len(panes) - 1 - active
		}
		x.focusBlock(panes[wrap(active, 1, len(panes))], false, nil)
	}
	return nil
}

// breakPane moves block to a window of its own. Rex makes a window only
// with new blocks in it, so it makes one with a shell, puts the pane beside
// that, and closes the shell.
func (x *Ctx) breakPane(a *command.Args, w *rex.Window, block string) error {
	if len(paneOrder(w)) < 2 {
		return nil
	}
	c := x.c
	x.goViewAsserted("session.new_window", map[string]any{"session_id": c.session, "layout": shellLayout(a), "focus": !a.Has('d')}, func(result json.RawMessage, err error) {
		var r struct {
			BlockIDs []string `json:"block_ids"`
		}
		if err != nil || json.Unmarshal(result, &r) != nil || len(r.BlockIDs) != 1 {
			return
		}
		x.goView("session.move_block", map[string]any{"session_id": c.session, "block_id": block, "anchor_block_id": r.BlockIDs[0]})
		x.goView("block.close", map[string]any{"session_id": c.session, "block_id": r.BlockIDs[0]})
		if !a.Has('d') {
			x.newWindowMade(result, nil)
		}
	})
	return nil
}
