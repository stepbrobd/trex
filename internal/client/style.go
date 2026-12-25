package client

import (
	"strconv"
	"strings"

	"github.com/RESPRiT/trex/internal/options"
	"github.com/RESPRiT/trex/internal/render"
)

// cellStyle is a tmux style: a colour it doesn't name is the default, or,
// put over cells that have their own (over), theirs.
type cellStyle struct {
	render.Style
	fill   *render.Color // fill=, the background of the rest of a message's row
	noattr bool          // the cells lose their attributes
}

func (s cellStyle) over(st render.Style) render.Style {
	if s.Fg.Kind != render.ColorDefault {
		st.Fg = s.Fg
	}
	if s.Bg.Kind != render.ColorDefault {
		st.Bg = s.Bg
	}
	if s.noattr {
		st.Attrs = 0
	}
	st.Attrs |= s.Attrs
	return st
}

// style is a style option as drawn now, its formats expanded for the
// focused pane; the terminal's colours if it makes no style. Only a value
// with a #{ has formats, as in tmux (bg=#D70000 stays a colour).
//
// TODO: tmux expands pane-border-style for each pane.
func (c *Client) style(name string) cellStyle {
	v := c.opt.String(name)
	if strings.Contains(v, "#{") {
		v = c.newFormat(c.focusedBlock()).expand(v)
	}
	s, _ := parseStyle(v)
	return s
}

// focusedBlock is the focused pane of trex's window, "" for none.
func (c *Client) focusedBlock() string {
	if c.sessionState == nil {
		return ""
	}
	if w := c.activeWindow(); w != nil {
		return w.FocusedBlockID
	}
	return ""
}

// parseStyle reads a tmux style: fg=, bg= and attributes, separated by
// commas or spaces, with "default" for the terminal's colours; ok is false,
// and the style the default one, for one with a word tmux doesn't have or a
// colour trex can't draw.
func parseStyle(v string) (s cellStyle, ok bool) {
	for tok := range strings.FieldsFuncSeq(v, func(r rune) bool { return r == ',' || r == ' ' }) {
		tok = strings.ToLower(tok)
		if fill, isFill := strings.CutPrefix(tok, "fill="); isFill {
			col, ok := parseColour(fill)
			if !ok {
				return cellStyle{}, false
			}
			s.fill = &col
			continue
		}
		s.noattr = s.noattr || tok == "noattr"
		if !styleWord(&s.Style, tok) {
			return cellStyle{}, false
		}
	}
	return s, true
}

// styleWord changes st by one word of a style, or reports false for one it
// doesn't know. Every kind of underline is a plain one; an underline's
// colour, a line drawing character and what lays out a scrollbar change
// nothing.
func styleWord(st *render.Style, word string) bool {
	k, v, isKV := strings.Cut(word, "=")
	if k == "fg" || k == "bg" {
		col, ok := parseColour(v)
		if ok && k == "fg" {
			st.Fg = col
		} else if ok {
			st.Bg = col
		}
		return ok
	}
	if isKV {
		return k == "us" || k == "width" || k == "pad"
	}
	name, off := strings.CutPrefix(word, "no")
	switch {
	case word == "default":
		st.Fg, st.Bg = render.Color{}, render.Color{}
	case word == "none", word == "noattr":
		st.Attrs = 0
	case strings.HasSuffix(name, "-underscore"):
		name = "underscore"
		fallthrough
	case styleAttrs[name] != 0:
		if off {
			st.Attrs &^= styleAttrs[name]
		} else {
			st.Attrs |= styleAttrs[name]
		}
	default:
		return name == "acs" || name == "ignore"
	}
	return true
}

// styleAttrs are the attributes a style may name, as tmux spells them.
var styleAttrs = map[string]render.Attr{
	"bright": render.AttrBold, "bold": render.AttrBold, "dim": render.AttrFaint,
	"italics": render.AttrItalic, "underscore": render.AttrUnderline, "blink": render.AttrBlink,
	"reverse": render.AttrInverse, "hidden": render.AttrInvisible, "strikethrough": render.AttrStrike,
	"overline": render.AttrOverline,
}

// paletteColours are tmux's colour names, by palette entry: the eight, and
// its theme's, which are the terminal's without a theme (measured).
var paletteColours = map[string]uint32{
	"black": 0, "red": 1, "green": 2, "yellow": 3, "blue": 4, "magenta": 5, "cyan": 6, "white": 7,
	"brightblack": 8, "brightred": 9, "brightgreen": 10, "brightyellow": 11,
	"brightblue": 12, "brightmagenta": 13, "brightcyan": 14, "brightwhite": 15,
	"themeblack": 0, "themered": 1, "themegreen": 2, "themeyellow": 3, "themeblue": 4,
	"thememagenta": 5, "themecyan": 6, "themewhite": 7, "themelightgrey": 7, "themedarkgrey": 0,
}

// parseColour reads a colour as tmux's styles name them: default (and
// terminal), paletteColours, colour0 to colour255, or #rrggbb. Other names
// (X11's) trex can't draw: ok is false.
func parseColour(s string) (col render.Color, ok bool) {
	s = strings.ToLower(s)
	if n, ok := paletteColours[s]; ok {
		return render.Color{Kind: render.ColorPalette, V: n}, true
	}
	if hex, ok := strings.CutPrefix(s, "#"); ok {
		v, err := strconv.ParseUint(hex, 16, 24)
		return render.Color{Kind: render.ColorRGB, V: uint32(v)}, err == nil && len(hex) == 6
	}
	if n, ok := strings.CutPrefix(strings.Replace(s, "color", "colour", 1), "colour"); ok {
		v, err := strconv.ParseUint(n, 10, 8)
		return render.Color{Kind: render.ColorPalette, V: uint32(v)}, err == nil
	}
	return render.Color{}, s == "default" || s == "terminal"
}

// undrawable is the colour in an option's value that tmux may know and trex
// doesn't (parseColour), "" for none.
func undrawable(t options.Type, value string) string {
	switch t {
	case options.Colour:
		value = "fg=" + value
	case options.Style:
	default:
		return ""
	}
	for w := range strings.FieldsFuncSeq(value, func(r rune) bool { return r == ',' || r == ' ' }) {
		k, v, _ := strings.Cut(w, "=")
		if _, ok := parseColour(v); !ok && (k == "fg" || k == "bg" || k == "fill") && options.IsColour(v) {
			return v
		}
	}
	return ""
}
