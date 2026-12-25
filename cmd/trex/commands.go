package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/RESPRiT/trex/internal/client"
	"github.com/RESPRiT/trex/internal/hosts"
	"github.com/RESPRiT/trex/internal/options"
	"github.com/RESPRiT/trex/internal/rex"
)

// The command line is tmux's as far as it goes: its session commands under
// their names, aliases, unique prefixes and flags. Flags before the command
// are trex's own, and -S and the long ones may also follow it. What tmux
// does to windows and panes from a shell, rex does.

// app is the flags every command shares.
type app struct {
	server, prefix                    string
	files                             []string
	truecolor, mouse, title, tmuxConf bool
	given                             func(flag string) bool
}

func newRoot() *cobra.Command {
	a := &app{}
	root := &cobra.Command{
		Use:   "trex [flags] [command]",
		Short: "A tmux-like terminal client for Rex",
		Long: `A tmux-like terminal client for Rex.

With no command, trex attaches to the first session, or creates one if there
are none. A command may be cut to any prefix that only it has, as in tmux.
For windows, panes and scripts from a shell, use rex.`,
		Version:          version,
		SilenceUsage:     true,
		SilenceErrors:    true,
		TraverseChildren: true,
		Args: func(_ *cobra.Command, args []string) error {
			if len(args) > 0 {
				return fmt.Errorf("unknown command: %s", args[0])
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, _ []string) error { return a.attach(cmd.Context(), "", true) },
	}
	cobra.EnablePrefixMatching = true
	root.SetVersionTemplate("trex {{.Version}}\n")
	root.Flags().BoolP("version", "V", false, "print trex's version")
	root.Flags().StringArrayVarP(&a.files, "file", "f", nil, "read this config `file` instead of the default ones (repeatable)")
	f := root.PersistentFlags()
	f.StringVarP(&a.server, "server", "S", defaultServer(), "Rex `server`: a host's label (see rex hosts), a unix socket, ssh://[USER@]HOST[:PORT][/SOCKET], http[s]://HOST[:PORT], HOST:PORT or HOST")
	f.StringVar(&a.prefix, "prefix", "C-b", "prefix `key`, as set -g prefix (None for none)")
	f.BoolVar(&a.truecolor, "truecolor", detectTruecolor(), "use 24-bit color")
	f.BoolVar(&a.mouse, "mouse", true, "use the mouse, like tmux's mouse option")
	f.BoolVar(&a.title, "title", true, "set the terminal's title, like tmux's set-titles")
	f.BoolVar(&a.tmuxConf, "tmux-conf", true, "read tmux's config files before trex's")
	a.given = f.Changed
	root.AddCommand(a.attachCmd(), a.newCmd(), a.lsCmd(), a.hasCmd(), a.killCmd(), a.renameCmd())
	root.RegisterFlagCompletionFunc("server", completeHosts)
	root.RegisterFlagCompletionFunc("prefix", cobra.NoFileCompletions)
	return root
}

// defaultServer is $REX_SERVER, as rex reads it, or this machine's server.
func defaultServer() string {
	if s := os.Getenv("REX_SERVER"); s != "" && !strings.HasPrefix(s, "unix://") {
		return s
	}
	return rex.DefaultSocket()
}

// targetFlag adds tmux's -t, a session to complete.
func (a *app) targetFlag(cmd *cobra.Command, p *string) {
	cmd.Flags().StringVarP(p, "target", "t", "", "the `session`: a label, the start of one, an ID or its end, and @HOST for one on another host")
	cmd.RegisterFlagCompletionFunc("target", a.completeSessions)
}

func (a *app) attachCmd() *cobra.Command {
	var target string
	cmd := &cobra.Command{
		Use:     "attach-session [-t] [SESSION][@HOST]",
		Aliases: []string{"attach"},
		Short:   "Attach to a session, the first one by default",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) > 0 {
				if target != "" {
					return errors.New("attach-session: two sessions given")
				}
				target = args[0]
			}
			return a.attach(cmd.Context(), target, false)
		},
		ValidArgsFunction: a.completeSessions,
	}
	a.targetFlag(cmd, &target)
	return cmd
}

