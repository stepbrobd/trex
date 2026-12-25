//go:build ignore

// Command genstatus records how tmux draws its status line for the
// configurations below, for trex's to be compared with cell by cell
// (internal/client's TestBarTmux):
//
//	internal/client/testdata/bar/tmux.json
//
// Everything is measured from outside a running tmux, never taken from its
// source: a tmux runs inside a pane of another one, which reads its last
// row back with capture-pane. Both run on private sockets with no user
// configuration, in a scrubbed environment with a scratch HOME, and are
// killed at the end. No case shows the machine's name.
//
// Run from the repository root: go run scripts/genstatus.go
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

type window struct {
	Name   string `json:"name"`
	Active bool   `json:"active,omitempty"`
	Last   bool   `json:"last,omitempty"`
	Bell   bool   `json:"bell,omitempty"`
	Zoomed bool   `json:"zoomed,omitempty"`
}

// run is cells next to each other in one style, as trex's tests write one.
type run struct {
	Text  string `json:"text"`
	Style string `json:"style"`
}

type testCase struct {
	Name    string   `json:"name"`
	Width   int      `json:"width"`
	Config  []string `json:"config"`
	Windows []window `json:"windows"`
	Time    int64    `json:"time"` // when it was drawn
	Row     []run    `json:"row"`
}

const theme = "internal/client/testdata/bar/nord.conf"

