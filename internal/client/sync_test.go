package client

import (
	"testing"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/RESPRiT/trex/internal/keys"
)

// synchronize-panes is one window's: what is typed or pasted there goes to
// each pane that shows and isn't in a mode.
func TestSynchronizePanes(t *testing.T) {
	c, rec := copyClient(t)
	mustRun(t, c, `bind s setw synchronize-panes \; display "sync #{?pane_synchronized,on,off}"`)
	border := func() any { return c.style("pane-active-border-style").Fg }
	typed := func(what string, want ...string) {
		t.Helper()
		rec.calls = nil
		press(c, "x")
		c.handleInput(uv.PasteEvent{Content: "p"})
		ev, _ := keys.Translate(key("x"), "press")
		calls := []call{jcall(t, "client.key", map[string]any{"session_id": "sess", "key": ev})}
		for _, b := range want {
			calls = append(calls, jcall(t, "block.event", inputEvent("sess", b, "key", ev)))
		}
		for _, b := range append([]string{c.focused()}, want...) {
			calls = append(calls, jcall(t, "block.event", inputEvent("sess", b, "paste", map[string]string{"text": "p"})))
		}
		checkCalls(t, what, rec.calls, calls...)
	}
	typed("off")
	press(c, "C-b", "s")
	if c.message != "sync on" || border() != pal(1) {
		t.Errorf("on: message %q, border %+v", c.message, border())
	}
	typed("on", "b2")
	if got := expandText(c, "#{W:#{pane_synchronized}#{synchronize-panes} }"); got != "11 00 " {
		t.Errorf("the windows' values: %q", got)
	}
	c.paneModes["b2"] = &fakePaneMode{}
	typed("the other pane is in a mode")
	delete(c.paneModes, "b2")
	c.view.Windows[0].TiledZoomedBlockID = "b0"
	c.applyView()
	typed("zoomed")
	c.view.Windows[0].TiledZoomedBlockID = ""
	c.applyView()
	mustRun(t, c, "set -g synchronize-panes on", "setw synchronize-panes off")
	typed("off here, on for the others")
	mustRun(t, c, "setw -u synchronize-panes")
	typed("on for all", "b2")
}
