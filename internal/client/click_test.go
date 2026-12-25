package client

import (
	"testing"
	"testing/synctest"
	"time"

	uv "github.com/charmbracelet/ultraviolet"
)

// The second click selects the word clicked once no third came, and it is
// copied after the delay; the third selects the line at once.
func TestClickCopies(t *testing.T) {
	const x, y = 6, 1 // on 027 of "line 027"
	for _, tc := range []struct {
		name   string
		inMode bool
		clicks int
		want   string
	}{
		{"one", false, 1, ""},
		{"double", false, 2, "027"},
		{"triple", false, 3, "line 027\n"},
		{"double in copy mode", true, 2, "027"},
		{"triple in copy mode", true, 3, "line 027\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				c, _ := mouseCopyClient(t)
				if tc.inMode {
					mustRun(t, c, "copy-mode")
					redraw(t, c)
				}
				for range tc.clicks {
					click(c, x, y, left, 0)
				}
				settle := func(d time.Duration) {
					time.Sleep(d)
					synctest.Wait()
					pump(c)
				}
				settle(clickTime)   // the double click
				settle(time.Second) // the delay before the copy
				if c.buffer != tc.want || c.paneModes["b0"] != nil && tc.want != "" {
					t.Errorf("copied %q, want %q; still in copy mode: %v", c.buffer, tc.want, c.paneModes["b0"] != nil)
				}
			})
		})
	}
}

// Clicks far apart in time, on different panes, or with a drag between
// them aren't a double click.
func TestClicksApart(t *testing.T) {
	for name, between := range map[string]func(c *Client){
		"late":       func(c *Client) { time.Sleep(clickTime); synctest.Wait(); pump(c) },
		"other pane": func(c *Client) { click(c, 30, 1, left, 0) },
		"button":     func(c *Client) { click(c, 6, 1, uv.MouseMiddle, 0) },
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				c, _ := mouseCopyClient(t)
				click(c, 6, 1, left, 0)
				between(c)
				click(c, 6, 1, left, 0)
				time.Sleep(time.Second)
				synctest.Wait()
				pump(c)
				if c.paneModes["b0"] != nil || c.buffer != "" {
					t.Errorf("copied %q", c.buffer)
				}
			})
		})
	}
}
