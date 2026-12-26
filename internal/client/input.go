package client

import (
	"encoding/json"
	"io"
	"log"
	"time"
	"unicode/utf8"

	uv "github.com/charmbracelet/ultraviolet"

	"ysun.co/trex/internal/command"
	"ysun.co/trex/internal/input"
	"ysun.co/trex/internal/keys"
	"ysun.co/trex/internal/layout"
)

// rawInput is what readInput read from the terminal: bytes, or the end
// of the input. It goes to the loop on inputCh, in order with everything
// else there, and the loop's input.Parser turns it into events.
type rawInput struct {
	data []byte
	at   time.Time // when it was read; zero for now
	eof  bool
}

type inputState struct {
	p     input.Parser
	timer *timer

	// parse on arrival even when dispatch must wait for the server
	binding  func()
	deadline *timer
	queued   []queuedEvent
	switches int       // switches replayed from the current input backlog
	at       time.Time // arrival time during replay, zero for live input
}

type queuedEvent struct {
	ev uv.Event
	at time.Time
}

func (s *inputState) arrival() time.Time {
	if !s.at.IsZero() {
		return s.at
	}
	return time.Now()
}

// readInput reads the terminal and hands the bytes to the loop as they
// come. It never blocks once the loop has quit.
func (c *Client) readInput() {
	buf := make([]byte, 4096)
	for {
		n, err := c.in.Read(buf)
		if n > 0 && !c.toLoop(rawInput{data: append([]byte(nil), buf[:n]...), at: time.Now()}) {
			return
		}
		if err != nil {
			if err != io.EOF {
				log.Printf("stdin: %v", err)
			}
			c.toLoop(rawInput{eof: true})
			return
		}
	}
}

// toLoop sends r to the loop, and reports false if the loop has quit.
func (c *Client) toLoop(r rawInput) bool {
	select {
	case c.inputCh <- r:
		return true
	case <-c.ctx.Done():
		return false
	}
}

// feedInput parses bytes from readInput and handles the events they
// complete. At the end of the input it settles what is waiting, handles
// that too, and then detaches.
func (c *Client) feedInput(r rawInput) {
	st := &c.input
	if st.p.Logf == nil {
		st.p.Logf = log.Printf
	}
	st.timer.Stop()
	st.timer = nil
	if r.eof {
		c.handleEvents(st.p.Close())
		if c.quit == nil {
			c.quit = errDetached
		}
		return
	}
	at := r.at
	if at.IsZero() {
		at = time.Now()
	}
	c.handleEvents(st.p.Feed(r.data, at))
	c.armInput()
}

// armInput schedules the parser's deadline, if it has one, replacing
// any timer: after it, a timer is armed exactly when Deadline is set.
func (c *Client) armInput() {
	st := &c.input
	st.timer.Stop()
	st.timer = nil
	d := st.p.Deadline()
	if d.IsZero() || c.quit != nil {
		return
	}
	st.timer = c.after(max(time.Until(d), 0), c.expireInput)
}

// inputRetry is how soon expireInput looks again when it found input
// queued.
const inputRetry = time.Millisecond

// expireInput runs at the parser's deadline.
//
// The parser is only ever told the time by input, in arrival order,
// except when no input is waiting. So if anything is queued on inputCh,
// the callback returns at once: the loop takes that input next, Feed
// settles the deadlines its stamp has passed, and armInput re-arms. Only
// with the queue empty does it call Expire with the clock. (It also arms
// a retry, in case what is queued isn't bytes, so a deadline is never
// left without a timer.)
//
// The reader stamps a chunk just before it sends it, so a chunk can
// arrive stamped a few microseconds before a clock reading the loop
// already gave Expire. That is harmless: deadlines are tens of
// milliseconds, so it is as if the chunk had been read a moment later,
// and the parser takes such a stamp as the time already settled, so
// nothing is reordered or repeated.
func (c *Client) expireInput() {
	st := &c.input
	st.timer = nil
	if len(c.inputCh) > 0 {
		st.timer = c.after(inputRetry, c.expireInput)
		return
	}
	c.handleEvents(st.p.Expire(time.Now()))
	c.armInput()
}