func (a *app) newCmd() *cobra.Command {
	var s newSession
	var detached, orAttach bool
	cmd := &cobra.Command{
		Use:     "new-session [-Ad] [-c start-directory] [-n window-name] [-s session-name]",
		Aliases: []string{"new"},
		Short:   "Create a session and attach to it",
		Args: func(_ *cobra.Command, args []string) error {
			if len(args) > 0 { // tmux's shell command
				return fmt.Errorf("new-session: trex runs no command given to it, use -s %s to name the session", args[0])
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, _ []string) error {
			return a.create(cmd.Context(), s, detached, orAttach)
		},
		ValidArgsFunction: cobra.NoFileCompletions,
	}
	f := cmd.Flags()
	f.StringVarP(&s.name, "session", "s", "", "`name` the session")
	f.StringVarP(&s.window, "window", "n", "", "`name` its first window")
	f.StringVarP(&s.dir, "start-directory", "c", "", "start in `directory` (default: this one, if the server is this machine's)")
	f.BoolVarP(&detached, "detached", "d", false, "don't attach to it")
	f.BoolVarP(&orAttach, "attach", "A", false, "attach to the session called -s if there is one")
	cmd.RegisterFlagCompletionFunc("session", a.completeSessions)
	cmd.RegisterFlagCompletionFunc("window", cobra.NoFileCompletions)
	cmd.MarkFlagDirname("start-directory")
	return cmd
}

func (a *app) lsCmd() *cobra.Command {
	var local bool
	cmd := &cobra.Command{
		Use:     "list-sessions [-l]",
		Aliases: []string{"ls"},
		Short:   "List sessions, and those of each host (see rex hosts)",
		Args:    cobra.NoArgs,
		RunE:    func(cmd *cobra.Command, _ []string) error { return a.list(cmd.Context(), local || a.given("server")) },
	}
	cmd.Flags().BoolVarP(&local, "local", "l", false, "one server's only, as with -S")
	return cmd
}

func (a *app) hasCmd() *cobra.Command {
	var target string
	cmd := &cobra.Command{
		Use:     "has-session [-t target-session]",
		Aliases: []string{"has"},
		Short:   "Exit with status 1 if there is no such session",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return a.on(cmd.Context(), target, func(context.Context, *rex.Conn, string) error { return nil })
		},
	}
	a.targetFlag(cmd, &target)
	return cmd
}

func (a *app) killCmd() *cobra.Command {
	var target string
	var others bool
	cmd := &cobra.Command{
		Use:   "kill-session [-a] -t target-session",
		Short: "Close a session and all that runs in it",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return a.on(cmd.Context(), target, func(ctx context.Context, conn *rex.Conn, id string) error { return kill(ctx, conn, id, others) })
		},
	}
	a.targetFlag(cmd, &target)
	cmd.MarkFlagRequired("target")
	cmd.Flags().BoolVarP(&others, "all", "a", false, "close all sessions but that one")
	return cmd
}

func (a *app) renameCmd() *cobra.Command {
	var target string
	cmd := &cobra.Command{
		Use:     "rename-session -t target-session new-name",
		Aliases: []string{"rename"},
		Short:   "Rename a session",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.on(cmd.Context(), target, func(ctx context.Context, conn *rex.Conn, id string) error {
				return change(ctx, conn, "session.set_label", map[string]any{"session_id": id, "label": args[0]})
			})
		},
		ValidArgsFunction: cobra.NoFileCompletions,
	}
	a.targetFlag(cmd, &target)
	cmd.MarkFlagRequired("target")
	return cmd
}

