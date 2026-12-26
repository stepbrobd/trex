package client

import (
	"encoding/json"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"ysun.co/trex/internal/rex"
)

const programFormat = "#{pane_program_status}/#{pane_program_kind}/#{pane_program_progress}/#{window_program_status}"

func wantProgram(t *testing.T, c *Client, id, want string) {
	t.Helper()
	if got := c.newFormat(id).expand(programFormat); got != want {
		t.Errorf("program status for %s = %q, want %q", id, got, want)
	}
}

func reportProgram(c *Client, id, state, kind string, progress any) {
	c.handleEvent(blockEventFrom(terminalCreator, "program_status_changed", map[string]any{
		"id": id, "record": map[string]any{"state": state, "kind": kind, "progress": progress},
	}))
}

func removePrograms(c *Client, ids ...string) {
	c.handleEvent(blockEventFrom(terminalCreator, "program_status_removed", map[string]any{"ids": ids}))
}

func TestProgramFormats(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, l := testClient(t, "")
		c.blockOf("b0").CreatorName = terminalCreator
		c.blockOf("b2").CreatorName = terminalCreator
		c.blockOf("b1").CreatorName = "com.superlogical.viewer"
		c.statusModel()
		reportProgram(c, "", "error", "", nil)
		wantProgram(t, c, "b1", "///")
		synctest.Wait()
		if c.programs != nil || len(l.requestsOf(programStatusMethod)) != 0 {
			t.Fatal("tracked a program before any format read its terminal")
		}

		l.answerFn[programStatusMethod] = func(b []byte) (string, error) {
			var arg struct {
				BlockID string `json:"block_id"`
			}
			if err := json.Unmarshal(b, &arg); err != nil {
				return "", err
			}
			if arg.BlockID == "b0" {
				return `{"records":[{"state":"working","progress":0},{"id":"a","state":"working","progress":70}]}`, nil
			}
			return `{"records":[{"state":"done"},{"id":"worker","state":"blocked","kind":"permission"}]}`, nil
		}
		wantProgram(t, c, "b0", "///")
		synctest.Wait()
		pump(c)
		wantProgram(t, c, "b0", "working//0/blocked")
		wantProgram(t, c, "b2", "blocked/permission//blocked")
		c.dirty = false
		reportProgram(c, "worker", "blocked", "question", 45)
		if !c.dirty {
			t.Fatal("no redraw after a status change")
		}
		wantProgram(t, c, "b0", "blocked/question/45/blocked")
		c.dirty = false
		reportProgram(c, "worker", "blocked", "question", 45)
		if c.dirty {
			t.Fatal("identical report requested a redraw")
		}
		reportProgram(c, "worker", "blocked", "#[fg=red]", 101)
		wantProgram(t, c, "b0", "blocked///blocked")
		removePrograms(c, "worker", "")
		wantProgram(t, c, "b0", "working//70/blocked")
		synctest.Wait()
		if n := len(l.requestsOf(programStatusMethod)); n != 2 {
			t.Errorf("got %d requests, want one per terminal", n)
		}
	})
}

func TestProgramSnapshot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, l := testClient(t, "")
		c.blockOf("b0").CreatorName = terminalCreator
		l.replies[programStatusMethod] = `{"records":[{"state":"blocked","kind":"auth"},{"id":"x","state":"error"},{"id":"y","state":"working","progress":31}]}`
		wantProgram(t, c, "b0", "///")
		synctest.Wait()
		// the initial reply is queued behind two events
		removePrograms(c, "")
		reportProgram(c, "x", "done", "", nil)
		if n := len(c.programs["b0"].records); n != 1 {
			t.Errorf("scanning %d records for one live program during the read", n)
		}
		pump(c)
		wantProgram(t, c, "b0", "working//31/working")
		removePrograms(c, "y")
		wantProgram(t, c, "b0", "done///done")

		c.dirty = false
		c.handleEvent(rex.Event{Type: "event_dropped", Session: "sess", Payload: json.RawMessage(`{"event_type":"block_event","block_id":"b0","block_event_name":"program_status_removed"}`)})
		if !c.dirty {
			t.Fatal("no refresh after a dropped event")
		}
		wantProgram(t, c, "b0", "///")
		synctest.Wait()
		pump(c)
		wantProgram(t, c, "b0", "blocked/auth//blocked")

		next := newFakeLink()
		next.resumed = true
		next.replies[programStatusMethod] = `{"records":[{"state":"idle"}]}`
		c.reattach(attempt{link: next, clientID: "me", view: *c.view})
		wantProgram(t, c, "b0", "///")
		synctest.Wait()
		pump(c)
		wantProgram(t, c, "b0", "idle///idle")
	})
}

func TestProgramReadRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, l := testClient(t, "")
		c.blockOf("b0").CreatorName = terminalCreator
		l.errs[programStatusMethod] = errors.New("timeout")
		wantProgram(t, c, "b0", "///")
		synctest.Wait()
		pump(c)
		reportProgram(c, "worker", "working", "", 0)
		wantProgram(t, c, "b0", "working//0/working")
		delete(l.errs, programStatusMethod)
		l.replies[programStatusMethod] = `{"records":[{"state":"blocked","kind":"permission"},{"id":"worker","state":"working","progress":0}]}`
		time.Sleep(viewRetryMin)
		synctest.Wait()
		pump(c)
		synctest.Wait()
		reportProgram(c, "worker", "done", "", nil)
		pump(c)
		wantProgram(t, c, "b0", "blocked/permission//blocked")
		removePrograms(c, "")
		wantProgram(t, c, "b0", "done///done")
	})
}

func TestProgramRetryLimit(t *testing.T) {
	for _, permanent := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			c, l := testClient(t, "")
			c.blockOf("b0").CreatorName = terminalCreator
			l.errs[programStatusMethod] = errors.New("timeout")
			want := 1 + viewRetries
			if permanent {
				l.errs[programStatusMethod] = &rex.APIError{Code: "method_not_found", Status: 404}
				want = 1
			}
			wantProgram(t, c, "b0", "///")
			for i := 0; i <= viewRetries; i++ {
				synctest.Wait()
				pump(c)
				time.Sleep(viewRetryMin << i)
				synctest.Wait()
				pump(c)
			}
			synctest.Wait()
			if n := len(l.requestsOf(programStatusMethod)); n != want {
				t.Fatalf("got %d reads, want %d", n, want)
			}
			delete(l.errs, programStatusMethod)
			l.replies[programStatusMethod] = `{"records":[{"state":"error"}]}`
			c.applyView()
			synctest.Wait()
			pump(c)
			if permanent {
				wantProgram(t, c, "b0", "///")
			} else {
				wantProgram(t, c, "b0", "error///error")
			}
		})
	}
}