// handleEvents handles events in order, stopping if one quits. Of
// consecutive mouse motion events alike, only the last is handled.
func (c *Client) handleEvents(evs []uv.Event) {
	for _, ev := range coalesceMotion(evs) {
		if c.quit != nil {
			return
		}
		c.handleInput(ev)
	}
}

func (c *Client) handleInput(ev uv.Event) {
	if r, ok := ev.(rawInput); ok {
		c.feedInput(r)
		return
	}
	if !c.online() {
		// keep local commands available without replaying keys on redial
		if c.input.deadline != nil {
			c.dropInput()
		}
		c.takeInput(ev)
		return
	}
	if c.inputReady(ev) {
		c.takeInput(ev)
		return
	}
	c.input.queued = append(c.input.queued, queuedEvent{ev, c.input.arrival()})
}

func (c *Client) inputReady(ev uv.Event) bool {
	if c.sw.busy || c.input.deadline != nil {
		return false
	}
	if _, paste := ev.(uv.PasteEvent); paste && c.focusMoving() {
		c.waitForFocus(nil)
		return false
	}
	return true
}

// the view can lag both the call and its reply
func (c *Client) focusMoving() bool { return c.viewCalls > 0 || c.owed }

// client.key follows the server's focus, but a paste or a command
// that pins a target needs its ID from the next view
func (c *Client) waitForFocus(run func()) {
	c.input.binding = run
	c.input.deadline = c.after(listWait, func() {
		c.dropInput()
		c.flash("Input discarded (the server didn't answer)")
	})
}

func (c *Client) dropInput() {
	if len(c.input.queued) != 0 {
		c.endStaleGesture(nil) // the queue may hold the release
	}
	c.input.p.DiscardPaste()
	c.input.deadline.Stop()
	c.input.deadline = nil
	c.input.binding = nil
	c.input.queued = nil
	c.input.switches = 0
	if c.repeating() {
		c.endRepeat()
		c.table = "root"
	}
}

// A refused focus change leaves the paste on the current pane. Commands
// behind it, including confirmations, must not act on that pane.
func (c *Client) focusFailed() {
	st := &c.input
	if st.deadline == nil {
		return
	}
	if st.binding != nil {
		c.dropInput()
		return
	}
	for i, q := range st.queued {
		ev := q.ev
		if _, piece := ev.(uv.PasteEvent); piece {
			continue
		}
		if _, end := ev.(input.PasteEnd); end {
			i++
		}
		if i < len(st.queued) {
			c.endStaleGesture(nil)
		}
		st.queued = st.queued[:i]
		st.p.DiscardPaste()
		break
	}
}

// replay can start another switch or wait for another view
func (c *Client) settleInput() {
	st := &c.input
	if c.quit != nil || c.sw.busy || st.deadline != nil && c.focusMoving() {
		return
	}
	run := st.binding
	if run == nil && len(st.queued) == 0 {
		if len(c.lists) == 0 {
			st.switches = 0
		}
		return
	}
	st.deadline.Stop()
	st.deadline, st.binding = nil, nil
	if run != nil {
		run()
	}
	for len(st.queued) > 0 && c.quit == nil && c.inputReady(st.queued[0].ev) {
		q := st.queued[0]
		st.queued[0] = queuedEvent{}
		st.queued = st.queued[1:]
		st.at = q.at
		c.takeInput(q.ev)
	}
	if len(st.queued) == 0 {
		st.queued = nil
		// the last key can still have a switch waiting in its list
		if st.binding == nil && len(c.lists) == 0 {
			st.switches = 0
		}
	}
	st.at = time.Time{}
}

