package client

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	"ysun.co/trex/internal/command"
	"ysun.co/trex/internal/options"
)

func init() {
	commands.Register(command.Spec{Name: "source-file", Alias: "source", Flags: "Fnqvt:", MinArgs: 1, MaxArgs: -1,
		Usage: "[-Fnqv] [-t target-pane] path ...", Config: true}, cmdSourceFile)
	bindDefault("prefix", "~", "show-messages", "Show messages")
	commands.Register(command.Spec{Name: "show-messages", Alias: "showmsgs", Flags: "JTt:", TakesInput: true,
		Usage: "[-JT] [-t target-client]"}, cmdShowMessages)
	commands.Register(command.Spec{Name: "show-options", Alias: "show", Flags: "AgHpqst:vw", MaxArgs: 1, TakesInput: true,
		Usage: "[-AgHpqsvw] [-t target-pane] [option]"}, cmdShowOptions)
	commands.Register(command.Spec{Name: "show-window-options", Alias: "showw", Flags: "gvt:", MaxArgs: 1, TakesInput: true,
		Usage: "[-gv] [-t target-window] [option]"}, cmdShowWindowOptions)
}

// cmdSourceFile is tmux's source-file: it reads, parses and runs each
// file, as tmux 3.8 does (measured): a relative path is relative to the
// working directory, from a file too; a path may be a glob; a missing
// file (or a glob matching none) is "No such file or directory: PATH",
// unless -q, and the other paths are still read; -n parses without
// running; files nest at most maxSourceDepth deep ("too many nested
// files"). -v is accepted and changes nothing. An empty path is refused
// (tmux reads the working directory, a directory). -F expands formats in
// the paths.
//
// From a prompt or a binding, one source-file is a load: the list gets one
// header for it and every file it sources; a file already being sourced is
// refused. The files' commands run with a config source: only those marked Spec.Config run.
func cmdSourceFile(x *Ctx, a *command.Args) error {
	c := x.c
	var l *confLoad
	if x.conf != nil {
		l = x.conf.r.load
	} else {
		l = &confLoad{names: a.Positional}
	}
	var missing []string
	var failed error
	for _, p := range a.Positional {
		if a.Has('F') {
			p = c.newFormat(c.focused()).expand(p)
		}
		if p == "" {
			failed = errors.New("source-file: empty path")
			continue
		}
		path := expandConfigPath(p)
		paths := []string{path}
		if hasGlob(path) {
			paths, _ = filepath.Glob(path)
		}
		if len(paths) == 0 || !hasGlob(path) && !exists(path) {
			if !a.Has('q') {
				missing = append(missing, p)
				if x.conf == nil {
					l.report(path).add(0, noSuchFile, msgError)
				}
			}
			continue
		}
		for _, f := range paths {
			if err := c.sourceFile(l, f, a.Has('n')); err != nil {
				failed = err
			}
		}
	}
	if x.conf == nil {
		c.finishLoad(l)
	}
	if len(missing) > 0 {
		return fmt.Errorf("%s: %s", noSuchFile, strings.Join(missing, ", "))
	}
	return failed
}

// noSuchFile is tmux's message for a missing file.
const noSuchFile = "No such file or directory"

// exists reports whether path is there to try: anything but a missing
// file (a symbolic link loop is there, and fails when read).
func exists(path string) bool {
	_, err := os.Stat(path)
	return !errors.Is(err, os.ErrNotExist)
}

// cmdShowMessages opens the config list (the errors and skips of the
// config files run, and of source-file) in help's viewer, newest last.
// tmux's show-messages shows its message log; trex's messages are in
// TREX_LOG.
func cmdShowMessages(x *Ctx, _ *command.Args) error {
	c := x.c
	c.openViewer("Config messages", func(c *Client) []helpLine {
		var ls []helpLine
		for _, m := range c.confMsgs {
			kind := "error"
			switch {
			case m.head:
				ls = append(ls, helpLine{heading: true, text: m.text})
				continue
			case m.skip:
				kind = "skipped"
			}
			ls = append(ls, helpLine{key: kind, text: m.text})
		}
		if len(ls) == 0 {
			ls = append(ls, helpLine{text: "No config messages"})
		}
		return ls
	})
	return nil
}

func cmdShowWindowOptions(x *Ctx, a *command.Args) error {
	return showOptions(x, a, options.Window, true)
}

