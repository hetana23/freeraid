package notify

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/smtp"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Channel is one destination. Exactly one of the type sections is used.
type Channel struct {
	Name     string    `yaml:"name" json:"name"`
	Type     string    `yaml:"type" json:"type"` // email | telegram | discord | webhook | gotify | pushover
	Enabled  bool      `yaml:"enabled" json:"enabled"`
	Email    *Email    `yaml:"email,omitempty" json:"email,omitempty"`
	Telegram *Telegram `yaml:"telegram,omitempty" json:"telegram,omitempty"`
	Discord  *Discord  `yaml:"discord,omitempty" json:"discord,omitempty"`
	Webhook  *Webhook  `yaml:"webhook,omitempty" json:"webhook,omitempty"`
	Gotify   *Gotify   `yaml:"gotify,omitempty" json:"gotify,omitempty"`
	Pushover *Pushover `yaml:"pushover,omitempty" json:"pushover,omitempty"`
}

// Webhook posts the event as JSON to any URL (Home Assistant, n8n, ...):
// {"host","title","message","level","time","id"}.
type Webhook struct {
	URL string `yaml:"url" json:"url"` // secret (may carry a token)
}

// Gotify sends to a self-hosted Gotify server with an app token.
type Gotify struct {
	Server string `yaml:"server" json:"server"` // https://gotify.example.com
	Token  string `yaml:"token" json:"token"`   // secret
}

// Pushover sends to the Pushover app.
type Pushover struct {
	User  string `yaml:"user" json:"user"`   // user key
	Token string `yaml:"token" json:"token"` // application token, secret
}

// pushoverAPI is Pushover's message endpoint (tests replace it).
var pushoverAPI = "https://api.pushover.net/1/messages.json"

// Email is SMTP with STARTTLS (587), implicit TLS (465) or none (25, LAN relays).
type Email struct {
	Host     string   `yaml:"host" json:"host"`
	Port     int      `yaml:"port" json:"port"`
	Security string   `yaml:"security" json:"security"` // starttls | tls | none
	Username string   `yaml:"username,omitempty" json:"username,omitempty"`
	Password string   `yaml:"password,omitempty" json:"password,omitempty"` // secret
	From     string   `yaml:"from" json:"from"`
	To       []string `yaml:"to" json:"to"`
}

// Telegram sends through a bot to one chat.
type Telegram struct {
	Token  string `yaml:"token" json:"token"` // secret
	ChatID string `yaml:"chat_id" json:"chatId"`
}

// Discord posts to a channel webhook.
type Discord struct {
	Webhook string `yaml:"webhook" json:"webhook"` // secret (the URL is the credential)
}

// Mask is what the API shows instead of a stored secret.
const Mask = "********"

// Validate checks a channel's settings.
func (c Channel) Validate() error {
	if c.Name == "" || len(c.Name) > 40 || strings.ContainsAny(c.Name, "\n\r") {
		return errors.New("알림 이름은 1~40자 한 줄")
	}
	switch c.Type {
	case "email":
		e := c.Email
		if e == nil || e.Host == "" || e.From == "" || len(e.To) == 0 {
			return errors.New("메일: 서버, 보내는 주소, 받는 주소가 필요합니다")
		}
		if e.Security != "starttls" && e.Security != "tls" && e.Security != "none" {
			return errors.New("메일: 보안 방식은 starttls, tls, none 중 하나")
		}
		for _, a := range append([]string{e.From}, e.To...) {
			if !strings.Contains(a, "@") || strings.ContainsAny(a, "\r\n<>") {
				return fmt.Errorf("메일 주소 %q 가 올바르지 않습니다", a)
			}
		}
	case "telegram":
		if c.Telegram == nil || c.Telegram.Token == "" || c.Telegram.ChatID == "" {
			return errors.New("텔레그램: 봇 토큰과 채팅 ID 가 필요합니다")
		}
	case "discord":
		if c.Discord == nil || !strings.HasPrefix(c.Discord.Webhook, "https://") {
			return errors.New("디스코드: https 로 시작하는 웹훅 주소가 필요합니다")
		}
	case "webhook":
		if c.Webhook == nil || !httpURL(c.Webhook.URL) {
			return errors.New("웹훅: http:// 또는 https:// 로 시작하는 주소가 필요합니다")
		}
	case "gotify":
		if c.Gotify == nil || !httpURL(c.Gotify.Server) || c.Gotify.Token == "" {
			return errors.New("Gotify: 서버 주소(http/https)와 앱 토큰이 필요합니다")
		}
	case "pushover":
		if c.Pushover == nil || c.Pushover.User == "" || c.Pushover.Token == "" {
			return errors.New("Pushover: 사용자 키와 앱 토큰이 필요합니다")
		}
	default:
		return fmt.Errorf("알 수 없는 알림 종류 %q", c.Type)
	}
	return nil
}

// Masked returns a copy with secrets replaced by Mask (for the API).
func (c Channel) Masked() Channel {
	m := c
	if c.Email != nil {
		e := *c.Email
		if e.Password != "" {
			e.Password = Mask
		}
		m.Email = &e
	}
	if c.Telegram != nil {
		t := *c.Telegram
		t.Token = Mask
		m.Telegram = &t
	}
	if c.Discord != nil {
		d := *c.Discord
		d.Webhook = Mask
		m.Discord = &d
	}
	if c.Webhook != nil {
		w := *c.Webhook
		w.URL = Mask
		m.Webhook = &w
	}
	if c.Gotify != nil {
		g := *c.Gotify
		g.Token = Mask
		m.Gotify = &g
	}
	if c.Pushover != nil {
		p := *c.Pushover
		p.Token = Mask
		m.Pushover = &p
	}
	return m
}

func httpURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

