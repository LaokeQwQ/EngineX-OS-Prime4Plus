// Package shadowmount serves a read-only APFS volume through the kernel's own ext4: it scans the
// volume (internal/apfsro), writes a small ext4 metadata image whose file extents point at the APFS
// blocks (internal/shadowext4), glues [image][APFS container] with dm-linear and mounts the result
// read-only. It is the AZ04 path (PRIME 4 G2, SYSTEM ONE): that kernel has no FUSE and loads no
// module from outside the root file system, but it has ext4, loop and dm-linear.
package shadowmount

import (
	"time"

	"github.com/Cd1s/EngineX-OS/internal/apfsro"
	"github.com/Cd1s/EngineX-OS/internal/shadowext4"
)

// Report says what was found and built. Times are milliseconds.
type Report struct {
	Volume      string         `json:"volume"`
	XID         uint64         `json:"xid"`
	Files       int            `json:"files"`
	Dirs        int            `json:"dirs"`
	Skipped     apfsro.Skipped `json:"skipped"`
	MetaBlocks  int64          `json:"meta_blocks"`
	DataBlocks  int64          `json:"data_blocks"`
	Groups      int            `json:"groups"`
	MetaWritten int64          `json:"meta_bytes_written"`
	Mapper      string         `json:"mapper,omitempty"`
	ScanMs      int64          `json:"scan_ms"`
	BuildMs     int64          `json:"build_ms"`
	MountMs     int64          `json:"mount_ms,omitempty"`
}

// Tree converts the APFS directory tree into the ext4 writer's nodes. Every name of a hard-linked
// file gets the same Link, so the writer gives them one inode.
func Tree(vol *apfsro.Volume) *shadowext4.Node {
	var conv func(e *apfsro.Entry) *shadowext4.Node
	conv = func(e *apfsro.Entry) *shadowext4.Node {
		n := &shadowext4.Node{Name: e.Name, Dir: e.Dir, Size: e.Size, Mtime: e.Mtime, Atime: e.Atime, Ctime: e.Ctime, Crtime: e.Crtime}
		if e.Dir {
			n.Children = make([]*shadowext4.Node, 0, len(e.Children))
			for _, c := range e.Children {
				n.Children = append(n.Children, conv(c))
			}
			return n
		}
		n.Link = e.Ino
		n.Extents = make([]shadowext4.Extent, 0, len(e.Extents))
		for _, x := range e.Extents {
			n.Extents = append(n.Extents, shadowext4.Extent{Logical: x.Logical / apfsro.BlockSize, Count: x.Length / apfsro.BlockSize, Phys: x.Phys})
		}
		return n
	}
	return conv(vol.Root)
}

// Plan lays out the shadow file system of a scanned volume.
func Plan(vol *apfsro.Volume, now time.Time) (*shadowext4.Image, error) {
	label := vol.Name
	if len(label) > 16 {
		label = label[:16]
	}
	uuid := vol.UUID
	for i := 0; i < 8; i++ { // a new checkpoint is a different file system
		uuid[8+i] ^= byte(vol.XID >> (8 * i))
	}
	return shadowext4.Plan(Tree(vol), vol.Blocks, shadowext4.Options{UUID: uuid, Label: label, Now: now})
}

func fill(r *Report, vol *apfsro.Volume, lay shadowext4.Layout) {
	r.Volume, r.XID, r.Files, r.Dirs, r.Skipped = vol.Name, vol.XID, vol.Files, vol.Dirs, vol.Skipped
	r.MetaBlocks, r.DataBlocks, r.Groups = lay.MetaBlocks, lay.DataBlocks, lay.Groups
}