// find is the server that holds target and the session on it: -S's, or for
// SESSION@HOST that host's, unless -S was given or a session here has that
// label.
func (a *app) find(ctx context.Context, target string) (hosts.Server, string, error) {
	if session, host, ok := hosts.SplitTarget(target); ok && !a.given("server") && !localSession(target) {
		server, err := hosts.Resolve(ctx, host, listHosts)
		return server, session, err
	}
	server, err := hosts.Resolve(ctx, a.server, listHosts)
	return server, target, err
}

// enter connects for a command that takes over the terminal. What can
// refuse it without the server does so first (a bad prefix, a config file
// that isn't there), and then a pane of that server, so that nothing is
// created in vain.
func (a *app) enter(ctx context.Context, target string) (*rex.Conn, string, client.Options, error) {
	opts := client.Options{Truecolor: a.truecolor, Mouse: a.mouse, Titles: a.title, MouseGiven: a.given("mouse"), TitleGiven: a.given("title")}
	// The prefix given, even as its default, is applied as set -g prefix.
	if a.given("prefix") {
		if _, ok := options.KeyName(a.prefix); !ok {
			return nil, "", opts, fmt.Errorf("prefix: unknown key: %s", a.prefix)
		}
		opts.Prefix = a.prefix
	}
	server, session, err := a.find(ctx, target)
	if err != nil {
		return nil, "", opts, err
	}
	client.SetServerHost(server.Name) // before the config, whose %if may read it
	paths := defaultConfigFiles(os.Getenv("HOME"), os.Getenv("XDG_CONFIG_HOME"), a.tmuxConf, exists)
	if len(a.files) > 0 {
		paths = nil
		for _, f := range a.files {
			paths = append(paths, client.ConfigPath{Path: f, Required: true})
		}
	}
	if opts.Config, err = client.LoadConfig(paths); err != nil {
		return nil, "", opts, fmt.Errorf("config: %w", err)
	}
	conn, err := connect(server)
	if err != nil {
		return nil, "", opts, err
	}
	if block := os.Getenv("REX_BLOCK"); block != "" {
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		if err := nested(ctx, conn, block); err != nil {
			return nil, "", opts, err
		}
	}
	return conn, session, opts, nil
}

// attach attaches to target, or to the first session, one made for it if
// there are none and orCreate says so.
func (a *app) attach(ctx context.Context, target string, orCreate bool) error {
	conn, session, opts, err := a.enter(ctx, target)
	if err != nil {
		return err
	}
	id, err := resolve(conn, session)
	if errors.Is(err, errNoSessions) && orCreate {
		id, err = a.newSession(ctx, conn, newSession{})
	}
	if err != nil {
		return err
	}
	attach(conn, id, opts)
	return nil
}

// create is new-session. As in tmux, two sessions can't have one name,
// though Rex would let them.
func (a *app) create(ctx context.Context, s newSession, detached, orAttach bool) error {
	var conn *rex.Conn
	var opts client.Options
	var err error
	if detached {
		var server hosts.Server
		if server, _, err = a.find(ctx, ""); err == nil {
			conn, err = connect(server)
		}
	} else {
		conn, _, opts, err = a.enter(ctx, "")
	}
	if err != nil {
		return err
	}
	id := ""
	if s.name != "" {
		sessions, err := hosts.Sessions(ctx, conn)
		if err != nil {
			return err
		}
		if i := slices.IndexFunc(sessions, func(x rex.SessionInfo) bool { return x.Label == s.name }); i >= 0 {
			if !orAttach {
				return fmt.Errorf("duplicate session: %s", s.name)
			}
			id = sessions[i].SessionID
		}
	}
	if id == "" {
		if id, err = a.newSession(ctx, conn, s); err != nil {
			return err
		}
	}
	if detached {
		conn.Close()
		return nil
	}
	attach(conn, id, opts)
	return nil
}

// newSession is a session to create: its name, its window's and the
// directory it starts in, each empty for the default.
type newSession struct{ name, window, dir string }

