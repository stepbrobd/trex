package client

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/synctest"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/RESPRiT/trex/internal/command"
	"github.com/RESPRiT/trex/internal/keys"
	"github.com/RESPRiT/trex/internal/lineedit"
	"github.com/RESPRiT/trex/internal/render"
)

// helpRows returns the frame's rows, trailing blanks trimmed.
func helpRows(t *testing.T, c *Client) []string {
	t.Helper()
	f, err := c.frame()
	if err != nil {
		t.Fatal(err)
	}
	checkCellsSafe(t, f)
	var rows []string
	for y := range f.H {
		rows = append(rows, strings.TrimRight(rowText(f, y), " "))
	}
	return rows
}

// checkCellsSafe fails if any cell holds a control character.
func checkCellsSafe(t *testing.T, f *render.Frame) {
	t.Helper()
	for i, cell := range f.Cells {
		if strings.IndexFunc(cell.Text, lineedit.IsControl) >= 0 {
			t.Fatalf("cell %d,%d holds %q", i%f.W, i/f.W, cell.Text)
		}
	}
}

func openedHelp(t *testing.T, c *Client) *Help {
	t.Helper()
	h, ok := c.overlay.(*Help)
	if !ok {
		t.Fatalf("overlay %#v, want help", c.overlay)
	}
	return h
}

// hasLine reports whether help has a line for key with text.
func hasLine(h *Help, key, text string) bool {
	return slices.ContainsFunc(h.lines, func(l helpLine) bool { return l.key == key && l.text == text })
}

// prefix ? opens help on the default bindings' notes: the prefix table,
// copy-mode-vi, then the mouse; the status line stays.
func TestPrefixQuestionHelp(t *testing.T) {
	c, _ := testClient(t, "ctrl+b")
	c.w, c.h = 80, 24
	press(c, "C-b", "?")
	h := openedHelp(t, c)
	if !h.notes || h.table != "" {
		t.Errorf("help %+v", h)
	}
	rows := helpRows(t, c)
	if !strings.HasPrefix(rows[0], "prefix") || !strings.HasSuffix(rows[0], fmt.Sprintf("[%d/%d]", h.maxTop(c), h.maxTop(c))) {
		t.Errorf("row 0 %q", rows[0])
	}
	if !slices.Contains(rows, "C-b %       Split window horizontally") {
		t.Errorf("rows %q", rows)
	}
	if !strings.Contains(rows[23], "work") {
		t.Errorf("status row %q", rows[23])
	}
	var headings []string
	for _, l := range h.lines {
		if l.heading && l.text != "test-defaults" { // another test's
			headings = append(headings, l.text)
		}
	}
	if !slices.Equal(headings, []string{"prefix", "copy-mode-vi", "move", "Mouse"}) {
		t.Errorf("headings %q", headings)
	}
	if f, _ := c.frame(); f.Cursor.Visible {
		t.Error("cursor shown")
	}
}

// Help's keys scroll it, the wheel too, and q, Escape, C-c and Enter
// close it; other keys don't reach the pane.
func TestHelpKeys(t *testing.T) {
	c, rec := testClient(t, "ctrl+b")
	c.opts.Mouse, c.mouseReporting = true, true
	press(c, "C-b", "?")
	h := openedHelp(t, c)
	rows := h.rows(c) // 9
	maxTop := h.maxTop(c)
	steps := []struct {
		key string
		top int
	}{
		{"j", 1}, {"Down", 2}, {"C-n", 3}, {"k", 2}, {"Up", 1}, {"C-p", 0}, {"k", 0},
		{"Space", rows}, {"PPage", 0}, {"NPage", rows}, {"C-u", rows - rows/2}, {"C-d", rows},
		{"G", maxTop}, {"j", maxTop}, {"g", 0}, {"End", maxTop}, {"Home", 0}, {"x", 0},
	}
	for _, s := range steps {
		press(c, s.key)
		if h.top != s.top {
			t.Errorf("%s: top %d, want %d", s.key, h.top, s.top)
		}
	}
	c.handleInput(uv.MouseWheelEvent{X: 1, Y: 1, Button: uv.MouseWheelDown})
	c.handleInput(uv.MouseWheelEvent{X: 1, Y: 1, Button: uv.MouseWheelDown})
	if h.top != 10 {
		t.Errorf("wheel down: top %d", h.top)
	}
	c.handleInput(uv.MouseWheelEvent{X: 1, Y: 1, Button: uv.MouseWheelUp})
	c.handleInput(uv.MouseClickEvent{X: 1, Y: 1, Button: uv.MouseLeft})
	c.handleInput(uv.MouseReleaseEvent{X: 1, Y: 1, Button: uv.MouseLeft})
	c.handleInput(uv.PasteEvent{Content: "pasted"})
	if h.top != 5 || c.overlay != h {
		t.Errorf("wheel up: top %d, overlay %v", h.top, c.overlay)
	}
	if len(rec.calls) != 0 {
		t.Errorf("reached Rex: %v", rec.calls)
	}
	for _, k := range []string{"q", "Escape", "C-c", "Enter"} {
		press(c, "C-b", "?")
		press(c, k)
		if c.overlay != nil {
			t.Errorf("%s left help open", k)
		}
	}
}

