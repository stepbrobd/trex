package client

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"ysun.co/trex/internal/rex"
)

// sessionView is a session's view with a window per block, the first
// active.
func sessionView(id, label string, blocks ...string) rex.View {
	v := rex.View{Revision: 5, SessionID: id, Label: label}
	for _, b := range blocks {
		v.Windows = append(v.Windows, rex.Window{WindowID: "w-" + b, Label: b, FocusedBlockID: b, Layers: []rex.Layer{{
			Kind: "tiled", Layout: &rex.Node{BlockID: b}, Blocks: []rex.Block{{BlockID: b}},
		}}})
	}
	v.ActiveWindowID = v.Windows[0].WindowID
	return v
}

// switchClient starts on work. Only list, attach and view distinguish
// sessions in fakeRex, so check the session ID on outgoing calls.
func switchClient(t *testing.T) (*Client, *fakeRex, *fakeLink) {
	t.Helper()
	c, f, l := loopClient(t, func(f *fakeRex) {
		f.sessions = []rex.SessionInfo{{SessionID: "sess", Label: "work"}, {SessionID: "s-z", Label: "zeta"}, {SessionID: "s-a", Label: "alpha"}}
		f.otherSessions = map[string]rex.View{"s-z": sessionView("s-z", "zeta", "z0", "z1"), "s-a": sessionView("s-a", "alpha", "a0")}
	})
	addDrawer(t, c)
	return c, f, l
}

// switchRun runs line as a key binding would and waits for what it
// started; it returns the command's own error.
func switchRun(t *testing.T, c *Client, line string) error {
	t.Helper()
	var err error
	onLoop(t, c, func() { err = runCmd(c, SrcKey, line) })
	synctest.Wait()
	return err
}

// onSession checks that c is attached to session, showing label, and
// returns the message shown.
func onSession(t *testing.T, c *Client, what, session, label string) string {
	t.Helper()
	var msg string
	onLoop(t, c, func() {
		if c.session != session || c.view.Label != label || c.statusModel().Session != label {
			t.Errorf("%s: on %s (%q), status %q; want %s (%q)", what, c.session, c.view.Label, c.statusModel().Session, session, label)
		}
		msg = c.message
	})
	return msg
}

// -n and -p walk the sessions by name and wrap; a switch to the session
// attached changes nothing.
func TestSwitchNextPrevious(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, _, _ := switchClient(t)
		startLoop(t, c)
		synctest.Wait()
		for _, step := range []struct{ line, session, label string }{
			{"switch-client -n", "s-z", "zeta"},
			{"switch-client -n", "s-a", "alpha"}, // wraps
			{"switchc -n", "sess", "work"},
			{"switch-client -p", "s-a", "alpha"},
			{"switch-client -p", "s-z", "zeta"},     // wraps
			{"switch-client -p -n", "s-a", "alpha"}, // -n wins
			{"switch-client -t alpha", "s-a", "alpha"},
		} {
			if err := switchRun(t, c, step.line); err != nil {
				t.Fatalf("%s: %v", step.line, err)
			}
			if msg := onSession(t, c, step.line, step.session, step.label); msg != "" {
				t.Errorf("%s: message %q", step.line, msg)
			}
		}
	})
}

// prefix ( ) and L are tmux's.
func TestSwitchKeys(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, _, _ := switchClient(t)
		startLoop(t, c)
		synctest.Wait()
		send(t, c, "ctrl+b", ")")
		onSession(t, c, "prefix )", "s-z", "zeta")
		send(t, c, "ctrl+b", "(")
		onSession(t, c, "prefix (", "sess", "work")
		send(t, c, "ctrl+b", "L")
		onSession(t, c, "prefix L", "s-z", "zeta")
	})
}

