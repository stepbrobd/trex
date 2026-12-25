package client

import (
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/RESPRiT/trex/internal/render"
)

// A live message takes the whole status row from the left edge, over the
// session, the window list and the prefix indicator, and over a prompt on
// the status row too, as in tmux. A key clears it and still goes to the
// prompt, which shows again.
func TestStatusMessageTakesRow(t *testing.T) {
	c, _ := testClient(t, "ctrl+b")
	c.w = 20
	setWin(c, "w0")
	c.table = "prefix"
	c.flash("clipboard text too large: 1.5 MiB (limit 768 KiB)")
	f, err := c.frame()
	if err != nil {
		t.Fatal(err)
	}
	y := c.h - 1
	if got := rowText(f, y); got != "clipboard text too l" {
		t.Errorf("status row %q", got)
	}
	for x := 0; x < f.W; x++ {
		if f.At(x, y).Style != messageDefault {
			t.Fatalf("cell %d style %+v, want message-style", x, f.At(x, y).Style)
		}
	}

	c.table = "root"
	p := c.OpenPrompt(PromptOptions{Fields: []PromptField{{Label: ":"}}})
	if c.message != "" {
		t.Errorf("message %q after opening a prompt", c.message)
	}
	c.flash("clipboard text too large: 1.5 MiB (limit 768 KiB)")
	f, err = c.frame()
	if err != nil {
		t.Fatal(err)
	}
	if got := rowText(f, y); got != "clipboard text too l" || f.Cursor.Visible {
		t.Errorf("status row over the prompt %q, cursor %+v", got, f.Cursor)
	}
	typeText(c, "x")
	if c.message != "" || p.Text() != "x" {
		t.Errorf("after a key: message %q, prompt %q", c.message, p.Text())
	}
	f, err = c.frame()
	if err != nil {
		t.Fatal(err)
	}
	if got := rowText(f, y); got != ":x"+strings.Repeat(" ", f.W-2) || f.Cursor != (render.Cursor{X: 2, Y: y, Visible: true}) {
		t.Errorf("status row after the key %q, cursor %+v", got, f.Cursor)
	}

	// An expired message gives the row back to the prompt too.
	c.flash("again")
	c.msgUntil = time.Now().Add(-time.Second)
	f, _ = c.frame()
	if got := rowText(f, y); got != ":x"+strings.Repeat(" ", f.W-2) {
		t.Errorf("status row after expiry %q", got)
	}
}

// A message over a pane's prompt (-P) leaves the prompt where it is.
func TestStatusMessageBesidePanePrompt(t *testing.T) {
	c := promptClient(t)
	openPrompt(t, c, `command-prompt -P -p "(pane)" "test-prompt-record %%"`)
	c.flash("hello")
	f, err := c.frame()
	if err != nil {
		t.Fatal(err)
	}
	r := c.lay.Panes[0].Rect
	py := r.Y + r.H - 1
	if got := promptRow(f, py, r.X, r.X+r.W); got != "(pane)" {
		t.Errorf("pane row %q", got)
	}
	if got := strings.TrimRight(rowText(f, c.h-1), " "); got != "hello" {
		t.Errorf("status row %q", got)
	}
	if f.Cursor != (render.Cursor{X: r.X + 7, Y: py, Visible: true}) {
		t.Errorf("cursor %+v", f.Cursor)
	}
}

// A key press or a paste clears a message, and is then handled as usual:
// a key that flashes shows its own message.
func TestKeyClearsMessage(t *testing.T) {
	c, link := testClient(t, "ctrl+b")
	c.flash("old")
	press(c, "x")
	if c.message != "" {
		t.Errorf("message %q after a key", c.message)
	}
	if sent := link.sent(); len(sent) != 1 || sent[0].Method != "client.key" {
		t.Errorf("sent %v, want the key sent on", sent)
	}

	c.flash("old")
	if err := bindKey(c.tables, "prefix", "F12", "send-keys -X cancel", ""); err != nil {
		t.Fatal(err)
	}
	press(c, "ctrl+b", "F12")
	if c.message != "send-keys: not in a mode" {
		t.Errorf("message %q, want the key's own", c.message)
	}

	// The prefix and an unbound key clear it and show nothing.
	c.flash("old")
	press(c, "ctrl+b", "F11")
	if c.message != "" || c.table != "root" {
		t.Errorf("message %q, table %q after the prefix and an unbound key", c.message, c.table)
	}

	c.flash("old")
	c.handleInput(uv.PasteEvent{Content: "p"})
	if c.message != "" {
		t.Errorf("message %q after a paste", c.message)
	}
}