// The prefix goes through help: prefix : replaces it with the prompt,
// and prefix ? opens a new help.
func TestHelpPrefix(t *testing.T) {
	c, _ := testClient(t, "ctrl+b")
	press(c, "C-b", "?")
	h := openedHelp(t, c)
	press(c, "C-b")
	if c.table != "prefix" || c.overlay != h {
		t.Fatalf("table %q, overlay %v", c.table, c.overlay)
	}
	press(c, "?")
	h2 := openedHelp(t, c)
	if h2 == h {
		t.Error("help not replaced")
	}
	press(c, "C-b", ":")
	if _, ok := c.overlay.(*Prompt); !ok {
		t.Fatalf("overlay %#v, want the prompt", c.overlay)
	}
	press(c, "Escape")
	if c.overlay != nil {
		t.Errorf("help came back: %#v", c.overlay)
	}

	// list-keys typed at the prompt opens help.
	press(c, "C-b", ":")
	typeText(c, "list-keys -T copy-mode-vi")
	press(c, "Enter")
	if h := openedHelp(t, c); h.table != "copy-mode-vi" || h.notes {
		t.Errorf("help %+v", h)
	}
}

// list-keys without -N lists commands, every binding, and -T one table
// (its mouse bindings too).
func TestListKeys(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, _ := testClient(t, "ctrl+b")
		if err := run(t, c, "list-keys -T nope"); err == nil || err.Error() != "table nope doesn't exist" {
			t.Errorf("unknown table: %v", err)
		}
		if err := run(t, c, "list-keys"); err != nil {
			t.Fatal(err)
		}
		h := openedHelp(t, c)
		if !hasLine(h, "C-b %", "split-window -h") {
			t.Errorf("lines %+v", h.lines)
		}
		run(t, c, "lsk -T root")
		h = openedHelp(t, c)
		if h.lines[0].text != "root" || !hasLine(h, "WheelUpStatus", "previous-window") {
			t.Errorf("root lines %+v", h.lines)
		}
	})
}

// Help copes with thousands of bindings and with the smallest screens.
func TestHelpLongAndSmall(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, _ := testClient(t, "ctrl+b")
		for i := range 5000 {
			c.tables.Table("prefix").Bind(command.Binding{Key: fmt.Sprintf("F%d", i+1), Note: strings.Repeat("长", 50)})
		}
		run(t, c, "list-keys -N")
		h := openedHelp(t, c)
		if len(h.lines) < 5000 {
			t.Fatalf("%d lines", len(h.lines))
		}
		for _, size := range [][2]int{{80, 24}, {1, 1}, {1, 24}, {80, 1}, {2, 2}, {3, 5}, {0, 0}, {300, 100}} {
			c.w, c.h = size[0], size[1]
			press(c, "G")
			if c.w == 0 {
				h.Draw(c, render.NewFrame(0, 0)) // never a frame this small; just no panic
				continue
			}
			rows := helpRows(t, c)
			if h.top != h.maxTop(c) {
				t.Errorf("%v: top %d, max %d", size, h.top, h.maxTop(c))
			}
			if size == [2]int{80, 24} {
				h.top /= 2
				if mid := helpRows(t, c); !strings.HasSuffix(rows[0], "[0/"+fmt.Sprint(h.maxTop(c))+"]") || !strings.HasSuffix(mid[1], "…") {
					t.Errorf("80x24: %q, halfway %q", rows[:2], mid[:2])
				}
			}
			if size == [2]int{80, 1} && !strings.HasSuffix(rows[0], "]") {
				t.Errorf("one row: %q", rows)
			}
			press(c, "g")
			if rows := helpRows(t, c); h.top != 0 || c.w > 6 && !strings.HasPrefix(rows[0], "prefix") {
				t.Errorf("%v: top %d, rows %q", size, h.top, rows)
			}
		}
	})
}

// An empty listing says so.
func TestHelpEmpty(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, _ := testClient(t, "ctrl+b")
		c.tables.Table("empty")
		run(t, c, "list-keys -T empty")
		if h := openedHelp(t, c); len(h.lines) != 1 || h.lines[0].text != "no key bindings" {
			t.Errorf("empty table: %+v", h.lines)
		}
	})
}

