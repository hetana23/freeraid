// Package shr opens a Synology SHR disk without changing it
// (docs/ko/design-migration.md §5).
package shr

import (
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
)

// Synology's btrfs sets flags the mainline kernel does not know. Its tree
// checker then refuses the whole volume, even read-only. These are the flags
// Linux 6.12 accepts (BTRFS_ROOT_SUBVOL_*, BTRFS_INODE_*).
const (
	rootFlagMask  = 1 | 1<<48
	inodeFlagMask = 0xfff | 1<<31 | 1<<32

	keyInodeItem = 1
	keyRootItem  = 132

	headerLen = 101 // struct btrfs_header
	superAt   = 64 << 10
)

// Fixed is what ClearFlags found.
type Fixed struct {
	Trees, Leaves int    // subvolumes walked, leaves rewritten
	Roots, Inodes int    // items with unknown flags
	Dirty         bool   // not cleanly unmounted (a log is waiting)
	Compat        string // feature flags, for the log
}

type readWriterAt interface {
	io.ReaderAt
	io.WriterAt
}

type chunk struct {
	start, length uint64
	stripes       []uint64 // physical offsets (one device)
}

type btrfs struct {
	dev      readWriterAt
	nodeSize int
	chunks   []chunk
	seen     map[uint64]bool
	fixed    Fixed
}

var (
	le         = binary.LittleEndian
	castagnoli = crc32.MakeTable(crc32.Castagnoli)
)

// ClearFlags clears the flags mainline Linux does not know. dev must be a
// throw-away overlay: the original disk is never given to this function.
func ClearFlags(dev readWriterAt) (Fixed, error) {
	sb := make([]byte, 4096)
	if _, err := dev.ReadAt(sb, superAt); err != nil {
		return Fixed{}, err
	}
	if string(sb[64:72]) != "_BHRfS_M" {
		return Fixed{}, errors.New("not btrfs")
	}
	if t := le.Uint16(sb[196:]); t != 0 {
		return Fixed{}, fmt.Errorf("checksum type %d is not supported", t)
	}
	if n := le.Uint64(sb[136:]); n != 1 {
		return Fixed{}, fmt.Errorf("%d devices in one btrfs are not supported", n)
	}
	b := &btrfs{dev: dev, nodeSize: int(le.Uint32(sb[148:])), seen: map[uint64]bool{}}
	if b.nodeSize < 4096 || b.nodeSize > 65536 {
		return Fixed{}, fmt.Errorf("node size %d", b.nodeSize)
	}
	b.fixed.Dirty = le.Uint64(sb[96:]) != 0
	b.fixed.Compat = fmt.Sprintf("compat=%#x compat_ro=%#x incompat=%#x", le.Uint64(sb[172:]), le.Uint64(sb[180:]), le.Uint64(sb[188:]))

	// The system chunks in the superblock lead to the chunk tree, which maps the rest.
	arr := sb[811:]
	if n := int(le.Uint32(sb[160:])); n <= 2048 {
		arr = arr[:n]
	} else {
		return b.fixed, errors.New("bad system chunk array")
	}
	for len(arr) >= 17+48 {
		n, err := b.addChunk(le.Uint64(arr[9:]), arr[17:])
		if err != nil {
			return b.fixed, err
		}
		arr = arr[17+n:]
	}
	err := b.walk(le.Uint64(sb[88:]), func(key key, item []byte) (bool, error) {
		if key.typ == 228 { // CHUNK_ITEM
			_, err := b.addChunk(key.offset, item)
			return false, err
		}
		return false, nil
	})
	if err != nil {
		return b.fixed, fmt.Errorf("chunk tree: %w", err)
	}

	var trees []uint64
	err = b.walk(le.Uint64(sb[80:]), func(key key, item []byte) (bool, error) {
		if key.typ != keyRootItem || len(item) < 239 {
			return false, nil
		}
		// File trees only; a deleted one (no references) may point at freed blocks.
		if (key.id == 5 || key.id >= 256 && key.id < 1<<63) && le.Uint32(item[216:]) > 0 {
			trees = append(trees, le.Uint64(item[176:]))
		}
		return clearBits(item[208:], rootFlagMask, &b.fixed.Roots), nil
	})
	if err != nil {
		return b.fixed, fmt.Errorf("root tree: %w", err)
	}
	for _, t := range trees {
		b.fixed.Trees++
		err := b.walk(t, func(key key, item []byte) (bool, error) {
			if key.typ != keyInodeItem || len(item) < 160 {
				return false, nil
			}
			return clearBits(item[64:], inodeFlagMask, &b.fixed.Inodes), nil
		})
		if err != nil {
			return b.fixed, fmt.Errorf("file tree: %w", err)
		}
	}
	return b.fixed, nil
}

