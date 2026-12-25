package options

// trexOptions are the options trex supports: what it does with them is
// in internal/client (options.go there). dflt, if set, is trex's default
// where it differs from tmux's; refuse says why trex can't take a value.
var trexOptions = map[string]struct {
	dflt   string
	refuse func(string) string
}{
	"prefix":              {},
	"prefix2":             {},
	"repeat-time":         {},
	"initial-repeat-time": {},
	"display-time":        {},
	"word-separators":     {},
	"automatic-rename":    {},
	"set-clipboard":       {},
	"mode-keys": {dflt: "vi", refuse: func(v string) string {
		if v != "vi" {
			return "vi keys only"
		}
		return ""
	}},
	"renumber-windows": {dflt: "on", refuse: func(v string) string {
		if v != "on" {
			return "always on"
		}
		return ""
	}},
	"set-titles": {},
	"mouse":      {},
	// Windows are numbered densely by position from base-index, panes
	// from pane-base-index (internal/client/index.go).
	"base-index":      {},
	"pane-base-index": {},
	// Which bells ring the outer terminal (internal/client's bellRings).
	"bell-action": {},
	// The status line (internal/client/statusopts.go): on or off (2 to 5
	// count as on), top or bottom, and the row's colours.
	"status":          {},
	"status-position": {},
	"status-style":    {},
	"status-bg":       {},
	"status-fg":       {},
	// The status line's format (internal/client/bar.go).
	"status-format":                {},
	"status-justify":               {},
	"status-interval":              {},
	"status-left":                  {},
	"status-left-length":           {},
	"status-left-style":            {},
	"status-right":                 {},
	"status-right-length":          {},
	"status-right-style":           {},
	"window-status-format":         {},
	"window-status-current-format": {},
	"window-status-separator":      {},
	"window-status-style":          {},
	"window-status-current-style":  {},
	"window-status-last-style":     {},
	"window-status-bell-style":     {},
	"window-status-activity-style": {},
	// The theme's colours (internal/client/style.go).
	"theme":                  {},
	"dark-theme-black":       {},
	"dark-theme-white":       {},
	"dark-theme-light-grey":  {},
	"dark-theme-dark-grey":   {},
	"dark-theme-green":       {},
	"dark-theme-yellow":      {},
	"dark-theme-red":         {},
	"dark-theme-blue":        {},
	"dark-theme-cyan":        {},
	"dark-theme-magenta":     {},
	"light-theme-black":      {},
	"light-theme-white":      {},
	"light-theme-light-grey": {},
	"light-theme-dark-grey":  {},
	"light-theme-green":      {},
	"light-theme-yellow":     {},
	"light-theme-red":        {},
	"light-theme-blue":       {},
	"light-theme-cyan":       {},
	"light-theme-magenta":    {},
	// Messages and prompts, and copy mode.
	"message-style":                 {},
	"mode-style":                    {},
	"copy-mode-position-style":      {},
	"copy-mode-selection-style":     {},
	"copy-mode-match-style":         {},
	"copy-mode-current-match-style": {},
	// The borders' styles (internal/client/draw.go, frameBorders).
	"pane-border-style":        {},
	"pane-active-border-style": {},
	// Which border cells are the active pane's (internal/layout's
	// ActiveBorder): colour and both split the line between two panes
	// in halves.
	// TODO: arrows and both don't draw tmux's arrow markers.
	"pane-border-indicators": {},
	// Floating panes' status lines and their controls
	// (internal/client/floatctl.go).
	// TODO: top and bottom don't give tiled panes theirs.
	"pane-border-status": {},
	// Typing goes to all of a window's panes (internal/client/input.go).
	"synchronize-panes": {},
	// Whose size panes take (internal/client's claimMode): latest, or
	// manual, where trex takes no panes; not largest or smallest.
	// TODO: a value tmux doesn't have gets the same refusal, where tmux
	// says "unknown value: bogus" (the generated table types window-size
	// as a string, not a choice). Repro: set -g window-size bogus.
	// TODO: set -a appends after the refusal check, so it stores a value
	// that is neither, which claimMode reads as latest. Repro:
	// set -ga window-size manual, then show -g window-size (latestmanual).
	"window-size": {refuse: func(v string) string {
		if v != "latest" && v != "manual" {
			return v + " is not supported in Trex"
		}
		return ""
	}},
	// display-panes (internal/client/displaypanes.go).
	"display-panes-time":          {},
	"display-panes-colour":        {},
	"display-panes-active-colour": {},
	"display-panes-border-style":  {},
}
