package bridge

// The silent same-export lane publishes an immutable *delta*, never a replacement
// m.db. A crash cannot orphan an already-modified mirror for another job to
// mistake for its own. Only a pre-Engine mount window can apply the delta,
// in a single exclusive SQLite transaction with the normal .next commit journal.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/gob"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/compat"
	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
	"github.com/Cd1s/EngineX-OS/pkg/rbstate"
)

const maxDelta = 8 << 20   // bytes per publication, independent of library size
const maxSource = 24 << 20 // maximum ANLZ bytes rechecked in one mount window
var errRevision = errors.New("ANLZ generation changed")

type anlzRow struct {
	Key  string
	ID   int64
	Sig  rbstate.TrackSig
	Hash [32]byte
	Perf rbstate.Perf
	BPM  float64
}
type anlzDelta struct {
	UUID, Stamp, Mode, Base string
	Origin                  [32]byte // raw bytes, includes write-back metadata even at the same SQLite commit
	Commit                  int64
	Rows                    []anlzRow
}

func deltaName(mount, uuid string) (string, error) {
	if !validStageUUID(uuid) || strings.HasPrefix(uuid, ".") {
		return "", errors.New("invalid library UUID")
	}
	root, err := rbstate.StageRoot()
	if err != nil {
		return "", err
	}
	// A copied UUID alone does not identify a stick. Use the validated stage UUID and a fixed, hashed basename within it.
	return filepath.Join(root, uuid, fmt.Sprintf(".anlz-%x", sha256.Sum256([]byte(filepath.Clean(mount)+"\x00"+uuid)))), nil
}
func snapshotForHash(dir string) (*os.File, error) {
	f, e := os.OpenFile(filepath.Join(dir, rbstate.SnapshotName), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if e != nil {
		return nil, e
	}
	st, e := f.Stat()
	if e != nil || !st.Mode().IsRegular() {
		f.Close()
		if e != nil {
			return nil, e
		}
		return nil, errors.New("not a regular bridge snapshot")
	}
	return f, nil
}
func generation(ctx context.Context, dir string) (*rbstate.Snapshot, [32]byte, error) {
	var hash [32]byte
	f, e := snapshotForHash(dir)
	if e != nil {
		return nil, hash, e
	}
	defer f.Close()
	h := sha256.New()
	s, e := rbstate.LoadReaderContext(ctx, io.TeeReader(f, h))
	copy(hash[:], h.Sum(nil))
	return s, hash, e
}
func snapshotHash(ctx context.Context, dir string) (out [32]byte, err error) {
	f, err := snapshotForHash(dir)
	if err != nil {
		return out, err
	}
	defer f.Close()
	h := sha256.New()
	buf := make([]byte, 64<<10)
	left := int64(256 << 20)
	for {
		if e := ctx.Err(); e != nil {
			return out, e
		}
		n, e := f.Read(buf)
		left -= int64(n)
		if left < 0 {
			return out, errors.New("oversize bridge snapshot")
		}
		h.Write(buf[:n])
		if e == io.EOF {
			break
		}
		if e != nil {
			return out, e
		}
	}
	copy(out[:], h.Sum(nil))
	return out, nil
}
func anlzHash(ctx context.Context, mount string, files []rbstate.FileSig, pause func(time.Duration) error) (out [32]byte, err error) {
	root, err := os.OpenRoot(mount)
	if err != nil {
		return out, err
	}
	defer root.Close()
	h := sha256.New()
	buf := make([]byte, 64<<10)
	var total int64
	for _, s := range files {
		if s.Size < 0 || s.Size > maxSource-total {
			return out, fmt.Errorf("ANLZ generation exceeds publication budget")
		}
		total += s.Size
		if e := ctx.Err(); e != nil {
			return out, e
		}
		f, e := root.Open(s.Rel)
		if e != nil {
			return out, e
		}
		e = func() error {
			defer f.Close()
			st, e := f.Stat()
			if e != nil {
				return e
			}
			if !st.Mode().IsRegular() || st.Size() != s.Size || st.ModTime().UnixNano() != s.MTimeNS {
				return errRevision
			}
			fmt.Fprintf(h, "%d:%s:%d:", len(s.Rel), s.Rel, s.Size)
			for left := s.Size; left > 0; {
				if e = ctx.Err(); e != nil {
					return e
				}
				start := time.Now()
				n, e := io.ReadFull(f, buf[:min(int64(len(buf)), left)])
				if e != nil {
					return e
				}
				h.Write(buf[:n])
				left -= int64(n)
				if pause != nil {
					if e = pause(time.Since(start)); e != nil {
						return e
					}
				}
			}
			return nil
		}()
		if e != nil {
			return out, e
		}
	}
	copy(out[:], h.Sum(nil))
	return out, nil
}
func deltaEligible(t *rbstate.Track) bool {
	return t != nil && !t.Native && !t.ANLZDeckOwned && t.EngineID > 0 && t.Perf == rbstate.PerfApplied && t.Built.Rules == rbstate.Rules && t.Built.Row != "" && t.Built.Row == t.Row && len(t.Built.ANLZ) > 0 && len(t.Written) > 0 && len(t.Synced) > 0
}

type rowReader interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func deltaOwned(ctx context.Context, db rowReader, t *rbstate.Track) (bool, error) {
	if !deltaEligible(t) {
		return false, nil
	}
	var beats, cues, loops []byte
	var active, edit int64
	var rel, genre, comment, label string
	var usable bool
	e := db.QueryRowContext(ctx, `SELECT t.path,p.beatData,p.quickCues,p.loops,coalesce(p.activeOnLoadLoops,0),coalesce(t.lastEditTime,0),coalesce(t.genre,''),coalesce(t.comment,''),coalesce(t.label,''), (p.thirdPartySourceId IS NULL AND coalesce(t.isBeatGridLocked,0)=0 AND p.trackData IS NOT NULL AND (coalesce(t.originTrackId,0)=0 OR t.originTrackId=t.id) AND (coalesce(t.originDatabaseUuid,'')='' OR t.originDatabaseUuid=(SELECT uuid FROM Information))) FROM Track t JOIN PerformanceData p ON p.trackId=t.id WHERE t.id=?`, t.EngineID).Scan(&rel, &beats, &cues, &loops, &active, &edit, &genre, &comment, &label, &usable)
	if errors.Is(e, sql.ErrNoRows) {
		return false, nil
	}
	if e != nil {
		return false, e
	}
	return usable && rel == "../"+t.Rel && edit == t.Edit && bytes.Equal(enginedb.WrittenDigest(beats, cues, loops), t.Written) && bytes.Equal(enginedb.SyncedDigest(nil, cues, loops, active, genre, comment, label), t.Synced), nil
}
func deltaSourceCurrent(ctx context.Context, mount string, d *anlzDelta, s *rbstate.Snapshot) bool {
	if s.LibraryUUID != d.UUID || s.Stamp != d.Stamp || s.Mode != d.Mode || s.Commit != d.Commit || s.Rules != rbstate.Rules {
		return false
	}
	if _, stamp, e := exportNow(mount, s.Layout); e != nil || stamp != d.Stamp {
		return false
	}
	for _, r := range d.Rows {
		t := s.Tracks[r.Key]
		if !deltaEligible(t) || t.EngineID != r.ID {
			return false
		}
		// A fresh resolver sees a sibling added since the job, even if it was absent in its cached resolver.
		var resolver *compat.Resolver
		files, e := statANLZForRefresh(ctx, mount, &resolver, t.AnalysisPath, nil)
		if e != nil || !anlzSigsMatch(files, r.Sig.ANLZ) {
			return false
		}
		hash, e := anlzHash(ctx, mount, r.Sig.ANLZ, nil)
		if e != nil || hash != r.Hash {
			return false
		}
	}
	return true
}

// This is an in-place SQLite transaction, not a file replacement. SQLite itself
// resolves rollback/WAL state; never remove or reject a legitimate crash journal.
func safeANLZDB(path string) bool {
	for _, suffix := range []string{"", "-journal", "-wal", "-shm"} {
		si, e := os.Lstat(path + suffix)
		if errors.Is(e, os.ErrNotExist) && suffix != "" {
			continue
		}
		if e != nil || !si.Mode().IsRegular() {
			return false
		}
		if sys, ok := si.Sys().(*syscall.Stat_t); !ok || sys.Nlink != 1 {
			return false
		}
	}
	return true
}

// Match enginedb.LibraryState without opening/closing m.db while SQLite has
// POSIX record locks. Closing any descriptor for that inode releases this
// process's locks; keep this descriptor pinned from before BEGIN until after COMMIT.
func pinnedDBState(pin *os.File, path string) string {
	var head [28]byte
	st, e := pin.Stat()
	current, ce := os.Lstat(path)
	if e != nil || ce != nil || !os.SameFile(st, current) {
		return ""
	}
	if _, e = pin.ReadAt(head[:], 0); e != nil {
		return ""
	}
	state := fmt.Sprintf("%d/%d/%d", binary.BigEndian.Uint32(head[24:]), st.Size(), st.ModTime().UnixNano())
	if wal, e := os.Lstat(path + "-wal"); e == nil {
		state += fmt.Sprintf("/%d/%d", wal.Size(), wal.ModTime().UnixNano())
	} else if !errors.Is(e, os.ErrNotExist) {
		return ""
	}
	return state
}
func pendingBridge(dir string) bool {
	for _, n := range []string{rbstate.SnapshotName + ".next", nextDB, rbstate.SwapName} {
		if _, e := os.Lstat(filepath.Join(dir, n)); !errors.Is(e, os.ErrNotExist) {
			return true
		}
	}
	return false
}
func planANLZ(ctx context.Context, mount, dir string, r *compat.Resolver, s *rbstate.Snapshot, origin [32]byte, v *View, p *pacer) (changed, publish bool, err error) {
	if s == nil || v == nil || s.DjayOneLibrary || v.DjayOneLibrary || s.Stamp == "" || s.Stamp != v.Stamp || !s.Pending.None() || !validStageUUID(s.LibraryUUID) || pendingBridge(dir) {
		return false, false, nil
	}
	mdb := filepath.Join(dir, "m.db")
	if !safeANLZDB(mdb) {
		return false, false, nil
	}
	d := anlzDelta{UUID: s.LibraryUUID, Stamp: s.Stamp, Mode: s.Mode, Base: enginedb.LibraryState(mdb), Origin: origin, Commit: s.Commit}
	draft, de := deltaName(mount, s.LibraryUUID)
	if de != nil {
		return false, false, nil
	}
	// PREP is written only under this lock. No mount reader accepts it; remove a
	// previous process's abandoned compile even if there is now nothing to do.
	if _, e := os.Lstat(draft + ".prep"); e == nil {
		_, release, e := rbstate.HoldVolume(ctx, mount, fillLockWait)
		if e != nil {
			return false, false, e
		}
		e = rbstate.RemoveFile(draft + ".prep")
		release()
		if e != nil && !errors.Is(e, os.ErrNotExist) {
			return false, false, e
		}
	}
	if d.Base == "" {
		return false, false, nil
	}
	db, e := openRO(mdb, 50)
	if e != nil {
		return false, false, e
	}
	defer db.Close()
	_, be := os.Lstat(filepath.Join(mount, ".enginex-backup"))
	legacyBackupsPossible := !errors.Is(be, os.ErrNotExist)
	var used, sourceBytes int64
	for _, vt := range v.Tracks {
		t := s.Tracks[vt.Key]
		if t == nil || len(t.Built.ANLZ) == 0 || t.Row != vt.Hash {
			continue
		}
		if err = p.waitNotLoading(); err != nil {
			return changed, false, err
		}
		start := time.Now()
		opts, playing := p.readOptions()
		sig, e := enginedb.StatTrack(ctx, r, vt.Track)
		if err = p.afterStat(playing, time.Since(start)); err != nil {
			return changed, false, err
		}
		if e != nil || sig.Missing || sig.Broken != nil || len(sig.Sig.ANLZ) == 0 {
			continue
		}
		sig.Sig.Row = vt.Hash
		if sig.Sig.Audio != t.Built.Audio || sig.Sig.Artwork != t.Built.Artwork {
			continue
		}
		sameStat := anlzSigsMatch(sig.Sig.ANLZ, t.Built.ANLZ)
		if sameStat && t.Built.ANLZHash == ([32]byte{}) {
			continue
		} // legacy signatures cannot attest old bytes
		pause := func(dt time.Duration) error { return p.afterStat(p.active(), dt) }
		h, e := anlzHash(ctx, mount, sig.Sig.ANLZ, pause)
		if e != nil {
			if ctx.Err() != nil {
				return changed, false, ctx.Err()
			}
			if !sameStat {
				changed = true
			}
			continue
		}
		if sameStat && h == t.Built.ANLZHash {
			continue
		}
		changed = true
		if legacyBackupsPossible && t.Built.ANLZHash == ([32]byte{}) {
			continue
		}
		yes, e := deltaOwned(ctx, db, t)
		if e != nil {
			return true, false, e
		}
		if !yes {
			continue
		}
		var sz int64
		for _, x := range sig.Sig.ANLZ {
			sz += x.Size
		}
		if sz+sourceBytes > maxSource || len(d.Rows) >= 16 {
			break
		}
		rec, e := enginedb.BuildTrack(r, vt.Track, sig, opts)
		if e != nil {
			return true, false, e
		}
		if rec.Missing || rec.Degraded != "" || !rec.Perf.Complete {
			continue
		}
		pf := rec.Perf
		n := int64(len(pf.TrackData) + len(pf.Overview) + len(pf.Beats) + len(pf.Loops) + len(pf.QuickCues) + 2048)
		if n > maxDelta/2 {
			continue
		}
		if used+n > maxDelta/2 {
			break
		}
		sig.Sig.ANLZHash = h
		d.Rows = append(d.Rows, anlzRow{Key: vt.Key, ID: t.EngineID, Sig: sig.Sig, Hash: h, Perf: pf, BPM: rec.Facts.BPM})
		used += n
		sourceBytes += sz
	}
	if len(d.Rows) == 0 {
		return changed, false, nil
	}
	var b bytes.Buffer
	if e = gob.NewEncoder(&b).Encode(&d); e != nil {
		return true, false, e
	}
	if b.Len() > maxDelta {
		return true, false, fmt.Errorf("ANLZ delta too large")
	}
	sum := sha256.Sum256(b.Bytes())
	data := append(sum[:], b.Bytes()...)
	path, e := deltaName(mount, s.LibraryUUID)
	if e != nil {
		return true, false, e
	}
	if e = os.MkdirAll(filepath.Dir(path), 0700); e != nil {
		return true, false, e
	}
	if info, e := os.Lstat(filepath.Dir(path)); e != nil || !info.IsDir() {
		return true, false, errors.New("ANLZ stage is not a directory")
	}
	if free, ok := stickFree(filepath.Dir(path)); !ok || free < int64(len(data))+(256<<20) {
		return true, false, rbstate.ErrStageFull
	}
	cut("anlz compiled")
	_, unlock, e := rbstate.HoldVolume(ctx, mount, fillLockWait)
	if e != nil {
		return true, false, e
	}
	defer unlock()
	current, identity, e := generation(ctx, dir)
	if e != nil {
		return true, false, e
	}
	if pendingBridge(dir) || identity != origin || enginedb.LibraryState(mdb) != d.Base || !deltaSourceCurrent(ctx, mount, &d, current) {
		return true, false, ctx.Err()
	}
	// PREP is intentionally *never* adoptable. After a cut, rebuild it from a fresh
	// origin; READY is one durable, hash-bound payload, or no visible publication.
	if e = rbstate.ReplaceFileCtx(ctx, path+".prep", data); e != nil {
		return true, false, e
	}
	cut("anlz prepared")
	if e = rbstate.RenameFileCtx(ctx, path+".prep", path); e != nil {
		return true, false, e
	}
	// Keep notification deduplication private to this lane. Starting a real
	// commit consumes the request, so a rollback can re-offer identical bytes.
	if old, err := os.ReadFile(path + ".asked"); err == nil && bytes.Equal(old, sum[:]) {
		return true, false, nil
	}
	if err := rbstate.ReplaceFileCtx(ctx, path+".asked", sum[:]); err != nil {
		return true, false, err
	}
	return true, true, nil
}

func applyANLZ(ctx context.Context, mount, dir, stamp string, onDemand bool) (int, error) {
	if !rbstate.VolumeHeld(ctx, mount) {
		return 0, errors.New("ANLZ window requires volume lock")
	}
	hdr, e := rbstate.ReadHeader(dir)
	if e != nil || hdr.Stamp != stamp || (hdr.Mode == rbstate.ModeOnDemand) != onDemand {
		return 0, nil
	}
	path, e := deltaName(mount, hdr.LibraryUUID)
	if e != nil {
		return 0, nil
	}
	st, e := os.Lstat(path)
	if errors.Is(e, os.ErrNotExist) {
		return 0, nil
	}
	if e != nil {
		return 0, e
	}
	unask := func() error {
		e := rbstate.RemoveFile(path + ".asked")
		if errors.Is(e, os.ErrNotExist) {
			return nil
		}
		return e
	}
	discard := func() (int, error) {
		if err := unask(); err != nil {
			return 0, err
		}
		return 0, rbstate.RemoveFile(path)
	}
	if !st.Mode().IsRegular() || st.Size() < 32 || st.Size() > maxDelta+32 {
		return discard()
	}
	if pendingBridge(dir) {
		return 0, nil
	}
	mdb := filepath.Join(dir, "m.db")
	if !safeANLZDB(mdb) || enginedb.OpenElsewhere(mdb) != 0 {
		return 0, nil
	}
	data, e := os.ReadFile(path)
	if e != nil {
		return 0, e
	}
	if len(data) < 32 {
		return discard()
	}
	sum := sha256.Sum256(data[32:])
	if !bytes.Equal(sum[:], data[:32]) {
		return discard()
	}
	var d anlzDelta
	if e = gob.NewDecoder(bytes.NewReader(data[32:])).Decode(&d); e != nil || len(d.Rows) == 0 || len(d.Rows) > 16 {
		return discard()
	}
	s, origin, e := generation(ctx, dir)
	if e != nil {
		return 0, e
	}
	if d.Origin != origin || enginedb.LibraryState(mdb) != d.Base || !deltaSourceCurrent(ctx, mount, &d, s) {
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		return discard()
	}
	// mode=rw prevents creating a DB after unplug. BEGIN EXCLUSIVE orders both SQL row checks
	// and updates. The volume lock remains held through the metadata promotion.
	pin, e := os.OpenFile(mdb, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if e != nil {
		return 0, e
	}
	defer pin.Close()
	db, e := enginedb.OpenLibraryRW(ctx, mount, "mode=rw&_txlock=exclusive&_pragma=busy_timeout(5)")
	if e != nil {
		return 0, e
	}
	defer db.Close()
	tx, e := db.BeginTx(ctx, nil)
	if e != nil {
		return 0, e
	}
	defer tx.Rollback()
	var uuid string
	var commit int64
	if e = tx.QueryRowContext(ctx, "SELECT uuid,coalesce(lastRekordBoxLibraryImportReadCounter,0) FROM Information").Scan(&uuid, &commit); e != nil {
		return 0, e
	}
	if uuid != s.LibraryUUID || commit != s.Commit || pinnedDBState(pin, mdb) != d.Base {
		return discard()
	}
	for _, r := range d.Rows {
		t := s.Tracks[r.Key]
		yes, e := deltaOwned(ctx, tx, t)
		if e != nil {
			return 0, e
		}
		if !yes {
			return discard()
		}
		pf := r.Perf
		if _, e = tx.ExecContext(ctx, "UPDATE PerformanceData SET trackData=?,overviewWaveFormData=?,beatData=?,quickCues=?,loops=?,activeOnLoadLoops=? WHERE trackId=?", pf.TrackData, pf.Overview, pf.Beats, pf.QuickCues, pf.Loops, pf.ActiveLoops, t.EngineID); e != nil {
			return 0, e
		}
		if r.BPM > 0 && r.BPM < 499.5 {
			if _, e = tx.ExecContext(ctx, "UPDATE Track SET bpm=?,bpmAnalyzed=? WHERE id=? AND NOT(bpm IS ? AND bpmAnalyzed IS ?)", int(r.BPM+.5), r.BPM, t.EngineID, int(r.BPM+.5), r.BPM); e != nil {
				return 0, e
			}
		}
		var genre, comment, label string
		if e = tx.QueryRowContext(ctx, "SELECT coalesce(lastEditTime,0),coalesce(genre,''),coalesce(comment,''),coalesce(label,'') FROM Track WHERE id=?", t.EngineID).Scan(&t.Edit, &genre, &comment, &label); e != nil {
			return 0, e
		}
		t.Built = r.Sig
		t.Written = enginedb.WrittenDigest(pf.Beats, pf.QuickCues, pf.Loops)
		t.Synced = enginedb.SyncedDigest(nil, pf.QuickCues, pf.Loops, int64(pf.ActiveLoops), genre, comment, label)
		t.SyncedColorTag, t.SyncedHotColors, t.SyncedLoopColors = nil, nil, nil
	}
	// Do not clobber an intervening desktop re-export or a metadata-only deck write.
	if identity, e := snapshotHash(ctx, dir); e != nil {
		return 0, e
	} else if identity != d.Origin {
		return discard()
	}
	if e = tx.QueryRowContext(ctx, `UPDATE Information SET lastRekordBoxLibraryImportReadCounter=coalesce(lastRekordBoxLibraryImportReadCounter,0)+1 RETURNING lastRekordBoxLibraryImportReadCounter`).Scan(&s.Commit); e != nil {
		return 0, e
	}
	if s.Mode == rbstate.ModeOnDemand && s.BrowseStamp == "" && rbstate.BrowseIndexMatches(dir, hdr) {
		s.BrowseAt, s.BrowseStamp = hdr.Applied, hdr.Stamp
	}
	s.Applied = time.Now().Unix()
	if e = unask(); e != nil {
		return 0, e
	}
	if e = s.SaveNextCtx(ctx, dir); e != nil {
		return 0, e
	}
	cut("anlz before commit")
	// Validate the source bytes after even the journal fsync, at the last possible
	// point before transaction commit. d.Commit describes the pre-transaction state.
	published := *s
	published.Commit = d.Commit
	stillValid := deltaSourceCurrent(ctx, mount, &d, &published)
	if !stillValid {
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		if e := rbstate.DropNext(dir); e != nil {
			return 0, e
		}
		return discard()
	}
	if enginedb.OpenElsewhere(mdb) != 0 {
		return 0, enginedb.ErrLibraryInUse
	}
	if e = tx.Commit(); e != nil {
		return 0, e
	} // leave journal: existing recovery checks the actual committed counter
	cut("anlz committed")
	if e = rbstate.PromoteCtx(ctx, dir); e != nil {
		return 0, e
	}
	if e = rbstate.RemoveFile(path); e != nil {
		return len(d.Rows), e
	}
	return len(d.Rows), nil
}
