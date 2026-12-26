// This file is derived from tmux 3.8's cmd-command-prompt.c, whose
// copyright and permission notice follow.
//
// Copyright (c) 2008 Nicholas Marriott <nicholas.marriott@gmail.com>
//
// Permission to use, copy, modify, and distribute this software for any
// purpose with or without fee is hereby granted, provided that the above
// copyright notice and this permission notice appear in all copies.
//
// THE SOFTWARE IS PROVIDED "AS IS" AND THE AUTHOR DISCLAIMS ALL WARRANTIES
// WITH REGARD TO THIS SOFTWARE INCLUDING ALL IMPLIED WARRANTIES OF
// MERCHANTABILITY AND FITNESS. IN NO EVENT SHALL THE AUTHOR BE LIABLE FOR
// ANY SPECIAL, DIRECT, INDIRECT, OR CONSEQUENTIAL DAMAGES OR ANY DAMAGES
// WHATSOEVER RESULTING FROM LOSS OF MIND, USE, DATA OR PROFITS, WHETHER
// IN AN ACTION OF CONTRACT, NEGLIGENCE OR OTHER TORTIOUS ACTION, ARISING
// OUT OF OR IN CONNECTION WITH THE USE OR PERFORMANCE OF THIS SOFTWARE.

package client

import (
	"slices"
	"strings"

	"ysun.co/trex/internal/command"
)

func init() {
	commands.Register(command.Spec{Name: "command-prompt", Flags: "1NPI:T:p:", MaxArgs: 1, TakesInput: true,
		Usage: "[-1NP] [-I inputs] [-p prompts] [-T prompt-type] [template]", Check: checkCommandPrompt}, cmdCommandPrompt)
	bindDefault("prefix", ":", "command-prompt", "Prompt for a command")
}

// Split fields before expanding formats so a comma in a window name
// stays in one field. Only labels and initial inputs expand here.
// ExpandTemplate quotes each answer where it lands in the command.
func cmdCommandPrompt(x *Ctx, a *command.Args) error {
	c := x.c
	if _, open := c.overlay.(*Prompt); open {
		return nil
	}
	target, err := x.Pane(a)
	if err != nil {
		return err
	}
	o := PromptOptions{Type: "command", Single: a.Has('1'), Numeric: a.Has('N') && !a.Has('1')}
	if a.Has('P') {
		o.Pane = target
	}
	if t, ok := a.Get('T'); ok {
		o.Type = t
	}
	template := "%1"
	if len(a.Positional) > 0 {
		template = a.Positional[0]
	}
	switch p, ok := a.Get('p'); {
	case ok:
		for l := range strings.SplitSeq(p, ",") {
			o.Fields = append(o.Fields, PromptField{Label: c.expandText(l, target) + " "})
		}
	case len(a.Positional) > 0:
		word, _, _ := strings.Cut(template, " ")
		word, _, _ = strings.Cut(word, ",")
		o.Fields = []PromptField{{Label: "(" + word + ") "}}
	default:
		o.Fields = []PromptField{{Label: ":"}}
	}
	if in, ok := a.Get('I'); ok {
		for i, s := range strings.Split(in, ",") {
			if i < len(o.Fields) {
				o.Fields[i].Input = c.expandText(s, target)
			}
		}
	}
	pr := x.promptRun(target, false)
	o.Done = func(c *Client, answers []string) {
		l, err := commands.Parse(command.ExpandTemplate(template, answers))
		if err != nil {
			pr.resume()
			c.flash(err.Error())
			return
		}
		if x.Src != SrcModeKey && pr.opts == nil && c.online() && c.focusMoving() && slices.ContainsFunc(l, c.needsFocus) {
			c.waitForFocus(func() {
				pr.run(l)
				pr.resume()
			})
			return
		}
		pr.run(l)
		pr.resume()
	}
	o.Cancel = func(*Client) { pr.resume() }
	c.OpenPrompt(o)
	return nil
}

// promptRun is how a list a prompt starts once answered runs: a
// command-prompt's template, a confirm-before's command. Make it with
// Ctx.promptRun when the prompt opens.
type promptRun struct {
	x    *Ctx
	held *listRun    // the list the prompt suspends, if any: its rest runs after
	opts []ctxOption // the pin (withPromptPane), if any
	// resume runs the rest of the list the prompt suspended: call it
	// once the prompt is done, whatever the answer.
	resume func()
}

// promptRun makes the rest of x's list wait for the prompt about to
// open on target, the prompt's pane, unless background (confirm-before
// -b: the rest runs at once), and returns how to run what the prompt
// starts. Its list acts on target (withPromptPane), unless the prompt
// opened while a list ahead of its own waits (waitView) and nothing
// named a pane for it (a mouse event, an outer prompt's pin): the list
// then resolves its targets when its turn comes, as a binding's list
// does, against the view the lists ahead made.
func (x *Ctx) promptRun(target string, background bool) *promptRun {
	c := x.c
	r := &promptRun{x: x, held: x.run, opts: []ctxOption{withPromptPane(target)}}
	if len(c.lists) > 0 && c.lists[0] != x.run && x.pane == "" && x.Mouse == nil {
		r.opts = nil
	}
	if background {
		r.held, r.resume = nil, func() {}
	} else {
		r.resume = x.Suspend()
	}
	return r
}

// run runs l as the prompt's list: from a prompt (Source.template),
// pinned as promptRun decided, and before the rest of the list the
// prompt suspended (runListFollowed), its errors shown.
func (r *promptRun) run(l command.List) {
	c := r.x.c
	px := c.newCtx(r.x.Src.template(), r.opts...)
	px.fromMouse = r.x.Mouse != nil || r.x.fromMouse
	followed := r.held != nil && mayChangeView(r.held.rest)
	if err := c.runListFollowed(px, l, followed); err != nil {
		px.onErr(err)
	}
}
