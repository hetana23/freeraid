package apps

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
)

// Terminal is a shell inside a container.
type Terminal interface {
	io.ReadWriteCloser
	Resize(cols, rows int) error
}

// Terminal opens a shell in the app's first running container.
func (m *Manager) Terminal(ctx context.Context, name string) (Terminal, error) {
	if !m.exists(name) {
		return nil, ErrNotFound
	}
	cs, err := m.Engine.Containers(ctx)
	if err != nil {
		return nil, &RefusedError{Reason: "Docker 엔진이 돌고 있지 않습니다"}
	}
	for _, c := range cs {
		if c.Labels["com.docker.compose.project"] == name && c.State == "running" {
			return m.Engine.Exec(ctx, c.ID)
		}
	}
	return nil, &RefusedError{Reason: "앱이 켜져 있을 때만 터미널을 열 수 있습니다"}
}

type socketTerminal struct {
	io.ReadWriteCloser
	r      *bufio.Reader
	e      *SocketEngine
	execID string
}

func (t *socketTerminal) Read(p []byte) (int, error) { return t.r.Read(p) }

func (t *socketTerminal) Resize(cols, rows int) error {
	return t.e.post(context.Background(), fmt.Sprintf("/exec/%s/resize?w=%d&h=%d", t.execID, cols, rows))
}

// Exec implements Engine: bash when the image has it, else sh.
func (e *SocketEngine) Exec(ctx context.Context, container string) (Terminal, error) {
	var made struct {
		ID string `json:"Id"`
	}
	resp, err := e.postJSON(ctx, "/containers/"+url.PathEscape(container)+"/exec", map[string]any{
		"AttachStdin": true, "AttachStdout": true, "AttachStderr": true, "Tty": true,
		"Env": []string{"TERM=xterm-256color"},
		"Cmd": []string{"/bin/sh", "-c", "command -v bash >/dev/null && exec bash; exec sh"},
	}, false)
	if err != nil {
		return nil, err
	}
	err = json.NewDecoder(resp.Body).Decode(&made)
	resp.Body.Close()
	if err != nil {
		return nil, err
	}
	// The connection becomes the terminal.
	resp, err = e.postJSON(context.WithoutCancel(ctx), "/exec/"+made.ID+"/start", map[string]any{"Tty": true}, true)
	if err != nil {
		return nil, err
	}
	rw, ok := resp.Body.(io.ReadWriteCloser)
	if !ok {
		resp.Body.Close()
		return nil, fmt.Errorf("docker exec: %s", resp.Status)
	}
	return &socketTerminal{ReadWriteCloser: rw, r: bufio.NewReader(rw), e: e, execID: made.ID}, nil
}

func (e *SocketEngine) postJSON(ctx context.Context, path string, body any, upgrade bool) (*http.Response, error) {
	b, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://docker"+path, bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	client := *e.client
	if upgrade {
		req.Header.Set("Connection", "Upgrade")
		req.Header.Set("Upgrade", "tcp")
		client.Timeout = 0 // as long as the terminal is open
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode/100 != 2 && resp.StatusCode != http.StatusSwitchingProtocols {
		resp.Body.Close()
		return nil, fmt.Errorf("docker %s: %s", path, resp.Status)
	}
	return resp, nil
}

// ImageUsage implements Engine.
func (e *SocketEngine) ImageUsage(ctx context.Context) (total, unused int64, err error) {
	var out struct {
		LayersSize int64 `json:"LayersSize"`
		Images     []struct {
			Size       int64 `json:"Size"`
			SharedSize int64 `json:"SharedSize"`
			Containers int64 `json:"Containers"`
		} `json:"Images"`
	}
	if err := e.get(ctx, "/system/df?type=image", &out); err != nil {
		return 0, 0, err
	}
	for _, i := range out.Images {
		if i.Containers == 0 {
			unused += i.Size - max(i.SharedSize, 0)
		}
	}
	return out.LayersSize, unused, nil
}

// PruneImages implements Engine.
func (e *SocketEngine) PruneImages(ctx context.Context) error {
	return e.post(ctx, "/images/prune?filters="+url.QueryEscape(`{"dangling":["false"]}`))
}
