package client

import (
	"fmt"
	"strconv"

	uv "github.com/charmbracelet/ultraviolet"

	"ysun.co/trex/internal/command"
	"ysun.co/trex/internal/input"
	"ysun.co/trex/internal/keys"
	"ysun.co/trex/internal/lineedit"
	"ysun.co/trex/internal/render"
	"ysun.co/trex/internal/rex"
)

func init() {
	commands.Register(command.Spec{Name: "choose-tree", Flags: "GNswZ", Usage: "[-GNswZ]"}, cmdChooseTree)
	bindDefault("prefix", "w", "choose-tree -Zw", "Choose a window from a list")
}

// chooseTree is choose-tree's overlay: the server's sessions and their
// windows, one of which it switches to. It has tmux's lines and keys, but
// for the preview, the panes under a window and the tagging of lines.
type chooseTree struct {
	sessions []treeSession
	cur, top int // the selected line and the first one shown
}

type treeSession struct {
	id, text string
	windows  []string
	open     bool
}

// treeLine is a line of the tree as it is folded now: a session, or a
// window of it if window isn't -1.
type treeLine struct {
	session, window int
}

// cmdChooseTree asks the server for its sessions and their windows, and
// opens the tree on the answers. session.attach_all is what lets a
// connection view sessions it isn't attached to. The events it also
// brings from them are dropped (handleEvent).
func cmdChooseTree(x *Ctx, a *command.Args) error {
	c := x.c
	request(c, "session.attach_all", map[string]any{"event_scope": "session"}, func(res struct {
		Sessions []rex.SessionInfo `json:"sessions"`
	}, err error) {
		if err != nil {
			c.flashErr(err)
			return
		}
		views := make([]*rex.View, len(res.Sessions))
		left := len(views)
		got := func(i int, v *rex.View) {
			views[i] = v
			if left--; left == 0 {
				c.openTree(res.Sessions, views, !a.Has('s'))
			}
		}
		for i, s := range res.Sessions {
			if s.SessionID == c.session {
				got(i, nil)
				continue
			}
			request(c, "session.view", map[string]any{"session_id": s.SessionID}, func(v rex.View, err error) {
				if err != nil { // gone since
					got(i, nil)
					return
				}
				got(i, &v)
			})
		}
	})
	return nil
}

// openTree opens the tree of sessions, each with its view, nil for one
// that has gone.
func (c *Client) openTree(sessions []rex.SessionInfo, views []*rex.View, open bool) {
	t := &chooseTree{}
	for i, v := range views {
		id := sessions[i].SessionID
		own := id == c.session
		if own {
			v = c.view // it may have changed since
		}
		if v == nil {
			continue
		}
		s := treeSession{id: id, text: fmt.Sprintf("%s: %d windows", v.Label, len(v.Windows)), open: open}
		if own {
			s.text += " (attached)"
			t.cur = len(t.lines())
		}
		for i := range v.Windows {
			w := &v.Windows[i]
			flags := ""
			if own {
				flags = c.statusModel().Windows[i].Flags()
				if open && w.WindowID == c.win {
					t.cur += i + 1
				}
			} else if w.WindowID == v.ActiveWindowID {
				flags = "*"
			}
			s.windows = append(s.windows, fmt.Sprintf("%d: %s%s", c.windowNumbers().shown(i), c.windowLabel(w), flags))
		}
		t.sessions = append(t.sessions, s)
	}
	if len(t.sessions) > 0 {
		c.setOverlay(t)
	}
}

func (t *chooseTree) lines() []treeLine {
	var ls []treeLine
	for i, s := range t.sessions {
		ls = append(ls, treeLine{i, -1})
		if s.open {
			for w := range s.windows {
				ls = append(ls, treeLine{i, w})
			}
		}
	}
	return ls
}

// fold closes the selected line's session, selecting it, or opens it.
func (t *chooseTree) fold(open bool) {
	at := t.lines()[t.cur]
	s := &t.sessions[at.session]
	if open && s.open {
		t.cur = min(t.cur+1, len(t.lines())-1)
		return
	}
	s.open = open
	t.cur -= at.window + 1
}