func (c *Client) takeInput(ev uv.Event) {
	defer c.endHolds(c.mouse.freeze.on) // a release may end a gesture and a drag that held them
	k, isKey := ev.(uv.KeyPressEvent)
	if isKey && k.Code == -1 {
		c.quit = errDetached
		return
	}
	if c.themeEvent(ev) {
		return
	}
	if me, ok := ev.(uv.MouseEvent); ok {
		// With the mouse off, a report still on its way (sent before the
		// terminal took the change) is dropped: never typed, never a key.
		if c.mouseReporting {
			c.handleMouse(me)
		}
		return
	}
	if _, blur := ev.(uv.BlurEvent); blur && c.mouseReporting {
		c.endStaleGesture(ev) // focus out ends a gesture (mouseState)
	}
	switch ev.(type) {
	case uv.FocusEvent:
		c.sendFocus("in")
	case uv.BlurEvent:
		c.sendFocus("out")
	}
	if isKey && !modifierOnly(uv.Key(k)) && c.gestureHolds() {
		// A key during a gesture that holds the window's size or the
		// panes' sizes is taken as its release lost: the gesture ends
		// before the key is handled, so that what the key does (a take,
		// say) sees the window as it is. Keys during other gestures (a
		// copy-mode selection) leave them going, as in tmux.
		c.endStaleGesture(ev)
	}
	c.clearMessage(ev)
	// A key that doesn't repeat ends a repeat (repeat.go), and is then
	// handled as any key with nothing pending: by an overlay first.
	if isKey && c.repeating() && (!c.input.arrival().Before(c.rep.until) || !c.repeatsKey(uv.Key(k))) {
		c.endRepeat()
		c.table = "root"
		c.dirty = true
	}
	// A pending key table takes the next key before the overlay, so the
	// prefix works over an overlay that lets the prefix key through.
	if o := c.overlay; o != nil && !(isKey && c.table != "root") && o.Event(c, ev) {
		c.dirty = true
		return
	}
	switch e := ev.(type) {
	case uv.KeyPressEvent:
		c.handleKey(uv.Key(e))
	case uv.PasteEvent:
		// A paste never goes through the key tables, and a pending
		// table stays pending (trex's choice: tmux 3.8 cancels the
		// prefix). A pane mode drops it.
		if block := c.focused(); block != "" && c.paneModes[block] == nil {
			c.use()
			c.sendPaste(block, e.Content)
		}
	}
}

// sendPaste pastes text typed into block, and into the panes that get the
// same (synced).
func (c *Client) sendPaste(block, text string) {
	c.paste(text, append([]string{block}, c.synced(block)...)...)
}

// paste sends text to blocks as Rex paste events: one, or for a paste
// too large for one request several, in order (block.event calls run in
// order on a connection), each request at most the connection's
// MaxMessageBytes as sent: the server closes the connection on a larger
// one (at least 64 KiB on every server; the welcome may say more).
func (c *Client) paste(text string, blocks ...string) {
	budget := c.link.MaxMessageBytes() - pasteOverhead(c.session, blocks[0])
	if budget <= 0 {
		log.Printf("paste of %d bytes not sent: the session and block IDs leave no room for it", len(text))
		return
	}
	c.assertWin() // typing makes trex's window the session's
	parts := pasteParts(text, budget)
	for _, b := range blocks {
		for _, part := range parts {
			c.link.Go("block.event", pastePayload(c.session, b, part))
		}
	}
	c.forwarded(blocks[0])
}

// synced are the panes that also get what is typed or pasted to block: with
// synchronize-panes, the window's others that show and aren't in a mode, as
// in tmux.
func (c *Client) synced(block string) []string {
	w := c.windowOf(block)
	if w == nil || !c.windowOpt(w.WindowID).Flag("synchronize-panes") {
		return nil
	}
	var ids []string
	for _, p := range layout.ComputeWindow(w, c.windowArea(w)).Panes {
		if p.BlockID != block && c.paneModes[p.BlockID] == nil {
			ids = append(ids, p.BlockID)
		}
	}
	return ids
}

// sendFocus tells the focused pane that the terminal gained or lost the
// focus, if the pane is trex's: it isn't use. The server sends it on if
// the program asked (mode 1004), as it does a change of pane.
func (c *Client) sendFocus(action string) {
	if block := c.focused(); block != "" && c.online() && c.owns(block) {
		c.link.Go("block.event", inputEvent(c.session, block, "focus", map[string]string{"action": action}))
	}
}

// inputEvent is a block.event call's payload.
func inputEvent(session, block, typ string, payload any) map[string]any {
	return map[string]any{
		"session_id": session,
		"block_id":   block,
		"event":      map[string]any{"type": typ, "payload": payload},
	}
}

func pastePayload(session, block, text string) map[string]any {
	return inputEvent(session, block, "paste", map[string]string{"text": text})
}