func clearBits(p []byte, mask uint64, count *int) bool {
	v := le.Uint64(p)
	if v&^mask == 0 {
		return false
	}
	le.PutUint64(p, v&mask)
	*count++
	return true
}

type key struct {
	id, offset uint64
	typ        byte
}

// addChunk reads a chunk item and returns its length.
func (b *btrfs) addChunk(start uint64, p []byte) (int, error) {
	if len(p) < 48 {
		return 0, errors.New("short chunk item")
	}
	n := int(le.Uint16(p[44:]))
	if n == 0 || len(p) < 48+32*n {
		return 0, errors.New("bad chunk item")
	}
	const striped = 1<<3 | 1<<6 | 1<<7 | 1<<8 // RAID0, RAID10, RAID5, RAID6
	if le.Uint64(p[24:])&striped != 0 {
		return 0, errors.New("striped btrfs is not supported")
	}
	c := chunk{start: start, length: le.Uint64(p)}
	for i := range n {
		c.stripes = append(c.stripes, le.Uint64(p[48+32*i+8:]))
	}
	b.chunks = append(b.chunks, c)
	return 48 + 32*n, nil
}

func (b *btrfs) physical(logical uint64) []int64 {
	for _, c := range b.chunks {
		if logical >= c.start && logical-c.start < c.length {
			var out []int64
			for _, s := range c.stripes {
				out = append(out, int64(s+logical-c.start))
			}
			return out
		}
	}
	return nil
}

// read returns a good copy of a tree block.
func (b *btrfs) read(logical uint64) ([]byte, []int64, error) {
	at := b.physical(logical)
	for _, p := range at {
		n := make([]byte, b.nodeSize)
		if _, err := b.dev.ReadAt(n, p); err != nil {
			continue
		}
		if le.Uint64(n[48:]) == logical && crc32.Checksum(n[32:], castagnoli) == le.Uint32(n) {
			return n, at, nil
		}
	}
	return nil, nil, fmt.Errorf("block %d cannot be read", logical)
}

// walk visits every item below a tree block. visit returns true when it
// changed the item; the leaf is then written back with a new checksum.
// Snapshots share blocks, so each is visited once.
func (b *btrfs) walk(logical uint64, visit func(key, []byte) (bool, error)) error {
	if b.seen[logical] {
		return nil
	}
	b.seen[logical] = true
	n, at, err := b.read(logical)
	if err != nil {
		return err
	}
	items := int(le.Uint32(n[96:]))
	if n[100] > 0 { // internal node
		if headerLen+33*items > len(n) {
			return fmt.Errorf("block %d is damaged", logical)
		}
		for i := range items {
			if err := b.walk(le.Uint64(n[headerLen+33*i+17:]), visit); err != nil {
				return err
			}
		}
		return nil
	}
	changed := false
	for i := range items {
		h := headerLen + 25*i
		if h+25 > len(n) {
			return fmt.Errorf("block %d is damaged", logical)
		}
		off, size := headerLen+int(le.Uint32(n[h+17:])), int(le.Uint32(n[h+21:]))
		if off > len(n) || size > len(n)-off {
			return fmt.Errorf("block %d is damaged", logical)
		}
		c, err := visit(key{id: le.Uint64(n[h:]), typ: n[h+8], offset: le.Uint64(n[h+9:])}, n[off:off+size])
		if err != nil {
			return err
		}
		changed = changed || c
	}
	if !changed {
		return nil
	}
	b.fixed.Leaves++
	le.PutUint32(n, crc32.Checksum(n[32:], castagnoli))
	for _, p := range at {
		if _, err := b.dev.WriteAt(n, p); err != nil {
			return err
		}
	}
	return nil
}