func (t *chooseTree) foldAll(open bool) {
	at := t.lines()[t.cur]
	for i := range t.sessions {
		t.sessions[i].open = open
	}
	for i, l := range t.lines() {
		if l == at || l == (treeLine{at.session, -1}) {
			t.cur = i
		}
	}
}

// choose switches to line i's session or window.
func (t *chooseTree) choose(c *Client, i int) {
	at := t.lines()[i]
	target := t.sessions[at.session].id + ":"
	if at.window >= 0 {
		target += strconv.Itoa(c.windowNumbers().shown(at.window))
	}
	c.clearOverlay(t)
	l, err := commands.ParseWords([]string{"switch-client", "-t", target})
	if err == nil {
		err = c.runList(c.newCtx(SrcKey), l)
	}
	if err != nil {
		c.flashErr(err)
	}
}

// treeKeys are the keys that choose the first lines, as each line shows.
const treeKeys = "0123456789abcdefghijklmnopqrstuvwxyz"

func treeKey(i int) string {
	switch {
	case i < 10:
		return treeKeys[i : i+1]
	case i < len(treeKeys):
		return "M-" + treeKeys[i:i+1]
	}
	return ""
}

// Event implements Overlay.
func (t *chooseTree) Event(c *Client, ev uv.Event) bool {
	last := len(t.lines()) - 1
	switch e := ev.(type) {
	case uv.KeyPressEvent:
		if c.isPrefix(uv.Key(e)) {
			return false
		}
		name := keys.Name(uv.Key(e))
		for i := range last + 1 {
			if name == treeKey(i) {
				t.choose(c, i)
				return true
			}
		}
		switch name {
		case "q", "Escape", "C-[", "C-c":
			c.clearOverlay(t)
		case "Enter":
			t.choose(c, t.cur)
		case "h", "Left", "-":
			t.fold(false)
		case "l", "Right", "+":
			t.fold(true)
		case "M--":
			t.foldAll(false)
		case "M-+":
			t.foldAll(true)
		default:
			if n, ok := pagerStep(name, c.listRows()); ok {
				t.cur = min(max(t.cur+n, 0), last)
			}
		}
		return true
	case uv.MouseClickEvent:
		if i := t.top + e.Mouse().Y - c.listY0(); e.Mouse().Button == uv.MouseLeft && i >= t.top && i <= last {
			if i == t.cur {
				t.choose(c, i)
			}
			t.cur = i
		}
		return true
	case uv.MouseWheelEvent:
		switch e.Mouse().Button {
		case uv.MouseWheelUp:
			t.cur = max(t.cur-1, 0)
		case uv.MouseWheelDown:
			t.cur = min(t.cur+1, last)
		}
		return true
	case uv.MouseEvent, uv.PasteEvent, input.PasteEnd:
		return true
	}
	return false
}

// Close implements Overlay.
func (t *chooseTree) Close(*Client) {}

// Draw implements Overlay.
func (t *chooseTree) Draw(c *Client, f *render.Frame) error {
	y0, rows := c.listY0(), c.listRows()
	ls := t.lines()
	t.top = min(max(t.top, t.cur-rows+1), t.cur)
	f.Cursor.Visible = false
	f.Fill(0, y0, f.W, rows, render.Cell{Text: " ", Width: 1})
	keyW := len("(0)")
	if len(ls) > 10 {
		keyW = len("(M-a)")
	}
	for i := t.top; i < min(len(ls), t.top+rows); i++ {
		l, s := ls[i], &t.sessions[ls[i].session]
		text := "- " + s.text
		switch {
		case l.window == len(s.windows)-1 && l.window >= 0:
			text = "└─→ " + s.windows[l.window]
		case l.window >= 0:
			text = "├─→ " + s.windows[l.window]
		case !s.open:
			text = "+ " + s.text
		}
		key := treeKey(i)
		if key != "" {
			key = "(" + key + ")"
		}
		st, y := render.Style{}, y0+i-t.top
		if i == t.cur {
			st = c.style("mode-style").Style
			f.Fill(0, y, f.W, 1, render.Cell{Text: " ", Width: 1, Style: st})
		}
		drawCut(f, 0, y, f.W, fmt.Sprintf("%-*s %s", keyW, key, lineedit.Printable(text)), st)
	}
	return nil
}
