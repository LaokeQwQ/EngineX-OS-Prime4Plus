package webui

import (
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/stems"
)

const (
	radarStepMS  = 125
	radarMaxBins = 2 * 3600 * 8
)

type vocalEnvelope struct {
	ms     int
	levels []byte
}

// readVocalEnvelope reads only the optional final moov/free padding written by
// tools/stems/drive_stems.py, plus small, fixed ranges at the packet edges and
// in the header. No codec, packet scan or whole-song read on the player.
func readVocalEnvelope(r io.ReaderAt, size int64) *vocalEnvelope {
	return readVocalHint(r, size, nil, 0)
}

// A desktop may also supply the same free box in a small .stems.exvr
// companion for older EngineX renders. The original must end at its one
// trak in that case: never mask a damaged embedded analysis with a sidecar.
func readVocalHint(r io.ReaderAt, size int64, side io.ReaderAt, sideSize int64) *vocalEnvelope {
	var tail [20]byte
	hint, end := r, size
	if side != nil {
		if sideSize < 29 || sideSize > radarMaxBins+28 {
			return nil
		}
		hint, end = side, sideSize
	}
	if size < 128 || size > (1<<32)+(16<<20)+36 {
		return nil
	}
	if _, err := hint.ReadAt(tail[:], end-20); err != nil || string(tail[:8]) != "EXVR0001" {
		return nil
	}
	be := binary.BigEndian
	ms, n := int64(be.Uint32(tail[8:])), int64(be.Uint32(tail[12:]))
	if n < 1 || n > radarMaxBins || n != (ms+radarStepMS-1)/radarStepMS {
		return nil
	}

	// Only our plain files. Check the clock against mvhd and require that
	// the padding actually follows trak, not a coincidental byte sequence.
	var head [76]byte
	if _, err := r.ReadAt(head[:], 0); err != nil || string(head[4:12]) != "ftypisom" || string(head[32:36]) != "free" ||
		string(head[40:60]) != "mdatEngineX plain 1\x00" {
		return nil
	}
	data := int64(be.Uint32(head[36:])) - 8
	moov, free := 44+data, end-n-28
	trakEnd := free
	if side != nil {
		if free != 0 {
			return nil
		}
		trakEnd = size
	}
	if data < 64 || data%16 != 0 || moov+44 > trakEnd || size-moov > 16<<20 {
		return nil
	}
	var index [68]byte // last 32 packet bytes, moov header and mvhd through duration
	if _, err := r.ReadAt(index[:], moov-32); err != nil || int64(be.Uint32(index[32:])) != size-moov ||
		string(index[36:40]) != "moov" || string(index[44:48]) != "mvhd" || be.Uint32(index[60:]) != 1000 || int64(be.Uint32(index[64:])) != ms {
		return nil
	}
	trak := moov + 8 + int64(be.Uint32(index[40:]))
	var track [8]byte
	if trak < moov+36 || trak+8 > trakEnd {
		return nil
	}
	if _, err := r.ReadAt(track[:], trak); err != nil || string(track[4:]) != "trak" || trak+int64(be.Uint32(track[:])) != trakEnd {
		return nil
	}
	buf := make([]byte, 8+n)
	if _, err := hint.ReadAt(buf, free); err != nil || int64(be.Uint32(buf)) != n+28 || string(buf[4:8]) != "free" {
		return nil
	}
	levels := buf[8:]
	for _, v := range levels {
		if v > 100 {
			return nil
		}
	}
	// Accidental corruption/mismatched copies: bind the hint to packet
	// edges, audio size, version, duration and bucket count, not its name.
	crc := crc32.NewIEEE()
	crc.Write(head[44:])
	crc.Write(index[:32])
	crc.Write(be.AppendUint32(nil, uint32(data)))
	crc.Write(levels)
	crc.Write(tail[:16])
	if crc.Sum32() != be.Uint32(tail[16:]) {
		return nil
	}
	return &vocalEnvelope{ms: int(ms), levels: levels}
}

type radarTrack struct {
	id        int64
	uuid, net string
}