func cmdShowOptions(x *Ctx, a *command.Args) error {
	scope := options.Session
	switch {
	case a.Has('s'):
		scope = options.Server
	case a.Has('w') || a.Has('p'):
		scope = options.Window
	}
	return showOptions(x, a, scope, false)
}

// a named option selects its own scope
func showOptions(x *Ctx, a *command.Args, scope options.Scope, windowTarget bool) error {
	c := x.c
	var named *options.Def
	var index *uint64
	if len(a.Positional) == 1 {
		name := a.Positional[0]
		d, i, err := options.LookupTarget(name, false)
		if err == nil && d.Class == options.User && !c.opt.IsSet(d.Name) {
			err = fmt.Errorf("invalid option: %s", name)
		}
		if err != nil {
			if a.Has('q') {
				return nil
			}
			return err
		}
		named, index, scope = d, i, d.Scope
	}
	opt := c.opt
	local := scope == options.Window && !a.Has('g')
	if local {
		w, _, err := optionTarget(x, a, windowTarget)
		if err != nil {
			if a.Has('q') {
				return nil
			}
			return err
		}
		if w != nil {
			opt = c.windowOpts[w.WindowID]
		} else {
			opt = nil
		}
	}
	var lines []helpLine
	add := func(name, value string) {
		if a.Has('v') {
			for l := range strings.SplitSeq(value, "\n") {
				lines = append(lines, helpLine{text: l})
			}
			return
		}
		lines = append(lines, helpLine{key: name, text: showValue(value)})
	}
	addDef := func(d *options.Def) {
		suffix, vals := "", opt
		if local && !opt.IsSet(d.Name) {
			if !a.Has('A') {
				return
			}
			suffix, vals = "*", c.opt
		}
		if !d.Array {
			add(d.Name+suffix, vals.String(d.Name))
			return
		}
		for _, e := range vals.Elems(d.Name) {
			if index == nil || e.Index == *index {
				add(fmt.Sprintf("%s[%d]%s", d.Name, e.Index, suffix), e.Value)
			}
		}
	}
	if named != nil {
		addDef(named)
	} else {
		if scope == options.Session {
			for _, n := range c.opt.UserNames() {
				add(n, c.opt.String(n))
			}
		}
		for _, d := range options.Defs() {
			if d.Scope == scope && (local || a.Has('g') || opt.IsSet(d.Name)) {
				addDef(d)
			}
		}
	}
	if len(lines) == 0 {
		lines = append(lines, helpLine{text: "No options set"})
	}
	c.openViewer("Options", func(*Client) []helpLine { return lines })
	return nil
}

// showValue quotes an option's value as tmux 3.8's show-options does
// (measured): two single quotes for nothing; a lone special character
// (; $ ~ # quotes braces) after a backslash; otherwise in double quotes
// if it has a blank, a quote, #, ;, $, { or }, its " and $ escaped; a
// backslash doubled, a newline, return and tab as \n \r \t, any other
// control character as \ooo; a leading ~ escaped.
func showValue(s string) string {
	const special = " \"'#;${}"
	switch {
	case s == "":
		return "''"
	case len(s) == 1 && strings.ContainsAny(s, special+"~"):
		return `\` + s
	}
	var b strings.Builder
	quoted := strings.ContainsAny(s, special)
	if quoted {
		b.WriteByte('"')
	}
	for i := 0; i < len(s); i++ {
		switch ch := s[i]; {
		case ch == '\\':
			b.WriteString(`\\`)
		case ch == '\n':
			b.WriteString(`\n`)
		case ch == '\r':
			b.WriteString(`\r`)
		case ch == '\t':
			b.WriteString(`\t`)
		case ch < 0x20 || ch == 0x7f:
			fmt.Fprintf(&b, "\\%03o", ch)
		case quoted && (ch == '"' || ch == '$'):
			b.WriteByte('\\')
			b.WriteByte(ch)
		case ch == '~' && i == 0:
			b.WriteString(`\~`)
		default:
			b.WriteByte(ch)
		}
	}
	if quoted {
		b.WriteByte('"')
	}
	return b.String()
}

// reportSkip reports, for a command run from a config file, something
// only trex can't do; elsewhere it only logs.
func (x *Ctx) reportSkip(msg string) {
	if x.conf != nil {
		x.conf.report(msg, true)
		return
	}
	log.Print(msg)
}
