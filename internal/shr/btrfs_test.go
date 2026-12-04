package shr

import (
	"bytes"
	"compress/gzip"
	"hash/crc32"
	"io"
	"math/rand/v2"
	"os"
	"testing"
)

type mem []byte

func (m mem) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 || off+int64(len(p)) > int64(len(m)) {
		return 0, io.EOF
	}
	return copy(p, m[off:]), nil
}
func (m mem) WriteAt(p []byte, off int64) (int, error) { return copy(m[off:], p), nil }

// volume is a 128 MB btrfs (mkfs.btrfs -m dup), gzipped twice because it is nearly all zeros.
func volume(t *testing.T) mem {
	t.Helper()
	f, err := os.Open("testdata/btrfs.img.gz.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	a, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	z, err := gzip.NewReader(a)
	if err != nil {
		t.Fatal(err)
	}
	d, err := io.ReadAll(z)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// setFlags does what Synology's kernel does: unknown flags on subvolumes and inodes.
func setFlags(t *testing.T, d mem) (roots, inodes int) {
	t.Helper()
	ns := int(le.Uint32(d[superAt+148:]))
	fsid := d[superAt+32 : superAt+48]
	// Only blocks in use: mkfs leaves old copies behind. Both trees are one leaf.
	live := map[uint64]bool{le.Uint64(d[superAt+80:]): true}
	b := &btrfs{dev: d, nodeSize: ns, seen: map[uint64]bool{}}
	if _, err := b.addChunk(le.Uint64(d[superAt+811+9:]), d[superAt+811+17:superAt+4096]); err != nil {
		t.Fatal(err)
	}
	chunks := func(k key, item []byte) (bool, error) {
		if k.typ == 228 {
			_, err := b.addChunk(k.offset, item)
			return false, err
		}
		return false, nil
	}
	if err := b.walk(le.Uint64(d[superAt+88:]), chunks); err != nil {
		t.Fatal(err)
	}
	if err := b.walk(le.Uint64(d[superAt+80:]), func(k key, item []byte) (bool, error) {
		if k.typ == keyRootItem && k.id == 5 {
			live[le.Uint64(item[176:])] = true
		}
		return false, nil
	}); err != nil {
		t.Fatal(err)
	}
	for p := 0; p+ns <= len(d); p += 4096 {
		if p == superAt || !bytes.Equal(d[p+32:p+48], fsid) || d[p+100] != 0 || !live[le.Uint64(d[p+48:])] || crc32.Checksum(d[p+32:p+ns], castagnoli) != le.Uint32(d[p:]) {
			continue
		}
		n := d[p : p+ns]
		for i := range int(le.Uint32(n[96:])) {
			h := headerLen + 25*i
			item := n[headerLen+int(le.Uint32(n[h+17:])):]
			switch owner := le.Uint64(n[88:]); {
			case owner == 1 && n[h+8] == keyRootItem && le.Uint64(n[h:]) == 5:
				le.PutUint64(item[208:], le.Uint64(item[208:])|0x400000000)
				roots++
			case owner == 5 && n[h+8] == keyInodeItem:
				le.PutUint64(item[64:], le.Uint64(item[64:])|0x40000000)
				inodes++
			}
		}
		le.PutUint32(n, crc32.Checksum(n[32:], castagnoli))
	}
	return
}

func TestClearFlags(t *testing.T) {
	want := volume(t)
	d := bytes.Clone(want)
	if r, i := setFlags(t, d); r == 0 || i == 0 || bytes.Equal(d, want) {
		t.Fatalf("test volume: %d roots, %d inodes", r, i)
	}
	got, err := ClearFlags(mem(d))
	if err != nil {
		t.Fatal(err)
	}
	if got.Roots != 1 || got.Inodes == 0 || got.Trees == 0 || got.Dirty {
		t.Errorf("fixed = %+v", got)
	}
	// Every copy of every block is back to what mainline btrfs wrote.
	if !bytes.Equal(d, want) {
		t.Error("the volume differs from the original")
	}
}

func TestClearFlagsLeavesOthersAlone(t *testing.T) {
	want := volume(t)
	d := bytes.Clone(want)
	if got, err := ClearFlags(mem(d)); err != nil || got.Leaves != 0 || !bytes.Equal(d, want) {
		t.Errorf("a plain volume was changed: %+v %v", got, err)
	}
	if _, err := ClearFlags(make(mem, 1<<20)); err == nil {
		t.Error("an empty disk was accepted")
	}
}

// Whatever is damaged, ClearFlags neither crashes nor writes anything but
// flags and checksums.
func TestClearFlagsOnDamagedVolumes(t *testing.T) {
	orig := volume(t)
	setFlags(t, orig)
	// The blocks that matter: everything in the first copy of the metadata.
	var used []int
	for p := 0; p+4096 <= len(orig); p += 4096 {
		if !bytes.Equal(orig[p:p+4096], make([]byte, 4096)) {
			used = append(used, p)
		}
	}
	r := rand.New(rand.NewPCG(1, 2))
	d := append(mem(nil), orig...)
	ns := int(le.Uint32(orig[superAt+148:]))
	fixed, refused := 0, 0
	for range 4000 {
		for range 1 + r.IntN(40) {
			at := used[r.IntN(len(used))] + r.IntN(4096)
			n := min(1+r.IntN(8), len(d)-at)
			for i := range n {
				d[at+i] = byte(r.Uint32())
			}
			if r.IntN(2) == 0 { // with a matching checksum, as if the kernel had written it
				b := at &^ (ns - 1)
				le.PutUint32(d[b:], crc32.Checksum(d[b+32:b+ns], castagnoli))
			}
		}
		w := &recorder{mem: d, t: t}
		if _, err := ClearFlags(w); err != nil {
			refused++
		} else {
			fixed++
		}
		for _, p := range used {
			copy(d[p:p+4096], orig[p:p+4096])
		}
	}
	t.Logf("%d volumes fixed, %d refused", fixed, refused)
}

// recorder checks every write: a tree block, the same but for a few bits.
type recorder struct {
	mem
	t *testing.T
}

func (r *recorder) WriteAt(p []byte, off int64) (int, error) {
	if off < 0 || off+int64(len(p)) > int64(len(r.mem)) {
		r.t.Fatalf("write outside the volume at %d", off)
	}
	old := r.mem[off : off+int64(len(p))]
	if le.Uint64(p[48:]) != le.Uint64(old[48:]) && crc32.Checksum(old[32:], castagnoli) == le.Uint32(old) {
		r.t.Fatalf("a healthy block at %d replaced by another one", off)
	}
	set := 0
	for i := 32; i < len(p); i++ {
		if p[i]&^old[i] != 0 {
			set++
		}
	}
	if set > 0 && crc32.Checksum(old[32:], castagnoli) == le.Uint32(old) {
		r.t.Fatalf("bits were set at %d", off)
	}
	return r.mem.WriteAt(p, off)
}