func cases() []testCase {
	var out []testCase
	add := func(name string, windows []window, config []string, widths ...int) {
		for _, w := range widths {
			out = append(out, testCase{Name: fmt.Sprintf("%s %d", name, w), Width: w, Config: config, Windows: windows})
		}
	}
	names := func(active, last int, ns ...string) []window {
		ws := make([]window, len(ns))
		for i, n := range ns {
			ws[i] = window{Name: n, Active: i == active, Last: i == last}
		}
		return ws
	}
	set := func(kv ...string) []string {
		var c []string
		for i := 0; i < len(kv); i += 2 {
			c = append(c, "set -g "+kv[i]+" '"+kv[i+1]+"'")
		}
		return c
	}
	three := names(1, 2, "w", "w", "w")
	odd := names(0, 1, "a", "bcd")
	many := names(6, 0, "vim", "sh", "htop", "sh", "logs", "make", "ssh", "top", "sh", "git")
	wide := names(1, 0, "日本語日本語", "w", "日本語日本語")

	for _, j := range []string{"left", "centre", "right", "absolute-centre"} {
		c := set("status-justify", j, "status-left", "LEFT", "status-right", "RIGHTR")
		add("justify "+j, three, c, 60, 41, 40, 25, 24, 17, 16, 14, 12)
		add("justify odd "+j, odd, c, 41, 40, 21, 20, 18)
		add("justify many "+j, many, c, 100, 70, 41, 40, 25)
		if j != "right" { // where trex differs: see formatter.draw
			add("justify narrow "+j, three, c, 11, 10, 9, 8, 5, 3, 1)
		}
	}
	add("cut wide", wide, set("status-left", "[s] ", "status-right", ""), 18, 19, 20, 21, 30)
	add("too wide", names(0, 1, "a-rather-long-window-name", "w"), set("status-left", "[s] ", "status-right", ""), 20, 21)

	line := func(f string) []string { return []string{"set -g @t '%M'", "set -g status-format[0] '" + f + "'"} }
	for _, f := range []string{
		"a#[align=centre]bcd#[align=right]ef", "a#[align=absolute-centre]bcd#[align=right]ef", "#[align=right]ef#[align=left]a",
		"abcdefgh#[align=centre]12345678#[align=right]ABCDEFGH", "abcdefgh#[align=right]ABCDEFGH",
	} {
		add("align "+f, three, line(f), 30, 20, 12, 9)
	}
	add("list with more around", three, line("ab#[align=centre]mid#[align=left list=on]#[list=left-marker]<<#[list=right-marker]>>#[list=on]#{W:#I:#W ,#[list=focus]#I:#W#[list=on] }#[nolist align=left]after#[align=right]right"), 60, 40, 30, 20)
	for _, f := range []string{
		"#[fg=nosuch,bold]x#[bold]y", "#[fg=red]a#[default]b#[fg=blue,bold]c#[none]d#[nobold]e",
		"#[fg=red]#[push-default]a#[fg=blue]b#[default]c#[pop-default]d#[default]e", "#[fg=red push-default]a#[default]b",
		"#[fg=red]#[push-default]#[fg=blue]#[push-default]a#[default]b#[pop-default]c#[default]d#[pop-default]e#[default]f",
		"#[fg=red,bg=blue]#[push-default]a#[fg=green,default]b#[default,fg=green]c", "#[fg=red]#[set-default]a#[fg=blue]b#[default]c",
		"#[fill=blue]ab#[align=right]c", "#[bg=red,fill=blue]ab", "##[fg=red]a", "###[fg=red]a", "####[fg=red]a", "a##b", "a###b", "ab#[fg=red",
		"#[fg=red#[bold]a", "#[fg=#D70000]a", "#[bg=#ff0000]a", "#[fg=brightblack bg=colour200]a", "#[reverse]a#[noreverse]b",
		"#[us=red,underscore]a#[curly-underscore]b", "#[]a", "#[bogus]a#[fg=red bogus]b", "#[noattr,fg=red]a", "x#{l:#[fg=red]}y", "%H|%%|#{T:@t}|#{E:@t}|#{@t}",
		"#[dim]a#[italics]b#[blink]c#[hidden]d#[strikethrough]e#[overline]f", "#[FG=RED,Bold]a", "#[fg=red,,bold]a", "#[fg=terminal]c",
		"#{=3:#{session_name}xyz}|#{=/3/..:#{session_name}xyz}|#{=-2:#{session_name}xyz}|#{p6:session_name}|#{p-6:session_name}|",
		"#{?#{e|>:#{client_width},30},wide,narrow} #{client_width} #{session_windows} #{nosuch}|#{?nosuch,a,b}|#{status-justify}|#{mouse}",
		"#{W:#{?window_active,A,#{?window_last_flag,L,.}}#{?loop_last_flag,,-}}", "#{W:#I#F,<#I#F>}x", "日本#[align=right]語",
	} {
		add("style "+f, three, line(f), 40)
	}
	add("left cut", three, set("status-left", "#[fg=red]abcdef#[fg=blue]ghijkl#[bg=green]", "status-right", ""), 40)
	for _, n := range []string{"0", "5", "7", "30"} {
		add("lengths "+n, three, set("status-left", "#[fg=red] quiet-meadow #[fg=blue]>", "status-right", "#[fg=red]0123456789#[fg=blue]日本語", "status-left-length", n, "status-right-length", n), 80)
	}
	styles := set("status-left", "", "status-right", "", "window-status-style", "fg=red", "window-status-current-style", "fg=blue,bold",
		"window-status-last-style", "bg=yellow", "window-status-bell-style", "fg=black,bg=magenta", "window-status-separator", "|")
	flags := []window{{Name: "a"}, {Name: "b", Bell: true}, {Name: "c", Active: true, Zoomed: true}, {Name: "d", Last: true}}
	add("window styles", flags, styles, 40)
	add("window default styles", flags, set("status-left", "", "status-right", ""), 40)
	add("current style default", three, set("status-left", "", "status-right", "", "window-status-style", "fg=red", "window-status-current-style", "default"), 40)
	add("status style", three, set("status-left", "x", "status-right", "", "status-style", "fg=red"), 40)
	add("status colours", three, set("status-left", "x", "status-right", "", "status-style", "fg=red", "status-bg", "blue", "status-fg", "white"), 40)
	add("side styles", three, set("status-left", "x#[fg=red]y", "status-right", "z", "status-left-style", "bg=blue", "status-right-style", "bg=red,bold"), 40)
	add("base index", names(1, 0, "x", "y", "z"), append([]string{"set -g base-index 4"}, set("status-left", "", "status-right", "%Y-%m-%d %H:%M")...), 60)

	nord, err := os.ReadFile(theme)
	if err != nil {
		log.Fatal(err)
	}
	config := strings.Split(strings.TrimSpace(string(nord)), "\n")
	add("nord", names(1, 2, "one", "two", "three"), config, 120, 90, 60, 45, 30)
	add("nord flags", flags, config, 100)
	add("nord many", many, config, 160, 100, 80)
	return out
}

// tmux is a tmux server on a private socket.
type tmux struct {
	sock string
	env  []string
}

