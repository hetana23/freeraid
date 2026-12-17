package config

import (
	"errors"
	"fmt"
	"net"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Share is one SMB share: a pool folder, by default /mnt/user/<Name> —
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
	// Folder is the folder served, relative to the pool (or the SSD pool),
	// e.g. "data/movie". Empty: the folder named like the share. The name
	// is what Windows shows; renaming a share keeps its folder.
	Folder string `yaml:"folder,omitempty"`
	// Recycle keeps files deleted over SMB in the share's #recycle folder
	// (as Synology does) for RecycleDays days (0: 30).
	Recycle     bool `yaml:"recycle,omitempty"`
	RecycleDays int  `yaml:"recycle_days,omitempty"`
	// TimeMachine offers the share to Macs as a Time Machine backup disk,
	// limited to TimeMachineGB (0: no limit).
	TimeMachine   bool `yaml:"time_machine,omitempty"`
	TimeMachineGB int  `yaml:"time_machine_gb,omitempty"`
	// NFS also exports the share over NFS (Linux, media players): "" off,
	// "ro" or "rw". NFS has no passwords, so NFSHosts limits who may
	// mount (addresses or networks; empty: the local networks).
	NFS      string   `yaml:"nfs,omitempty"`
	NFSHosts []string `yaml:"nfs_hosts,omitempty"`
	// Disks get the share's folder so new files go there (the pool's
	// path-preserving policy); empty: the pool decides. Array shares only.
	Disks []string `yaml:"disks,omitempty"`
}

// RecycleFolder is the recycle bin inside a share (Synology's name, so a
// moved Synology disk's bins stay where they are).
const RecycleFolder = "#recycle"

// DefaultRecycleDays is how long deleted files stay in the bin.
const DefaultRecycleDays = 30

// KeepDays is RecycleDays with its default.
func (s Share) KeepDays() int {
	if s.RecycleDays <= 0 {
		return DefaultRecycleDays
	}
	return s.RecycleDays
}

// Dir is the share's folder relative to the pool (or the SSD pool).
func (s Share) Dir() string {
	if s.Folder != "" {
		return s.Folder
	}
	return s.Name
}

// Path is the folder a share serves.
func (s Share) Path() string {
	if s.Storage == "cache" {
		return CacheMount + "/" + s.Dir()
	}
	return "/mnt/user/" + s.Dir()
}

var diskNameRE = regexp.MustCompile(`^disk[1-9][0-9]?$`)

// Top-level folders a share may not serve: OpenRAID's own (apps, VMs)
// and Synology's internal ones (@appstore, @docker ...).
var (
	reservedArrayFolders = []string{"system"}
	reservedCacheFolders = []string{"appdata", "system", "domains", "isos"}
)

// ValidShareFolder reports whether f can be a share's folder: a clean
// relative path inside the pool, without hidden or reserved folders.
func ValidShareFolder(f, storage string) error {
	bad := func(why string) error { return fmt.Errorf("folder %q: %s", f, why) }
	if f == "" || len(f) > 1024 || !utf8.ValidString(f) {
		return bad("1-1024 characters")
	}
	if strings.HasPrefix(f, "/") || path.Clean(f) != f {
		return bad("a folder inside the shares, like data/movie")
	}
	parts := strings.Split(f, "/")
	for _, p := range parts {
		if p == "." || p == ".." || len(p) > 255 || strings.ContainsFunc(p, unicode.IsControl) {
			return bad("a folder inside the shares, like data/movie")
		}
		if strings.HasPrefix(p, ".") {
			return bad("hidden folders cannot be shared")
		}
	}
	reserved := reservedArrayFolders
	if storage == "cache" {
		reserved = reservedCacheFolders
	}
	if slices.Contains(reserved, strings.ToLower(parts[0])) || strings.HasPrefix(parts[0], "@") {
		return bad("a system folder cannot be shared")
	}
	return nil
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
	// Names Samba treats specially or OpenRAID uses itself.
	reservedShares = []string{"global", "homes", "printers", "print$", "ipc$", "system"}
	// Accounts that exist on every Debian system or matter to OpenRAID.
	reservedUsers = []string{"root", "nobody", "daemon", "bin", "sys", "sync", "games", "man", "lp", "mail",
		"news", "uucp", "proxy", "www-data", "backup", "list", "irc", "_apt", "messagebus", "systemd-network",
		"systemd-resolve", "systemd-timesync", "sshd", "avahi", "admin", "administrator", "guest", "users", "openraid", "openraid-guest", "freeraid", "freeraid-guest"}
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
		if s.Folder != "" {
			if err := ValidShareFolder(s.Folder, s.Storage); err != nil {
				errs = append(errs, fmt.Errorf("shares: %s: %w", s.Name, err))
			}
		}
		for _, d := range s.Disks {
			if !diskNameRE.MatchString(d) {
				errs = append(errs, fmt.Errorf("shares: %s: disks: %q is not a data disk", s.Name, d))
			}
		}
		if len(s.Disks) > 0 && s.Storage == "cache" {
			errs = append(errs, fmt.Errorf("shares: %s: disks are for array shares", s.Name))
		}
		if s.NFS != "" && s.NFS != "ro" && s.NFS != "rw" {
			errs = append(errs, fmt.Errorf("shares: %s: nfs must be ro or rw", s.Name))
		}
		for _, h := range s.NFSHosts {
			if net.ParseIP(h) == nil {
				if _, _, err := net.ParseCIDR(h); err != nil {
					errs = append(errs, fmt.Errorf("shares: %s: nfs_hosts: %q is not an address or network", s.Name, h))
				}
			}
		}
		if s.TimeMachineGB < 0 || s.TimeMachineGB > 1<<20 {
			errs = append(errs, fmt.Errorf("shares: %s: time_machine_gb must be 0..1048576", s.Name))
		}
		if s.RecycleDays < 0 || s.RecycleDays > 3650 {
			errs = append(errs, fmt.Errorf("shares: %s: recycle_days must be 1..3650", s.Name))
		}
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
