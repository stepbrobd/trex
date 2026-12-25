package render

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"

	"go.mitchellh.com/libghostty"
)

// A row read from its packed cells is the row the getters give, links
// included, on every kind of screen and on random ones.
func TestPlainCellEquivalence(t *testing.T) {
	const w, h = 40, 12
	if !packedCell().plain {
		t.Fatalf("libghostty's cell layout not understood: %+v", packedCell())
	}
	seqs := []string{equivScreen()}
	for _, s := range drawScreens {
		seqs = append(seqs, s.text(w, h), s.text(w-1, h))
	}
	rng := rand.New(rand.NewPCG(11, 12))
	words := []string{"a", "bc ", "é", "│", "●", "日本", "e\u0301", "👩\u200d👧", "\t", "\r\n", " ", "~"}
	codes := []string{"\x1b[0m", "\x1b[1m", "\x1b[31m", "\x1b[38;2;1;2;3m", "\x1b[48;5;200m", "\x1b[4:3m", "\x1b[7m",
		"\x1b[K", "\x1b[X", "\x1b[2P", "\x1b[3@", "\x1b[H", "\x1b[?2027h", "\x1b]8;;http://x/1\x1b\\", "\x1b]8;id=k;http://x/2\x1b\\", "\x1b]8;;\x1b\\"}
	for range 400 {
		var b strings.Builder
		for range 60 {
			if rng.IntN(3) == 0 {
				b.WriteString(codes[rng.IntN(len(codes))])
			} else {
				b.WriteString(words[rng.IntN(len(words))])
			}
			if rng.IntN(12) == 0 {
				fmt.Fprintf(&b, "\x1b[%d;%dH", 1+rng.IntN(h), 1+rng.IntN(w))
			}
		}
		seqs = append(seqs, b.String())
	}
	links := 0
	for _, seq := range seqs {
		for _, width := range []int{w, w - 1} { // cut, too
			fast, slow := newDrawer(t), newDrawer(t)
			slow.layout.plain = false
			a := drawPane(t, fast, paneTerm(t, w, h, seq), width, h, "p")
			b := drawPane(t, slow, paneTerm(t, w, h, seq), width, h, "p")
			for i := range a.Cells {
				x, y := a.Cells[i], b.Cells[i]
				if (x.Link == nil) != (y.Link == nil) || x.Link != nil && x.Link.uri != y.Link.uri {
					t.Fatalf("%q: cell %d,%d links to %v, by the getters %v", seq, i%width, i/width, x.Link, y.Link)
				}
				if x.Link != nil {
					links++
				}
				x.Link, y.Link = nil, nil
				if x != y {
					t.Fatalf("%q: cell %d,%d is %+v, by the getters %+v", seq, i%width, i/width, x, y)
				}
			}
		}
	}
	if links < 1000 {
		t.Errorf("only %d cells with links", links)
	}
}

// Without the layout of a plain cell every cell is read by the getters;
// the one of an empty cell is known by itself.
func TestPlainCellLayoutRefused(t *testing.T) {
	doc := libghostty.TypeJSON()
	for name, bad := range map[string]string{
		"no style":       strings.Replace(doc, `"style_id":{`, `"style":{`, 1),
		"style over tag": strings.Replace(doc, `"style_id":{"lsb":26,`, `"style_id":{"lsb":0,`, 1),
		"style past 64":  strings.Replace(doc, `"style_id":{"lsb":26,`, `"style_id":{"lsb":60,`, 1),
		"wide of 3 bits": strings.Replace(doc, `"wide":{"lsb":42,"width":2`, `"wide":{"lsb":42,"width":3`, 1),
		"no link":        strings.Replace(doc, `"hyperlink":{`, `"link":{`, 1),
		"short text":     strings.Replace(doc, `"CODEPOINT":{"kind":"packed","width":24,"bits":{"codepoint":{"lsb":0,"width":21`, `"CODEPOINT":{"kind":"packed","width":24,"bits":{"codepoint":{"lsb":0,"width":16`, 1),
		"renumbered":     strings.Replace(doc, `"SPACER_TAIL":2`, `"SPACER_TAIL":4`, 1),
	} {
		if bad == doc {
			t.Errorf("%s: the description isn't changed", name)
			continue
		}
		if l := parseCellLayout(bad); l.plain || !l.ok {
			t.Errorf("%s: %+v", name, l)
		}
	}
}
