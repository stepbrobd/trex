package client

import (
	"strings"
	"testing"
	"testing/synctest"
	"time"

	uv "github.com/charmbracelet/ultraviolet"

	"ysun.co/trex/internal/keys"
	"ysun.co/trex/internal/rex"
)

func TestSyncAfterRefusedChange(t *testing.T) {
	for _, tc := range []struct{ method, command string }{
		{"session.set_label", "rename-session dev"},
		{"session.resize_pane", "resize-pane -R"},
		{"session.move_window", "move-window -d -t :1"},
		{"session.new_window", "new-window -d"},
		{"session.new_split", "split-window -d"},
	} {
		synctest.Test(t, func(t *testing.T) {
			c, _, l := ownClient(t)
			hold(l, tc.method)
			onLoop(t, c, func() {
				mustRun(t, c, "setw synchronize-panes on", tc.command)
				c.feedInput(rawInput{data: []byte("x")})
			})
			l.refuseHeld(&rex.APIError{Code: "bad_request", Message: "refused"})
			settle(time.Second)
			if !keysSent(l.sent()) {
				t.Errorf("%s refusal discarded unrelated input", tc.command)
			}
		})
	}
}

func TestSyncAfterNewWindow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, _, l := ownClient(t)
		onLoop(t, c, func() {
			mustRun(t, c, "setw synchronize-panes on")
			c.feedInput(rawInput{data: []byte("\x02cx")})
		})
		settle(time.Second)
		for _, cl := range l.sent() {
			if cl.Method == "block.event" && strings.Contains(cl.Payload, "b2") {
				t.Errorf("typed in the previous window: %v", cl)
			}
		}
	})
}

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
	if c.message != "sync on" || border() != theme("red") {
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