// pasteOverhead is the bytes of a paste request but its text: the
// payload, in the request rex.Conn writes with json.Marshal, with the
// longest ID and room to spare for a field more.
func pasteOverhead(session, block string) int {
	req := map[string]any{
		"type": "request", "id": "18446744073709551615", "method": "block.event",
		"payload": pastePayload(session, block, ""),
	}
	b, err := json.Marshal(req)
	if err != nil {
		panic(err) // strings and maps of strings always marshal
	}
	return len(b) + 64
}

// pasteParts cuts s into pieces whose JSON strings (without quotes) are
// at most budget bytes each, cutting only between characters and never
// between CR and LF. With no budget there are none.
func pasteParts(s string, budget int) []string {
	if budget <= 0 {
		return nil
	}
	var parts []string
	start, size := 0, 0
	for i := 0; i < len(s); {
		cost, n := jsonCost(s, i)
		if size+cost > budget && i > start {
			cut := i
			if s[i] == '\n' && s[i-1] == '\r' && i-1 > start {
				cut = i - 1
			}
			parts = append(parts, s[start:cut])
			start, size, i = cut, 0, cut
			continue
		}
		size += cost
		i += n
	}
	if start < len(s) {
		parts = append(parts, s[start:])
	}
	return parts
}

// jsonCost returns the bytes encoding/json writes for the character at
// s[i], and the bytes it takes in s. json.Marshal escapes quotes,
// backslashes and control characters, the HTML characters <, > and &,
// U+2028 and U+2029, and writes an invalid byte as U+FFFD.
func jsonCost(s string, i int) (cost, n int) {
	if c := s[i]; c < utf8.RuneSelf {
		switch {
		case c == '"', c == '\\', c == '\b', c == '\f', c == '\n', c == '\r', c == '\t':
			return 2, 1
		case c < 0x20, c == '<', c == '>', c == '&':
			return 6, 1
		}
		return 1, 1
	}
	r, n := utf8.DecodeRuneInString(s[i:])
	switch {
	case r == utf8.RuneError && n == 1:
		return len("\ufffd"), n
	case r == '\u2028', r == '\u2029':
		return 6, n
	}
	return n, n
}

// keyName is the name k is matched by in the key tables: keys.Name,
// unless nothing is bound to that name and something is to the name the
// key had before trex asked the terminal for base-layout keys
// (keys.OwnName): ctrl+и on a Russian layout is C-b, or C-и where only
// that is bound. bound says whether a name is bound where k is matched.
func (c *Client) keyName(k uv.Key, bound func(string) bool) string {
	name := keys.Name(k)
	if own := keys.OwnName(k); own != name && !bound(name) && bound(own) {
		return own
	}
	return name
}

// boundNow reports whether handleKey would find name bound now: in the
// pending table, in the focused pane's mode table, or in the root table.
func (c *Client) boundNow(name string) bool {
	switch {
	case c.table != "root":
		return c.binding(c.table, name) != nil
	case c.paneModes[c.focused()] != nil:
		return c.binding(c.paneModes[c.focused()].Table(), name) != nil
	}
	return c.binding("root", name) != nil
}

// isPrefix reports whether k is the prefix key, or prefix2, by either of
// its names (keys.Name or keys.OwnName): with C-и or C-b for one, ctrl+и on a Russian layout is the prefix, before any table.
func (c *Client) isPrefix(k uv.Key) bool { return keyIs(k, c.prefixName) || keyIs(k, c.prefix2Name) }

