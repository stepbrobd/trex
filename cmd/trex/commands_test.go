package main

import (
	"slices"
	"strings"
	"testing"

	"ysun.co/trex/internal/rex"
)

// sessionServer is a server with sessions work and website, that takes the
// calls that change them.
func sessionServer(t *testing.T) *fakeRex {
	f := newFakeRex(t)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.takes = true
	f.sessions = []rex.SessionInfo{{Label: "work", SessionID: "session:1"}, {Label: "website", SessionID: "session:2"}}
	return f
}

// The session commands, under tmux's names, aliases, prefixes and flags,
// with -S before or after them: what they send, say and exit with.
func TestSessionCommands(t *testing.T) {
	const window = `"initial_windows":[{"layout":{"block":{"flavor":"com.superlogical.terminal.shell"}}`
	for _, tc := range []struct {
		args, stderr string
		sent         []string
	}{
		{"has-session -t work", "", nil},
		{"has -t web", "", nil},
		{"has -t w", `trex: "w" matches 2 sessions`, nil},
		{"has -t nope", `trex: no session matches "nope"`, nil},
		{"new-session -d", "", []string{`session.create {` + window + `}]}`}},
		{"new -d -s api -n editor", "", []string{`session.create {` + window + `,"window_label":"editor"}],"label":"api"}`}},
		{"new -d -c /srv", "", []string{`session.create {"initial_windows":[{"layout":{"block":{"flavor":"com.superlogical.terminal.shell","options":{"cwd":"/srv"}}}}]}`}},
		{"new -ds work", "trex: duplicate session: work", nil},
		{"new -Ads work", "", nil},
		{"new -Ad -s wor", "", []string{`session.create {` + window + `}],"label":"wor"}`}},
		{"new -d htop -d", "", []string{`session.create {"initial_windows":[{"layout":{"block":{"flavor":"com.superlogical.terminal.shell","options":{"command":["htop","-d"]}}}}]}`}},
		{"rename-session -t website site", "", []string{`session.attach {"session_id":"session:2"}`, `session.set_label {"label":"site","session_id":"session:2"}`}},
		{"rename site", `trex: required flag(s) "target" not set`, nil},
		{"kill-session -t work", "", []string{`session.attach {"session_id":"session:1"}`, `session.destroy {"session_id":"session:1"}`}},
		{"kill -a -t work", "", []string{`session.attach {"session_id":"session:2"}`, `session.destroy {"session_id":"session:2"}`}},
		{"kill-session", `trex: required flag(s) "target" not set`, nil},
		{"kill -t w", `trex: "w" matches 2 sessions`, nil},
		{"attach -t work web", "trex: attach-session: two sessions given", nil},
		{"split-window", "trex: unknown command: split-window", nil},
		{"attach -x", "trex: unknown shorthand flag: 'x' in -x", nil},
	} {
		for _, after := range []bool{false, true} {
			f := sessionServer(t)
			args := "-S " + f.socket + " " + tc.args
			if after {
				if strings.Contains(tc.args, "htop") {
					continue // the rest is the command's
				}
				args = tc.args + " -S " + f.socket
			}
			// This machine's server is another one, which nothing may reach.
			local := sessionServer(t)
			stdout, stderr, code := runLocal(t, local.socket, "-", args)
			want := 0
			if tc.stderr != "" {
				want = 1
			}
			if stdout != "" || strings.TrimSpace(stderr) != tc.stderr || code != want {
				t.Errorf("%s: stdout %q, stderr %q, exit %d", args, stdout, stderr, code)
			}
			f.mu.Lock()
			if !slices.Equal(f.sent, tc.sent) {
				t.Errorf("%s: sent\n%q, want\n%q", args, f.sent, tc.sent)
			}
			f.mu.Unlock()
			if got := local.calls(); len(got) != 0 {
				t.Errorf("%s: this machine's server got %v", args, got)
			}
		}
	}
}

func TestSessionTargets(t *testing.T) {
	for _, args := range []string{"kill -t work", "rename -t work dev", "new -Ads work", "kill -a --target=", "rename --target= dev"} {
		f := sessionServer(t)
		f.mu.Lock()
		f.sessions[1].Label = "work"
		f.mu.Unlock()
		want := "trex: \"work\" matches 2 sessions\n"
		if strings.Contains(args, "=") {
			want = "trex: empty session target\n"
		}
		_, stderr, code := runMain(t, f.socket, "-", args)
		f.mu.Lock()
		if code != 1 || stderr != want || len(f.sent) != 0 {
			t.Errorf("%s: exit %d, stderr %q, sent %q", args, code, stderr, f.sent)
		}
		f.mu.Unlock()
	}

	f := sessionServer(t)
	f.mu.Lock()
	f.sessions[0].Label = "session:2"
	f.mu.Unlock()
	_, stderr, code := runMain(t, f.socket, "-", "kill -t session:2")
	f.mu.Lock()
	defer f.mu.Unlock()
	if code != 0 || stderr != "" || len(f.sent) != 2 || !strings.Contains(f.sent[1], "session:2") {
		t.Errorf("full ID: exit %d, stderr %q, sent %q", code, stderr, f.sent)
	}
}

// trex alone makes a session if there are none, where attach says so.
func TestNoSessions(t *testing.T) {
	f := newFakeRex(t)
	runMain(t, f.socket, "-", "")
	if got := f.calls(); !slices.Equal(got, []string{"session.list", "session.create"}) {
		t.Errorf("trex: calls %v", got)
	}
	f = newFakeRex(t)
	if _, stderr, code := runMain(t, f.socket, "-", "attach"); code != 1 || stderr != "trex: no sessions\n" {
		t.Errorf("attach: %q, exit %d", stderr, code)
	}
}

// $REX_SERVER names the server in any form -S takes.
func TestRexServer(t *testing.T) {
	for v, want := range map[string]string{"devbox:7297": "devbox:7297", "ssh://devbox": "ssh://devbox", "/tmp/s.sock": "/tmp/s.sock", "unix:///tmp/s.sock": "/tmp/s.sock"} {
		t.Setenv("REX_SERVER", v)
		if got := defaultServer(); got != want {
			t.Errorf("%s: %q, want %q", v, got, want)
		}
	}
}

// What cobra answers a shell, or carapace's bridge.
func TestCompletion(t *testing.T) {
	local, _ := hostsSetup(t)
	for args, want := range map[string]string{
		"__complete attach -t w":   "work\ts1 a@devbox\ts2 :4",
		"__complete attach ":       "work\ts1 a@devbox\ts2 :4",
		"__complete kill -t w":     "work\ts1 a@devbox\ts2 :4",
		"__complete attach work@d": "work@dead work@devbox work@mirror work@self :4",
		"__complete -S d":          "dead devbox mirror self :0",
		"__complete new -n x":      ":4",
	} {
		if strings.HasSuffix(args, " ") {
			args += "''"
		}
		stdout, _, code := runLocal(t, local.socket, "-", args)
		if got := strings.Join(strings.Split(strings.TrimSpace(stdout), "\n"), " "); got != want || code != 0 {
			t.Errorf("%s: %q, exit %d, want %q", args, got, code, want)
		}
	}
}