func TestSwitchInput(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, _, l := switchClient(t)
		startLoop(t, c)
		synctest.Wait()
		l.sent()
		onLoop(t, c, func() {
			c.feedInput(rawInput{data: []byte("\x02)a\x1b[200~text\x1b[201~b\x02)c")})
		})
		synctest.Wait()
		var got []string
		for _, cl := range l.sent() {
			if cl.Method != "client.key" && cl.Method != "block.event" {
				continue
			}
			var p struct {
				Session string `json:"session_id"`
				Block   string `json:"block_id"`
			}
			if err := json.Unmarshal([]byte(cl.Payload), &p); err != nil {
				t.Fatal(err)
			}
			got = append(got, cl.Method+" "+p.Session+" "+p.Block)
		}
		want := []string{"client.key s-z ", "block.event s-z z0", "client.key s-z ", "client.key s-a "}
		if !slices.Equal(got, want) {
			t.Errorf("sent %q, want %q", got, want)
		}
	})
}

func TestSwitchPromptPastes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, _, _ := switchClient(t)
		startLoop(t, c)
		synctest.Wait()
		onLoop(t, c, func() {
			c.feedInput(rawInput{data: []byte("\x02)\x02:\x1b[200~foo\nbar\x1b[201~\x1b[200~baz\x1b[201~")})
		})
		synctest.Wait()
		onLoop(t, c, func() {
			if p, ok := c.overlay.(*Prompt); !ok || p.Text() != "foobaz" {
				t.Errorf("prompt %v, want foobaz", p)
			}
		})
	})
}

func TestSwitchBurstBound(t *testing.T) {
	const chained = "rename-session work ; switch-client -n"
	const paste = "\x1b[200~text\x1b[201~"
	for _, tc := range []struct{ binding, suffix string }{
		{"switch-client -n", paste}, {chained, paste}, {chained, ""},
	} {
		synctest.Test(t, func(t *testing.T) {
			c, _, l := switchClient(t)
			// the fake tracks revisions only for the initial session
			l.noRevision["session.set_label"] = true
			l.replies["session.set_label"] = `{"revision":1}`
			startLoop(t, c)
			synctest.Wait()
			onLoop(t, c, func() {
				mustBind(t, c, "prefix", "j", tc.binding)
				c.feedInput(rawInput{data: []byte("\x02)" + strings.Repeat("\x02j", maxLists+1) + tc.suffix)})
			})
			settle(time.Second)
			if got := len(l.requestsOf("session.attach")); got != 1+maxLists {
				t.Errorf("%+v: %d attaches for one burst", tc, got)
			}
			if got := pastes(l.sent()); got != 0 {
				t.Errorf("%d pastes after rejected switch", got)
			}
		})
	}
}

func TestFailedSwitchDuringPaste(t *testing.T) {
	const paste = "\x1b[200~textmore\x1b[201~"
	for _, cut := range []int{1, 5, 6, 10} {
		synctest.Test(t, func(t *testing.T) {
			c, _, l := switchClient(t)
			l.errs["session.attach"] = errNoLastSession
			startLoop(t, c)
			synctest.Wait()
			onLoop(t, c, func() {
				c.feedInput(rawInput{data: []byte("\x02)" + paste[:cut])})
			})
			synctest.Wait()
			onLoop(t, c, func() {
				c.feedInput(rawInput{data: []byte(paste[cut:])})
			})
			if keysSent(l.sent()) {
				t.Errorf("cut at %d: sent paste to the original session", cut)
			}
		})
	}
}

func TestSwitchDuplicateLabels(t *testing.T) {
	ss := []rex.SessionInfo{
		{SessionID: "session:1", Label: "work"},
		{SessionID: "session:2", Label: "work"},
	}
	for _, target := range []string{"work", "work:1"} {
		if s, _, _, err := findSession(ss, target); err == nil || s != nil {
			t.Errorf("ambiguous %q: got %v, %v", target, s, err)
		}
	}
	ss[0].Label = ss[1].SessionID
	if s, _, _, err := findSession(ss, "session:2"); err != nil || s != &ss[1] {
		t.Errorf("full ID: got %v, %v", s, err)
	}
}

