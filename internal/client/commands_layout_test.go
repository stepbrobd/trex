package client

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"

	"ysun.co/trex/internal/layout"
	"ysun.co/trex/internal/rex"
)

// layoutRex plays the calls a client made on its view's first window, as the
// server would.
func layoutRex(t *testing.T, c *Client, calls []call) {
	t.Helper()
	tree := c.view.Windows[0].Tiled().Layout
	var find func(n *rex.Node, id string) *rex.Node
	find = func(n *rex.Node, id string) *rex.Node {
		if n.Split == nil {
			if n.BlockID == id {
				return n
			}
			return nil
		}
		if m := find(&n.Split.Before, id); m != nil {
			return m
		}
		return find(&n.Split.After, id)
	}
	var drop func(n *rex.Node, id string)
	drop = func(n *rex.Node, id string) {
		switch s := n.Split; {
		case s == nil:
		case s.Before.BlockID == id:
			*n = s.After
		case s.After.BlockID == id:
			*n = s.Before
		default:
			drop(&s.Before, id)
			drop(&s.After, id)
		}
	}
	for _, cl := range calls {
		var p struct {
			Block     string `json:"block_id"`
			Anchor    string `json:"anchor_block_id"`
			Other     string `json:"other_block_id"`
			Direction string
			Ratio     float64
		}
		if err := json.Unmarshal([]byte(cl.Payload), &p); err != nil {
			t.Fatal(err)
		}
		switch cl.Method {
		case "session.move_block":
			drop(tree, p.Block)
			at := find(tree, p.Anchor)
			*at = rex.Node{Split: &rex.Split{Direction: p.Direction, Ratio: p.Ratio, Before: *at, After: rex.Node{BlockID: p.Block}}}
		case "session.swap_blocks":
			a, b := find(tree, p.Block), find(tree, p.Other)
			a.BlockID, b.BlockID = b.BlockID, a.BlockID
		case "session.focus_block":
			c.view.Windows[0].FocusedBlockID = p.Block
		default:
			t.Errorf("unexpected %v", cl)
		}
	}
	c.view.Revision++
	c.viewCalls, c.owed = 0, false
	c.applyView()
}

// fivePanes is a client whose window has five panes, p0 to p4, with p1
// focused.
func fivePanes(t *testing.T) (*Client, *fakeLink) {
	t.Helper()
	c, rec := testClient(t, "")
	c.w, c.h = 80, 25
	leaf := func(id string) rex.Node { return rex.Node{BlockID: id} }
	pair := func(dir string, a, b rex.Node) rex.Node {
		return rex.Node{Split: &rex.Split{Direction: dir, Ratio: 0.5, Before: a, After: b}}
	}
	tree := pair("horizontal", pair("vertical", leaf("p0"), leaf("p1")), pair("vertical", leaf("p2"), pair("horizontal", leaf("p3"), leaf("p4"))))
	w := &c.view.Windows[0]
	w.Layers[0].Layout, w.Layers[0].Blocks, w.FocusedBlockID = &tree, nil, "p1"
	for _, id := range layout.Blocks(&tree) {
		w.Layers[0].Blocks = append(w.Layers[0].Blocks, rex.Block{BlockID: id, Owner: "me"})
		c.panes[id] = &paneState{}
	}
	c.applyView()
	rec.calls = nil
	return c, rec
}