// keepSecrets copies stored secrets into c where the API sent Mask back.
func (c *Channel) keepSecrets(old Channel) {
	if c.Email != nil && c.Email.Password == Mask && old.Email != nil {
		c.Email.Password = old.Email.Password
	}
	if c.Telegram != nil && c.Telegram.Token == Mask && old.Telegram != nil {
		c.Telegram.Token = old.Telegram.Token
	}
	if c.Discord != nil && c.Discord.Webhook == Mask && old.Discord != nil {
		c.Discord.Webhook = old.Discord.Webhook
	}
	if c.Webhook != nil && c.Webhook.URL == Mask && old.Webhook != nil {
		c.Webhook.URL = old.Webhook.URL
	}
	if c.Gotify != nil && c.Gotify.Token == Mask && old.Gotify != nil {
		c.Gotify.Token = old.Gotify.Token
	}
	if c.Pushover != nil && c.Pushover.Token == Mask && old.Pushover != nil {
		c.Pushover.Token = old.Pushover.Token
	}
}

// sender delivers one event.
type sender struct {
	http        *http.Client
	telegramAPI string // https://api.telegram.org (tests replace it)
	// smtpDial is replaceable in tests.
	smtpSend func(addr string, security string, auth smtp.Auth, host, from string, to []string, msg []byte) error
}

func newSender() *sender {
	return &sender{http: &http.Client{Timeout: 15 * time.Second}, smtpSend: sendMail, telegramAPI: "https://api.telegram.org"}
}

func (s *sender) send(ctx context.Context, c Channel, host string, e Event) error {
	title := fmt.Sprintf("[%s] %s", host, e.Title)
	switch c.Type {
	case "telegram":
		body, _ := json.Marshal(map[string]any{"chat_id": c.Telegram.ChatID, "text": title + "\n" + e.Message, "disable_web_page_preview": true})
		return s.post(ctx, s.telegramAPI+"/bot"+c.Telegram.Token+"/sendMessage", "application/json", body, nil)
	case "discord":
		body, _ := json.Marshal(map[string]any{"content": "**" + title + "**\n" + e.Message})
		return s.post(ctx, c.Discord.Webhook, "application/json", body, nil)
	case "webhook":
		body, _ := json.Marshal(map[string]any{"host": host, "title": e.Title, "message": e.Message, "level": e.Level, "time": e.Time, "id": e.ID})
		return s.post(ctx, c.Webhook.URL, "application/json", body, nil)
	case "gotify":
		body, _ := json.Marshal(map[string]any{"title": title, "message": e.Message, "priority": map[Level]int{LevelInfo: 2, LevelWarning: 5, LevelError: 8}[e.Level]})
		return s.post(ctx, strings.TrimRight(c.Gotify.Server, "/")+"/message", "application/json", body, map[string]string{"X-Gotify-Key": c.Gotify.Token})
	case "pushover":
		form := url.Values{"token": {c.Pushover.Token}, "user": {c.Pushover.User}, "title": {title}, "message": {e.Message}}
		if e.Level == LevelError {
			form.Set("priority", "1")
		}
		return s.post(ctx, pushoverAPI, "application/x-www-form-urlencoded", []byte(form.Encode()), nil)
	case "email":
		m := c.Email
		port := m.Port
		if port == 0 {
			port = map[string]int{"starttls": 587, "tls": 465, "none": 25}[m.Security]
		}
		var auth smtp.Auth
		if m.Username != "" {
			auth = smtp.PlainAuth("", m.Username, m.Password, m.Host)
		}
		msg := fmt.Sprintf("From: %s\r\nTo: %s\r\nSubject: %s\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\nContent-Transfer-Encoding: 8bit\r\nDate: %s\r\n\r\n%s\r\n",
			m.From, strings.Join(m.To, ", "), encodeHeader(title), e.Time.Format(time.RFC1123Z), e.Message)
		return s.smtpSend(net.JoinHostPort(m.Host, strconv.Itoa(port)), m.Security, auth, m.Host, m.From, m.To, []byte(msg))
	}
	return fmt.Errorf("unknown channel type %q", c.Type)
}

func (s *sender) post(ctx context.Context, u, ctype string, body []byte, headers map[string]string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", ctype)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := s.http.Do(req)
	if err != nil {
		return redact(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	return nil
}

// redact keeps tokens in URLs (Telegram, Discord) out of error messages.
func redact(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return fmt.Errorf("%s: %v", ue.Op, ue.Err)
	}
	return err
}

// encodeHeader makes a UTF-8 header value safe (RFC 2047).
func encodeHeader(s string) string {
	for _, r := range s {
		if r > 127 {
			return "=?UTF-8?B?" + base64Std(s) + "?="
		}
	}
	return s
}

func sendMail(addr, security string, auth smtp.Auth, host, from string, to []string, msg []byte) error {
	d := net.Dialer{Timeout: 15 * time.Second}
	var conn net.Conn
	var err error
	if security == "tls" {
		conn, err = tls.DialWithDialer(&d, "tcp", addr, &tls.Config{ServerName: host})
	} else {
		conn, err = d.Dial("tcp", addr)
	}
	if err != nil {
		return err
	}
	_ = conn.SetDeadline(time.Now().Add(30 * time.Second))
	c, err := smtp.NewClient(conn, host)
	if err != nil {
		conn.Close()
		return err
	}
	defer c.Close()
	if security == "starttls" {
		if err := c.StartTLS(&tls.Config{ServerName: host}); err != nil {
			return err
		}
	}
	if auth != nil {
		if err := c.Auth(auth); err != nil {
			return err
		}
	}
	if err := c.Mail(from); err != nil {
		return err
	}
	for _, t := range to {
		if err := c.Rcpt(t); err != nil {
			return err
		}
	}
	w, err := c.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write(msg); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return c.Quit()
}
