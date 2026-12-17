package vms

import (
	"cmp"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/openraid/openraid/internal/config"
)

// ISORoots are where an image already on the NAS may be used from, without
// copying it: the shares (HDD) and the SSD pool.
var ISORoots = map[string]string{"user": "/mnt/user", "cache": config.CacheMount}

// ISO is an installation image in the isos folder. Link is set when it is a
// link to a file elsewhere on the NAS (deleting it leaves that file alone).
type ISO struct {
	Name    string `json:"name"`
	Size    int64  `json:"size"`
	Link    string `json:"link,omitempty"`
	Missing bool   `json:"missing,omitempty"` // the linked file is gone
}

// ISOFolder is one folder of a root, for picking an image.
type ISOFolder struct {
	Folders []string  `json:"folders"`
	Files   []ISOFile `json:"files"`
}

// ISOFile is an image in an ISOFolder.
type ISOFile struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
}

// ISOs lists the installation images.
func (m *Manager) ISOs() ([]ISO, error) {
	p, err := m.Locate()
	if err != nil {
		return nil, refuse("%s", err)
	}
	out := []ISO{}
	entries, _ := os.ReadDir(p.ISOs)
	for _, e := range entries {
		if e.IsDir() || !isoRE.MatchString(e.Name()) || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		iso := ISO{Name: e.Name()}
		full := filepath.Join(p.ISOs, e.Name())
		if e.Type()&fs.ModeSymlink != 0 {
			iso.Link, _ = os.Readlink(full)
		}
		if st, err := os.Stat(full); err == nil {
			iso.Size = st.Size()
		} else {
			iso.Missing = true
		}
		out = append(out, iso)
	}
	return out, nil
}

// BrowseISOs lists the folders and images in a folder of a root ("user" or
// "cache"). os.Root keeps it inside the root, symlinks included.
func BrowseISOs(root, dir string) (ISOFolder, error) {
	r, err := openISORoot(root)
	if err != nil {
		return ISOFolder{}, err
	}
	defer r.Close()
	f, err := r.Open(path.Clean("./" + dir))
	if err != nil {
		return ISOFolder{}, refuse("폴더를 열지 못했습니다: %s", dir)
	}
	defer f.Close()
	entries, err := f.ReadDir(-1)
	if err != nil {
		return ISOFolder{}, refuse("폴더가 아닙니다: %s", dir)
	}
	out := ISOFolder{Folders: []string{}, Files: []ISOFile{}}
	for _, e := range entries {
		n := e.Name()
		if strings.HasPrefix(n, ".") || strings.HasPrefix(n, "@") || strings.HasPrefix(n, "#") {
			continue // hidden, and Synology's own folders
		}
		info, err := r.Stat(path.Join(path.Clean("./"+dir), n)) // follows links, inside the root
		switch {
		case err != nil:
		case info.IsDir():
			out.Folders = append(out.Folders, n)
		case info.Mode().IsRegular() && strings.EqualFold(path.Ext(n), ".iso"):
			out.Files = append(out.Files, ISOFile{Name: n, Size: info.Size()})
		}
	}
	// File.ReadDir returns the folder's own order, which differs between
	// file systems: sort by name, ignoring case, as file managers do.
	byName := func(a, b string) int {
		return cmp.Or(strings.Compare(strings.ToLower(a), strings.ToLower(b)), strings.Compare(a, b))
	}
	slices.SortFunc(out.Folders, byName)
	slices.SortFunc(out.Files, func(a, b ISOFile) int { return byName(a.Name, b.Name) })
	return out, nil
}

func openISORoot(root string) (*os.Root, error) {
	top, ok := ISORoots[root]
	if !ok {
		return nil, refuse("위치를 다시 고르세요")
	}
	r, err := os.OpenRoot(top)
	if err != nil {
		if root == "cache" {
			return nil, refuse("SSD 풀이 없습니다")
		}
		return nil, refuse("어레이가 시작되지 않았습니다")
	}
	return r, nil
}

// LinkISO makes an image already on the NAS usable for VMs: a link to it in
// the isos folder, named like the file. Nothing is copied or changed there.
func (m *Manager) LinkISO(root, file string) (string, error) {
	p, err := m.ready()
	if err != nil {
		return "", err
	}
	r, err := openISORoot(root)
	if err != nil {
		return "", err
	}
	defer r.Close()
	rel := path.Clean("./" + file)
	info, err := r.Stat(rel)
	if err != nil || !info.Mode().IsRegular() || !strings.EqualFold(path.Ext(rel), ".iso") {
		return "", refuse("ISO 파일(.iso)을 고르세요")
	}
	target := filepath.Join(ISORoots[root], filepath.FromSlash(rel))
	if filepath.Dir(target) == filepath.Clean(p.ISOs) {
		return "", refuse("이미 ISO 목록에 있는 파일입니다")
	}
	base := path.Base(rel)
	name := strings.TrimSuffix(base, path.Ext(base)) + ".iso"
	if !isoRE.MatchString(name) || strings.HasPrefix(name, ".") {
		return "", refuse("파일 이름에 쉼표가 있거나 너무 길어 쓸 수 없습니다 — 이름을 바꾼 뒤 다시 고르세요")
	}
	if err := m.mkdir(p.ISOs); err != nil {
		return "", err
	}
	if err := os.Symlink(target, filepath.Join(p.ISOs, name)); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return "", refuse("같은 이름의 ISO %s 가 이미 있습니다", name)
		}
		return "", err
	}
	return name, nil
}