// newSession creates a session with one shell in it, as in tmux in the
// directory trex runs in, if that is a directory of the server's.
func (a *app) newSession(ctx context.Context, conn *rex.Conn, s newSession) (string, error) {
	if s.dir == "" && conn.Addr == rex.DefaultSocket() {
		s.dir, _ = os.Getwd()
	}
	block := map[string]any{"flavor": "com.superlogical.terminal.shell"}
	if s.dir != "" {
		block["options"] = map[string]any{"cwd": s.dir}
	}
	first := map[string]any{"layout": map[string]any{"block": block}}
	if s.window != "" {
		first["window_label"] = s.window
	}
	payload := map[string]any{"initial_windows": []any{first}}
	if s.name != "" {
		payload["label"] = s.name
	}
	var res struct {
		SessionID string `json:"session_id"`
	}
	err := conn.Call(ctx, "session.create", payload, &res)
	return res.SessionID, err
}

// on runs do with the session target names.
func (a *app) on(ctx context.Context, target string, do func(context.Context, *rex.Conn, string) error) error {
	server, session, err := a.find(ctx, target)
	if err != nil {
		return err
	}
	conn, err := connect(server)
	if err != nil {
		return err
	}
	defer conn.Close()
	id, err := resolve(conn, session)
	if err != nil {
		return err
	}
	return do(ctx, conn, id)
}

// change calls method, which changes the session p names. Rex only takes
// that from a client attached to it.
func change(ctx context.Context, conn *rex.Conn, method string, p map[string]any) error {
	if err := conn.Call(ctx, "session.attach", map[string]any{"session_id": p["session_id"]}, nil); err != nil {
		return err
	}
	return conn.Call(ctx, method, p, nil)
}

// kill destroys the session id, or all the others.
func kill(ctx context.Context, conn *rex.Conn, id string, others bool) error {
	ids := []string{id}
	if others {
		sessions, err := hosts.Sessions(ctx, conn)
		if err != nil {
			return err
		}
		ids = nil
		for _, s := range sessions {
			if s.SessionID != id {
				ids = append(ids, s.SessionID)
			}
		}
	}
	for _, id := range ids {
		if err := change(ctx, conn, "session.destroy", map[string]any{"session_id": id}); err != nil {
			return err
		}
	}
	return nil
}

// completeTimeout is how long completion waits for a server.
const completeTimeout = time.Second

// completeSessions completes a session's label, and the host after its @.
func (a *app) completeSessions(cmd *cobra.Command, args []string, word string) ([]cobra.Completion, cobra.ShellCompDirective) {
	if len(args) > 0 {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	ctx, cancel := context.WithTimeout(context.Background(), completeTimeout)
	defer cancel()
	var out []cobra.Completion
	if session, _, ok := hosts.SplitTarget(word); ok && !a.given("server") {
		all, _ := listHosts(ctx)
		for _, h := range all {
			out = append(out, hosts.JoinTarget(session, safeText(h.Label)))
		}
		return out, cobra.ShellCompDirectiveNoFileComp
	}
	server, err := hosts.Resolve(ctx, a.server, listHosts)
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	conn, closeTunnel, err := server.Connect(ctx, version, hosts.QuietTunnel)
	defer closeTunnel()
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	defer conn.Abandon()
	sessions, _ := hosts.Sessions(ctx, conn)
	for _, s := range sessions {
		out = append(out, cobra.CompletionWithDesc(safeText(s.Label), safeText(s.SessionID)))
	}
	return out, cobra.ShellCompDirectiveNoFileComp
}

// completeHosts completes -S: the hosts' labels, else a socket's path.
func completeHosts(*cobra.Command, []string, string) ([]cobra.Completion, cobra.ShellCompDirective) {
	ctx, cancel := context.WithTimeout(context.Background(), completeTimeout)
	defer cancel()
	all, _ := listHosts(ctx)
	var out []cobra.Completion
	for _, h := range all {
		out = append(out, safeText(h.Label))
	}
	return out, cobra.ShellCompDirectiveDefault
}