func TestSwitchPaneBeforeKill(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, f, l := switchClient(t)
		paneCalls(f)
		startLoop(t, c)
		synctest.Wait()
		switchRun(t, c, "switch-client -t zeta")
		switchRun(t, c, "setw pane-base-index 1")
		hold(l, "session.focus_block")
		l.sent()
		switchRun(t, c, "switch-client -t work:0.1 ; kill-pane")
		if got := viewCallsOf(l.sent()); !slices.Contains(got, "session.focus_block b2") || slices.Contains(got, "block.close b0") {
			t.Errorf("before focus: %v", got)
		}
		l.releaseHeld()
		settle(time.Second)
		if got := viewCallsOf(l.sent()); !slices.Contains(got, "block.close b2") {
			t.Errorf("kill after switch: %v", got)
		}
	})
}

func TestSwitchBackRelativeTarget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, _, l := switchClient(t)
		startLoop(t, c)
		synctest.Wait()
		hold(l, "session.focus_window")
		send(t, c, "ctrl+b", "1", "ctrl+b", ")")
		switchRun(t, c, "switch-client -t work:.1")
		onSession(t, c, "no pane 1 in w1", "s-z", "zeta")
		l.releaseHeld()
	})
}

func TestSwitchBackBeforeLeaveFocus(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, _, l := switchClient(t)
		startLoop(t, c)
		synctest.Wait()
		hold(l, "session.focus_window")
		send(t, c, "ctrl+b", "1", "ctrl+b", ")", "ctrl+b", "L")
		onSession(t, c, "back", "sess", "work")
		l.releaseHeld()
		settle(2 * leaveTimeout)
		onLoop(t, c, func() {
			if c.win != "w1" || c.lastWindow() == nil || c.lastWindow().WindowID != "w0" {
				t.Errorf("after return: current %s, last %v", c.win, c.lastWindow())
			}
		})
		if calls := l.sent(); slices.Contains(calls, jcall(t, "session.detach", map[string]any{"session_id": "sess"})) {
			t.Errorf("detached from work after switching back: %v", calls)
		}
	})
}

// -l goes back to the session attached before, and with none says
// tmux's error; so it does once that session has gone.
func TestSwitchLast(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, f, _ := switchClient(t)
		startLoop(t, c)
		synctest.Wait()
		if err := switchRun(t, c, "switch-client -l"); err == nil || err.Error() != "can't find last session" {
			t.Errorf("-l with no last session: %v", err)
		}
		switchRun(t, c, "switch-client -t zeta")
		switchRun(t, c, "switch-client -t zeta") // the same session: the last stays
		switchRun(t, c, "switch-client -l")
		onSession(t, c, "-l", "sess", "work")
		switchRun(t, c, "switch-client -l -t alpha") // -l wins
		onSession(t, c, "-l again", "s-z", "zeta")
		f.mu.Lock()
		f.sessions = slices.DeleteFunc(f.sessions, func(s rex.SessionInfo) bool { return s.SessionID == "sess" })
		f.mu.Unlock()
		switchRun(t, c, "switch-client -l")
		if msg := onSession(t, c, "-l to a session gone", "s-z", "zeta"); msg != "Can't find last session" {
			t.Errorf("-l to a session gone: message %q", msg)
		}
	})
}

