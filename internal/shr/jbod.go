package shr

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/freeraid/freeraid/internal/sysexec"
)

// JBOD makes a read-only device of a DSM JBOD: an md "linear" array, whose
// driver newer kernels do not have. The members simply follow each other.
func JBOD(ctx context.Context, run sysexec.Runner, name string, members []string) (dev string, done func(), err error) {
	heads := make([][]byte, len(members))
	for i, p := range members {
		f, err := os.Open(p)
		if err != nil {
			return "", nil, err
		}
		heads[i] = make([]byte, 4096)
		_, err = f.ReadAt(heads[i], 4096) // md metadata 1.2
		if err := errors.Join(err, f.Close()); err != nil {
			return "", nil, err
		}
	}
	table, err := jbodTable(members, heads)
	if err != nil {
		return "", nil, err
	}
	t := &trial{run: run}
	if _, err := t.cmd(ctx, "dmsetup", "create", "--concise", name+",,,ro,"+table); err != nil {
		return "", nil, err
	}
	_, _ = t.cmd(ctx, "udevadm", "settle")
	quiet := context.WithoutCancel(ctx)
	return "/dev/mapper/" + name, func() { _, _ = t.cmd(quiet, "dmsetup", "remove", "--retry", name) }, nil
}

func jbodTable(members []string, heads [][]byte) (string, error) {
	lines := make([]string, len(members))
	sizes := make([]uint64, len(members))
	for i, h := range heads {
		if le.Uint32(h) != 0xa92b4efc || int32(le.Uint32(h[72:])) != -1 {
			return "", fmt.Errorf("%s: JBOD 정보를 읽을 수 없습니다", members[i])
		}
		n, at := int(le.Uint32(h[92:])), 256+2*int(le.Uint32(h[160:]))
		if n != len(members) || at+2 > len(h) {
			return "", fmt.Errorf("JBOD 디스크 %d개가 모두 필요합니다", n)
		}
		role := int(le.Uint16(h[at:]))
		if role >= n || lines[role] != "" || string(h[16:32]) != string(heads[0][16:32]) {
			return "", errors.New("JBOD 디스크의 순서를 알 수 없습니다")
		}
		size := le.Uint64(h[136:])
		if chunk := uint64(le.Uint32(h[88:])); chunk > 0 {
			size -= size % chunk
		}
		sizes[role] = size
		lines[role] = fmt.Sprintf("linear %s %d", members[i], le.Uint64(h[128:]))
	}
	var start uint64
	for i, l := range lines {
		lines[i] = fmt.Sprintf("%d %d %s", start, sizes[i], l)
		start += sizes[i]
	}
	return strings.Join(lines, ","), nil
}
