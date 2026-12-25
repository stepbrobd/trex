// This file is derived from tmux 3.8's layout-set.c, whose copyright and
// permission notice follow.
//
// Copyright (c) 2009 Nicholas Marriott <nicholas.marriott@gmail.com>
//
// Permission to use, copy, modify, and distribute this software for any
// purpose with or without fee is hereby granted, provided that the above
// copyright notice and this permission notice appear in all copies.
//
// THE SOFTWARE IS PROVIDED "AS IS" AND THE AUTHOR DISCLAIMS ALL WARRANTIES
// WITH REGARD TO THIS SOFTWARE INCLUDING ALL IMPLIED WARRANTIES OF
// MERCHANTABILITY AND FITNESS. IN NO EVENT SHALL THE AUTHOR BE LIABLE FOR
// ANY SPECIAL, DIRECT, INDIRECT, OR CONSEQUENTIAL DAMAGES OR ANY DAMAGES
// WHATSOEVER RESULTING FROM LOSS OF MIND, USE, DATA OR PROFITS, WHETHER
// IN AN ACTION OF CONTRACT, NEGLIGENCE OR OTHER TORTIOUS ACTION, ARISING
// OUT OF OR IN CONNECTION WITH THE USE OR PERFORMANCE OF THIS SOFTWARE.

package layout

import (
	"slices"
	"strconv"
	"strings"

	"ysun.co/trex/internal/rex"
)

// Arrangements are tmux's preset layouts, in next-layout's order.
var Arrangements = []string{
	"even-horizontal", "even-vertical", "main-horizontal", "main-horizontal-mirrored",
	"main-vertical", "main-vertical-mirrored", "tiled",
}

// Arrange is the tree that puts panes in area as one of Arrangements does,
// cell for cell as tmux's layout-set.c; option reads the options it goes by
// (main-pane-width and the like).
func Arrange(name string, panes []string, area Rect, option func(string) string) rex.Node {
	nodes := make([]rex.Node, len(panes))
	for i, id := range panes {
		nodes[i].BlockID = id
	}
	switch name {
	case "even-horizontal":
		return row("horizontal", nodes, spread(area.W, len(nodes)))
	case "even-vertical":
		return row("vertical", nodes, spread(area.H, len(nodes)))
	case "tiled":
		limit, _ := strconv.Atoi(option("tiled-layout-max-columns"))
		return tile(nodes, area, limit)
	}
	if len(nodes) < 2 {
		return nodes[0]
	}
	dir, across, size, length, key, dflt := "vertical", "horizontal", area.H, area.W, "height", 24
	if strings.HasPrefix(name, "main-vertical") {
		dir, across, size, length, key, dflt = across, dir, length, size, "width", 80
	}
	first, rest := mainSizes(size-1, dflt, option("main-pane-"+key), option("other-pane-"+key))
	others := row(across, nodes[1:], spread(length, len(nodes)-1))
	if strings.HasSuffix(name, "-mirrored") {
		return row(dir, []rex.Node{others, nodes[0]}, []int{rest, first})
	}
	return row(dir, []rex.Node{nodes[0], others}, []int{first, rest})
}

// row puts nodes side by side in direction dir, each with its size in cells.
func row(dir string, nodes []rex.Node, sizes []int) rex.Node {
	if len(nodes) == 1 {
		return nodes[0]
	}
	n := rex.Node{Split: &rex.Split{Direction: dir, Before: nodes[0], After: row(dir, nodes[1:], sizes[1:])}}
	resize(&n, dir, sizes)
	return n
}

// resize gives the parts of n's row in direction dir their sizes, and
// returns how many cells they take and the sizes left over.
func resize(n *rex.Node, dir string, sizes []int) (int, []int) {
	if n.Split == nil || n.Split.Direction != dir {
		return sizes[0], sizes[1:]
	}
	before, sizes := resize(&n.Split.Before, dir, sizes)
	after, sizes := resize(&n.Split.After, dir, sizes)
	n.Split.Ratio = float64(before) / float64(max(before+after, 1)) // divide's inverse
	return before + after + 1, sizes
}

// spread shares size cells, less the lines between them, among n panes, the
// first ones getting what doesn't divide.
func spread(size, n int) []int {
	each, over := max(size-(n-1), 0)/n, max(size-(n-1), 0)%n
	sizes := make([]int, n)
	for i := range sizes {
		sizes[i] = each
		if i < over {
			sizes[i]++
		}
	}
	return sizes
}

// mainSizes shares size cells between the main pane and the others, by
// main-pane-* and other-pane-*.
func mainSizes(size, dflt int, mainOpt, otherOpt string) (first, rest int) {
	first, ok := cellsOf(mainOpt, size)
	if !ok {
		first = dflt
	}
	if first+1 >= size {
		first = max(size-1, 1)
		return first, 1
	}
	if rest, ok = cellsOf(otherOpt, size); !ok || rest == 0 || size-rest < first {
		return first, size - first
	}
	return size - rest, rest
}

