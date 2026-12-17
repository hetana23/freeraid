package snapraid

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/openraid/openraid/internal/storage"
)

// OpNetCopyIn copies a shared folder of another computer or NAS (SMB) into
// a pool folder — docs/ko/design-migration.md §6.1: no disks to move. The
// share is mounted read-only; the password never goes into the plan (plans
// can be read back), only a token for it kept in memory.
const OpNetCopyIn = "net-copy-in"

// NetCopyParams selects the source share and the destination folder.
type NetCopyParams struct {
	Host   string `json:"host"`  // name or address of the old NAS
	Share  string `json:"share"` // its shared folder
	Folder string `json:"folder"`
	// Login is the token from RememberLogin ("" guest).
	Login string `json:"login,omitempty"`
	// User is shown in the plan (the password is not).
	User string `json:"user,omitempty"`
}

var (
	hostRE  = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]{0,252}[A-Za-z0-9])?$|^\[?[0-9a-fA-F:]+\]?$`)
	shareRE = regexp.MustCompile(`^[^/\\:*?"<>|\x00-\x1f]{1,80}$`)
	// Synology and Windows housekeeping inside shares.
	netExcludes = []string{"--exclude=@eaDir", "--exclude=#recycle", "--exclude=#snapshot", "--exclude=.DS_Store", "--exclude=Thumbs.db"}
)

type netLogin struct {
	user, password string
	until          time.Time
}

// logins keeps passwords for planned network copies (one day at most).
var logins = struct {
	sync.Mutex
	m map[string]netLogin
}{m: map[string]netLogin{}}

// RememberLogin keeps a user and password for a network copy and returns
// the token to put in the plan.
func RememberLogin(user, password string) string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	t := hex.EncodeToString(b)
	logins.Lock()
	defer logins.Unlock()
	for k, l := range logins.m {
		if time.Now().After(l.until) {
			delete(logins.m, k)
		}
	}
	logins.m[t] = netLogin{user, password, time.Now().Add(24 * time.Hour)}
	return t
}

func login(token string) (netLogin, bool) {
	logins.Lock()
	defer logins.Unlock()
	l, ok := logins.m[token]
	return l, ok && time.Now().Before(l.until)
}

// credFile writes a cifs credentials file (0600, in /run) and returns its
// path and a function that removes it.
func (b *Backend) credFile(l netLogin) (string, func(), error) {
	dir := b.root + "/run/openraid/netcopy"
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", nil, err
	}
	f, err := os.CreateTemp(dir, "cred-")
	if err != nil {
		return "", nil, err
	}
	fmt.Fprintf(f, "username=%s\npassword=%s\n", l.user, l.password)
	if err := f.Close(); err != nil {
		os.Remove(f.Name())
		return "", nil, err
	}
	return strings.TrimPrefix(f.Name(), b.root), func() { os.Remove(f.Name()) }, nil
}

func (b *Backend) checkNetCopy(nc NetCopyParams) (dest string, err error) {
	refuse := func(format string, a ...any) (string, error) {
		return "", &storage.RefusedError{Reason: "가져올 수 없습니다: " + fmt.Sprintf(format, a...)}
	}
	mounts, err := b.mounts()
	if err != nil {
		return "", err
	}
	if _, up := mounts[b.layout.Pool.Mount]; !up {
		return refuse("어레이가 정지되어 있습니다 — 먼저 시작하세요")
	}
	if !hostRE.MatchString(nc.Host) {
		return refuse("예전 NAS 의 주소(%q)를 다시 확인하세요 (예: 192.168.0.10)", nc.Host)
	}
	if !shareRE.MatchString(nc.Share) {
		return refuse("공유 폴더 이름 %q 를 쓸 수 없습니다", nc.Share)
	}
	if nc.Login != "" {
		if _, ok := login(nc.Login); !ok {
			return refuse("로그인 정보가 만료되었습니다 — 처음부터 다시 하세요")
		}
	}
	folder := nc.Folder
	if folder == "" {
		folder = "imported-" + nc.Share
	}
	if !folderRE.MatchString(folder) || folder == "." || folder == ".." || folder == "system" {
		return refuse("폴더 이름 %q는 쓸 수 없음 (글자·숫자·공백·_.-() 만, 'system' 제외)", folder)
	}
	return path.Join(b.layout.Pool.Mount, folder), nil
}

