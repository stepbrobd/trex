package client

import (
	"fmt"
	"log"
	"strings"

	"ysun.co/trex/internal/command"
	"ysun.co/trex/internal/options"
	"ysun.co/trex/internal/rex"
)

func init() {
	commands.Register(command.Spec{Name: "set-option", Alias: "set", Flags: "aFgopqst:uUw", MinArgs: 1, MaxArgs: 2,
		Usage: "[-aFgopqsuUw] [-t target-pane] option [value]", Check: checkSetOption, Config: true}, cmdSetOption)
	commands.Register(command.Spec{Name: "set-window-option", Alias: "setw", Flags: "aFgoqt:u", MinArgs: 1, MaxArgs: 2,
		Usage: "[-aFgoqu] [-t target-window] option [value]", Check: checkSetOption, Config: true}, cmdSetWindowOption)
}

// set and show take pane targets. For setw and showw a bare number
// names a window, even if a pane with that number exists.
func optionTarget(x *Ctx, a *command.Args, windowTarget bool) (*rex.Window, string, error) {
	t, explicit := a.Get('t')
	if windowTarget && explicit && !isMouseTarget(t) {
		name := t
		if _, rest, ok := strings.Cut(t, ":"); ok {
			name = rest
		}
		// Prefer a complete window name over a pane, and a pane over
		// a prefix match on a different window.
		if strings.Contains(name, ".") && !strings.HasPrefix(name, "=") && !x.c.hasWindowName(name) {
			if b, err := x.Pane(a); err == nil && b != "" {
				return x.c.windowOf(b), b, nil
			}
		}
		w, err := x.Window(a)
		if err != nil || w == nil {
			return nil, "", err
		}
		return w, w.FocusedBlockID, nil
	}
	b, err := x.Pane(a)
	if err != nil {
		return nil, "", err
	}
	if b == "" {
		return x.c.activeWindow(), "", nil
	}
	return x.c.windowOf(b), b, nil
}

func (c *Client) hasWindowName(name string) bool {
	for i := range c.view.Windows {
		if c.windowLabel(&c.view.Windows[i]) == name {
			return true
		}
	}
	return false
}

func cmdSetWindowOption(x *Ctx, a *command.Args) error {
	return setOption(x, a, true)
}

func cmdSetOption(x *Ctx, a *command.Args) error {
	return setOption(x, a, false)
}

// Pane options still apply to the whole window.
func setOption(x *Ctx, a *command.Args, windowTarget bool) error {
	name, value, hasValue, f := setArgs(a)
	d, _, err := options.LookupTarget(name, f.Quiet)
	if err != nil {
		return err
	}
	vals := x.c.opt
	local := d != nil && d.Scope == options.Window && !a.Has('g')
	if local || a.Has('F') {
		w, block, err := optionTarget(x, a, windowTarget)
		if err != nil {
			if f.Quiet {
				return nil
			}
			return err
		}
		if a.Has('F') {
			value = x.c.newFormat(block).expand(value)
		}
		if local && w != nil {
			vals = x.c.ownWindowOpt(w.WindowID)
		}
	}
	r, err := vals.Set(name, value, hasValue, f)
	switch {
	case err != nil:
		return err
	case r.Ignored:
		log.Printf("set-option: %q: no such option (-q)", name)
	case r.Refused != "":
		log.Printf("set-option: %q %q not taken: %s", r.Def.Name, value, r.Refused)
		if x.Src != SrcConfig && x.Src != SrcFile {
			x.c.flash(r.Def.Name + ": " + r.Refused)
		} else {
			x.reportSkip(r.Def.Name + ": " + r.Refused)
		}
	case r.Def.Class == options.Accepted:
		log.Printf("set-option: %q has no effect in Trex", r.Def.Name)
		if x.Src == SrcFile {
			x.reportSkip(r.Def.Name + ": no effect in Trex")
		}
	case r.Changed && r.Def.Class == options.Supported:
		x.c.optionChanged(x, r.Def.Name)
	case r.Changed && r.Def.Class == options.User:
		x.c.dirty = true // a style's format may read it (liveStatusStyle)
	}
	return nil
}

// setArgs reads set-option's arguments.
func setArgs(a *command.Args) (name, value string, hasValue bool, f options.Flags) {
	if len(a.Positional) > 0 {
		name = a.Positional[0]
	}
	if hasValue = len(a.Positional) > 1; hasValue {
		value = a.Positional[1]
	}
	f = options.Flags{
		Append:      a.Has('a'),
		Unset:       a.Has('u') || a.Has('U'),
		OnlyIfUnset: a.Has('o'),
		Quiet:       a.Has('q'),
	}
	return
}

// checkSetOption is what set-option can be judged on with no state: an
// option that exists (unless -q), and a value its type takes
// (options.CheckSet), unless -F makes the value when it runs. So bind x set
// -g nosuchoption 1 is refused at the bind.
func checkSetOption(a *command.Args) error {
	name, value, hasValue, f := setArgs(a)
	if len(a.Positional) == 0 {
		return nil // the spec's argument count refuses it first
	}
	if a.Has('F') && strings.Contains(value, "#") {
		_, _, err := options.LookupTarget(name, f.Quiet)
		return err
	}
	if err := options.CheckSet(name, value, hasValue, f); err != nil {
		return err
	}
	if d, err := options.Lookup(name); err == nil && d.Type == options.Style && !strings.Contains(value, "#{") {
		if _, ok := parseStyle(value); !ok {
			return fmt.Errorf("invalid style: %s", value)
		}
	}
	return nil
}
