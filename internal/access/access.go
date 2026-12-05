// Package access controls how the NAS is reached: the LAN-only firewall,
// which opens only the ports of services that run, and the web UI's own
// ports — docs/ko/design-settings.md §6.
//
// Nothing here can lock the user out. A new HTTPS port is opened next to
// the old one, which closes only after a confirmation that arrived through
// the new port; and a firewall range that would exclude the client making
// the change is refused.
package access

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/freeraid/freeraid/internal/config"
	"github.com/freeraid/freeraid/internal/firewall"
)

// Window is how long a new HTTPS port waits for its confirmation.
const Window = 90 * time.Second

// Service is something reachable from the local network.
type Service struct {
	Name   string `json:"name"`
	Reason string `json:"reason"`
	TCP    []int  `json:"tcp"`
	UDP    []int  `json:"udp"`
	Open   bool   `json:"open"`
	// Forwarded ports belong to containers: Docker passes them on and the
	// firewall's forward chain limits them to the LAN. The port list opens
	// them only to Docker's bridges (a container using this machine's
	// address).
	Forwarded bool `json:"forwarded"`
}

// Settings is what the security page edits.
type Settings struct {
	Firewall  bool     `json:"firewall"`
	Allow     []string `json:"allow"` // empty: the private ranges
	HTTPPort  int      `json:"httpPort"`
	HTTPSPort int      `json:"httpsPort"`
}

func (s Settings) allow() []string {
	if len(s.Allow) == 0 {
		return firewall.DefaultLAN
	}
	return s.Allow
}

// Status is GET /system/security.
type Status struct {
	Settings
	DefaultAllow []string   `json:"defaultAllow"`
	Client       string     `json:"client"` // the address asking
	Services     []Service  `json:"services"`
	Pending      *time.Time `json:"pending,omitempty"`
}

// Pending is a new HTTPS port waiting for its confirmation.
type Pending struct {
	Token    string    `json:"token"`
	Deadline time.Time `json:"deadline"`
	Port     int       `json:"port"`
}

// RefusedError is a change that cannot be made as asked.
type RefusedError struct{ Reason string }

func (e *RefusedError) Error() string { return e.Reason }

func refuse(format string, a ...any) error { return &RefusedError{Reason: fmt.Sprintf(format, a...)} }

// ErrBadToken: nothing waits for that token.
var ErrBadToken = errors.New("확인할 변경이 없습니다 (시간이 지나 되돌렸거나 이미 확인됨)")

// Opener is the part of Listeners the manager uses.
type Opener interface {
	Open(secure bool, addr string) error
	Close(secure bool, addr string)
}

// Manager applies the settings.
type Manager struct {
	ConfigPath string
	Writable   bool
	Window     time.Duration
	Web        Opener
	// Services lists what else is reachable (SMB, SSH, apps).
	Services func() []Service
	// LoadRules replaces the firewall table (off: removes it).
	LoadRules func(on bool, allow []string, ports firewall.Ports) error
	// RulesPresent: the table exists. The console can remove it once.
	RulesPresent func() bool
	// OnSaved runs after new settings were kept (other parts know the ports).
	OnSaved func(Settings)
	Notify  func(title, msg string)

	httpHost, httpsHost string // listen addresses may name a host

	mu      sync.Mutex
	saved   Settings
	pending *pending
	kick    chan struct{}

	rulesMu sync.Mutex
	last    string // what LoadRules got last
}

type pending struct {
	Pending
	next  Settings
	timer *time.Timer
}

// New reads the current settings from the server section.
func New(sc config.ServerConfig, configPath string, writable bool, web Opener) (*Manager, error) {
	m := &Manager{ConfigPath: configPath, Writable: writable, Window: Window, Web: web, kick: make(chan struct{}, 1),
		saved: Settings{Firewall: sc.Firewall != "off", Allow: slices.Clone(sc.FirewallAllow)}}
	var err error
	if m.httpHost, m.saved.HTTPPort, err = split(sc.Listen); err != nil {
		return nil, err
	}
	if sc.TLSListen != "" { // port 0: no HTTPS
		if m.httpsHost, m.saved.HTTPSPort, err = split(sc.TLSListen); err != nil {
			return nil, err
		}
	}
	return m, nil
}