// -t takes a name, a unique prefix of one or a full ID, and says
// tmux's error for one that names nothing.
func TestSwitchTarget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, _, _ := switchClient(t)
		startLoop(t, c)
		synctest.Wait()
		switchRun(t, c, "switch-client -t ze")
		onSession(t, c, "-t ze", "s-z", "zeta")
		switchRun(t, c, "switch-client -t s-a")
		onSession(t, c, "-t s-a", "s-a", "alpha")
		switchRun(t, c, "switch-client -t nosuch")
		if msg := onSession(t, c, "-t nosuch", "s-a", "alpha"); msg != "Can't find session: nosuch" {
			t.Errorf("-t nosuch: message %q", msg)
		}
		if err := switchRun(t, c, "switch-client -t $0"); err == nil || err.Error() != "can't find session: $0" {
			t.Errorf("-t $0: %v", err)
		}
		if err := switchRun(t, c, "switch-client -E"); err == nil || !onlyTrex(err) {
			t.Errorf("-E: %v", err)
		}
	})
}

// The switch closes the old session's streams, leaves it, and opens and
// claims the new one's panes as an attach does; the old session's
// events count for nothing after.
func TestSwitchStreams(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, f, l := switchClient(t)
		startLoop(t, c)
		synctest.Wait()
		b0, b2 := f.mustStream(t, "b0", 0), f.mustStream(t, "b2", 0)
		l.sent()
		switchRun(t, c, "switch-client -t alpha")
		if !b0.isClosed() || !b2.isClosed() {
			t.Errorf("old streams closed: b0 %v, b2 %v", b0.isClosed(), b2.isClosed())
		}
		if n := len(f.opened("a0")); n != 1 {
			t.Errorf("a0 opened %d times, want once", n)
		}
		calls := l.sent()
		want := []call{
			jcall(t, "session.detach", map[string]any{"session_id": "sess"}),
			jcall(t, "session.own_block", map[string]any{"session_id": "s-a", "block_ids": []string{"a0"}, "mode": "take"}),
		}
		for _, w := range want {
			if !slices.Contains(calls, w) {
				t.Errorf("calls %v, want %v among them", calls, w)
			}
		}
		resized := false
		for _, cl := range calls {
			if cl.Method == "com.superlogical.terminal.resize" {
				if !strings.Contains(cl.Payload, `"block_id":"a0"`) || !strings.Contains(cl.Payload, `"session_id":"s-a"`) {
					t.Errorf("resize of an old pane: %v", cl)
				}
				resized = true
			}
		}
		if !resized {
			t.Errorf("calls %v, want a0 resized", calls)
		}
		if views := l.requestsOf("session.view"); !slices.Contains(views, `{"session_id":"s-a"}`) {
			t.Errorf("session.view calls %v, want one for alpha after the switch", views)
		}
		onLoop(t, c, func() {
			if _, ok := c.panes["b0"]; ok || c.panes["a0"] == nil {
				t.Errorf("panes %v, want a0's only", c.panes)
			}
		})
		before := len(l.requestsOf("session.view"))
		f.mu.Lock()
		f.changed() // "sess" changes: not this client's session any more
		f.mu.Unlock()
		synctest.Wait()
		onSession(t, c, "after an old session's event", "s-a", "alpha")
		if views := l.requestsOf("session.view"); len(views) != before {
			t.Errorf("an old session's event fetched a view: %v", views[before:])
		}
	})
}