// Like lineKeepFile, disallow an ambiguous fallback across identical paths.
// Its recovery search can also return a path on an unrelated volume; a
// radar row needs a matching label, not just a unique relative filename.
func radarLocalFile(np, dataRoot, mediaRoot string) string {
	_, volume, _, _ := parseNetFile(np)
	if volume == "(Unknown)" && dataRoot == "" {
		return ""
	}
	f := lineKeepFile(np, dataRoot, mediaRoot)
	if f == "" || f == netPathFile(np, dataRoot, mediaRoot) {
		return f
	}
	// A literal mounted name wins, even when its file is absent. Only
	// then allow a deck socket suffix ("USB (SD)") on a unique file.
	if _, err := os.Lstat(filepath.Join(mediaRoot, volume)); !errors.Is(err, os.ErrNotExist) {
		return ""
	}
	if strings.HasSuffix(volume, " (Internal)") && regularAudioFileWithinRoot(f, dataRoot) {
		return f
	}
	if rel, err := filepath.Rel(mediaRoot, f); err == nil && filepath.IsLocal(rel) {
		mount, _, _ := strings.Cut(rel, string(filepath.Separator))
		if namesDrive(volume, mount) == deckBySuffix {
			return f
		}
	}
	return ""
}

// A local Track ID is not unique across sticks. Prefer a library identity;
// without it, only an exact, on-volume file match can select a row.
func (s *Server) radarLibrary(ctx context.Context, k radarTrack) (lib, file string) {
	dataRoot, mediaRoot := s.stemsInternalRoot(), s.mediaRoot()
	if k.net != "" {
		if own := s.ownLinkUUID(); own != "" && netTrackHost(k.net) != own {
			return "", ""
		}
	}
	if k.id <= 0 || k.uuid == "" {
		// Match the deck's own file resolver, not the artwork fallback.
		// Unknown volume names must resolve to one physical file only.
		for _, np := range trackGainNameVariants(k.net) {
			if !mixLocalNet(np) || strings.Count(np, "/") != strings.Count(k.net, "/") {
				continue
			}
			if f := radarLocalFile(np, dataRoot, mediaRoot); f != "" {
				if file != "" && f != file && !sameFile(file, f) {
					return "", ""
				}
				file = f
			}
		}
		if file == "" {
			return "", ""
		}
	}
	for _, candidate := range s.stemsLibraries() {
		if ctx.Err() != nil {
			return "", ""
		}
		root := candidate.LibRoot
		if file != "" {
			drive := candidate.DriveRoot
			// Internal storage may be listed under /media as a bind
			// mount before stemsLibraries de-duplicates /data.
			want := engineLibrary(file, dataRoot, mediaRoot)
			if candidate.Internal && dataRoot != "" && sameFile(drive, dataRoot) {
				if rel, err := filepath.Rel(drive, file); err == nil && filepath.IsLocal(rel) {
					want = engineLibrary(filepath.Join(dataRoot, rel), dataRoot, mediaRoot)
				} else {
					drive = dataRoot
				}
			}
			if (want != root && !sameFile(want, root)) || !regularAudioFileWithinRoot(file, drive) {
				continue
			}
		}
		if s.onEjectingDrive(root) || stems.LibraryDatabaseLinked(root) {
			continue
		}
		if k.uuid != "" && !strings.EqualFold(stems.ReadLibraryUUID(ctx, root), k.uuid) {
			continue
		}
		if lib != "" {
			return "", "" // twin library, unresolved
		}
		lib = root
	}
	return lib, file
}

