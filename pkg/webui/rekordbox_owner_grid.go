package webui

// A Pro DJ Link track of a stick that an EngineX deck owns (its USB/SD export, or a computer's export
// of such a stick) loads here with the grid the owner's library row holds, so two decks sync the same
// beats. rb-bridge's background import writes the Rules 9 grid into the owner's row and records it in
// the stick's snapshot (Engine Library/Database2/.rb-bridge-snapshot). Once that row holds the
// import's write under this build's rules, the Link analysis uses the import's own encoder
// (enginedb.EncodePerformance, deterministic for the same ANLZ and audio header). Before the import,
// when the deck changed the row, or on a volume without an EngineX library, both sides use the exact
// source grid (enginedb.EncodePerformanceOnDemand).

import (
	"context"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
	"github.com/Cd1s/EngineX-OS/pkg/prolink"
	"github.com/Cd1s/EngineX-OS/pkg/rbstate"
	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

const rbxOwnerSnapshotPath = "/Engine Library/Database2/" + rbstate.SnapshotName

// rbxOwnerRecheck is how long a volume's snapshot answer is reused before LOOKUP asks again
// (a variable for the tests).
var rbxOwnerRecheck = 5 * time.Second

type rbxOwnerSnap struct {
	stamp   string // file handle, size and mtime of the snapshot file; "" when the volume has none
	checked time.Time
	snap    *rbstate.Snapshot
}

var rbxOwnerSnaps = struct {
	sync.Mutex
	m map[string]rbxOwnerSnap
}{m: map[string]rbxOwnerSnap{}}

// rbxOwnerVolume is the NFS client, export and track path of a library key: a player's medium
// ("<ip>/<slot>") or a computer ("<ip>").
func rbxOwnerVolume(key, rbPath string) (*prolink.NFSClient, string, string, bool) {
	ipText, slot := rbxMedia(key)
	ip := net.ParseIP(ipText)
	if ip == nil {
		return nil, "", "", false
	}
	if slot != 0 {
		export, err := prolink.SlotExport(slot)
		if err != nil {
			return nil, "", "", false
		}
		return rbxPlayerNFS(ip), export, rbPath, true
	}
	return rbxNFS(ip), rbxExport, rbxPath(rbPath), true
}

// rbxOwnerSnapshot is the rb-bridge snapshot on the volume of key, or nil when it has none or it
// cannot be read in time (the exact grid then, as before the import).
func rbxOwnerSnapshot(ctx context.Context, key string) *rbstate.Snapshot {
	c, export, _, ok := rbxOwnerVolume(key, "")
	if !ok {
		return nil
	}
	rbxOwnerSnaps.Lock()
	e := rbxOwnerSnaps.m[key]
	rbxOwnerSnaps.Unlock()
	if !e.checked.IsZero() && time.Since(e.checked) < rbxOwnerRecheck {
		return e.snap
	}
	store := func(e rbxOwnerSnap) *rbstate.Snapshot {
		e.checked = time.Now()
		rbxOwnerSnaps.Lock()
		if len(rbxOwnerSnaps.m) >= 8 {
			clear(rbxOwnerSnaps.m)
		}
		rbxOwnerSnaps.m[key] = e
		rbxOwnerSnaps.Unlock()
		return e.snap
	}
	lctx, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	fh, f, err := c.Lookup(lctx, export, rbxOwnerSnapshotPath)
	cancel()
	if err != nil {
		return store(rbxOwnerSnap{})
	}
	// rb-bridge saves the snapshot by renaming a new file over it: a new handle every save.
	stamp := fmt.Sprintf("%x %d %d", fh, f.Size, f.MTime)
	if stamp == e.stamp && e.snap != nil {
		return store(e)
	}
	fctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	b, _, err := c.Fetch(fctx, export, rbxOwnerSnapshotPath, 64<<20)
	if err != nil {
		return store(rbxOwnerSnap{})
	}
	snap, err := rbstate.LoadBytesContext(fctx, b)
	if err != nil {
		return store(rbxOwnerSnap{})
	}
	return store(rbxOwnerSnap{stamp: stamp, snap: snap})
}

// rbxOwnerKnown reports whether this deck has found an rb-bridge snapshot on the volume of key before:
// only the share-aware first analysis (rbxOwnerFitted) looks a volume up, so a computer reached
// through a share is never looked up over NFS by a later refresh.
func rbxOwnerKnown(key string) bool {
	rbxOwnerSnaps.Lock()
	defer rbxOwnerSnaps.Unlock()
	e, ok := rbxOwnerSnaps.m[key]
	return ok && e.snap != nil
}

// rbxSnapshotFitted reports whether the owner's row of the track holds rb-bridge's write under
// this build's rules: the grid the Link must then give too.
func rbxSnapshotFitted(snap *rbstate.Snapshot, key, rbPath string) bool {
	if snap == nil || snap.Rules != rbstate.Rules || rbPath == "" {
		return false
	}
	_, _, rel, ok := rbxOwnerVolume(key, rbPath)
	if !ok {
		return false
	}
	t, ok := snap.TrackAt(rel)
	return ok && t.Perf == rbstate.PerfApplied && t.Built.Rules == rbstate.Rules
}

// rbxOwnerFitted is rbxSnapshotFitted for the track rbPath of library key. A computer is looked up
// over NFS only when this deck reaches it over NFS: rbxFind tries a share folder and the enabled SMB
// mounts first, so with either the computer's volume is not asked (and NFS is never tried first).
func (g *tidalGateway) rbxOwnerFitted(ctx context.Context, key, rbPath string) bool {
	if rbPath == "" {
		return false
	}
	if _, slot := rbxMedia(key); slot == 0 {
		if file, _ := g.s.rbxShareFile(rbPath); file != "" {
			return false
		}
		for _, m := range g.s.loadMounts() {
			if m.Enabled && (m.Protocol == "smb" || m.Protocol == "cifs") {
				return false
			}
		}
	}
	return rbxSnapshotFitted(rbxOwnerSnapshot(ctx, key), key, rbPath)
}

// rbxEncodeFor encodes a Link track's analysis the way the owner's row holds it.
func rbxEncodeFor(fitted bool, t rekordbox.Track, a *rekordbox.Analysis) (enginedb.Performance, error) {
	if fitted {
		return enginedb.EncodePerformance(t, a)
	}
	return enginedb.EncodePerformanceOnDemand(t, a)
}

// The cache's .source stamp: the source fingerprint, then one byte 1 when the cached grid is the
// owner's fitted one (a 64-byte stamp, as written before, is the exact grid).
func rbxSourceStamp(fp rbxFingerprint, fitted bool) []byte {
	b := append([]byte(nil), fp[:]...)
	if fitted {
		b = append(b, 1)
	}
	return b
}

func rbxReadSourceStamp(b []byte) (fp rbxFingerprint, fitted bool) {
	switch {
	case len(b) == len(fp):
		copy(fp[:], b)
	case len(b) == len(fp)+1 && b[len(fp)] == 1:
		copy(fp[:], b)
		fitted = true
	}
	return fp, fitted
}

// rbxOwnerChecked remembers, per gateway track, the snapshot a prepared load last compared its cached
// grid with: a load of a prepared track looks again only when the owner's snapshot has changed.
var rbxOwnerChecked = struct {
	sync.Mutex
	m map[int64]string
}{m: map[int64]string{}}

// rbxOwnerKindStale reports whether a prepared player-medium track's cached analysis holds the other
// grid kind than the owner's row now does (rb-bridge's background import finished, or the row left
// its write): the load then prepares again and gets the row's grid. A computer's tracks switch at
// the list's next browse (rbxRefresh).
func (g *tidalGateway) rbxOwnerKindStale(ctx context.Context, id int64, ref trackRef) bool {
	parts := strings.Split(ref.track.ID, "\x00")
	if len(parts) != 3 || !rbxAnalysisReady(id) {
		return false
	}
	key := parts[1]
	if _, slot := rbxMedia(key); slot == 0 {
		return false
	}
	snap := rbxOwnerSnapshot(ctx, key)
	rbxOwnerSnaps.Lock()
	seen := rbxOwnerSnaps.m[key].stamp
	rbxOwnerSnaps.Unlock()
	rbxOwnerChecked.Lock()
	same := rbxOwnerChecked.m[id] == seen
	rbxOwnerChecked.Unlock()
	if same {
		return false
	}
	stamp, _ := os.ReadFile(rbxAnalysisPath(id) + ".source")
	_, cachedFitted := rbxReadSourceStamp(stamp)
	fitted := false
	if snap != nil {
		tid, err := strconv.ParseUint(parts[2], 10, 32)
		if err != nil {
			return false
		}
		rbxSession.Lock()
		link, err := g.s.rbxDial(ctx, key)
		var rbPath string
		if err == nil {
			rbPath, err = link.Path(uint32(tid))
			link.Close()
		}
		rbxSession.Unlock()
		if err != nil {
			return false
		}
		fitted = rbxSnapshotFitted(snap, key, rbPath)
	}
	rbxOwnerChecked.Lock()
	if len(rbxOwnerChecked.m) >= 4096 {
		clear(rbxOwnerChecked.m)
	}
	rbxOwnerChecked.m[id] = seen
	rbxOwnerChecked.Unlock()
	return fitted != cachedFitted
}
