package update

import (
	"os"

	"golang.org/x/sys/unix"
)

// syncFS flushes the boot USB's filesystem (FAT: data, FAT and directory
// entries) so a power loss leaves either the old or the new state.
func syncFS(dir string) {
	f, err := os.Open(dir)
	if err != nil {
		return
	}
	defer f.Close()
	_ = unix.Syncfs(int(f.Fd()))
}
