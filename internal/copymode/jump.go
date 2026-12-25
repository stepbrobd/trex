// This file is derived from tmux 3.8's window-copy.c, grid-reader.c and format.c,
// whose copyright and permission notice follow.
//
// Copyright (c) 2007 Nicholas Marriott <nicholas.marriott@gmail.com>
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

package copymode

import (
	"strconv"
	"strings"
)

// Commands that look for a character: the jumps, the matching bracket and
// the word at the cursor.

// jump is a jump command's kind and character, kept for jump-again and
// jump-reverse (tmux's jumptype and jumpchar).
type jump struct {
	char  string
	back  bool
	short bool // stop one character before it
}

// argCommands are the commands that take an argument.
var argCommands = map[string]func(v *View, arg string, n int){
	"jump-forward":     jumpCommand(false, false),
	"jump-backward":    jumpCommand(true, false),
	"jump-to-forward":  jumpCommand(false, true),
	"jump-to-backward": jumpCommand(true, true),
	"goto-line":        func(v *View, arg string, _ int) { v.gotoLine(arg) },
}

func jumpCommand(back, short bool) func(*View, string, int) {
	return func(v *View, arg string, n int) {
		for _, r := range arg {
			v.jump = jump{string(r), back, short}
			v.jumpAgain(false, n)
			return
		}
	}
}

// jumpAgain repeats the last jump, the other way if reverse.
func (v *View) jumpAgain(reverse bool, n int) bool {
	j := v.jump
	if j.char == "" {
		return false
	}
	j.back = j.back != reverse
	return v.steps(n, func() bool { v.jumpTo(j); return false })
}

// jumpTo is window_copy_cursor_jump and its three kin.
func (v *View) jumpTo(j jump) {
	r := v.reader()
	if j.back {
		r.left(false)
		if j.short {
			r.left(false)
		}
		if r.jumpBack(j.char) {
			if j.short {
				r.right(true, false, false)
			}
			v.acquireBack(r)
		}
		return
	}
	r.cx++
	if j.short {
		r.cx++
	}
	if r.jump(j.char) {
		if j.short {
			r.left(true)
		}
		v.acquireDown(r.cx, r.cy)
	}
}

// jump moves to char on the wrapped line, from the reader on
// (grid_reader_cursor_jump).
func (r *reader) jump(char string) bool {
	for x, y := r.cx, r.cy; ; x, y = 0, y+1 {
		for n := r.v.lineLength(y); x < n; x++ {
			if r.v.cell(x, y).Text == char {
				r.cx, r.cy = x, y
				return true
			}
		}
		if y == r.maxY() || !r.v.wrapped(y) {
			return false
		}
	}
}

// jumpBack is jump the other way (grid_reader_cursor_jump_back).
func (r *reader) jumpBack(char string) bool {
	for x, y := r.cx, r.cy; ; y-- {
		for ; x >= 0; x-- {
			if r.v.cell(x, y).Text == char {
				r.cx, r.cy = x, y
				return true
			}
		}
		if y == 0 || !r.v.wrapped(y-1) {
			return false
		}
		x = r.v.lineLength(y-1) - 1
	}
}

// gotoLine scrolls until the bottom row is that many rows above the last
// (window_copy_goto_line).
func (v *View) gotoLine(arg string) {
	n, err := strconv.ParseInt(arg, 10, 32)
	if err != nil || n < -1 {
		return
	}
	if n < 0 || int(n) > v.hsize() {
		n = int64(v.hsize())
	}
	v.oy = int(n)
	v.updateSelection(false)
}

const openBrackets, closeBrackets = "{[(", "}])"

// bracket is the cell's index in set, -1 if it isn't one of them.
func (v *View) bracket(x, y int, set string) int {
	if c := v.cell(x, y); len(c.Text) == 1 {
		return strings.Index(set, c.Text)
	}
	return -1
}

// nextMatchingBracket goes from the first bracket at the cursor or after it
// on the line to its match, n times, or from a closing one back n times
// (window_copy_cmd_next_matching_bracket).
func (v *View) nextMatchingBracket(n int) bool {
	back := false
	return v.steps(n, func() bool {
		if !back {
			back = v.nextBracket(n)
		}
		return false
	})
}

// nextBracket is one step of it, or all n when they go back, which it
// reports.
func (v *View) nextBracket(count int) (back bool) {
	x, y := v.Cursor().X, v.Cursor().Y
	n := v.lineLength(y)
	if n == 0 {
		return false
	}
	for v.bracket(x, y, openBrackets+closeBrackets) < 0 {
		if x++; x > n+1 {
			if y == v.rows-1 || !v.wrapped(y) {
				return false
			}
			x, y = 0, y+1
			n = v.lineLength(y)
		}
	}
	if v.bracket(x, y, closeBrackets) >= 0 {
		from := v.Cursor()
		v.scrollTo(x, y)
		v.steps(count, func() bool { v.previousMatchingBracket(); return false })
		if p := v.Cursor(); v.bracket(p.X, p.Y, closeBrackets) >= 0 {
			v.scrollTo(from.X, from.Y)
		}
		return true
	}
	i := v.bracket(x, y, openBrackets)
	for depth := 1; depth > 0; {
		if x++; x > n+1 {
			if y == v.rows-1 {
				return false
			}
			x, y = 0, y+1
			n = v.lineLength(y)
		}
		switch v.cell(x, y).Text {
		case openBrackets[i : i+1]:
			depth++
		case closeBrackets[i : i+1]:
			depth--
		}
	}
	v.scrollTo(x, y)
	return false
}

// previousMatchingBracket goes from the closing bracket at the cursor back
// to its match (window_copy_cmd_previous_matching_bracket).
func (v *View) previousMatchingBracket() {
	x, y := v.Cursor().X, v.Cursor().Y
	i := v.bracket(x, y, closeBrackets)
	if i < 0 {
		return
	}
	for depth := 1; depth > 0; {
		for x--; x < 0; x = v.lineLength(y) - 1 {
			if y--; y < 0 {
				return
			}
		}
		switch v.cell(x, y).Text {
		case closeBrackets[i : i+1]:
			depth++
		case openBrackets[i : i+1]:
			depth--
		}
	}
	v.scrollTo(x, y)
}

// WordAtCursor is the word at the cursor (#{copy_cursor_word},
// format_grid_word), "" on a separator.
func (v *View) WordAtCursor() string {
	set := v.Separators + " "
	x, y := v.Cursor().X, v.Cursor().Y
	inWord := func(x, y int) bool {
		return !isPadding(v.cell(x, y)) && v.inSet(x, y, set) == 0 && !isBlank(v.cell(x, y))
	}
	if !inWord(x, y) {
		return ""
	}
	for {
		px, py := x-1, y
		if px < 0 {
			if y == 0 || !v.wrapped(y-1) {
				break
			}
			px, py = v.lineLength(y-1)-1, y-1
		}
		if px >= 0 && isPadding(v.cell(px, py)) {
			px--
		}
		if px < 0 || !inWord(px, py) {
			break
		}
		x, y = px, py
	}
	var b strings.Builder
	for x < v.sx && (isPadding(v.cell(x, y)) || inWord(x, y)) {
		b.WriteString(v.cell(x, y).Text)
		if x++; x >= v.lineLength(y) {
			if !v.wrapped(y) {
				break
			}
			x, y = 0, y+1
		}
	}
	return b.String()
}
