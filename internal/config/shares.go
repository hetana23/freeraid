package config

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// Share is one SMB share: the pool folder /mnt/user/<Name> —
// docs/ko/design-shares.md.
type Share struct {
	Name    string `yaml:"name"`
	Comment string `yaml:"comment,omitempty"`
	// Access: private (only Users/ReadUsers), public-read (anyone may read,
	// Users may write) or public (anyone may read and write).
	Access    string   `yaml:"access"`
	Users     []string `yaml:"users,omitempty"`      // read and write
	ReadUsers []string `yaml:"read_users,omitempty"` // read only
	// Storage: array (default, /mnt/user/<name>, parity-protected) or cache
	// (/mnt/cache/<name> directly, for data that changes often).
	Storage string `yaml:"storage,omitempty"`
}

// Path is the folder a share serves.
func (s Share) Path() string {
	if s.Storage == "cache" {
		return CacheMount + "/" + s.Name
	}
	return "/mnt/user/" + s.Name
}

// ShareUser is an SMB account. Its password hash lives in the Samba
// smbpasswd file on the boot USB, never in this file.
type ShareUser struct {
	Name string `yaml:"name"`
}

// Share access modes.
const (
	AccessPrivate    = "private"
	AccessPublicRead = "public-read"
	AccessPublic     = "public"
)

var (
	shareNameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)
	userNameRE  = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`)
	// Names Samba treats specially or freeRaid uses itself.
	reservedShares = []string{"global", "homes", "printers", "print$", "ipc$", "system"}
	// Accounts that exist on every Debian system or matter to freeRaid.
	reservedUsers = []string{"root", "nobody", "daemon", "bin", "sys", "sync", "games", "man", "lp", "mail",
		"news", "uucp", "proxy", "www-data", "backup", "list", "irc", "_apt", "messagebus", "systemd-network",
		"systemd-resolve", "systemd-timesync", "sshd", "avahi", "admin", "administrator", "guest", "users", "freeraid"}
)

// ValidShareName reports whether n can name a share (and its pool folder).
func ValidShareName(n string) error {
	if !shareNameRE.MatchString(n) || strings.Contains(n, "..") {
		return fmt.Errorf("share name %q: use letters, digits, _ . - (1-64, starting with a letter or digit)", n)
	}
	if slices.Contains(reservedShares, strings.ToLower(n)) {
		return fmt.Errorf("share name %q is reserved", n)
	}
	return nil
}

// ValidUserName reports whether n can name a share user.
func ValidUserName(n string) error {
	if !userNameRE.MatchString(n) {
		return fmt.Errorf("user name %q: use lowercase letters, digits, _ - (1-32, not starting with a digit)", n)
	}
	if slices.Contains(reservedUsers, n) || strings.HasPrefix(n, "systemd-") {
		return fmt.Errorf("user name %q is reserved", n)
	}
	return nil
}

func validateShares(shares []Share, users []ShareUser) error {
	var errs []error
	known := map[string]bool{}
	for _, u := range users {
		if err := ValidUserName(u.Name); err != nil {
			errs = append(errs, fmt.Errorf("share_users: %w", err))
		} else if known[u.Name] {
			errs = append(errs, fmt.Errorf("share_users: %s is listed twice", u.Name))
		}
		known[u.Name] = true
	}
	seen := map[string]bool{}
	for _, s := range shares {
		if err := ValidShareName(s.Name); err != nil {
			errs = append(errs, fmt.Errorf("shares: %w", err))
		}
		if seen[strings.ToLower(s.Name)] {
			errs = append(errs, fmt.Errorf("shares: %s is listed twice (names are case-insensitive)", s.Name))
		}
		seen[strings.ToLower(s.Name)] = true
		if s.Storage != "" && s.Storage != "array" && s.Storage != "cache" {
			errs = append(errs, fmt.Errorf("shares: %s: storage %q is not array or cache", s.Name, s.Storage))
		}
		switch s.Access {
		case AccessPrivate, AccessPublicRead, AccessPublic:
		default:
			errs = append(errs, fmt.Errorf("shares: %s: access %q is not one of private, public-read, public", s.Name, s.Access))
		}
		// Counted in characters: 200 Korean characters are fine.
		if strings.ContainsAny(s.Comment, "\n\r") || utf8.RuneCountInString(s.Comment) > 200 || !utf8.ValidString(s.Comment) {
			errs = append(errs, fmt.Errorf("shares: %s: comment must be one line of text (max 200 characters)", s.Name))
		}
		for _, u := range append(slices.Clone(s.Users), s.ReadUsers...) {
			if !known[u] {
				errs = append(errs, fmt.Errorf("shares: %s: unknown user %q", s.Name, u))
			}
		}
		for _, u := range s.ReadUsers {
			if slices.Contains(s.Users, u) {
				errs = append(errs, fmt.Errorf("shares: %s: %s is in both users and read_users", s.Name, u))
			}
		}
	}
	return errors.Join(errs...)
}