func split(addr string) (string, int, error) {
	h, p, err := net.SplitHostPort(addr)
	if err != nil {
		return "", 0, err
	}
	n, err := strconv.Atoi(p)
	return h, n, err
}

func (m *Manager) addr(secure bool, port int) string {
	h := m.httpHost
	if secure {
		h = m.httpsHost
	}
	return net.JoinHostPort(h, strconv.Itoa(port))
}

// HTTPSAddr is where plain HTTP redirects to: the port in use, not one
// that still waits for its confirmation.
func (m *Manager) HTTPSAddr() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.addr(true, m.saved.HTTPSPort)
}

// Status implements GET /system/security.
func (m *Manager) Status(client net.IP) Status {
	m.mu.Lock()
	st := Status{Settings: m.saved, DefaultAllow: firewall.DefaultLAN, Client: client.String()}
	if m.pending != nil {
		d := m.pending.Deadline
		st.Pending = &d
	}
	m.mu.Unlock()
	if st.Allow == nil {
		st.Allow = []string{}
	}
	st.Services = append(webServices(st.Settings), m.Services()...)
	return st
}

func webServices(s Settings) []Service {
	if s.HTTPSPort == 0 {
		return []Service{{Name: "관리 화면 (HTTP)", Reason: "항상", TCP: []int{s.HTTPPort}, Open: true}}
	}
	return []Service{
		{Name: "관리 화면 (HTTPS)", Reason: "항상", TCP: []int{s.HTTPSPort}, Open: true},
		{Name: "관리 화면 → HTTPS 로 이동", Reason: "항상", TCP: []int{s.HTTPPort}, Open: true},
	}
}

func allowed(ip net.IP, nets []string) bool {
	for _, a := range nets {
		if _, n, err := net.ParseCIDR(a); err == nil && n.Contains(ip) {
			return true
		}
	}
	return false
}

func (m *Manager) check(client net.IP, old, next Settings) error {
	if err := firewall.Validate(next.Allow); err != nil {
		return refuse("허용할 네트워크는 192.168.0.0/16 같은 형식이어야 합니다")
	}
	if next.Firewall && client != nil && !client.IsLoopback() && !allowed(client, next.allow()) {
		return refuse("지금 접속한 주소 %s 가 허용할 네트워크 밖입니다 — 저장하면 이 화면에 들어올 수 없습니다", client)
	}
	if old.HTTPSPort == 0 {
		// HTTP is the only way in: a wrong port would lock the user out.
		if next.HTTPPort != old.HTTPPort || next.HTTPSPort != 0 {
			return refuse("HTTPS 가 꺼져 있어 포트를 바꿀 수 없습니다")
		}
		return nil
	}
	if next.HTTPPort == next.HTTPSPort {
		return refuse("HTTP 와 HTTPS 는 다른 포트여야 합니다")
	}
	for _, p := range []int{next.HTTPPort, next.HTTPSPort} {
		if p < 1 || p > 65535 {
			return refuse("포트는 1~65535 입니다")
		}
		if p == old.HTTPPort || p == old.HTTPSPort {
			continue
		}
		for _, s := range m.Services() {
			if slices.Contains(s.TCP, p) {
				return refuse("포트 %d 는 %s 가 씁니다", p, s.Name)
			}
		}
	}
	if (next.HTTPPort == old.HTTPSPort && next.HTTPPort != old.HTTPPort) || (next.HTTPSPort == old.HTTPPort && next.HTTPSPort != old.HTTPSPort) {
		return refuse("두 포트를 서로 바꿀 수는 없습니다 — 한 번에 하나씩, 쓰지 않는 포트로 바꾸세요")
	}
	return nil
}