// Match the writer's origin-based filename, never a title or an arbitrary
// basename. A missing or busy DB is unknown; do not start a catalogue scan.
func radarFilename(ctx context.Context, lib, file string, k radarTrack) string {
	db, err := openLibraryRows(lib)
	if err != nil {
		return ""
	}
	defer db.Close()
	var uuid string
	if db.QueryRowContext(ctx, "SELECT uuid FROM Information LIMIT 1").Scan(&uuid) != nil || uuid == "" ||
		(k.uuid != "" && !strings.EqualFold(k.uuid, uuid)) {
		return ""
	}
	if file != "" {
		id, err := internalTrackID(ctx, db, lib, file)
		// An unqualified ID can belong to a temporary folder list,
		// not the library. The exact on-volume path decides (#592).
		if err != nil || id <= 0 || (k.uuid != "" && k.id > 0 && k.id != id) {
			return ""
		}
		k.id = id
	}
	var originID sql.NullInt64
	var originUUID sql.NullString
	if db.QueryRowContext(ctx, "SELECT originTrackId, originDatabaseUuid FROM Track WHERE id=?", k.id).Scan(&originID, &originUUID) != nil {
		return ""
	}
	if originID.Int64 > 0 && originUUID.String != "" {
		k.id, uuid = originID.Int64, originUUID.String
	}
	// The desktop writer preserves originDatabaseUuid's case.
	name := fmt.Sprintf("%d %s.stems", k.id, strings.TrimSpace(uuid))
	if _, _, ok := stems.ParseStemFilename(name); !ok {
		return ""
	}
	return name
}

func (s *Server) loadVocalEnvelope(k radarTrack) (*vocalEnvelope, string) {
	select {
	case <-s.closed:
		return nil, "missing"
	default:
	}
	if s.batchLoading() {
		return nil, "pending"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	lib, file := s.radarLibrary(ctx, k)
	if lib == "" {
		return nil, "missing"
	}
	name := radarFilename(ctx, lib, file, k)
	if name == "" || ctx.Err() != nil || s.onEjectingDrive(lib) {
		return nil, "missing"
	}
	return readRadarFile(lib, name)
}

func readRadarFile(lib, name string) (*vocalEnvelope, string) {
	// Probe only the database spelling and the common normalized spellings.
	// Avoid a directory scan on large drives. FAT may alias all of them.
	names := []string{name}
	if lower := strings.ToLower(name); lower != name {
		names = append(names, lower)
	}
	if upper := strings.ToUpper(strings.TrimSuffix(name, ".stems")) + ".stems"; upper != name {
		names = append(names, upper)
	}
	// Engine's native file takes precedence. Do not attribute the activity
	// of an older, hidden EngineX render to that track.
	native := stems.Dir(lib, false)
	if err := stems.VerifyStemsDir(lib, native); err == nil {
		for _, candidate := range names {
			if _, err := os.Lstat(filepath.Join(native, candidate)); err == nil {
				return nil, "native"
			} else if !errors.Is(err, os.ErrNotExist) {
				return nil, "missing"
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, "missing"
	}
	dir := stems.Dir(lib, true)
	if stems.VerifyStemsDir(lib, dir) != nil {
		return nil, "missing"
	}
	var before os.FileInfo
	for _, candidate := range names {
		info, err := os.Lstat(filepath.Join(dir, candidate))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil || !info.Mode().IsRegular() || (before != nil && !os.SameFile(before, info)) {
			return nil, "missing" // distinct case variants are ambiguous
		}
		name, before = candidate, info
	}
	if before == nil {
		return nil, "missing"
	}
	f, err := os.OpenInRoot(dir, name)
	if err != nil {
		return nil, "missing"
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !os.SameFile(before, info) {
		return nil, "missing"
	}
	if v := readVocalEnvelope(f, info.Size()); v != nil {
		return v, ""
	}
	// Companion names follow the actual spelling of the file. Reject
	// links, non-regular files, wrong sizes and replaced descriptors.
	side := name + ".exvr"
	st, err := os.Lstat(filepath.Join(dir, side))
	if err != nil || !st.Mode().IsRegular() || st.Size() < 29 || st.Size() > radarMaxBins+28 {
		return nil, "analysis"
	}
	h, err := os.OpenInRoot(dir, side)
	if err != nil {
		return nil, "analysis"
	}
	defer h.Close()
	sideInfo, err := h.Stat()
	if err != nil || !os.SameFile(st, sideInfo) {
		return nil, "analysis"
	}
	if v := readVocalHint(f, info.Size(), h, sideInfo.Size()); v != nil {
		return v, ""
	}
	return nil, "analysis"
}