// Copy mode open before the switch is gone after it, and so is the
// command prompt; the last window and pane of each session are kept for
// a switch back.
func TestSwitchDropsState(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, f, _ := switchClient(t)
		startLoop(t, c)
		synctest.Wait()
		onLoop(t, c, func() {
			c.panes["b0"].p.Close()
			c.panes["b0"].p = readyPane(t, "b0")
			if err := runCmd(c, SrcKey, "copy-mode"); err != nil {
				t.Errorf("copy-mode: %v", err)
			}
		})
		f.focusBlock("b2") // b0 becomes w0's last pane
		synctest.Wait()
		onLoop(t, c, func() { c.newCtx(SrcKey).selectWindow("w1") })
		synctest.Wait()
		var m PaneMode
		onLoop(t, c, func() {
			if m = c.paneModes["b0"]; m == nil {
				t.Errorf("no copy mode on b0")
			}
			if w := c.lastWindow(); w == nil || w.WindowID != "w0" {
				t.Errorf("last window %v, want w0", w)
			}
		})
		onLoop(t, c, func() {
			runCmd(c, SrcKey, "command-prompt")
			if _, ok := c.overlay.(*Prompt); !ok {
				t.Errorf("overlay %T, want the prompt", c.overlay)
			}
		})
		switchRun(t, c, "switch-client -t zeta") // run as a script would, under the prompt
		onLoop(t, c, func() {
			if c.overlay != nil {
				t.Errorf("overlay %T after the switch", c.overlay)
			}
			if len(c.paneModes) != 0 {
				t.Errorf("pane modes after the switch: %v", c.paneModes)
			}
			if cm, ok := m.(*copyMode); !ok || !cm.closed {
				t.Errorf("copy mode not closed: %#v", m)
			}
			if w := c.lastWindow(); w != nil {
				t.Errorf("zeta's last window %v, want none", w.WindowID)
			}
		})
		// Back in work, trex shows w1, which leaving made the session's
		// window (leaveSession), and the kept stacks: w0 is the last
		// window, and keeps its last pane.
		switchRun(t, c, "switch-client -l")
		onLoop(t, c, func() {
			if w := c.lastWindow(); c.win != "w1" || w == nil || w.WindowID != "w0" {
				t.Errorf("work after coming back: %s shown, last window %v, want w1 and w0", c.win, w)
			} else if p := c.lastPane(c.view.Window("w0")); p != "b0" {
				t.Errorf("w0's last pane after coming back: %q, want b0", p)
			}
		})
	})
}

func TestSwitchResumePendingLeave(t *testing.T) {
	for _, method := range []string{"session.focus_window", "session.detach"} {
		synctest.Test(t, func(t *testing.T) {
			c, f, l := switchClient(t)
			startLoop(t, c)
			synctest.Wait()
			hold(l, method)
			send(t, c, "ctrl+b", "1", "ctrl+b", ")")
			l.drop()
			settle(time.Minute)
			onSession(t, c, "after resume", "s-z", "zeta")
			next := f.newest()
			if !next.Resumed() || !slices.Contains(next.sent(), jcall(t, "session.detach", map[string]any{"session_id": "sess"})) {
				t.Errorf("disconnect during %s left work attached", method)
			}
		})
	}
}

// A reconnect after a switch attaches the session switched to.
func TestSwitchThenReconnect(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, f, l := switchClient(t)
		startLoop(t, c)
		synctest.Wait()
		switchRun(t, c, "switch-client -t zeta")
		settle(redialStable)
		l.drop()
		settle(time.Minute)
		f.mu.Lock()
		attaches := slices.Clone(f.attaches)
		f.mu.Unlock()
		if want := []string{"s-z", "s-z"}; !slices.Equal(attaches, want) {
			t.Errorf("attaches %v, want %v", attaches, want)
		}
		onSession(t, c, "after the reconnect", "s-z", "zeta")
		onLoop(t, c, func() {
			if c.rc.down || c.link == l {
				t.Errorf("not reconnected")
			}
		})
	})
}

// A switch to a session that has gone stays put, with a message, and
// keeps the old session's streams.
func TestSwitchFails(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, f, l := switchClient(t)
		f.mu.Lock()
		f.sessions = append(f.sessions, rex.SessionInfo{SessionID: "s-gone", Label: "gone"})
		f.mu.Unlock()
		startLoop(t, c)
		synctest.Wait()
		b0 := f.mustStream(t, "b0", 0)
		l.sent()
		switchRun(t, c, "switch-client -t gone")
		if msg := onSession(t, c, "-t gone", "sess", "work"); msg != "Can't find session: gone" {
			t.Errorf("message %q", msg)
		}
		if b0.isClosed() {
			t.Errorf("b0's stream closed")
		}
		for _, cl := range l.sent() {
			if cl.Method == "session.detach" {
				t.Errorf("detached: %v", cl)
			}
		}
		// A window the new session lacks: no switch, and the attach is
		// undone.
		switchRun(t, c, "switch-client -t zeta:nowin")
		if msg := onSession(t, c, "-t zeta:nowin", "sess", "work"); msg != "Can't find window: nowin" {
			t.Errorf("message %q", msg)
		}
		if calls := l.sent(); !slices.Contains(calls, jcall(t, "session.detach", map[string]any{"session_id": "s-z"})) {
			t.Errorf("calls %v, want zeta left", calls)
		}
	})
}

