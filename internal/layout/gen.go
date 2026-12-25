//go:build ignore

// gen writes testdata/layouts.json: where the tmux in PATH puts the panes of
// a window for each of its preset layouts.
package main

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"os/exec"
	"strings"
)

type layout struct {
	W, H, N int
	Name    string
	Options map[string]string `json:",omitempty"`
	Panes   [][4]int          // x, y, width and height, in pane order
}

var names = []string{
	"even-horizontal", "even-vertical", "main-horizontal", "main-horizontal-mirrored",
	"main-vertical", "main-vertical-mirrored", "tiled",
}

var options = []map[string]string{
	{"main-pane-height": "10", "main-pane-width": "30"},
	{"main-pane-height": "66%", "main-pane-width": "33%"},
	{"other-pane-height": "5", "other-pane-width": "20"},
	{"other-pane-height": "50%", "other-pane-width": "50%"},
	{"main-pane-height": "nonsense", "main-pane-width": "500"},
	{"tiled-layout-max-columns": "1"},
	{"tiled-layout-max-columns": "2"},
}

func tmux(args ...string) string {
	cmd := exec.Command("tmux", append([]string{"-L", "trex-gen", "-f", "/dev/null"}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		log.Fatalf("tmux %s: %v: %s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

func main() {
	os.Unsetenv("TMUX")
	tmux("new-session", "-d", "-x", "240", "-y", "100", "sleep 1000")
	defer tmux("kill-server")
	tmux("set", "-g", "status", "off")
	tmux("set", "-g", "window-size", "manual")
	var all []layout
	for n := 2; n <= 10; n++ {
		tmux("resize-window", "-x", "240", "-y", "100")
		tmux("select-layout", "tiled")
		tmux("split-window", "sleep 1000")
		for _, size := range [][2]int{{80, 24}, {100, 41}, {61, 30}, {203, 53}} {
			tmux("resize-window", "-x", fmt.Sprint(size[0]), "-y", fmt.Sprint(size[1]))
			sets := []map[string]string{nil}
			if size[0] == 100 && n%2 == 1 {
				sets = append(sets, options...)
			}
			for _, set := range sets {
				for k, v := range set {
					tmux("set", "-w", k, v)
				}
				for _, name := range names {
					tmux("select-layout", name)
					l := layout{W: size[0], H: size[1], N: n, Name: name, Options: set}
					for line := range strings.Lines(tmux("list-panes", "-F", "#{pane_left} #{pane_top} #{pane_width} #{pane_height}")) {
						var p [4]int
						if _, err := fmt.Sscan(line, &p[0], &p[1], &p[2], &p[3]); err != nil {
							log.Fatal(err)
						}
						l.Panes = append(l.Panes, p)
					}
					all = append(all, l)
				}
				for k := range set {
					tmux("set", "-wu", k)
				}
			}
		}
	}
	var b strings.Builder
	b.WriteString("[\n")
	for i, l := range all {
		line, err := json.Marshal(l)
		if err != nil {
			log.Fatal(err)
		}
		b.Write(line)
		if i < len(all)-1 {
			b.WriteByte(',')
		}
		b.WriteByte('\n')
	}
	b.WriteString("]\n")
	if err := os.WriteFile("testdata/layouts.json", []byte(b.String()), 0o644); err != nil {
		log.Fatal(err)
	}
	fmt.Println(len(all), "layouts,", tmux("-V"))
}