func (b *Backend) planNetCopy(params json.RawMessage) (storage.Plan, error) {
	var nc NetCopyParams
	if err := json.Unmarshal(params, &nc); err != nil {
		return storage.Plan{}, &storage.RefusedError{Reason: `params must be {"host": "...", "share": "...", "folder": "..."}`}
	}
	dest, err := b.checkNetCopy(nc)
	if err != nil {
		return storage.Plan{}, err
	}
	who := "손님(guest)"
	if nc.User != "" {
		who = nc.User
	}
	src := fmt.Sprintf(`\\%s\%s`, nc.Host, nc.Share)
	p := storage.Plan{
		Title: fmt.Sprintf("네트워크로 가져오기: %s → %s", src, dest),
		Steps: []storage.Step{
			{Title: fmt.Sprintf("%s 에 %s 로 읽기 전용 연결 — 원본은 바뀌지 않음", src, who)},
			{Title: fmt.Sprintf("모든 파일을 %s 로 복사 (중단해도 다시 실행하면 이어서 진행)", dest)},
			{Title: "연결 끊기"},
		},
		Warnings: []string{
			"복사한 파일은 다음 동기화부터 패리티로 보호됩니다",
			"네트워크 속도에 따라 오래 걸립니다 (1Gbps 에서 1TB 에 약 3시간). 유선 연결을 권장합니다",
			"풀의 여유 공간이 모자라면 복사가 도중에 멈춥니다 — 디스크를 추가한 뒤 다시 실행하면 이어서 복사합니다",
			"시놀로지의 썸네일(@eaDir)·휴지통(#recycle)·스냅샷(#snapshot) 폴더는 건너뜁니다",
		},
	}
	if _, err := os.Stat(b.root + dest); err == nil {
		p.Warnings = append(p.Warnings, fmt.Sprintf("%s 폴더가 이미 있습니다 — 같은 파일은 건너뜁니다. 이름이 같고 내용이 다른 파일은 이름 뒤에 .이전-날짜 를 붙여 남깁니다", dest))
	}
	return p, nil
}

func (b *Backend) applyNetCopy(ctx context.Context, p storage.Plan, report func(storage.Progress)) error {
	var nc NetCopyParams
	if err := json.Unmarshal(p.Params, &nc); err != nil {
		return err
	}
	dest, err := b.checkNetCopy(nc)
	if err != nil {
		return err
	}
	l := netLogin{user: "guest"}
	if nc.Login != "" {
		l, _ = login(nc.Login)
	}
	cred, forget, err := b.credFile(l)
	if err != nil {
		return err
	}
	defer forget()
	host := strings.Trim(nc.Host, "[]")
	mnt := path.Join(importMountRoot, "net-"+regexp.MustCompile(`[^A-Za-z0-9]+`).ReplaceAllString(host+"-"+nc.Share, "_"))
	opts := "ro,credentials=" + cred + ",iocharset=utf8,noserverino,nobrl,file_mode=0444,dir_mode=0555"
	unit := File{Path: path.Join(UnitDir, MountUnitName(mnt)), Content: header + fmt.Sprintf(`[Unit]
Description=OpenRAID network import source (read-only)
DefaultDependencies=no

[Mount]
What=//%s/%s
Where=%s
Type=cifs
Options=%s
`, host, escapeUnitValue(nc.Share), mnt, opts)}
	report(storage.Progress{Indefinite: true, Message: fmt.Sprintf(`\\%s\%s 에 연결하는 중`, host, nc.Share), LogLine: fmt.Sprintf("mount //%s/%s (cifs, read-only) on %s", host, nc.Share, mnt)})
	unmount, err := b.tempMount(ctx, unit, mnt)
	if err != nil {
		return fmt.Errorf("연결하지 못했습니다 — 주소, 공유 폴더 이름, 아이디·비밀번호를 확인하세요 (%w)", err)
	}
	defer unmount()
	if err := os.MkdirAll(b.root+dest, 0o755); err != nil {
		return err
	}
	if err := b.rsyncInto(ctx, nil, mnt, dest, netExcludes, report); err != nil {
		return err
	}
	report(storage.Progress{Percent: 100, Message: "복사 완료 — 동기화하면 보호됩니다", LogLine: "copied to " + dest})
	return nil
}

// escapeUnitValue keeps a share name intact in a unit file: What= takes
// the rest of the line as it is (spaces too) but expands % specifiers.
func escapeUnitValue(s string) string { return strings.ReplaceAll(s, "%", "%%") }

// NetShares lists the shared folders of another computer (smbclient -L).
func (b *Backend) NetShares(ctx context.Context, host, user, password string) ([]string, error) {
	if !hostRE.MatchString(host) {
		return nil, &storage.RefusedError{Reason: "주소를 다시 확인하세요 (예: 192.168.0.10)"}
	}
	l := netLogin{user: user, password: password}
	if user == "" {
		l.user = "guest"
	}
	cred, forget, err := b.credFile(l)
	if err != nil {
		return nil, err
	}
	defer forget()
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	res, err := b.run(ctx, "smbclient", "-g", "-L", "//"+strings.Trim(host, "[]"), "-A", cred)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, line := range strings.Split(string(res.Output), "\n") {
		// Disk|name|comment; IPC$ and admin shares end in $.
		f := strings.Split(line, "|")
		if len(f) >= 2 && f[0] == "Disk" && !strings.HasSuffix(f[1], "$") {
			out = append(out, f[1])
		}
	}
	if len(out) == 0 && res.ExitCode != 0 {
		msg := strings.TrimSpace(string(res.Output))
		switch {
		case strings.Contains(msg, "LOGON_FAILURE") || strings.Contains(msg, "ACCESS_DENIED"):
			return nil, &storage.RefusedError{Reason: "아이디 또는 비밀번호가 틀렸습니다"}
		case strings.Contains(msg, "Connection") || strings.Contains(msg, "NT_STATUS_IO_TIMEOUT") || strings.Contains(msg, "HOST_UNREACHABLE"):
			return nil, &storage.RefusedError{Reason: "그 주소에 연결할 수 없습니다 — 예전 NAS 가 켜져 있고 같은 네트워크에 있는지 확인하세요"}
		}
		return nil, &storage.RefusedError{Reason: "공유 목록을 읽지 못했습니다: " + lastLine(res.Output)}
	}
	return out, nil
}