// prefix Space goes through tmux's layouts, each pane moving once at most;
// a mirrored layout doesn't change which pane is the main one.
func TestNextLayout(t *testing.T) {
	c, rec := fivePanes(t)
	panes := []string{"p0", "p1", "p2", "p3", "p4"}
	area := c.lay.Area
	for i := range len(layout.Arrangements) + 1 {
		name := layout.Arrangements[i%len(layout.Arrangements)]
		press(c, "C-b", "Space")
		pump(c)
		if len(rec.calls) != 4 {
			t.Errorf("%s: %d calls", name, len(rec.calls))
		}
		layoutRex(t, c, rec.calls)
		rec.calls = nil
		want := layout.Arrange(name, panes, area, c.opt.String)
		if got, want := c.lay, layout.Compute(&rex.Window{Layers: []rex.Layer{{Kind: "tiled", Layout: &want}}}, area); !slices.Equal(got.Panes, want.Panes) {
			t.Errorf("%s: %+v, want %+v", name, got.Panes, want.Panes)
		}
	}
	mustRun(t, c, "select-layout even-h", "select-layout")
	if len(rec.calls) != 0 {
		t.Errorf("the layout it has: %v", rec.calls)
	}
	// Quicker than the view: each from the order the window will have.
	mustRun(t, c, "select-layout main-horizontal-m", "select-layout tiled")
	if len(rec.calls) != 8 || c.layouts["w0"].placed[0] != "p0" {
		t.Errorf("two at once: %d calls, %+v", len(rec.calls), c.layouts["w0"])
	}
	layoutRex(t, c, rec.calls)
	rec.calls = nil
	mustRun(t, c, "setw main-pane-width 20", "select-layout main-vertical")
	layoutRex(t, c, rec.calls)
	if r := c.lay.Panes[0].Rect; r.W != 20 {
		t.Errorf("main-pane-width 20: %+v", r)
	}
	for line, want := range map[string]string{"select-layout main": "invalid layout: main", "bind x select-layout 1234,80x24,0,0,1": "invalid layout: 1234,80x24,0,0,1"} {
		if err := runCmd(c, SrcPrompt, line); err == nil || err.Error() != want {
			t.Errorf("%s: %v", line, err)
		}
	}
	c, _ = testClient(t, "")
	mustRun(t, c, "next-layout", "next-layout")
	if i := c.layouts[c.win].index; i != 1 {
		t.Errorf("one pane, two steps: layout %d", i)
	}
}

func TestRotateWindow(t *testing.T) {
	c, rec := fivePanes(t)
	for _, tc := range []struct{ key, focus, order string }{
		{"C-o", "p2", "[p1 p2 p3 p4 p0]"}, {"M-o", "p1", "[p0 p1 p2 p3 p4]"}, {"M-o", "p0", "[p4 p0 p1 p2 p3]"},
	} {
		rec.calls = nil
		press(c, "C-b", tc.key)
		pump(c)
		layoutRex(t, c, rec.calls)
		if got := fmt.Sprint(tiledOrder(&c.view.Windows[0])); got != tc.order || c.focused() != tc.focus {
			t.Errorf("%s: %s with %s focused, want %s with %s", tc.key, got, c.focused(), tc.order, tc.focus)
		}
	}
}

// new-window -a puts the window after the current one, the last place
// needing no move.
func TestNewWindowAfter(t *testing.T) {
	c, rec := testClient(t, "")
	rec.replies = map[string]string{"session.new_window": `{"window_id":"w9","block_ids":["b9"],"revision":2}`}
	mustRun(t, c, "new-window -ad")
	pump(c)
	checkCalls(t, "new-window -ad", rec.calls,
		call{"session.new_window", `{"focus":false,"layout":` + shellJSON + `,"session_id":"sess"}`}, moveWin("w9", "w1"))
	setWin(c, "w1")
	rec.calls = nil
	mustRun(t, c, "new-window -ad")
	pump(c)
	checkCalls(t, "from the last window", rec.calls,
		call{"session.new_window", `{"focus":false,"layout":` + shellJSON + `,"session_id":"sess"}`})
}

// break-pane makes a window with a shell, moves the pane there and closes
// the shell.
func TestBreakPaneWindow(t *testing.T) {
	c, rec := testClient(t, "")
	rec.replies = map[string]string{"session.new_window": `{"window_id":"w9","block_ids":["b9"],"revision":2}`}
	press(c, "C-b", "!")
	pump(c)
	checkCalls(t, "prefix !", rec.calls,
		call{"session.new_window", `{"focus":true,"layout":` + shellJSON + `,"session_id":"sess"}`},
		call{"session.move_block", `{"anchor_block_id":"b9","block_id":"b0","session_id":"sess"}`},
		call{"block.close", `{"block_id":"b9","session_id":"sess"}`})
	if c.newWin.id != "w9" {
		t.Errorf("the new window isn't trex's next: %+v", c.newWin)
	}
	c, rec = testClient(t, "")
	mustRun(t, c, "break-pane -s :1.0")
	checkCalls(t, "a window's only pane", rec.calls)
}
