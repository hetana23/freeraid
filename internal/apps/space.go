package apps

import (
	"cmp"
	"context"
	"errors"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// Disk space the apps use, and the NAS folders an app can be given.

// UserRoot is where the shares are.
var UserRoot = "/mnt/user"

// Space is what Docker takes, in bytes.
type Space struct {
	Images  int64  `json:"images"`
	Unused  int64  `json:"unused"` // part of Images no app needs
	AppData int64  `json:"appData"`
	Logs    int64  `json:"logs"`
	Where   string `json:"where"` // the apps' own folders
}

// Space measures it (walks the appdata folder).
func (m *Manager) Space(ctx context.Context) (Space, error) {
	p, err := m.Locate()
	if err != nil {
		return Space{}, err
	}
	s := Space{Where: p.AppData}
	if m.engineUp(ctx) {
		if s.Images, s.Unused, err = m.Engine.ImageUsage(ctx); err != nil {
			return s, err
		}
	}
	s.AppData = m.du(ctx, p.AppData)
	s.Logs = m.du(ctx, filepath.Join(p.DataRoot, "containers"))
	return s, nil
}

func (m *Manager) du(ctx context.Context, dir string) int64 {
	res, err := m.Run(ctx, "du", "-skx", dir)
	if err != nil {
		return 0
	}
	// Files that vanish meanwhile make du fail; the total is still last.
	lines := strings.Split(strings.TrimSpace(string(res.Output)), "\n")
	kb, _, _ := strings.Cut(lines[len(lines)-1], "\t")
	n, _ := strconv.ParseInt(kb, 10, 64)
	return n * 1024
}

// Prune deletes images no app uses. Not during an operation: an update
// needs the old image to go back to.
func (m *Manager) Prune(ctx context.Context) error {
	m.mu.Lock()
	busy := len(m.ops) > 0
	m.mu.Unlock()
	if busy {
		return &RefusedError{Reason: "앱 작업이 끝난 뒤에 정리할 수 있습니다"}
	}
	if !m.engineUp(ctx) {
		return &RefusedError{Reason: "Docker 엔진이 돌고 있지 않습니다"}
	}
	return m.Engine.PruneImages(ctx)
}

// nasFolder is how the app list names a folder: "" for the app's own one,
// "media/movies" in a share, the full path elsewhere.
func nasFolder(p Paths, name, src string) string {
	own := filepath.Join(p.AppData, name)
	if src == own || strings.HasPrefix(src, own+"/") {
		return ""
	}
	if s, ok := strings.CutPrefix(src, UserRoot+"/"); ok {
		return s
	}
	return src
}

// SubFolders lists the folders in a folder of the shares (dir "": the
// shares themselves). os.Root keeps it inside them, symlinks included.
func SubFolders(dir string) ([]string, error) { return SubFoldersIn(UserRoot, dir) }

// SubFoldersIn is SubFolders for another top folder (the SSD pool).
func SubFoldersIn(top, dir string) ([]string, error) {
	root, err := os.OpenRoot(top)
	if err != nil {
		return nil, &RefusedError{Reason: "어레이가 시작되지 않았습니다"}
	}
	defer root.Close()
	f, err := root.Open(path.Clean("./" + dir))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	defer f.Close()
	entries, err := f.ReadDir(-1)
	if err != nil {
		return nil, err
	}
	out := []string{}
	for _, e := range entries {
		if e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
			out = append(out, e.Name())
		}
	}
	// File.ReadDir keeps the file system's order: sort, ignoring case.
	slices.SortFunc(out, func(a, b string) int {
		return cmp.Or(strings.Compare(strings.ToLower(a), strings.ToLower(b)), strings.Compare(a, b))
	})
	return out, nil
}