// Apply changes the settings. Everything takes effect and is saved at
// once, except a new HTTPS port: that returns a Pending to confirm.
func (m *Manager) Apply(client net.IP, next Settings) (*Pending, error) {
	if !m.Writable {
		return nil, refuse("설정이 부팅 USB에 저장되지 않는 상태라 바꿀 수 없습니다")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.pending != nil {
		return nil, refuse("확인을 기다리는 포트 변경이 있습니다 — 확인하거나 되돌린 뒤 다시 하세요")
	}
	old := m.saved
	if err := m.check(client, old, next); err != nil {
		return nil, err
	}
	// The HTTPS port is the way in: it changes only after its confirmation.
	now := next
	now.HTTPSPort = old.HTTPSPort
	if now.HTTPPort != old.HTTPPort {
		if err := m.Web.Open(false, m.addr(false, now.HTTPPort)); err != nil {
			return nil, refuse("포트 %d 를 열 수 없습니다 (다른 프로그램이 쓰는 중): %v", now.HTTPPort, err)
		}
	}
	if next.HTTPSPort != old.HTTPSPort {
		if err := m.Web.Open(true, m.addr(true, next.HTTPSPort)); err != nil {
			if now.HTTPPort != old.HTTPPort {
				m.Web.Close(false, m.addr(false, now.HTTPPort))
			}
			return nil, refuse("포트 %d 를 열 수 없습니다 (다른 프로그램이 쓰는 중): %v", next.HTTPSPort, err)
		}
	}
	if err := m.keep(now); err != nil {
		if now.HTTPPort != old.HTTPPort {
			m.Web.Close(false, m.addr(false, now.HTTPPort))
		}
		if next.HTTPSPort != old.HTTPSPort {
			m.Web.Close(true, m.addr(true, next.HTTPSPort))
		}
		return nil, err
	}
	if now.HTTPPort != old.HTTPPort {
		m.Web.Close(false, m.addr(false, old.HTTPPort))
	}
	var out *Pending
	if next.HTTPSPort != old.HTTPSPort {
		tok := make([]byte, 16)
		_, _ = rand.Read(tok) // never fails (crypto/rand)
		p := &pending{next: next, Pending: Pending{Token: hex.EncodeToString(tok), Deadline: time.Now().Add(m.Window), Port: next.HTTPSPort}}
		p.timer = time.AfterFunc(m.Window, func() { _ = m.drop(p.Token, true) })
		m.pending = p
		out = &p.Pending
	}
	// With the lock held: the rules must include the new port before the
	// browser is sent there.
	if err := m.load(m.saved, m.pending); err != nil {
		slog.Error("firewall", "err", err)
	}
	return out, nil
}

// keep saves s to the boot USB and makes it current. Caller holds mu.
func (m *Manager) keep(s Settings) error {
	cfg, err := config.Load(m.ConfigPath, false)
	if err != nil {
		return err
	}
	cfg.Server.Firewall = ""
	if !s.Firewall {
		cfg.Server.Firewall = "off"
	}
	cfg.Server.FirewallAllow = s.Allow
	cfg.Server.Listen = m.addr(false, s.HTTPPort)
	if s.HTTPSPort != 0 {
		cfg.Server.TLSListen = m.addr(true, s.HTTPSPort)
	}
	if err := config.Save(m.ConfigPath, cfg); err != nil {
		return err
	}
	m.saved = s
	if m.OnSaved != nil {
		m.OnSaved(s)
	}
	return nil
}

// Deadline of the pending port change.
func (m *Manager) Deadline(token string) (time.Time, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.pending == nil || m.pending.Token != token {
		return time.Time{}, ErrBadToken
	}
	return m.pending.Deadline, nil
}

// Confirm keeps the new HTTPS port. The request must have come in through
// it: that is the proof that it works for this user.
func (m *Manager) Confirm(token string, via int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.pending
	if p == nil || p.Token != token {
		return ErrBadToken
	}
	if via != p.Port {
		return refuse("새 포트(%d)로 연 화면에서 확인하세요", p.Port)
	}
	old := m.saved.HTTPSPort
	next := m.saved
	next.HTTPSPort = p.Port
	if err := m.keep(next); err != nil {
		return err // still pending: try again, or it reverts
	}
	p.timer.Stop()
	m.pending = nil
	m.Web.Close(true, m.addr(true, old))
	m.Kick()
	return nil
}

// Cancel closes the new port again.
func (m *Manager) Cancel(token string) error { return m.drop(token, false) }

func (m *Manager) drop(token string, timeout bool) error {
	m.mu.Lock()
	p := m.pending
	if p == nil || p.Token != token {
		m.mu.Unlock()
		return ErrBadToken
	}
	p.timer.Stop()
	m.pending = nil
	m.Web.Close(true, m.addr(true, p.Port))
	m.mu.Unlock()
	m.Kick()
	if timeout && m.Notify != nil {
		m.Notify("관리 화면 포트 되돌림", fmt.Sprintf("새 포트 %d 가 확인되지 않아 원래 포트를 계속 씁니다", p.Port))
	}
	return nil
}

// Kick makes Run look at the services now (something changed).
func (m *Manager) Kick() {
	select {
	case m.kick <- struct{}{}:
	default:
	}
}

// Run keeps the firewall in step with the running services.
func (m *Manager) Run(ctx context.Context) {
	t := time.NewTicker(5 * time.Second) // cheap: a few small files in the page cache
	defer t.Stop()
	for {
		m.Reconcile()
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-m.kick:
		}
	}
}