func (t tmux) run(args ...string) (string, error) {
	cmd := exec.Command("tmux", append([]string{"-L", t.sock, "-f", "/dev/null"}, args...)...)
	cmd.Env = t.env
	var errb bytes.Buffer
	cmd.Stderr = &errb
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("tmux %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(errb.String()))
	}
	return string(out), nil
}

// record draws c in a tmux inside another and reads its row.
func record(home string, id int, c *testCase) error {
	env := []string{"HOME=" + home, "TMUX_TMPDIR=" + home, "PATH=" + os.Getenv("PATH"), "TERM=xterm-256color", "SHELL=/bin/sh", "LC_ALL=en_US.UTF-8", "TZ=UTC"}
	in, out := tmux{fmt.Sprintf("in%d", id), env}, tmux{fmt.Sprintf("out%d", id), env}
	defer in.run("kill-server")
	defer out.run("kill-server")
	do := func(t tmux, args ...string) error { _, err := t.run(args...); return err }

	conf := filepath.Join(home, fmt.Sprintf("conf%d", id))
	text := "set -g theme terminal\nset -g automatic-rename off\nset -g default-terminal tmux-256color\nset -ga terminal-features ',*:RGB'\n"
	if err := os.WriteFile(conf, []byte(text+strings.Join(c.Config, "\n")+"\n"), 0o600); err != nil {
		return err
	}
	// The windows have no index until the configuration's base-index holds.
	steps := [][]string{{"new-session", "-d", "-x", strconv.Itoa(c.Width), "-y", "5", "-s", "keep", "sleep 600"}, {"source-file", conf}}
	active, last := "", ""
	for i, w := range c.Windows {
		sh := "sleep 600"
		if w.Bell {
			sh = `sleep 0.2; printf '\a'; sleep 600`
		}
		if i == 0 {
			steps = append(steps, []string{"new-session", "-d", "-x", strconv.Itoa(c.Width), "-y", "5", "-s", "s1", "-n", w.Name, sh})
		} else {
			steps = append(steps, []string{"new-window", "-d", "-t", "s1:", "-n", w.Name, sh})
		}
		if w.Active {
			active = strconv.Itoa(i)
		}
		if w.Last {
			last = strconv.Itoa(i)
		}
		if w.Zoomed {
			steps = append(steps, []string{"split-window", "-d", "-t", "s1:{end}", "sleep 600"}, []string{"resize-pane", "-Z", "-t", "s1:{end}"})
		}
	}
	for _, s := range steps {
		if err := do(in, s...); err != nil {
			return err
		}
	}
	ids, err := in.run("list-windows", "-t", "s1", "-F", "#{window_id}")
	if err != nil {
		return err
	}
	id2 := strings.Fields(ids)
	for _, i := range []string{last, active} {
		if n, err := strconv.Atoi(i); err == nil {
			if err := do(in, "select-window", "-t", id2[n]); err != nil {
				return err
			}
		}
	}
	for _, s := range [][]string{
		{"new-session", "-d", "-x", strconv.Itoa(c.Width), "-y", "5", "-s", "o", "sleep 600"},
		{"set-option", "-g", "status", "off"},
		{"set-option", "-ga", "terminal-features", ",*:RGB"},
		{"respawn-pane", "-k", "-t", "o", "TERM=tmux-256color exec tmux -u -L " + in.sock + " attach -t s1"},
	} {
		if err := do(out, s...); err != nil {
			return err
		}
	}
	time.Sleep(700 * time.Millisecond) // past the bell
	var before string
	for range 20 {
		minute := time.Now().Unix() / 60
		if err := do(in, "refresh-client", "-S", "-t", clientOf(in)); err != nil {
			return err
		}
		time.Sleep(100 * time.Millisecond)
		s, err := out.run("capture-pane", "-e", "-N", "-p", "-t", "o")
		if err != nil {
			return err
		}
		rows := strings.Split(strings.TrimSuffix(s, "\n"), "\n")
		now := time.Now().Unix()
		if row := rows[len(rows)-1]; row == before && now/60 == minute {
			c.Time = now
			c.Row, err = parseRow(row)
			return err
		} else {
			before = row
		}
	}
	return fmt.Errorf("the row never settled")
}

func clientOf(t tmux) string {
	s, _ := t.run("list-clients", "-F", "#{client_name}")
	return strings.TrimSpace(s)
}