// cellsOf reads a number of cells, or a percentage of size.
func cellsOf(s string, size int) (int, bool) {
	s, percent := strings.CutSuffix(s, "%")
	n, err := strconv.Atoi(s)
	if percent {
		n = size * n / 100
	}
	return n, err == nil && n >= 0 && n <= size
}

// tile puts nodes in rows of equal columns, no more than limit if it isn't
// 0; the last row and the last column take what is left.
func tile(nodes []rex.Node, area Rect, limit int) rex.Node {
	n, rows, cols := len(nodes), 1, 1
	for rows*cols < n {
		if rows++; rows*cols < n && (limit == 0 || cols < limit) {
			cols++
		}
	}
	width, height := max((area.W-(cols-1))/cols, 1), max((area.H-(rows-1))/rows, 1)
	var lines []rex.Node
	var heights []int
	for len(nodes) > 0 {
		k := min(cols, len(nodes))
		widths := make([]int, k)
		for i := range widths {
			widths[i] = width
		}
		widths[k-1] = area.W - (k-1)*(width+1)
		lines, heights = append(lines, row("horizontal", nodes[:k], widths)), append(heights, height)
		nodes = nodes[k:]
	}
	last := len(heights) - 1
	heights[last] = area.H - last*(height+1)
	return row("vertical", lines, heights)
}

// Spread is this layout's tree with the row or column of block's pane
// shared evenly, or if it is already, the next one out that isn't, as
// select-layout -E does.
func (r *Result) Spread(block string) rex.Node {
	if r.root == nil {
		return rex.Node{}
	}
	tree := clone(*r.root)
	spreadOut(&tree, r.Area, block)
	return tree
}

func clone(n rex.Node) rex.Node {
	if n.Split != nil {
		s := *n.Split
		s.Before, s.After = clone(s.Before), clone(s.After)
		n.Split = &s
	}
	return n
}

// spreadOut reports whether it changed something in n, laid out in area.
func spreadOut(n *rex.Node, area Rect, block string) bool {
	if n.Split == nil || !holds(n, block) {
		return false
	}
	dir, size := n.Split.Direction, area.W
	if dir == "vertical" {
		size = area.H
	}
	var sizes []int
	for _, p := range parts(n, dir, area, nil) {
		if spreadOut(p.node, p.area, block) {
			return true
		}
		if dir == "vertical" {
			sizes = append(sizes, p.area.H)
		} else {
			sizes = append(sizes, p.area.W)
		}
	}
	even := spread(size, len(sizes))
	if slices.Equal(sizes, even) {
		return false
	}
	resize(n, dir, even)
	return true
}

type part struct {
	node *rex.Node
	area Rect
}

// parts appends the parts of n's row in direction dir to ps.
func parts(n *rex.Node, dir string, area Rect, ps []part) []part {
	if n.Split == nil || n.Split.Direction != dir {
		return append(ps, part{n, area})
	}
	before, after, _, _ := sides(n.Split, n.Split.Ratio, area)
	return parts(&n.Split.After, dir, after, parts(&n.Split.Before, dir, before, ps))
}

// sides are the areas of a split's sides and the line between them.
func sides(s *rex.Split, ratio float64, area Rect) (before, after, line Rect, ok bool) {
	before, after, line = area, area, area
	if s.Direction == "vertical" {
		before.H, after.H, ok = divide(area.H, ratio)
		line.Y, line.H = area.Y+before.H, 1
		after.Y = line.Y + 1
	} else {
		before.W, after.W, ok = divide(area.W, ratio)
		line.X, line.W = area.X+before.W, 1
		after.X = line.X + 1
	}
	return before, after, line, ok
}

// Retarget is the ratios that make this layout's tree to; ok is false if
// they differ in more than ratios.
func (r *Result) Retarget(to *rex.Node) (targets []Target, ok bool) {
	if r.root == nil {
		return nil, false
	}
	ok = retarget(r.root, to, r.Area, &targets)
	return targets, ok
}

func retarget(n, to *rex.Node, area Rect, targets *[]Target) bool {
	if n.Split == nil || to.Split == nil {
		return n.Split == to.Split && n.BlockID == to.BlockID
	}
	if n.Split.Direction != to.Split.Direction {
		return false
	}
	before, after, line, ok := sides(n.Split, to.Split.Ratio, area)
	if ok {
		*targets = append(*targets, Target{newBorder(n.Split, line, area), to.Split.Ratio})
	}
	return retarget(&n.Split.Before, &to.Split.Before, before, targets) &&
		retarget(&n.Split.After, &to.Split.After, after, targets)
}

// Blocks are the tree's panes in order.
func Blocks(n *rex.Node) []string {
	if n.Split == nil {
		if n.BlockID == "" {
			return nil
		}
		return []string{n.BlockID}
	}
	return append(Blocks(&n.Split.Before), Blocks(&n.Split.After)...)
}
