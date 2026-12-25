// Package hosts knows the Rex servers a user connects to: the host list,
// what a server address means, and how to connect to one.
package hosts

import (
	"context"
)

// Host is another Rex server, by the label the user gave it.
type Host struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	// Endpoints are the addresses that reach it, in the order to try them,
	// each in a form ParseEndpoint takes.
	Endpoints []string `json:"endpoints"`
	// HostID is the host_id its server reported when it was added, if known.
	HostID string `json:"host_id"`
}

// Caller is the part of *rex.Conn that List uses.
type Caller interface {
	Call(ctx context.Context, method string, payload, out any) error
}

// List is the host list of the server c is connected to, once.
func List(ctx context.Context, c Caller) ([]Host, error) {
	var res struct {
		Hosts []Host `json:"hosts"`
	}
	err := c.Call(ctx, "hosts.list", nil, &res)
	return res.Hosts, err
}

// ServerID is the host_id of the server c is connected to, which a Host's
// HostID is compared with.
func ServerID(ctx context.Context, c Caller) (string, error) {
	var res struct {
		HostID string `json:"host_id"`
	}
	err := c.Call(ctx, "server.status", nil, &res)
	return res.HostID, err
}
