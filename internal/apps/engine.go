package apps

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"time"
)

// Container is the part of the Engine API's container list OpenRAID uses.
type Container struct {
	ID     string            `json:"Id"`
	Names  []string          `json:"Names"` // "/gluetun"
	Image  string            `json:"Image"`
	State  string            `json:"State"`  // running, exited, paused, ...
	Status string            `json:"Status"` // "Up 2 hours (healthy)"
	Labels map[string]string `json:"Labels"`
	Ports  []struct {
		PrivatePort int    `json:"PrivatePort"`
		PublicPort  int    `json:"PublicPort"`
		Type        string `json:"Type"`
	} `json:"Ports"`
	Mounts []struct {
		Type        string `json:"Type"`
		Source      string `json:"Source"`
		Destination string `json:"Destination"`
	} `json:"Mounts"`
	NetworkSettings struct {
		Networks map[string]struct {
			IPAddress string `json:"IPAddress"`
		} `json:"Networks"`
	} `json:"NetworkSettings"`
}

// SocketEngine talks to dockerd over its Unix socket with plain HTTP: no
// Docker SDK (a large dependency) for a handful of read-only calls.
type SocketEngine struct {
	client *http.Client
	// ConfigDir holds the registry login (see ghcr.go).
	ConfigDir string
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
	return e.getAuth(ctx, path, "", out)
}

func (e *SocketEngine) getAuth(ctx context.Context, path, auth string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://docker"+path, nil)
	if err != nil {
		return err
	}
	if auth != "" {
		req.Header.Set("X-Registry-Auth", auth)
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

func (e *SocketEngine) post(ctx context.Context, path string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://docker"+path, nil)
	if err != nil {
		return err
	}
	resp, err := e.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("docker %s: %s", path, resp.Status)
	}
	return nil
}

// ImageInfo is the part of an image inspect OpenRAID uses.
type ImageInfo struct {
	ID          string   `json:"Id"`
	RepoDigests []string `json:"RepoDigests"`
}

// Image implements Engine.
func (e *SocketEngine) Image(ctx context.Context, ref string) (ImageInfo, error) {
	var out ImageInfo
	err := e.get(ctx, "/images/"+ref+"/json", &out)
	return out, err
}

// RemoteDigest implements Engine: the registry's current digest for ref,
// looked up by dockerd with the saved login.
func (e *SocketEngine) RemoteDigest(ctx context.Context, ref string) (string, error) {
	var out struct {
		Descriptor struct {
			Digest string `json:"digest"`
		} `json:"Descriptor"`
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	err := e.getAuth(ctx, "/distribution/"+ref+"/json", registryAuth(e.ConfigDir, ref), &out)
	return out.Descriptor.Digest, err
}

// Tag implements Engine: give image id the name repo:tag (rollback).
func (e *SocketEngine) Tag(ctx context.Context, id, repo, tag string) error {
	return e.post(ctx, "/images/"+id+"/tag?repo="+url.QueryEscape(repo)+"&tag="+url.QueryEscape(tag))
}

// Stats implements Engine: one sample with the previous one, so CPU can be
// computed (takes about a second inside dockerd).
func (e *SocketEngine) Stats(ctx context.Context, id string) (Usage, error) {
	type cpu struct {
		Usage struct {
			Total uint64 `json:"total_usage"`
		} `json:"cpu_usage"`
		System uint64 `json:"system_cpu_usage"`
	}
	var st struct {
		CPU    cpu `json:"cpu_stats"`
		PreCPU cpu `json:"precpu_stats"`
		Memory struct {
			Usage uint64            `json:"usage"`
			Stats map[string]uint64 `json:"stats"`
		} `json:"memory_stats"`
	}
	if err := e.get(ctx, "/containers/"+id+"/stats?stream=false", &st); err != nil {
		return Usage{}, err
	}
	var info struct {
		State struct {
			StartedAt string `json:"StartedAt"`
		} `json:"State"`
	}
	if err := e.get(ctx, "/containers/"+id+"/json", &info); err != nil {
		return Usage{}, err
	}
	u := Usage{MemBytes: st.Memory.Usage, StartedAt: info.State.StartedAt}
	// Page cache is not the app's memory (docker stats subtracts it too).
	if c := st.Memory.Stats["inactive_file"]; c < u.MemBytes {
		u.MemBytes -= c
	}
	c, p := st.CPU, st.PreCPU
	if c.System > p.System && c.Usage.Total >= p.Usage.Total {
		u.CPUPercent = float64(c.Usage.Total-p.Usage.Total) / float64(c.System-p.System) * 100
	}
	return u, nil
}

// Usage is a container's resource use.
type Usage struct {
	CPUPercent float64 // share of the whole machine
	MemBytes   uint64
	StartedAt  string // RFC 3339
}

// Network is the part of a network inspect OpenRAID uses.
type Network struct {
	Name    string            `json:"Name"`
	Driver  string            `json:"Driver"`
	Options map[string]string `json:"Options"`
	IPAM    struct {
		Config []IPAMConfig `json:"Config"`
	} `json:"IPAM"`
	Containers map[string]any `json:"Containers"`
}

// IPAMConfig is one address range of a network.
type IPAMConfig struct {
	Subnet  string `json:"Subnet,omitempty"`
	Gateway string `json:"Gateway,omitempty"`
	IPRange string `json:"IPRange,omitempty"`
}

// NetworkSpec is a network to create.
type NetworkSpec struct {
	Name    string            `json:"Name"`
	Driver  string            `json:"Driver"`
	Options map[string]string `json:"Options,omitempty"`
	IPAM    *struct {
		Config []IPAMConfig `json:"Config"`
	} `json:"IPAM,omitempty"`
	Labels map[string]string `json:"Labels,omitempty"`
}

// Networks implements NetworkEngine.
func (e *SocketEngine) Networks(ctx context.Context) ([]Network, error) {
	var out []Network
	err := e.get(ctx, "/networks", &out)
	return out, err
}

// CreateNetwork implements NetworkEngine.
func (e *SocketEngine) CreateNetwork(ctx context.Context, s NetworkSpec) error {
	body, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return e.send(ctx, http.MethodPost, "/networks/create", body)
}

// RemoveNetwork implements NetworkEngine.
func (e *SocketEngine) RemoveNetwork(ctx context.Context, name string) error {
	return e.send(ctx, http.MethodDelete, "/networks/"+url.PathEscape(name), nil)
}

func (e *SocketEngine) send(ctx context.Context, method, path string, body []byte) error {
	req, err := http.NewRequestWithContext(ctx, method, "http://docker"+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := e.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		var msg struct {
			Message string `json:"message"`
		}
		_ = json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&msg)
		return fmt.Errorf("docker %s: %s %s", path, resp.Status, msg.Message)
	}
	return nil
}