// Reconcile loads the rules when the set of open ports changed. A table
// that is gone was removed at the console ("firewall off once"): it stays
// off until the next start or until the user saves the settings.
func (m *Manager) Reconcile() {
	m.mu.Lock()
	s, p := m.saved, m.pending
	m.mu.Unlock()
	m.rulesMu.Lock()
	skip := m.last != "" && (m.last == m.want(s, p).key() || (s.Firewall && !m.RulesPresent()))
	m.rulesMu.Unlock()
	if skip {
		return
	}
	if err := m.load(s, p); err != nil {
		slog.Error("firewall", "err", err)
	}
}

type rules struct {
	on    bool
	allow []string
	ports firewall.Ports
}

func (r rules) key() string { return fmt.Sprintf("%v %v %v", r.on, r.allow, r.ports) }

func (m *Manager) want(s Settings, p *pending) rules {
	r := rules{on: s.Firewall, allow: s.allow()}
	svcs := append(webServices(s), m.Services()...)
	if p != nil {
		svcs = append(svcs, Service{TCP: []int{p.Port}, Open: true})
	}
	for _, x := range svcs {
		switch {
		case x.Open && x.Forwarded:
			r.ports.ForwardedTCP = append(r.ports.ForwardedTCP, x.TCP...)
			r.ports.ForwardedUDP = append(r.ports.ForwardedUDP, x.UDP...)
		case x.Open:
			r.ports.TCP = append(r.ports.TCP, x.TCP...)
			r.ports.UDP = append(r.ports.UDP, x.UDP...)
		}
	}
	for _, p := range []*[]int{&r.ports.TCP, &r.ports.UDP, &r.ports.ForwardedTCP, &r.ports.ForwardedUDP} {
		slices.Sort(*p)
	}
	return r
}

func (m *Manager) load(s Settings, p *pending) error {
	r := m.want(s, p)
	m.rulesMu.Lock()
	defer m.rulesMu.Unlock()
	if err := m.LoadRules(r.on, r.allow, r.ports); err != nil {
		return err
	}
	m.last = r.key()
	return nil
}
