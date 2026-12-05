package auth

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Login is one sign-in, or wrong passwords in a row from one address.
type Login struct {
	Time    time.Time `json:"time"`
	Address string    `json:"address"`
	Via     string    `json:"via"` // web, recovery, ssh
	OK      bool      `json:"ok"`
	Count   int       `json:"count"`
}

const (
	keepLogins = 200
	inARow     = time.Hour
	// tellAfter is how many wrong tries in a row are worth a notification.
	tellAfter = 5
)

// Logins remembers who signed in. Names are not kept: people type their
// password into the name field.
type Logins struct {
	OnRepeated func(Login) // wrong tries in a row; may be nil

	mu     sync.Mutex
	path   string // on the array
	list   []Login
	loaded bool
	dirty  bool
}

// NewLogins keeps the list in path once its folder exists (the array is up).
func NewLogins(path string) *Logins { return &Logins{path: path} }

// Add records one try.
func (l *Logins) Add(x Login) {
	x.Count = 1
	l.mu.Lock()
	l.dirty = true
	merged := false
	if !x.OK {
		for i, p := range l.list {
			if p.Address != x.Address || p.Via != x.Via {
				continue
			}
			if !p.OK && x.Time.Sub(p.Time) < inARow {
				x.Count += p.Count
				l.list = append(l.list[:i], l.list[i+1:]...)
				merged = true
			}
			break
		}
	}
	l.list = append([]Login{x}, l.list...)
	if len(l.list) > keepLogins {
		l.list = l.list[:keepLogins]
	}
	l.mu.Unlock()
	if merged && x.Count == tellAfter && l.OnRepeated != nil {
		l.OnRepeated(x)
	}
}

// List returns the newest first.
func (l *Logins) List() []Login {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.load()
	return append([]Login{}, l.list...)
}

func (l *Logins) load() {
	if l.loaded || l.path == "" {
		return
	}
	b, err := os.ReadFile(l.path)
	if err != nil {
		if _, e := os.Stat(filepath.Dir(l.path)); e == nil && os.IsNotExist(err) {
			l.loaded = true
		}
		return
	}
	l.loaded = true
	var old []Login
	if json.Unmarshal(b, &old) == nil {
		l.list = append(l.list, old...)
		if len(l.list) > keepLogins {
			l.list = l.list[:keepLogins]
		}
	}
}

// Save writes what is new. Not on every try: a wrong password must not cost
// a disk write each.
func (l *Logins) Save() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.load()
	if !l.dirty || !l.loaded {
		return
	}
	b, err := json.Marshal(l.list)
	if err != nil {
		return
	}
	tmp := l.path + ".tmp"
	if os.WriteFile(tmp, b, 0o600) == nil && os.Rename(tmp, l.path) == nil {
		l.dirty = false
	}
}
