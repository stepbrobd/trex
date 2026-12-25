package client

import (
	"slices"
	"strings"

	uv "github.com/charmbracelet/ultraviolet"

	"ysun.co/trex/internal/render"
)

// cellStyle is a tmux style: a colour it doesn't name is the default, or,
// put over cells that have their own (over), theirs.
type cellStyle struct {
	render.Style
	fill   *render.Color // fill=, the background of the rest of a message's row
	noattr bool          // the cells lose their attributes
	align  string        // align=, for a message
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

// style is a style option as drawn now, the terminal's colours if it makes
// no style.
//
// TODO: tmux expands pane-border-style for each pane.
func (c *Client) style(name string) cellStyle {
	s, _ := parseStyle(c.expanded(name))
	return s
}

// colour is a colour option as drawn now, the terminal's if it makes none.
func (c *Client) colour(name string) render.Color {
	col, _ := render.ParseColor(c.expanded(name))
	return col
}

// expanded is an option's value with its formats expanded for the focused
// pane. Only a value with a #{ has formats, as in tmux (bg=#D70000 stays a
// colour).
func (c *Client) expanded(name string) string {
	v := c.winOpt().String(name)
	if strings.Contains(v, "#{") {
		v = c.newFormat(c.focused()).expand(v)
	}
	return v
}

// setTheme sets the colours the theme's names are drawn in: the terminal's
// own with the theme option at terminal, else what the dark-theme-* options
// say, or light-theme-* on a light one.
func (c *Client) setTheme() {
	mode := c.opt.String("theme")
	prefix := "dark-theme-"
	if mode == "light" || mode == "detect" && c.light {
		prefix = "light-theme-"
	}
	c.theme = render.Theme{}
	for i, col := range render.ThemeColors {
		if mode == "terminal" {
			c.theme[i] = render.Color{Kind: render.ColorPalette, V: col.Palette}
		} else if v := c.colour(prefix + col.Name); v.Kind != render.ColorTheme {
			c.theme[i] = v
		}
	}
	c.dirty = true
}

// themeEvent takes the outer terminal's answers about its colours
// (render.Renderer.Enter asks). A light background is one tmux calls light.
func (c *Client) themeEvent(ev uv.Event) bool {
	light := false
	switch e := ev.(type) {
	case uv.LightColorSchemeEvent:
		light = true
	case uv.DarkColorSchemeEvent:
	case uv.BackgroundColorEvent:
		r, g, b, _ := e.RGBA()
		light = r>>8+g>>8+b>>8 > 382
	default:
		return false
	}
	if light != c.light {
		c.light = light
		c.setTheme()
	}
	return true
}

// parseStyle reads a tmux style: fg=, bg= and attributes, separated by
// commas or spaces, with "default" for the terminal's colours; ok is false,
// and the style the default one, for one with a word or a colour tmux
// doesn't have.
func parseStyle(v string) (s cellStyle, ok bool) {
	for tok := range strings.FieldsFuncSeq(v, func(r rune) bool { return r == ',' || r == ' ' }) {
		tok = strings.ToLower(tok)
		if fill, isFill := strings.CutPrefix(tok, "fill="); isFill {
			col, ok := render.ParseColor(fill)
			if !ok {
				return cellStyle{}, false
			}
			s.fill = &col
			continue
		}
		if v, ok := strings.CutPrefix(tok, "align="); ok {
			s.align = v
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
// colour, a line drawing character, a link, and what lays out a format's row
// or a scrollbar change nothing.
func styleWord(st *render.Style, word string) bool {
	k, v, isKV := strings.Cut(word, "=")
	if k == "fg" || k == "bg" {
		col, ok := render.ParseColor(v)
		if ok && k == "fg" {
			st.Fg = col
		} else if ok {
			st.Bg = col
		}
		return ok
	}
	if isKV {
		if k == "align" {
			return slices.Contains([]string{"left", "centre", "right", "absolute-centre"}, v)
		}
		return slices.Contains([]string{"us", "width", "pad", "list", "range", "dim", "link"}, k)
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
		return slices.Contains([]string{"acs", "ignore", "align", "list", "range", "link", "push-default", "pop-default", "set-default"}, name)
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