// handleKey dispatches a key like tmux's server_client_key_callback. A
// pending table (after the prefix) gets the key; otherwise the prefix
// switches to the prefix table, and the key goes to the focused pane's
// mode table if it has a mode, then the root table. Only the root table
// forwards unbound keys to the pane. During a repeat (repeat.go) only a
// repeatable key comes here with the table pending: handleInput ends the
// repeat for any other key first. A key the pending table doesn't bind
// keeps the prefix pending if it is a prefix key (tmux 3.8, measured:
// unbind C-b, then C-b C-b c makes a window), else runs the root table's
// binding if there is one (bind -n F7 ..., then C-b F7), else is
// swallowed.
func (c *Client) handleKey(k uv.Key) {
	if c.table == "root" && c.isPrefix(k) {
		c.enterPrefix()
		return
	}
	name := c.keyName(k, c.boundNow)
	if c.table != "root" {
		table, again := c.table, c.repeating()
		b := c.binding(table, name)
		if b == nil && c.isPrefix(k) {
			c.enterPrefix()
			return
		}
		c.endRepeat()
		c.table = "root"
		c.dirty = true
		if b == nil {
			// tmux 3.8: a key the pending table doesn't bind runs the
			// root table's binding, in a pane mode or not; one neither
			// binds is swallowed, with no message.
			if rb := c.binding("root", c.keyName(k, func(n string) bool { return c.binding("root", n) != nil })); rb != nil {
				c.runKeyBinding("root", rb, k, false)
			}
			return
		}
		c.runKeyBinding(table, b, k, again)
		return
	}
	if m := c.paneModes[c.focused()]; m != nil {
		if b := c.binding(m.Table(), name); b != nil {
			c.runBinding(SrcModeKey, b, k)
			return
		}
		// tmux 3.8 (measured): a key the mode's table doesn't bind runs
		// the root table's binding (bind -n M-Left select-pane -L works
		// in copy mode); one neither binds is swallowed, never sent.
		rootName := c.keyName(k, func(n string) bool { return c.binding("root", n) != nil })
		if b := c.binding("root", rootName); b != nil {
			c.runKeyBinding("root", b, k, false)
		}
		return
	}
	if b := c.binding("root", name); b != nil {
		c.runKeyBinding("root", b, k, false)
		return
	}
	if c.online() && c.focusMoving() && c.winOpt().Flag("synchronize-panes") {
		c.waitForFocus(func() { c.handleKey(k) })
		return
	}
	c.use()
	c.sendKey(k)
}

// a binding may refer to a pane the server just created or selected
func (c *Client) needsFocus(cmd command.Command) bool {
	switch cmd.Spec.Name {
	case "confirm-before", "paste-buffer", "send-keys", "kill-pane", "kill-window":
		return true
	case "select-window", "last-window", "next-window", "previous-window":
		// only a new window can still take over the local selection
		return c.newWin.pending > 0 || c.newWin.id != ""
	case "select-pane":
		// Rex resolves directional moves and next-pane in request order
		t, explicit := cmd.Args.Get('t')
		return cmd.Args.Has('l') || explicit && (t != ":.+" || hasFloats(c.activeWindow()))
	case "split-window", "if-shell", "last-pane":
		return len(c.lists) == 0 // otherwise startList already queues the binding
	case "switch-client":
		return viewChanging(cmd)
	case "command-prompt":
		return len(c.lists) == 0 || len(cmd.Args.Positional) != 0
	}
	return false
}

func (c *Client) runBinding(src Source, b *command.Binding, k uv.Key) {
	x := c.newCtx(src)
	x.Key, x.Event = b.Key, uv.KeyPressEvent(k)
	c.dirty = true
	if err := c.runList(x, b.Cmds); err != nil {
		x.onErr(err)
	}
}

// sendKey types k into the focused pane, through Rex's own bindings.
func (c *Client) sendKey(k uv.Key) {
	ev, ok := keys.Translate(k, "press")
	if !ok {
		log.Printf("untranslatable key %q", k.String())
		return
	}
	block := c.focused()
	// client.key goes to the session's focused block.
	// TODO: a Lua function the key reaches in the user's Rex config that
	// switches the session's window doesn't move trex's (the call says only
	// whether a function took the key): repro: an init.lua binding ctrl+t
	// to a function calling rex.session focus_window, typed in trex.
	c.assertWin()
	c.link.Go("client.key", map[string]any{"session_id": c.session, "key": c.forKitty(block, k, ev)})
	for _, b := range c.synced(block) {
		c.sendKeyEvent(b, k, ev)
	}
	if block != "" {
		c.forwarded(block)
	}
}

// typeKey types k into block, past Rex's bindings.
func (c *Client) typeKey(block string, k uv.Key) {
	ev, ok := keys.Translate(k, "press")
	if !ok {
		log.Printf("untranslatable key %q", k.String())
		return
	}
	for _, b := range append([]string{block}, c.synced(block)...) {
		c.sendKeyEvent(b, k, ev)
	}
	c.forwarded(block)
}

func (c *Client) sendKeyEvent(block string, k uv.Key, ev keys.Event) {
	c.link.Go("block.event", inputEvent(c.session, block, "key", c.forKitty(block, k, ev)))
}
