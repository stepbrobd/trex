package client

import (
	"testing"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/RESPRiT/trex/internal/keys"
)

func keyCall(t *testing.T, block string, k uv.Key) call {
	t.Helper()
	ev, ok := keys.Translate(k, "press")
	if !ok {
		t.Fatalf("can't translate %s", k)
	}
	return jcall(t, "block.event", inputEvent("sess", block, "key", ev))
}

// send-keys types key names as keys and other words as text, to -t's pane
// and past Rex's bindings.
func TestSendKeysTyped(t *testing.T) {
	c, rec := copyClient(t)
	text := func(r rune) uv.Key { return uv.Key{Code: r, Text: string(r)} }
	for line, want := range map[string][]call{
		"send-keys C-l":                {keyCall(t, "b0", key("C-l"))},
		"send-keys -N 2 -t 1 Up":       {keyCall(t, "b2", key("Up")), keyCall(t, "b2", key("Up"))},
		"send-keys 'l é' Enter":        {keyCall(t, "b0", text('l')), keyCall(t, "b0", text(' ')), keyCall(t, "b0", text('é')), keyCall(t, "b0", key("Enter"))},
		"send-keys -l Up":              {keyCall(t, "b0", text('U')), keyCall(t, "b0", text('p'))},
		"send-keys -F '#{pane_index}'": {keyCall(t, "b0", text('0'))},
		"send-keys -N 3":               nil,
	} {
		rec.calls = nil
		mustRun(t, c, line)
		checkCalls(t, line, rec.calls, want...)
	}
	// In a mode the keys are the mode's.
	rec.calls = nil
	mustRun(t, c, "copy-mode", "send-keys k k 0")
	if p := copyModeOf(t, c, "b0").v.Cursor(); p.X != 0 || p.Y != 28 {
		t.Errorf("k k 0: %+v", p)
	}
	mustRun(t, c, "send-keys q")
	if c.paneModes["b0"] != nil || len(rec.calls) != 0 {
		t.Errorf("q: %v, calls %v", c.paneModes["b0"], rec.calls)
	}
}

// A count typed before a copy-mode key repeats it, once.
func TestCopyModeCounts(t *testing.T) {
	c, _ := copyClient(t)
	press(c, "C-b", "[", "1", "2", "k")
	m := copyModeOf(t, c, "b0")
	if p := m.v.Cursor(); p.Y != 18 {
		t.Errorf("12k: %+v", p)
	}
	press(c, "k", "0")
	if p := m.v.Cursor(); p.Y != 17 || p.X != 0 {
		t.Errorf("k 0: %+v", p)
	}
	press(c, "*")
	if p := m.v.Cursor(); p.Y != 18 || p.X != 0 || c.newFormat("b0").expand("#{copy_cursor_word}") != "line" {
		t.Errorf("*: %+v on %q", p, c.newFormat("b0").expand("#{copy_cursor_word}"))
	}
}

func TestPasteBuffer(t *testing.T) {
	c, rec := copyClient(t)
	press(c, "C-b", "]")
	checkCalls(t, "nothing copied", rec.calls)
	press(c, "C-b", "[", "k", "0", "Space", "e", "Enter")
	rec.calls = nil
	press(c, "C-b", "]")
	paste := func(b string) call { return call{"block.event", jcall(t, "", pastePayload("sess", b, "line")).Payload} }
	checkCalls(t, "prefix ]", rec.calls, paste("b0"))
	rec.calls = nil
	mustRun(t, c, "setw synchronize-panes on", "paste-buffer -d -t 1", "paste-buffer")
	checkCalls(t, "paste-buffer -d -t 1", rec.calls, paste("b2"))
}

func TestNextWindowAlert(t *testing.T) {
	c, _ := testClient(t, "")
	press(c, "C-b", "M-n")
	if c.message != "no next window" {
		t.Errorf("no alert: %q", c.message)
	}
	c.bells["w1"] = true
	press(c, "C-b", "M-p")
	if c.win != "w1" {
		t.Errorf("window %s", c.win)
	}
}

// select-pane -T names the pane, which #{pane_title} then shows.
func TestSelectPaneTitle(t *testing.T) {
	c, rec := testClient(t, "")
	mustRun(t, c, "select-pane -t 1 -T 'a #{window_name}'")
	checkCalls(t, "select-pane -T", rec.calls, call{"session.set_block_label", `{"block_id":"b2","label":"a one","session_id":"sess"}`})
	b := &c.view.Windows[1].Layers[0].Blocks[0]
	b.Flavor = "com.superlogical.terminal.zsh"
	for label, want := range map[string]string{"zsh": "", "Block b1": "", "logs": "logs"} {
		b.Label = label
		if got := c.newFormat("b1").expand("#T"); got != want {
			t.Errorf("label %q: title %q", label, got)
		}
	}
}