// flash keeps at most maxMessage runes once printable, cut on a character
// boundary, and logs what it keeps, quoted.
func TestFlashLogsAndCaps(t *testing.T) {
	logs := captureLog(t)
	c, _ := testClient(t, "ctrl+b")
	for _, tc := range []struct {
		msg  string
		want string
	}{
		{"start " + strings.Repeat("x", 1<<20), "start " + strings.Repeat("x", maxMessage-6)},
		{strings.Repeat("\x01", 1000), strings.Repeat("^A", maxMessage/2)},
		{"x" + strings.Repeat("e\u0301", 1000), "x" + strings.Repeat("e\u0301", (maxMessage-1)/2)},
		{"a\xffb\r\n", "a\ufffdb^M^J"},
	} {
		c.flash(tc.msg)
		if c.message != tc.want {
			t.Errorf("flash(%.20q...): kept %d runes %.40q, want %d runes", tc.msg, utf8.RuneCountInString(c.message), c.message, utf8.RuneCountInString(tc.want))
		}
	}
	if got := logs.matching("message: "); len(got) != 4 || got[3] != "message: \"a\ufffdb^M^J\"" || len(got[0]) > maxMessage+20 {
		t.Errorf("log lines %d, last %q", len(got), got[len(got)-1])
	}
}

// An async refusal is logged once, as the message flash logs.
func TestAsyncErrLoggedOnce(t *testing.T) {
	logs := captureLog(t)
	c, _ := testClient(t, "ctrl+b")
	c.handleAsyncErr(errors.New("refused: boom"))
	if got := logs.matching("boom"); len(got) != 1 {
		t.Errorf("logged %q", got)
	}
}

// A message's timer, stopped by a newer message, can't end that one: the
// newer message shows for its own full time.
func TestOldTimerKeepsNewMessage(t *testing.T) {
	c, _ := testClient(t, "ctrl+b")
	c.flash("old")
	old := c.msgTimer
	c.msgUntil = time.Now().Add(10 * time.Millisecond) // old is nearly done
	c.flash("new")
	if !old.stopped {
		t.Error("the old message's timer still runs")
	}
	time.Sleep(20 * time.Millisecond) // past the old message's end
	if m := c.statusModel().Message; m != "new" {
		t.Errorf("message %q", m)
	}
}

// A pane's error, which can carry the server's text, is drawn without its
// control characters.
func TestPaneErrorNoEscape(t *testing.T) {
	c, _ := testClient(t, "C-b")
	c.panes["b0"] = &paneState{err: errors.New("x\x1b]0;pwn\a\u009by")}
	f, err := c.frame()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, lp := range c.lay.Panes {
		if lp.BlockID != "b0" {
			continue
		}
		found = true
		var row strings.Builder
		for x := lp.Rect.X; x < lp.Rect.X+lp.Rect.W; x++ {
			row.WriteString(f.At(x, lp.Rect.Y).Text)
		}
		if got := row.String(); !strings.HasPrefix(got, "error: x ]0;pwn  y") {
			t.Errorf("pane row = %q", got)
		}
	}
	if !found {
		t.Fatal("b0 not in the layout")
	}
	for i, cell := range f.Cells {
		for _, ch := range cell.Text {
			if ch < 0x20 || (ch >= 0x7f && ch <= 0x9f) {
				t.Errorf("cell %d holds %q", i, cell.Text)
			}
		}
	}
}

// A window is zoomed on the status line (tmux's Z) for a tiled zoom or a
// floating pane's, current or not.
func TestStatusZoomed(t *testing.T) {
	c, _ := testClient(t, "ctrl+b")
	zoomed := func() []bool {
		var z []bool
		for _, w := range c.statusModel().Windows {
			z = append(z, w.Zoomed)
		}
		return z
	}
	// testView's w1 has a tiled zoom; w0 none.
	if got := zoomed(); len(got) != 2 || got[0] || !got[1] {
		t.Fatalf("zoomed %v", got)
	}
	c.view.Windows[0].ZoomedBlockID = "b0" // a floating pane's zoom, say
	c.view.Windows[1].TiledZoomedBlockID = ""
	if got := zoomed(); !got[0] || got[1] {
		t.Errorf("after the change: zoomed %v", got)
	}
}
