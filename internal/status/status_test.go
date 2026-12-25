package status

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/RESPRiT/trex/internal/render"
)

func rowText(f *render.Frame) string {
	var b strings.Builder
	for x := range f.W {
		b.WriteString(f.At(x, 0).Text)
	}
	return b.String()
}

// Outside the frame nothing is drawn, and nothing panics.
func TestDrawOutside(t *testing.T) {
	f := render.NewFrame(4, 1)
	for _, y := range []int{-1, 1} {
		if rs := Draw(f, y, Model{Message: "hi"}); rs != nil {
			t.Errorf("row %d: %v", y, rs)
		}
	}
	Draw(render.NewFrame(0, 1), 0, Model{Message: "hi"})
}

// The alert shows in its longest form that fits, ahead of a message, else
// over the row's right end.
func TestAlert(t *testing.T) {
	m := Model{Alert: []string{"focus: hidden pane", "hidden!", "!"}, Format: Format{Text: "[fl] 0:one* 1:two"}}
	msg := m
	msg.Message = "no such pane"
	for _, tc := range []struct {
		w    int
		m    Model
		want string
	}{
		{40, m, "[fl] 0:one* 1:two    focus: hidden pane "},
		{30, m, "[fl] 0:one focus: hidden pane "},
		{20, m, " focus: hidden pane "},
		{18, m, "focus: hidden pane"},
		{12, m, "[fl hidden! "},
		{1, m, "!"},
		{40, msg, "focus: hidden pane no such paneone* 1:tw"[:31] + "         "},
		{20, msg, "focus: hidden pane n"},
		{1, msg, "!"},
	} {
		tc.m.MessageStyle.Fill = &render.Color{}
		f := render.NewFrame(tc.w, 1)
		Draw(f, 0, tc.m)
		if got := rowText(f); got != tc.want {
			t.Errorf("%d columns, message %q:\n got %q\nwant %q", tc.w, tc.m.Message, got, tc.want)
		}
	}
}

func TestFlags(t *testing.T) {
	for want, w := range map[string]Window{
		"": {}, "*Z": {Active: true, Bell: true, Zoomed: true}, "!-Z": {Bell: true, Last: true, Zoomed: true}, "-": {Last: true},
	} {
		if got := w.Flags(); got != want {
			t.Errorf("%+v: %q, want %q", w, got, want)
		}
	}
}

// clip cuts at a code point boundary, keeping at least clipBytes bytes and
// 16 a cell of a wider row.
func TestClip(t *testing.T) {
	s := strings.Repeat("a", clipBytes-1) + "é" + "z"
	if got := Clip(s, 10); got != strings.Repeat("a", clipBytes-1) {
		t.Errorf("clip cut inside é: %d bytes, ends %q", len(got), got[len(got)-2:])
	}
	if got := Clip(s, 100); got != s {
		t.Errorf("a 100-cell row keeps 1600 bytes: got %d", len(got))
	}
	if got := Clip("short", 0); got != "short" {
		t.Errorf("Clip(short) = %q", got)
	}
	// A run of stray continuation bytes is cut at the limit, not erased.
	for _, s := range []string{strings.Repeat("\x80", 1025), "abc" + strings.Repeat("\x80", 1100)} {
		if got := Clip(s, 40); len(got) != clipBytes || got != s[:clipBytes] {
			t.Errorf("Clip(%q…) kept %d bytes", s[:4], len(got))
		}
	}
	// The cut falls between characters: not inside the family emoji,
	// leaving a joiner at the end.
	family := "👨🏻\u200d👩🏻\u200d👧🏻\u200d👦🏻"
	fam := strings.Repeat(family, 30)
	got := Clip(fam, 40)
	if len(got)%len(family) != 0 || len(got) == 0 || len(got) > clipBytes {
		t.Errorf("clip cut a family: kept %d bytes of %d-byte families", len(got), len(family))
	}
	// One character longer than the limit is cut inside, at a code point.
	marks := "a" + strings.Repeat("\u0301", 600) + "b"
	if got := Clip(marks, 40); len(got) != clipBytes-1 || !utf8.ValidString(got) {
		t.Errorf("clip of one long character kept %d bytes", len(got))
	}
}
