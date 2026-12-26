package client

import (
	"encoding/json"
	"errors"
	"log"
	"strconv"

	"ysun.co/trex/internal/rex"
)

const programStatusMethod = "com.superlogical.terminal.program_status"

// only the state, kind and percentage go into the format
type programRecord struct {
	ID       string `json:"id"`
	State    string `json:"state"`
	Kind     string `json:"kind"`
	Progress *int   `json:"progress"`
}

type programSummary struct {
	state, kind, progress string
}

func (r programRecord) summary() programSummary {
	s := programSummary{state: r.State}
	switch r.State {
	case "blocked":
		switch r.Kind {
		case "permission", "question", "auth":
			s.kind = r.Kind
		}
		fallthrough
	case "working":
		if r.Progress != nil && *r.Progress >= 0 && *r.Progress <= 100 {
			s.progress = strconv.Itoa(*r.Progress)
		}
	case "error", "done":
	default:
		s.state = "idle"
	}
	return s
}

var programPriority = map[string]int{"blocked": 5, "error": 4, "working": 3, "done": 2, "idle": 1}

type programStatus struct {
	records     map[string]programSummary
	removed     map[string]bool // only while reading the initial records
	retryOnView bool
}

// at equal priority use Rex's listing order, root first
func (p *programStatus) best() programSummary {
	var best programSummary
	var first string
	for id, s := range p.records {
		if programPriority[s.state] > programPriority[best.state] || s.state == best.state && id < first {
			best, first = s, id
		}
	}
	return best
}

// start tracking a block only when a format asks for it
func (c *Client) program(b *rex.Block) programSummary {
	if b == nil || b.CreatorName != terminalCreator {
		return programSummary{}
	}
	id := b.BlockID
	p := c.programs[id]
	if p == nil {
		if !c.online() {
			return programSummary{}
		}
		if c.programs == nil {
			c.programs = make(map[string]*programStatus)
		}
		p = &programStatus{records: make(map[string]programSummary)}
		c.programs[id] = p
		c.readPrograms(id, p, 0)
	}
	return p.best()
}

func (c *Client) windowProgramStatus(w *rex.Window) string {
	var best string
	for _, layer := range w.Layers {
		for i := range layer.Blocks {
			state := c.program(&layer.Blocks[i]).state
			if programPriority[state] > programPriority[best] {
				best = state
			}
		}
	}
	return best
}

// events during the read supersede the corresponding records in the reply
func (c *Client) readPrograms(id string, p *programStatus, attempt int) {
	p.removed, p.retryOnView = make(map[string]bool), false
	request(c, programStatusMethod, map[string]any{
		"session_id": c.session, "block_id": id, "args": map[string]any{},
	}, func(reply struct {
		Records []programRecord `json:"records"`
	}, err error) {
		removed := p.removed
		p.removed = nil
		if c.programs[id] != p || errors.Is(err, errConnReplaced) {
			return
		}
		if err == nil {
			for _, r := range reply.Records {
				if _, seen := p.records[r.ID]; !seen && !removed[r.ID] {
					p.records[r.ID] = r.summary()
				}
			}
		} else {
			log.Printf("program status %q: %v", id, err)
			var api *rex.APIError
			switch {
			case errors.As(err, &api) && api.Status < 500:
				// older servers may lack program_status
			case attempt >= viewRetries:
				p.retryOnView = true
			default:
				c.after(viewRetryMin<<attempt, func() {
					if c.sessionState != nil && c.programs[id] == p && c.online() {
						c.readPrograms(id, p, attempt+1)
					}
				})
			}
		}
	})
}

func (c *Client) programEvent(ev blockEvent) {
	p := c.programs[ev.BlockID]
	if p == nil {
		return
	}
	var change struct {
		ID     string        `json:"id"`
		Record programRecord `json:"record"`
		IDs    []string      `json:"ids"`
	}
	if err := json.Unmarshal(ev.Payload, &change); err != nil {
		log.Printf("%s: %q", ev.Name, err.Error())
		return
	}
	before := p.best()
	if ev.Name == "program_status_changed" {
		p.records[change.ID] = change.Record.summary()
	} else {
		for _, id := range change.IDs {
			delete(p.records, id)
			if p.removed != nil {
				p.removed[id] = true
			}
		}
	}
	c.dirty = c.dirty || before != p.best()
}
