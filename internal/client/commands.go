package client

import (
	"strings"

	"ysun.co/trex/internal/command"
	"ysun.co/trex/internal/rex"
)

// commands holds every trex command. Each commands_*.go file registers its
// own in init, so new commands don't touch existing files.
var commands = command.NewRegistry[*Ctx]()

// binding returns key's binding in the named table, or nil.
func (c *Client) binding(table, key string) *command.Binding {
	t := c.tables.Find(table)
	if t == nil {
		return nil
	}
	return t.Lookup(key)
}

// focused returns the active window's focused block, or "".
func (c *Client) focused() string {
	if c.sessionState == nil {
		return ""
	}
	if win := c.activeWindow(); win != nil {
		return win.FocusedBlockID
	}
	return ""
}

// shellLayout is a new shell, or the command a's arguments give, started
// in the directory a's -c names.
// Without one, or for a format trex doesn't expand (which is mostly
// #{pane_current_path}), Rex starts it where the focused pane is.
func shellLayout(a *command.Args) map[string]any {
	dir, _ := a.Get('c')
	if strings.Contains(dir, "#{") {
		dir = ""
	}
	return map[string]any{"block": rex.ShellBlock(dir, a.Positional)}
}
