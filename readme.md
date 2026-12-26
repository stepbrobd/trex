# Trex

[![atelier](https://github.com/stepbrobd/trex/actions/workflows/ci.yaml/badge.svg)](https://github.com/stepbrobd/atelier)

Binary Cache:

- Cache: <https://cache.ysun.co>
- Key: `cache.ysun.co-1:WxPYwT5g3kt9XhUhHPpNLZKI9HIOsVVAuqSHpok8Qt4=`

A terminal client for [Rex](https://www.superlogical.com/rex) with the look, the
keys and the configuration file of tmux. This is a hard fork of
[resprit/trex](https://github.com/resprit/trex) that follows tmux 3.8 where the
two differ.

A Rex server owns the sessions, windows, layouts and terminals. Trex attaches to
one session over the server's WebSocket API, keeps a copy of each visible pane
in a local [libghostty](https://github.com/ghostty-org/ghostty) terminal, and
draws the panes, borders and status line of the current window. Key tables, copy
mode, options and the status line live in Trex, and its commands become calls to
the server.

## Usage

```sh
trex                     # Attach to the first session or create one
trex new -s work         # Create a session and attach
trex new -A -s work      # Attach if it exists
trex attach -t work      # By label, a prefix of one, or ID
trex attach work@studio  # On a host from `rex hosts`
trex ls                  # Sessions here and on each host
```

The session commands take tmux's names, aliases, unique prefixes and flags:
`attach-session`, `new-session`, `list-sessions`, `has-session`, `kill-session`
and `rename-session`. Script windows and panes with `rex`. Each shell pane is a
Rex block. Scripts and
[agents](https://www.superlogical.com/rex/docs/automate/agent-skill) can use
`$REX_BLOCK` to target their own pane.

Trex also displays Rex blocks with a terminal UI. For example, run
`rex block new com.superlogical.fs.browser` in a pane to open the file browser.

Trex connects to `$REX_SERVER` or the default socket. `-S` takes another server
as a socket path, a label from `rex hosts`, an `http://` or `https://` URL, or
`ssh://[user@]host[:port][/socket]`, which forwards the remote socket and needs
no Trex on the other machine. After a lost connection Trex reconnects and keeps
its windows on screen.

`trex completion <shell>` prints a completion script. `TREX_LOG=<path>` writes a
log.

## Configuration

Trex reads tmux's configuration files, `~/.tmux.conf`,
`$XDG_CONFIG_HOME/tmux/tmux.conf` and `~/.config/tmux/tmux.conf`, or those named
with `-f`. It parses tmux's syntax, including `%if`, `source-file`,
`if-shell -F` and command blocks. Options and commands without a counterpart in
Trex are skipped, and `prefix ~` lists them with their lines.

The status line is tmux's `status-format[0]`, expanded with tmux's formats,
conditions and styles, and themes made of options draw as they do in tmux. Trex
itself runs no shell commands, which leaves out `run-shell`, `#(...)`, hooks and
plugins. A theme plugin that sets its options through a script needs the files
behind that script sourced directly:

```tmux
source-file ~/.config/tmux/plugins/nord/src/nord.conf
source-file ~/.config/tmux/plugins/nord/src/nord-status-content.conf
```

### Program status

To show
[Rex program status](https://www.superlogical.com/rex/docs/build/program-status)
on inactive windows, add this to your tmux configuration.

```tmux
setw -g window-status-format '#I:#W#F#{?window_program_status, [#{window_program_status}],}'
```

`#{window_program_status}` covers all panes in the window.
`#{pane_program_status}` covers one pane. The states, in descending priority,
are `blocked`, `error`, `working`, `done`, `idle`. Ties in a pane go to the
first record by ID, root first. For that record, `#{pane_program_kind}` gives
the reason for blocking (`permission`, `question` or `auth`) and
`#{pane_program_progress}` gives a percentage from 0 to 100.

Missing values are empty. Trex requests status on first use and redraws when Rex
replies. A one-time expansion in `display-message` or `if-shell -F` can see an
empty value before the reply.

## Differences from tmux

- Window options, `synchronize-panes` and the position in the cycle of preset
  layouts belong to the client and end when it detaches.
- There is one paste buffer. A copy goes there and to the clipboard of the outer
  terminal.
- `choose-tree` lists sessions and windows without a preview.
- Copy mode has the vi keys.
- Floating panes come from Rex, with tmux 3.8's commands for them.

`prefix ?` lists the keys.

## Build

`nix build` builds Trex. With Go alone,
`go install ysun.co/trex/cmd/trex@latest` needs `libghostty-vt` 1.1.0 and
`pkg-config` to find it.

## License

The contents inside this repository, excluding all submodules, are licensed
under the [MIT License](license.txt). Third-party file(s) and/or code(s) are
subject to their original term(s) and/or license(s), listed in the
[notice](notice.txt).
