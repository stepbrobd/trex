package client

import (
	"fmt"

	"github.com/RESPRiT/trex/internal/command"
)

func init() {
	commands.Register(command.Spec{Name: "run-shell", Alias: "run", Flags: "bCEc:d:t:", MaxArgs: 1,
		Usage: "-d delay", Check: checkRunShell}, cmdRunShell)
	commands.Register(command.Spec{Name: "if-shell", Alias: "if", Flags: "Ft:", MinArgs: 2, MaxArgs: 3,
		Usage: "-F [-t target-pane] condition command [command]", Check: checkIfShell, Config: true}, cmdIfShell)
}

// cmdIfShell is tmux's if-shell -F: the first command if condition, a
// format (formatTrue), is true for the pane (-t's, or without it the
// pane the binding ran on, else the focused one), else the second, if
// any. The command is parsed when it runs and runs next, before the rest
// of the list (insertAfter), so one that suspends holds up the rest.
// Without -F, if-shell would run a shell command: checkIfShell refuses it.
func cmdIfShell(x *Ctx, a *command.Args) error {
	block, err := x.Pane(a)
	if err != nil {
		return fmt.Errorf("if-shell: %w", err)
	}
	if x.Mouse != nil {
		// A mouse event's condition is judged against the newest mirror
		// trex has, as a press is (applyQueuedOutput).
		x.c.applyQueuedOutput()
	}
	src := ""
	switch {
	case x.c.formatTrue(a.Positional[0], block):
		src = a.Positional[1]
	case len(a.Positional) > 2:
		src = a.Positional[2]
	}
	if src == "" {
		return nil
	}
	l, err := commands.Parse(src)
	if err != nil {
		return fmt.Errorf("if-shell: %w", err)
	}
	x.insertAfter(l)
	return nil
}

// cmdRunShell is tmux's run-shell -d without a command: the rest of the
// list waits that many seconds.
func cmdRunShell(x *Ctx, a *command.Args) error {
	d, err := shellDelay(a)
	if err != nil {
		return err
	}
	x.c.after(d, x.Suspend())
	return nil
}