// -t session:window selects the window after the switch (trex's alone:
// no call); the rest of the list runs on the new session; a second
// switch waits for the first.
func TestSwitchWindowAndList(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, _, l := switchClient(t)
		startLoop(t, c)
		synctest.Wait()
		l.sent()
		switchRun(t, c, "switch-client -t zeta:1 ; next-window")
		onSession(t, c, "-t zeta:1", "s-z", "zeta")
		calls := l.sent()
		if fw := focusWindows(calls); len(fw) != 0 {
			t.Errorf("focus calls %v", fw)
		}
		onLoop(t, c, func() {
			if c.win != "w-z0" { // zeta:1, then next-window, wrapping
				t.Errorf("shown %s, want w-z0", c.win)
			}
		})
		// Two in a row, the second sent before the first is answered.
		onLoop(t, c, func() {
			runCmd(c, SrcKey, "switch-client -n")
			runCmd(c, SrcKey, "switch-client -n")
		})
		synctest.Wait()
		onSession(t, c, "-n twice", "sess", "work")
	})
}

// switch-client -T doesn't wait behind lists waiting for the view: the
// key after prefix g meets the move table, not the pane.
func TestSwitchTableWhileListsWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, _, l := loopClient(t, paneCalls)
		startLoop(t, c)
		synctest.Wait()
		typeLists(t, c, l, 1)
		send(t, c, "ctrl+b", "g")
		onLoop(t, c, func() {
			if c.table != "move" {
				t.Errorf("table %q after prefix g, want move", c.table)
			}
		})
		l.sent()
		send(t, c, "1")
		for _, cl := range l.sent() {
			if cl.Method == "client.key" {
				t.Errorf("1 went to the pane: %v", cl)
			}
		}
		onLoop(t, c, func() {
			if c.table != "root" {
				t.Errorf("table %q after the move key", c.table)
			}
		})
	})
}

// noDestroyOf fails the test if a session.destroy named session.
func noDestroyOf(t *testing.T, l *fakeLink, session string) {
	t.Helper()
	for _, p := range l.requestsOf("session.destroy") {
		if strings.Contains(p, `"`+session+`"`) {
			t.Errorf("session.destroy for %s: %s", session, p)
		}
	}
}

// gateMethod holds l's Calls of method until the returned func is
// called, answering them then from the fake server.
func gateMethod(f *fakeRex, l *fakeLink, method string, answer func([]byte) (string, error)) func() {
	gate := make(chan struct{})
	l.mu.Lock()
	l.answerFn[method] = func(b []byte) (string, error) {
		<-gate
		return answer(b)
	}
	l.mu.Unlock()
	return func() { close(gate) }
}

// The emptied session's chain (sessionEmptied) started before a switch
// ends at the switch: no exit, no destroy, whatever its answers say.
func TestSwitchDuringEmptied(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, f, l := switchClient(t)
		release := gateMethod(f, l, "session.list_clients", func([]byte) (string, error) { return f.listClients(), nil })
		_, finished := startLoop(t, c)
		synctest.Wait()
		f.closeWindows()
		synctest.Wait()
		onLoop(t, c, func() {
			if !c.emptied {
				t.Errorf("not emptied")
			}
			// As if a switch had got through (startSwitch refuses one now).
			v := sessionView("s-z", "zeta", "z0")
			c.switchTo(newSessionState("s-z", &v))
		})
		release()
		settle(time.Second)
		if _, ended := finished(); ended {
			t.Errorf("exited for the session switched from")
		}
		onSession(t, c, "after the old chain", "s-z", "zeta")
		if n := len(l.requestsOf("session.destroy")); n != 0 {
			t.Errorf("%d destroys", n)
		}
		noDestroyOf(t, l, "s-z")
	})
}

