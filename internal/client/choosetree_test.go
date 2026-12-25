package client

import (
	"slices"
	"strings"
	"testing"
	"testing/synctest"
)

// treeText is the open tree's lines, a > before the selected one.
func treeText(t *testing.T, c *Client) []string {
	t.Helper()
	rows := frameRows(t, c)
	tree, ok := c.overlay.(*chooseTree)
	if !ok {
		t.Fatalf("overlay %#v, want the tree", c.overlay)
	}
	var out []string
	for i := range tree.lines() {
		row := strings.TrimRight(rows[c.listY0()+i-tree.top], " ")
		if i == tree.cur {
			row = ">" + row
		}
		out = append(out, row)
	}
	return out
}

// The tree lists the sessions with their windows, folds as tmux's does,
// and switches to what is chosen.
func TestChooseTree(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, _, _ := switchClient(t)
		startLoop(t, c)
		synctest.Wait()
		if err := switchRun(t, c, "choose-tree -Zw"); err != nil {
			t.Fatal(err)
		}
		check := func(what string, want ...string) {
			t.Helper()
			onLoop(t, c, func() {
				if got := treeText(t, c); !slices.Equal(got, want) {
					t.Errorf("%s:\n%q, want\n%q", what, got, want)
				}
			})
		}
		typed := func(names ...string) {
			onLoop(t, c, func() { press(c, names...) })
			synctest.Wait()
		}
		check("opened", "(0) - work: 2 windows (attached)", ">(1) ├─→ 0: one-10*", "(2) └─→ 1: zshZ",
			"(3) - zeta: 2 windows", "(4) ├─→ 0: z0*", "(5) └─→ 1: z1", "(6) - alpha: 1 windows", "(7) └─→ 0: a0*")
		typed("Left", "j")
		check("Left, j", "(0) + work: 2 windows (attached)", ">(1) - zeta: 2 windows", "(2) ├─→ 0: z0*", "(3) └─→ 1: z1", "(4) - alpha: 1 windows", "(5) └─→ 0: a0*")
		typed("Right", "M--")
		check("Right, M--", "(0) + work: 2 windows (attached)", ">(1) + zeta: 2 windows", "(2) + alpha: 1 windows")
		typed("Right", "3")
		if msg := onSession(t, c, "line 3 chosen", "s-z", "zeta"); msg != "" {
			t.Errorf("message %q", msg)
		}
		onLoop(t, c, func() {
			if c.overlay != nil || c.win != "w-z1" {
				t.Errorf("overlay %v, window %s; want none, w-z1", c.overlay, c.win)
			}
		})
	})
}