// Keys sort as tmux 3.8's list-keys lists them.
func TestHelpKeyOrder(t *testing.T) {
	// From tmux 3.8: list-keys -T copy-mode-vi, a table of assorted keys,
	// and list-keys -T root (mouse events), each in its order.
	for _, want := range [][]string{
		strings.Fields(`Enter Escape Space # $ % * , / 0 1 2 3 4 5 6 7 8 9 : ; ? A B D E F G H J K L M N P T V W X ^ b e f g h j k l n o q r t v w z { } BSpace Home End NPage PPage Up Down Left Right MouseDown1Pane MouseDrag1Pane MouseDragEnd1Pane WheelDownPane WheelUpPane DoubleClick1Pane TripleClick1Pane M-x C-[ C-b C-c C-d C-e C-f C-h C-j C-u C-v C-y C-Up C-Down`),
		strings.Fields(`Enter Escape ~ BSpace F5 Home C-Space C-M-a M-S-Up C-S-a`),
		strings.Fields(`Tab Space ! " # $ % & ' ( ) * , - . / 0 1 2 3 4 5 6 7 8 9 : ; < = > ? @ C D E L M T [ ] c d f g i l m n o p q r s t w x z { } ~ DC PPage BTab Up Down Left Right M-1 M-n M-Up C-b C-o C-z C-Up S-Up`),
		strings.Fields(`MouseDown1Pane MouseDown1Status MouseDown1Border MouseDown1ScrollbarUp MouseDown1ScrollbarDown MouseDown2Pane MouseDown3Pane MouseDown3Status MouseDown3StatusLeft MouseDown3Empty MouseDrag1Pane MouseDrag1Border MouseDrag1ScrollbarSlider WheelDownStatus WheelUpPane WheelUpStatus DoubleClick1Pane TripleClick1Pane M-MouseDown3Pane M-MouseDrag1Border C-MouseDown1Status C-MouseDrag1Pane C-MouseDrag1Empty`),
	} {
		got := slices.Clone(want)
		slices.Reverse(got)
		slices.SortStableFunc(got, helpKeyCompare)
		if !slices.Equal(got, want) {
			t.Errorf("order\n got %q\nwant %q", got, want)
		}
	}
}

// ctrl+i, ctrl+m and ctrl+[ reach a legacy program as Tab, Enter and
// Escape, and a program that asked for the kitty keyboard protocol as
// they are, by what trex's mirror of the focused pane says.
func TestForKitty(t *testing.T) {
	c, rec := testClient(t, "ctrl+b")
	sent := func() string {
		t.Helper()
		if len(rec.calls) == 0 {
			t.Fatal("nothing sent")
		}
		var p struct {
			Key keys.Event `json:"key"`
		}
		json.Unmarshal([]byte(rec.calls[len(rec.calls)-1].Payload), &p)
		return p.Key.Key + "/" + p.Key.Mods
	}
	press(c, "C-i")
	if got := sent(); got != "tab/" {
		t.Errorf("no mirror: %s", got)
	}
	p := sizedPane(t, "b0", 20, 5, "x")
	c.panes["b0"].p = p
	for k, want := range map[string]string{"C-i": "tab/", "C-m": "enter/", "C-[": "escape/", "C-h": "key_h/ctrl"} {
		press(c, k)
		if got := sent(); got != want {
			t.Errorf("legacy %s: %s, want %s", k, got, want)
		}
	}
	p.Term.VTWrite([]byte("\x1b[>1u")) // the program asks for the kitty protocol
	for k, want := range map[string]string{"C-i": "key_i/ctrl", "C-m": "key_m/ctrl", "C-[": "bracket_left/ctrl"} {
		press(c, k)
		if got := sent(); got != want {
			t.Errorf("kitty %s: %s, want %s", k, got, want)
		}
	}
}

// lastKey is the key event of the last client.key sent, as key/mods.
func lastKey(t *testing.T, rec *fakeLink) string {
	t.Helper()
	for i := len(rec.calls) - 1; i >= 0; i-- {
		if rec.calls[i].Method == "client.key" {
			var p struct {
				Key keys.Event `json:"key"`
			}
			json.Unmarshal([]byte(rec.calls[i].Payload), &p)
			return p.Key.Key + "/" + p.Key.Mods
		}
	}
	t.Fatal("no client.key sent")
	return ""
}

// The wheel's notes in prefix ? tell the window list's two places apart,
// and fit an 80-column row whole.
func TestHelpWheelNotes(t *testing.T) {
	c, _ := testClient(t, "ctrl+b")
	c.w, c.h = 80, 400
	press(c, "ctrl+b", "?")
	f, err := c.frame()
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"WheelUpStatus":          "Select the previous window",
		"WheelDownStatus":        "Select the next window",
		"WheelUpStatusDefault":   "Select the previous window (elsewhere on the list)",
		"WheelDownStatusDefault": "Select the next window (elsewhere on the list)",
	}
	found := 0
	for y := 0; y < c.h; y++ {
		fields := strings.Fields(rowText(f, y))
		if len(fields) < 2 {
			continue
		}
		if note, ok := want[fields[0]]; ok {
			found++
			if got := strings.Join(fields[1:], " "); got != note {
				t.Errorf("%s: %q, want %q", fields[0], got, note)
			}
		}
	}
	if found != len(want) {
		t.Errorf("found %d of the wheel's lines", found)
	}
}
