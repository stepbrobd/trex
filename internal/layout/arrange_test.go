package layout

import (
	"cmp"
	"encoding/json"
	"fmt"
	"os"
	"testing"

	"github.com/RESPRiT/trex/internal/rex"
)

//go:generate go run gen.go

// Every pane is where tmux puts it.
func TestArrangeTmux(t *testing.T) {
	b, err := os.ReadFile("testdata/layouts.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		W, H, N int
		Name    string
		Options map[string]string
		Panes   [][4]int
	}
	if err := json.Unmarshal(b, &cases); err != nil {
		t.Fatal(err)
	}
	dflt := map[string]string{"main-pane-height": "24", "main-pane-width": "80", "other-pane-height": "0", "other-pane-width": "0", "tiled-layout-max-columns": "0"}
	for _, tc := range cases {
		var ids []string
		for i := range tc.N {
			ids = append(ids, fmt.Sprint(i))
		}
		area := Rect{W: tc.W, H: tc.H}
		tree := Arrange(tc.Name, ids, area, func(o string) string { return cmp.Or(tc.Options[o], dflt[o]) })
		lay := Compute(&rex.Window{Layers: []rex.Layer{{Kind: "tiled", Layout: &tree}}}, area)
		got := make([][4]int, tc.N)
		for _, p := range lay.Panes {
			i := 0
			fmt.Sscan(p.BlockID, &i)
			got[i] = [4]int{p.Rect.X, p.Rect.Y, p.Rect.W, p.Rect.H}
		}
		if fmt.Sprint(got) != fmt.Sprint(tc.Panes) {
			t.Errorf("%s of %d in %dx%d %v:\n got %v\nwant %v", tc.Name, tc.N, tc.W, tc.H, tc.Options, got, tc.Panes)
		}
	}
}

// The pane's own column, then the row it is in, then nothing.
func TestSpread(t *testing.T) {
	leaf := func(id string) rex.Node { return rex.Node{BlockID: id} }
	split := func(dir string, ratio float64, a, b rex.Node) rex.Node {
		return rex.Node{Split: &rex.Split{SplitID: a.BlockID + b.BlockID, Direction: dir, Ratio: ratio, Before: a, After: b}}
	}
	area := Rect{W: 100, H: 40}
	at := func(n *rex.Node) *Result {
		return Compute(&rex.Window{Layers: []rex.Layer{{Kind: "tiled", Layout: n}}}, area)
	}
	sizes := func(n *rex.Node) string {
		s := ""
		for _, p := range at(n).Panes {
			s += fmt.Sprintf("%s%dx%d ", p.BlockID, p.Rect.W, p.Rect.H)
		}
		return s
	}
	n := split("horizontal", 0.2, leaf("a"), split("horizontal", 0.7, split("vertical", 0.8, leaf("b"), leaf("c")), leaf("d")))
	for i, tc := range []struct{ block, want string }{
		{"b", "a20x40 b55x20 c55x19 d23x40 "}, {"b", "a33x40 b33x20 c33x19 d32x40 "}, {"b", "a33x40 b33x20 c33x19 d32x40 "},
	} {
		r := at(&n)
		tree := r.Spread(tc.block)
		targets, ok := r.Retarget(&tree)
		if got := sizes(&tree); got != tc.want || !ok || len(targets) != 3 {
			t.Errorf("%d: %s, want %s (%d targets, %v)", i, got, tc.want, len(targets), ok)
		}
		n = tree
	}
	other := split("vertical", 0.5, leaf("a"), leaf("b"))
	if _, ok := at(&n).Retarget(&other); ok {
		t.Error("another tree is no other ratios")
	}
}
