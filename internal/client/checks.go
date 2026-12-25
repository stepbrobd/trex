package client

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/RESPRiT/trex/internal/command"
	"github.com/RESPRiT/trex/internal/copymode"
)

// Argument checks (command.Spec.Check): what makes a command fail
// whenever it runs, found when it is resolved, so a key binding or a
// prompt line holding it is refused before anything runs, and with the
// same error running it would give (Exec checks first too).

// errIfShellNoF is the refusal of if-shell without -F, which would run a
// shell command.
var errIfShellNoF = fmt.Errorf("if-shell without -F runs a shell command: %w", command.ErrUnsupported)

// checkRunShell: a delay and nothing to run.
func checkRunShell(a *command.Args) error {
	if len(a.Positional) > 0 || !a.Has('d') {
		return fmt.Errorf("%w: run-shell", command.ErrUnsupported)
	}
	_, err := shellDelay(a)
	return err
}

func shellDelay(a *command.Args) (time.Duration, error) {
	s, _ := a.Get('d')
	n, err := strconv.ParseFloat(s, 64)
	if err != nil || n < 0 || n > math.MaxInt32 {
		return 0, fmt.Errorf("invalid delay time: %s", s)
	}
	return time.Duration(n * float64(time.Second)), nil
}

// checkIfShell: -F, and commands that
// resolve (and pass their own checks), in both branches.
func checkIfShell(a *command.Args) error {
	if !a.Has('F') {
		return errIfShellNoF
	}
	for _, src := range a.Positional[min(1, len(a.Positional)):] {
		if _, err := commands.Parse(src); errors.Is(err, errIfShellNoF) {
			return err // one wording, however deep
		} else if err != nil {
			return fmt.Errorf("if-shell: %w", err)
		}
	}
	return nil
}

// checkSendKeys: a repeat count it can read, and with -X a copy-mode
// command trex has.
func checkSendKeys(a *command.Args) error {
	if s, ok := a.Get('N'); ok {
		if _, err := repeatCount(s); err != nil {
			return err
		}
	}
	if !a.Has('X') {
		return nil
	}
	if len(a.Positional) == 0 {
		return errors.New("send-keys: no command given")
	}
	if cmd := a.Positional[0]; !isCopyModeCommand(cmd) {
		if command.TmuxCopyModeCommand(cmd) {
			return unsupportedf("send-keys -X %s: not supported in trex", cmd)
		}
		return fmt.Errorf("send-keys: unknown copy-mode command: %s", cmd)
	}
	return nil
}

// repeatCount reads send-keys -N's count, with tmux's wording
// (args_strtonum) for one it can't.
func repeatCount(s string) (int, error) {
	n, err := strconv.Atoi(s)
	switch {
	case errors.Is(err, strconv.ErrRange) && !strings.HasPrefix(s, "-"):
		return 0, errors.New("send-keys: repeat count too large")
	case errors.Is(err, strconv.ErrRange) || err == nil && n < 1:
		return 0, errors.New("send-keys: repeat count too small")
	case err != nil:
		return 0, errors.New("send-keys: repeat count invalid")
	}
	return n, nil
}

// isCopyModeCommand reports whether copy mode runs cmd (copyMode.Command).
func isCopyModeCommand(cmd string) bool {
	return cmd == "refresh-now" || copymode.IsSearchCommand(cmd) || slices.Contains(copymode.Commands(), cmd)
}

// checkNoShellCommand: new-window's and split-window's shell command,
// which tmux runs in the new pane, trex refuses (Rex starts the pane).
func checkNoShellCommand(name string) func(*command.Args) error {
	return func(a *command.Args) error {
		if len(a.Positional) > 0 {
			return unsupportedf("%s: trex runs no command given to it", name)
		}
		return nil
	}
}

// checkCommandPrompt: a prompt type trex has.
func checkCommandPrompt(a *command.Args) error {
	switch t, _ := a.Get('T'); t {
	case "", "command", "search", "target", "window-target":
		return nil
	default:
		return fmt.Errorf("unknown type: %s", t)
	}
}

// checkResizePane: unless -M, the adjustment and -x and -y read as tmux
// 3.4 reads them, with its wording: an adjustment from 1, a size from 0 or a
// percentage from 0 to 100.
func checkResizePane(a *command.Args) error {
	if a.Has('M') {
		return nil // -M wins, reading nothing else, as in tmux
	}
	if len(a.Positional) > 0 {
		if _, err := resizeAdjustment(a); err != nil {
			return err
		}
	}
	for _, f := range []byte{'x', 'y'} {
		if _, err := resizeSize(a, f, 0); err != nil {
			return err
		}
	}
	return nil
}

// resizeAdjustment is resize-pane's adjustment: its argument, 1 without
// one.
func resizeAdjustment(a *command.Args) (int, error) {
	if len(a.Positional) == 0 {
		return 1, nil
	}
	n, why := strtonum(a.Positional[0], 1, math.MaxInt32)
	if why != "" {
		return 0, errors.New("resize-pane: adjustment " + why)
	}
	return n, nil
}

// resizeSize is resize-pane's -x (or -y, by flag) in cells, -1 without
// it: a number of cells, or a percentage of total, the window's width
// (or height), as tmux's args_percentage reads it.
func resizeSize(a *command.Args, flag byte, total int) (int, error) {
	s, ok := a.Get(flag)
	if !ok {
		return -1, nil
	}
	what := map[byte]string{'x': "width", 'y': "height"}[flag]
	if p, pct := strings.CutSuffix(s, "%"); pct {
		n, why := strtonum(p, 0, 100)
		if why != "" {
			return 0, fmt.Errorf("resize-pane: %s %s", what, why)
		}
		return total * n / 100, nil
	}
	n, why := strtonum(s, 0, math.MaxInt32)
	if why != "" {
		return 0, fmt.Errorf("resize-pane: %s %s", what, why)
	}
	return n, nil
}

// strtonum reads s as a decimal in [lo, hi], or says why not in
// strtonum(3)'s words: "invalid", "too small" or "too large".
func strtonum(s string, lo, hi int) (int, string) {
	n, err := strconv.ParseInt(s, 10, 64)
	switch {
	case errors.Is(err, strconv.ErrRange) && strings.HasPrefix(s, "-"), err == nil && n < int64(lo):
		return 0, "too small"
	case errors.Is(err, strconv.ErrRange), err == nil && n > int64(hi):
		return 0, "too large"
	case err != nil:
		return 0, "invalid"
	}
	return int(n), ""
}