// A switch asked for while the emptied chain runs does nothing: trex
// exits for the session that emptied. The chain starting while a
// switch's attach is out stops the switch: trex leaves the new session
// and exits for the old.
func TestSwitchEmptiedRaces(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, f, l := switchClient(t)
		release := gateMethod(f, l, "session.list_clients", func([]byte) (string, error) { return f.listClients(), nil })
		_, finished := startLoop(t, c)
		synctest.Wait()
		f.closeWindows()
		synctest.Wait()
		switchRun(t, c, "switch-client -t zeta")
		release()
		settle(time.Second)
		if err, ended := finished(); !ended || err != ErrExited {
			t.Errorf("switch during the chain: ended %v with %v", ended, err)
		}
		if a := l.requestsOf("session.attach"); len(a) != 0 {
			t.Errorf("attached %v during the chain", a)
		}
		noDestroyOf(t, l, "s-z")
	})
	synctest.Test(t, func(t *testing.T) {
		c, f, l := switchClient(t)
		zeta, _ := json.Marshal(sessionView("s-z", "zeta", "z0"))
		releaseAttach := gateMethod(f, l, "session.attach", func([]byte) (string, error) {
			return `{"client_id":"me","view":` + string(zeta) + `}`, nil
		})
		releaseList := gateMethod(f, l, "session.list_clients", func([]byte) (string, error) { return f.listClients(), nil })
		_, finished := startLoop(t, c)
		synctest.Wait()
		switchRun(t, c, "switch-client -t zeta") // the attach is held
		f.closeWindows()
		synctest.Wait()
		l.sent()
		releaseAttach()
		synctest.Wait()
		if calls := l.sent(); !slices.Contains(calls, jcall(t, "session.detach", map[string]any{"session_id": "s-z"})) {
			t.Errorf("calls %v, want zeta left", calls)
		}
		releaseList()
		settle(time.Second)
		if err, ended := finished(); !ended || err != ErrExited {
			t.Errorf("chain during the attach: ended %v with %v", ended, err)
		}
		if d := l.requestsOf("session.destroy"); !slices.Equal(d, []string{`{"session_id":"sess"}`}) {
			t.Errorf("destroys %v, want the emptied session's only", d)
		}
		noDestroyOf(t, l, "s-z")
	})
}

// A switch to a session with no windows is an attach to one: trex stays,
// and nothing reads it as emptied.
func TestSwitchToEmptySession(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, f, l := switchClient(t)
		f.mu.Lock()
		f.sessions = append(f.sessions, rex.SessionInfo{SessionID: "s-e", Label: "empty"})
		f.otherSessions["s-e"] = rex.View{Revision: 3, SessionID: "s-e", Label: "empty"}
		f.mu.Unlock()
		_, finished := startLoop(t, c)
		synctest.Wait()
		switchRun(t, c, "switch-client -t empty")
		settle(time.Second)
		onSession(t, c, "-t empty", "s-e", "empty")
		switchRun(t, c, "switch-client -t zeta")
		settle(time.Second)
		onSession(t, c, "from empty", "s-z", "zeta")
		if _, ended := finished(); ended {
			t.Errorf("exited")
		}
		if r := l.requestsOf("session.list_clients"); len(r) != 0 {
			t.Errorf("read as emptied: %v", r)
		}
	})
}

