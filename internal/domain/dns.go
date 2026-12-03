package domain

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// provider changes a domain's DNS.
type provider interface {
	address(ctx context.Context, domain string, ip net.IP) error
	// text sets the proof record; clean removes it.
	text(ctx context.Context, domain, value string) (clean func(), err error)
}

func (m *Manager) provider(s Settings) provider {
	if s.Provider == "cloudflare" {
		return cloudflare{m.Cloudflare, s.Token}
	}
	return duck{m.DuckDNS, s.Token}
}

// do sends a request. Errors never include the URL: it may hold the token.
func do(ctx context.Context, method, u, bearer string, body any) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	r, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		return nil, errors.New("invalid request")
	}
	if bearer != "" {
		r.Header.Set("Authorization", "Bearer "+bearer)
		r.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return nil, fmt.Errorf("서비스에 연결할 수 없습니다. 인터넷 연결을 확인하세요 (%w)", err)
	}
	defer resp.Body.Close()
	return io.ReadAll(io.LimitReader(resp.Body, 1<<20))
}

type duck struct{ base, token string }

func (d duck) update(ctx context.Context, domain string, q url.Values) error {
	q.Set("domains", strings.TrimSuffix(domain, ".duckdns.org"))
	q.Set("token", d.token)
	b, err := do(ctx, http.MethodGet, d.base+"/update?"+q.Encode(), "", nil)
	if err == nil && !strings.HasPrefix(string(b), "OK") {
		err = errors.New("DuckDNS 가 거부했습니다. 도메인과 토큰을 확인하세요")
	}
	return err
}

func (d duck) address(ctx context.Context, domain string, ip net.IP) error {
	return d.update(ctx, domain, url.Values{"ip": {ip.String()}})
}

func (d duck) text(ctx context.Context, domain, value string) (func(), error) {
	clean := func() {
		_ = d.update(context.Background(), domain, url.Values{"txt": {value}, "clear": {"true"}})
	}
	return clean, d.update(ctx, domain, url.Values{"txt": {value}})
}

type cloudflare struct{ base, token string }

type cfRecord struct {
	ID      string `json:"id,omitempty"`
	Type    string `json:"type"`
	Name    string `json:"name"`
	Content string `json:"content"`
	TTL     int    `json:"ttl"`
	Proxied bool   `json:"proxied"`
}

func (c cloudflare) call(ctx context.Context, method, path string, body, out any) error {
	b, err := do(ctx, method, c.base+path, c.token, body)
	if err != nil {
		return err
	}
	var r struct {
		Success bool
		Errors  []struct{ Message string }
		Result  json.RawMessage
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return errors.New("Cloudflare 응답을 읽을 수 없습니다")
	}
	if !r.Success {
		msg := "거부됨"
		if len(r.Errors) > 0 {
			msg = r.Errors[0].Message
		}
		return fmt.Errorf("Cloudflare: %s", msg)
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(r.Result, out)
}

// zone finds the registered domain the name belongs to.
func (c cloudflare) zone(ctx context.Context, domain string) (string, error) {
	for d := domain; strings.Contains(d, "."); _, d, _ = strings.Cut(d, ".") {
		var z []struct{ ID string }
		if err := c.call(ctx, http.MethodGet, "/zones?name="+d, nil, &z); err != nil {
			return "", err
		}
		if len(z) > 0 {
			return z[0].ID, nil
		}
	}
	return "", errors.New("이 토큰으로 관리하는 도메인이 아닙니다")
}

func (c cloudflare) address(ctx context.Context, domain string, ip net.IP) error {
	z, err := c.zone(ctx, domain)
	if err != nil {
		return err
	}
	var have []cfRecord
	if err := c.call(ctx, http.MethodGet, "/zones/"+z+"/dns_records?type=A&name="+domain, nil, &have); err != nil {
		return err
	}
	rec := cfRecord{Type: "A", Name: domain, Content: ip.String(), TTL: 60}
	switch {
	case len(have) == 0:
		return c.call(ctx, http.MethodPost, "/zones/"+z+"/dns_records", rec, nil)
	case have[0].Content == rec.Content && !have[0].Proxied:
		return nil
	}
	return c.call(ctx, http.MethodPut, "/zones/"+z+"/dns_records/"+have[0].ID, rec, nil)
}

func (c cloudflare) text(ctx context.Context, domain, value string) (func(), error) {
	z, err := c.zone(ctx, domain)
	if err != nil {
		return nil, err
	}
	var rec cfRecord
	if err := c.call(ctx, http.MethodPost, "/zones/"+z+"/dns_records",
		cfRecord{Type: "TXT", Name: "_acme-challenge." + domain, Content: value, TTL: 60}, &rec); err != nil {
		return nil, err
	}
	return func() {
		_ = c.call(context.Background(), http.MethodDelete, "/zones/"+z+"/dns_records/"+rec.ID, nil, nil)
	}, nil
}