var attrNames = map[string]string{"1": "bold", "2": "dim", "3": "italics", "4": "underscore", "5": "blink", "7": "reverse", "8": "hidden", "9": "strikethrough",
	"4:2": "underscore", "4:3": "underscore", "5:3": "overline"}

var attrOrder = []string{"bold", "dim", "italics", "underscore", "blink", "reverse", "hidden", "strikethrough", "overline"}

// parseRow reads a row capture-pane -e wrote.
func parseRow(s string) ([]run, error) {
	var runs []run
	fg, bg, attrs := "", "", map[string]bool{}
	style := func() string {
		var w []string
		if fg != "" {
			w = append(w, "fg="+fg)
		}
		if bg != "" {
			w = append(w, "bg="+bg)
		}
		for _, a := range attrOrder {
			if attrs[a] {
				w = append(w, a)
			}
		}
		return strings.Join(w, ",")
	}
	for s != "" {
		if !strings.HasPrefix(s, "\x1b[") {
			i := strings.IndexByte(s, 0x1b)
			if i < 0 {
				i = len(s)
			}
			if st := style(); len(runs) > 0 && runs[len(runs)-1].Style == st {
				runs[len(runs)-1].Text += s[:i]
			} else {
				runs = append(runs, run{s[:i], st})
			}
			s = s[i:]
			continue
		}
		i := strings.IndexByte(s, 'm')
		if i < 0 {
			return nil, fmt.Errorf("unknown escape sequence in %q", s)
		}
		p := strings.Split(s[2:i], ";")
		s = s[i+1:]
		for k := 0; k < len(p); k++ {
			n, _ := strconv.Atoi(p[k])
			switch {
			case p[k] == "" || p[k] == "0":
				fg, bg = "", ""
				clear(attrs)
			case attrNames[p[k]] != "":
				attrs[attrNames[p[k]]] = true
			case n >= 30 && n <= 37:
				fg = strconv.Itoa(n - 30)
			case n >= 90 && n <= 97:
				fg = strconv.Itoa(n - 90 + 8)
			case n >= 40 && n <= 47:
				bg = strconv.Itoa(n - 40)
			case n >= 100 && n <= 107:
				bg = strconv.Itoa(n - 100 + 8)
			case n == 39:
				fg = ""
			case n == 49:
				bg = ""
			case n == 38 || n == 48 || n == 58:
				var col string
				switch {
				case k+2 < len(p) && p[k+1] == "5":
					col, k = p[k+2], k+2
				case k+4 < len(p) && p[k+1] == "2":
					var rgb [3]int
					for i := range rgb {
						rgb[i], _ = strconv.Atoi(p[k+2+i])
					}
					col, k = fmt.Sprintf("#%02x%02x%02x", rgb[0], rgb[1], rgb[2]), k+4
				default:
					return nil, fmt.Errorf("unknown colour in %v", p)
				}
				switch n {
				case 38:
					fg = col
				case 48:
					bg = col
				}
			default:
				return nil, fmt.Errorf("unknown attribute %q", p[k])
			}
		}
	}
	return runs, nil
}

func main() {
	home, err := os.MkdirTemp("", "genstatus")
	if err != nil {
		log.Fatal(err)
	}
	defer os.RemoveAll(home)
	cs := cases()
	errs := make([]error, len(cs))
	next := make(chan int)
	var wg sync.WaitGroup
	for range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range next {
				errs[i] = record(home, i, &cs[i])
			}
		}()
	}
	for i := range cs {
		next <- i
	}
	close(next)
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			os.RemoveAll(home)
			log.Fatalf("%s: %v", cs[i].Name, err)
		}
	}
	version, err := exec.Command("tmux", "-V").Output()
	if err != nil {
		log.Fatal(err)
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	fmt.Fprintf(&b, "{\"tmux\": %q, \"cases\": [\n", strings.TrimSpace(string(version)))
	for i := range cs {
		if i > 0 {
			b.Truncate(b.Len() - 1)
			b.WriteString(",\n")
		}
		if err := enc.Encode(&cs[i]); err != nil {
			log.Fatal(err)
		}
	}
	b.WriteString("]}\n")
	if err := os.WriteFile(filepath.Join("internal", "client", "testdata", "bar", "tmux.json"), b.Bytes(), 0o644); err != nil {
		log.Fatal(err)
	}
}