// kill-session after a switch destroys the session switched to.
func TestSwitchThenKillSession(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, _, l := switchClient(t)
		startLoop(t, c)
		synctest.Wait()
		switchRun(t, c, "switch-client -t zeta")
		runOnLoop(t, c, SrcKey, "kill-session")
		synctest.Wait()
		if d := l.requestsOf("session.destroy"); !slices.Equal(d, []string{`{"session_id":"s-z"}`}) {
			t.Errorf("destroys %v, want zeta's", d)
		}
	})
}

// A switch refused because the session has emptied drops the rest of
// its list, at once or queued behind a switch undone for the same
// reason: kill-session after it never runs, and the emptied chain alone
// decides (here it keeps the session, for its detached block).
func TestSwitchEmptiedDropsRest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, f, l := switchClient(t)
		f.detached = []string{"b7"}
		release := gateMethod(f, l, "session.list_clients", func([]byte) (string, error) { return f.listClients(), nil })
		_, finished := startLoop(t, c)
		synctest.Wait()
		f.closeWindows()
		synctest.Wait()
		if err := runOnLoop(t, c, SrcKey, "switch-client -t zeta ; kill-session"); err != errSwitchEmptied {
			t.Errorf("switch after the emptying: %v", err)
		}
		release()
		settle(time.Second)
		if err, ended := finished(); !ended || err != ErrExited {
			t.Errorf("ended %v with %v", ended, err)
		}
		if d := l.requestsOf("session.destroy"); len(d) != 0 {
			t.Errorf("destroys %v", d)
		}
	})
}

// The same, queued behind a switch undone because the session emptied
// while its attach was out.
func TestSwitchEmptiedDropsQueued(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, f, l := switchClient(t)
		f.detached = []string{"b7"}
		zeta, _ := json.Marshal(sessionView("s-z", "zeta", "z0"))
		releaseAttach := gateMethod(f, l, "session.attach", func([]byte) (string, error) {
			return `{"client_id":"me","view":` + string(zeta) + `}`, nil
		})
		releaseList := gateMethod(f, l, "session.list_clients", func([]byte) (string, error) { return f.listClients(), nil })
		_, finished := startLoop(t, c)
		synctest.Wait()
		switchRun(t, c, "switch-client -t zeta") // the attach is held
		if err := runOnLoop(t, c, SrcKey, "switch-client -n ; kill-session"); err != nil {
			t.Errorf("queued switch: %v", err)
		}
		f.closeWindows()
		synctest.Wait()
		releaseAttach()
		synctest.Wait()
		releaseList()
		settle(time.Second)
		if err, ended := finished(); !ended || err != ErrExited {
			t.Errorf("ended %v with %v", ended, err)
		}
		if d := l.requestsOf("session.destroy"); len(d) != 0 {
			t.Errorf("destroys %v", d)
		}
		if a := l.requestsOf("session.attach"); len(a) != 1 {
			t.Errorf("attaches %v, want the first switch's only", a)
		}
	})
}

// The session switched to destroyed before the switch went in (its
// session_destroyed taken for another session's): the view fetched at
// the switch says session_not_found, and trex exits [exited].
func TestSwitchToSessionGone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, f, l := switchClient(t)
		zeta, _ := json.Marshal(sessionView("s-z", "zeta", "z0"))
		releaseAttach := gateMethod(f, l, "session.attach", func([]byte) (string, error) {
			return `{"client_id":"me","view":` + string(zeta) + `}`, nil
		})
		_, finished := startLoop(t, c)
		synctest.Wait()
		switchRun(t, c, "switch-client -t zeta")
		l.mu.Lock()
		l.errs["session.view"] = &rex.APIError{Code: "session_not_found", Message: "session session:x not found", Status: 404}
		l.mu.Unlock()
		releaseAttach()
		settle(time.Second)
		if err, ended := finished(); !ended || err != ErrExited {
			t.Errorf("ended %v with %v", ended, err)
		}
	})
}
