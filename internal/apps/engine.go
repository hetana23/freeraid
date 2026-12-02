package apps

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"time"
)

// Container is the part of the Engine API's container list freeRaid uses.
type Container struct {
	ID     string            `json:"Id"`
	Image  string            `json:"Image"`
	State  string            `json:"State"` // running, exited, ...
	Labels map[string]string `json:"Labels"`
	Ports  []struct {
		PrivatePort int    `json:"PrivatePort"`
		PublicPort  int    `json:"PublicPort"`
		Type        string `json:"Type"`
	} `json:"Ports"`
}

// SocketEngine talks to dockerd over its Unix socket with plain HTTP: no
// Docker SDK (a large dependency) for a handful of read-only calls.
type SocketEngine struct {
	client *http.Client
}

// NewSocketEngine returns a client for the socket at path.
func NewSocketEngine(path string) *SocketEngine {
	return &SocketEngine{client: &http.Client{
		Timeout: 10 * time.Second,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				var d net.Dialer
				return d.DialContext(ctx, "unix", path)
			},
		},
	}}
}

func (e *SocketEngine) get(ctx context.Context, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://docker"+path, nil)
	if err != nil {
		return err
	}
	resp, err := e.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("docker %s: %s", path, resp.Status)
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// Ping implements Engine.
func (e *SocketEngine) Ping(ctx context.Context) error { return e.get(ctx, "/_ping", nil) }

// Containers implements Engine: every Compose-made container.
func (e *SocketEngine) Containers(ctx context.Context) ([]Container, error) {
	filters := url.QueryEscape(`{"label":["com.docker.compose.project"]}`)
	var out []Container
	err := e.get(ctx, "/containers/json?all=1&filters="+filters, &out)
	return out, err
}
