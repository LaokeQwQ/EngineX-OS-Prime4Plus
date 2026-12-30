package bridge

// The small waveforms of a rekordbox stick's list rows, for a player linked to the one that has the stick.
//
// On the deck with the stick the UI hook draws them itself from the stick's ANLZ files (tools/ui-mod/rekordbox_browse.h:
// the table .rb-bridge-browse, sc_rbb_scan_anlz_file and sc_rbb_encode_bins). A linked player has neither, so this deck's
// service makes the same picture for it. The two are held together by one set of files in
// tools/ui-mod/testdata/listwave, which both tests read.
//
// Only the table's tracks have a picture: they are the rows rekordbox made. Nothing is written to the stick.

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"io/fs"
	"math"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// ListWaveLen is one overview as Engine holds it before compressing: the two entry counts, the samples an entry,
	// 1,024 entries of low, mid and high, and the highest of each.
	ListWaveLen = 24 + 1024*3 + 3
	// ListWaveMaxIDs bounds one question.
	ListWaveMaxIDs = 16

	listWaveIndex         = "Engine Library/Database2/.rb-bridge-browse"
	listWaveMaxIndexBytes = 16 << 20 // SC_RBB_MAX_INDEX_BYTES
	listWaveMaxSection    = 4 << 20  // SC_RBB_MAX_SECTION_BYTES
	listWaveCacheCap      = 64       // pictures of this deck's sticks, about 200 KB
	listWaveTablesCap     = 4
	listWaveNoneTTL       = 5 * time.Second // as SC_RBB_NEG_TTL_SECS
	// How long a row waits for the slot or for a LOAD before it is "later": the asking deck must hear it in time, or it
	// takes this one for silent.
	listWaveTurnWait = 100 * time.Millisecond
)

// ListWaveState is what one row's question ended in.
type ListWaveState uint8

const (
	ListWaveNone    ListWaveState = iota // no picture: no rekordbox row, or no waveform in its files
	ListWavePicture                      // Raw is the overview
	ListWaveLater                        // not looked at: a track is being loaded, or the time ran out
)

// ListWave is one row's answer.
type ListWave struct {
	ID    int64
	State ListWaveState
	Raw   []byte // ListWaveLen bytes when State is ListWavePicture
}

type listWaveTrack struct {
	ap  string
	dur float64
	sr  uint32
}

type listWaveTable struct {
	file   OnDemandFileID
	uuid   string
	tracks map[int64]listWaveTrack
}

type listWaveKey struct {
	mount pinnedMountKey
	file  OnDemandFileID
	id    int64
}

type listWaveEntry struct {
	raw  []byte // nil: none
	at   time.Time
	used uint64
}

// ListWaves answers ids (at most ListWaveMaxIDs) of the rekordbox library uuid on the stick at mount. It reads one file
// at a time, on a slot of its own, never one a LOAD waits for; while busy says a track is being loaded it does not read at
// all, and answers "later" for the rows it has not looked at when ctx runs out.
func (b *OnDemandBuilder) ListWaves(ctx context.Context, mount, uuid string, ids []int64, busy func() bool) ([]ListWave, error) {
	if b == nil || uuid == "" || len(ids) == 0 || len(ids) > ListWaveMaxIDs {
		return nil, ErrOnDemandNotFound
	}
	if isVolumeEjecting(mount) {
		return nil, ErrOnDemandUnavailable
	}
	if Off(mount) { // the DJ switched rekordbox off for this drive: its analysis is not taken either
		return nil, ErrOnDemandNotFound
	}
	root, key, err := openPinnedRoot(b.cfg.MediaRoot, mount, b.cfg.RequireMountpoint)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	out := make([]ListWave, len(ids))
	for i, id := range ids {
		out[i].ID = id
	}
	table, err := b.listWaveTableOf(root, key, func() (func(), bool) { return b.listWaveTurn(ctx, busy) })
	if errors.Is(err, errListWaveLater) {
		for i := range out {
			out[i].State = ListWaveLater
		}
		return out, nil
	}
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return out, nil // no rekordbox table: an Engine library's rows carry their own pictures
		}
		return nil, ErrOnDemandUnavailable
	}
	if table.uuid != uuid {
		return nil, ErrOnDemandUUIDMismatch
	}
	for i, id := range ids {
		track, ok := table.tracks[id]
		if !ok {
			continue
		}
		k := listWaveKey{mount: key, file: table.file, id: id}
		if raw, found := b.listWaveCached(k); found {
			if raw != nil {
				out[i].State, out[i].Raw = ListWavePicture, raw
			}
			continue
		}
		release, ok := b.listWaveTurn(ctx, busy)
		if !ok {
			out[i].State = ListWaveLater
			continue
		}
		raw, rerr := listWaveOfTrack(ctx, root, mount, track)
		release()
		if rerr != nil {
			out[i].State = ListWaveLater
			continue
		}
		b.listWaveKeep(k, raw)
		if raw != nil {
			out[i].State, out[i].Raw = ListWavePicture, raw
		}
	}
	// Another stick may have taken the mount while it was read.
	if err := verifyMountPinned(key); err != nil {
		return nil, err
	}
	return out, nil
}

// listWaveTurn waits a moment for the one reading slot, and for no track to be loading.
func (b *OnDemandBuilder) listWaveTurn(ctx context.Context, busy func() bool) (release func(), ok bool) {
	ctx, cancel := context.WithTimeout(ctx, listWaveTurnWait)
	defer cancel()
	b.listMu.Lock()
	if b.listSem == nil {
		b.listSem = make(chan struct{}, 1)
	}
	sem := b.listSem
	b.listMu.Unlock()
	for ctx.Err() == nil {
		if busy == nil || !busy() {
			select {
			case sem <- struct{}{}:
				if ctx.Err() == nil && (busy == nil || !busy()) {
					return func() { <-sem }, true
				}
				<-sem // a LOAD could start while we waited for the current reader
			case <-ctx.Done():
				return nil, false
			}
		}
		select {
		case <-time.After(10 * time.Millisecond):
		case <-ctx.Done():
		}
	}
	return nil, false
}

func (b *OnDemandBuilder) listWaveCached(k listWaveKey) (raw []byte, found bool) {
	b.listMu.Lock()
	defer b.listMu.Unlock()
	e := b.listWaves[k]
	if e == nil || e.raw == nil && time.Since(e.at) >= listWaveNoneTTL {
		return nil, false
	}
	b.listTick++
	e.used = b.listTick
	return e.raw, true
}

func (b *OnDemandBuilder) listWaveKeep(k listWaveKey, raw []byte) {
	b.listMu.Lock()
	defer b.listMu.Unlock()
	if b.listWaves == nil {
		b.listWaves = map[listWaveKey]*listWaveEntry{}
	}
	if b.listWaves[k] == nil && len(b.listWaves) >= listWaveCacheCap {
		var oldest listWaveKey
		var used uint64 = math.MaxUint64
		for key, e := range b.listWaves {
			if e.used < used {
				oldest, used = key, e.used
			}
		}
		delete(b.listWaves, oldest)
	}
	b.listTick++
	b.listWaves[k] = &listWaveEntry{raw: raw, at: time.Now(), used: b.listTick}
}

var errListWaveLater = errors.New("the list's table waits for its turn")

// listWaveTableOf is the stick's table, read again only when the file is another one. Only that reading needs a turn: the pictures
// this deck already has are given out at any time.
func (b *OnDemandBuilder) listWaveTableOf(root *os.Root, key pinnedMountKey, turn func() (release func(), ok bool)) (*listWaveTable, error) {
	open := func() (*os.File, os.FileInfo, error) {
		f, err := openRootFileNonblock(root, listWaveIndex)
		if err != nil {
			return nil, nil, err
		}
		st, err := f.Stat()
		if err != nil {
			f.Close()
			return nil, nil, err
		}
		return f, st, nil
	}
	f, st, err := open()
	if err != nil {
		return nil, err
	}
	defer func() { f.Close() }()
	id := statFileInfoID(st)
	known := func() *listWaveTable {
		b.listMu.Lock()
		defer b.listMu.Unlock()
		if t := b.listTables[key]; t != nil && t.file == id {
			return t
		}
		return nil
	}
	if t := known(); t != nil {
		return t, nil
	}
	if st.Size() > listWaveMaxIndexBytes {
		return nil, ErrOnDemandLimit
	}
	release, ok := turn()
	if !ok {
		return nil, errListWaveLater
	}
	defer release()
	if g, now, err := open(); err == nil { // it can have been replaced while this waited
		f.Close()
		if f, id = g, statFileInfoID(now); now.Size() > listWaveMaxIndexBytes {
			return nil, ErrOnDemandLimit
		}
	}
	if t := known(); t != nil {
		return t, nil // the one that had the turn before has read it
	}
	raw, err := io.ReadAll(io.LimitReader(f, listWaveMaxIndexBytes+1))
	if err != nil {
		return nil, err
	}
	t, ok := parseListWaveTable(string(raw))
	if !ok {
		return nil, ErrOnDemandDegraded
	}
	t.file = id
	b.listMu.Lock()
	if b.listTables == nil || b.listTables[key] == nil && len(b.listTables) >= listWaveTablesCap {
		b.listTables = map[pinnedMountKey]*listWaveTable{}
	}
	b.listTables[key] = t
	b.listMu.Unlock()
	return t, nil
}

// parseListWaveTable reads an RBB1 table's track rows as sc_rbb_parse_index_buf does.
func parseListWaveTable(body string) (*listWaveTable, bool) {
	head, rest, ok := strings.Cut(body, "\n")
	head, magic := strings.CutPrefix(head, "RBB1 ")
	if !ok || !magic {
		return nil, false
	}
	uuid, _, _ := strings.Cut(strings.ReplaceAll(strings.ReplaceAll(head, "\t", " "), "\r", " "), " ")
	if uuid == "" || len(uuid) >= 64 {
		return nil, false
	}
	t := &listWaveTable{uuid: uuid, tracks: map[int64]listWaveTrack{}}
	for rest != "" {
		var line string
		line, rest, _ = strings.Cut(rest, "\n")
		f := strings.SplitN(strings.TrimSuffix(line, "\r"), "\t", 5)
		if len(f) != 5 || f[0] != "T" {
			continue
		}
		id, err := strconv.ParseInt(f[1], 10, 64)
		if err != nil || id <= 0 || !listWaveSafeRel(f[4]) {
			continue
		}
		sr, err := strconv.ParseUint(f[3], 10, 32)
		if err != nil || sr < 8000 || sr > 384000 {
			sr = 44100
		}
		t.tracks[id] = listWaveTrack{ap: f[4], dur: listWaveSeconds(f[2]), sr: uint32(sr)}
	}
	return t, true
}

// listWaveSeconds is sc_rbb_parse_nonneg_double, digit by digit, so that both decks count the same samples.
func listWaveSeconds(s string) float64 {
	i, val := 0, 0.0
	digit := func() bool { return i < len(s) && s[i] >= '0' && s[i] <= '9' }
	if !digit() {
		return 0
	}
	for ; digit(); i++ {
		val = float64(val*10.0) + float64(s[i]-'0')
	}
	if i < len(s) && s[i] == '.' {
		i++
		for scale := 0.1; digit(); i++ {
			val += float64(float64(s[i]-'0') * scale)
			scale *= 0.1
		}
	}
	if i != len(s) || !(val >= 0 && val <= 86400*7) {
		return 0
	}
	return val
}

func listWaveSafeRel(p string) bool {
	p = strings.TrimLeft(p, "/")
	if p == "" || strings.ContainsAny(p, "\\\x00") {
		return false
	}
	for _, seg := range strings.Split(strings.TrimSuffix(p, "/"), "/") {
		if seg == "." || seg == ".." {
			return false
		}
	}
	return true
}

// listWaveOfTrack is sc_rbb_build_from_anlz: the .2EX's three bands, else the .EXT's colours, else the .DAT's one.
// A nil picture without an error: the track's files have none.
func listWaveOfTrack(ctx context.Context, root *os.Root, mount string, t listWaveTrack) ([]byte, error) {
	base := strings.TrimLeft(t.ap, "/")
	lower := false
	if n := len(base); n >= 4 && base[n-4] == '.' {
		lower = base[n-3] >= 'a' && base[n-3] <= 'z'
		base = base[:n-4]
	}
	for mode, ext := range []string{".2EX", ".EXT", ".DAT"} {
		names := []string{base + ext}
		if lower {
			names = []string{base + strings.ToLower(ext), base + ext}
		}
		for _, name := range names {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if isVolumeEjecting(mount) {
				return nil, ErrOnDemandUnavailable
			}
			f, err := openRootFileNonblock(root, name)
			if err != nil {
				if errors.Is(err, fs.ErrNotExist) {
					continue
				}
				return nil, nil // not a file, or none that can be opened: no picture
			}
			kind, data, width, count := scanListWave(f, mode)
			f.Close()
			if data != nil {
				return encodeListWave(kind, data, width, count, t.dur, t.sr), nil
			}
		}
	}
	return nil, nil
}

const (
	listWaveNoKind = iota
	listWavePWV6
	listWavePWV4
	listWavePWV5
	listWaveMono // PWAV, PWV2, PWV3
)

// scanListWave is sc_rbb_scan_anlz_file: the best waveform section of one ANLZ file for mode 0 (.2EX: PWV6), 1 (.EXT:
// PWV4, PWV5, PWV3) or 2 (.DAT: PWAV, PWV2). It stops at the best one, so a .2EX's large waveform is never read.
func scanListWave(f io.ReaderAt, mode int) (kind int, best []byte, width, count uint32) {
	at := func(b []byte, off uint64) bool {
		n, _ := f.ReadAt(b, int64(off))
		return n == len(b)
	}
	var head [24]byte
	if !at(head[:12], 0) || string(head[:4]) != "PMAI" {
		return
	}
	headLen, fileLen := uint64(binary.BigEndian.Uint32(head[4:])), uint64(binary.BigEndian.Uint32(head[8:]))
	if headLen < 12 || fileLen != 0 && fileLen < headLen {
		return
	}
	bestPrio, stop := 0, []int{5, 4, 2}[mode]
	off := headLen
	for range 128 {
		if fileLen != 0 && off+12 > fileLen {
			break
		}
		if !at(head[:12], off) {
			break
		}
		tag := string(head[:4])
		sh, sn := uint64(binary.BigEndian.Uint32(head[4:])), uint64(binary.BigEndian.Uint32(head[8:]))
		if sh < 12 || sn < sh || sn > listWaveMaxSection || fileLen != 0 && off+sn > fileLen {
			break
		}
		k, prio := listWaveNoKind, 0
		switch {
		case mode == 0 && tag == "PWV6":
			k, prio = listWavePWV6, 5
		case mode == 1 && tag == "PWV4":
			k, prio = listWavePWV4, 4
		case mode == 1 && tag == "PWV5":
			k, prio = listWavePWV5, 3
		case mode == 1 && tag == "PWV3":
			k, prio = listWaveMono, 2
		case mode == 2 && tag == "PWAV":
			k, prio = listWaveMono, 2
		case mode == 2 && tag == "PWV2":
			k, prio = listWaveMono, 1
		}
		if k != listWaveNoKind && prio > bestPrio && sn >= 20 {
			need := uint64(24)
			if k == listWavePWV6 || tag == "PWAV" || tag == "PWV2" {
				need = 20
			}
			if sh >= need && at(head[12:need], off+12) {
				w, n := uint32(1), binary.BigEndian.Uint32(head[12:])
				if k == listWavePWV6 || k == listWavePWV4 || k == listWavePWV5 || tag == "PWV3" {
					w, n = binary.BigEndian.Uint32(head[12:]), binary.BigEndian.Uint32(head[16:])
				}
				if k == listWavePWV4 {
					w = 6
				}
				minW := uint32(1)
				switch k {
				case listWavePWV6:
					minW = 3
				case listWavePWV4:
					minW = 6
				case listWavePWV5:
					minW = 2
				}
				size := uint64(w) * uint64(n)
				if w >= minW && n > 0 && size <= sn-sh && size <= listWaveMaxSection {
					data := make([]byte, size)
					if at(data, off+sh) {
						kind, best, width, count, bestPrio = k, data, w, n, prio
						if prio >= stop {
							return
						}
					}
				}
			}
		}
		off += sn
	}
	return
}

// encodeListWave is sc_rbb_encode_bins (with its blue tint of a waveform of one colour), before compression.
func encodeListWave(kind int, data []byte, width, count uint32, dur float64, sr uint32) []byte {
	const bins = 1024
	raw := make([]byte, ListWaveLen)
	if sr == 0 {
		sr = 44100
	}
	samples := uint64(bins)
	if dur > 0 {
		samples = uint64(float64(dur*float64(sr)) + 0.5)
	}
	if samples == 0 {
		samples = bins
	}
	binary.BigEndian.PutUint64(raw, bins)
	binary.BigEndian.PutUint64(raw[8:], bins)
	binary.BigEndian.PutUint64(raw[16:], math.Float64bits(float64(samples)/bins))
	var top [3]byte
	for i := uint64(0); i < bins; i++ {
		lo, hi := i*uint64(count)/bins, (i+1)*uint64(count)/bins
		if hi <= lo {
			hi = lo + 1
		}
		var peak [3]byte
		for j := lo; j < hi && j < uint64(count); j++ {
			p := data[j*uint64(width):]
			var v [3]byte
			switch kind {
			case listWavePWV6:
				v = [3]byte{p[0], p[1], p[2]}
			case listWavePWV4:
				v = [3]byte{p[3], p[4], p[5]}
			case listWavePWV5:
				w := uint32(binary.BigEndian.Uint16(p))
				h := w >> 2 & 31
				for c, shift := range []uint32{13, 10, 7} {
					v[c] = byte((w >> shift & 7) * 255 * h / (7 * 31))
				}
			default:
				m := byte(uint32(p[0]&31) * 255 / 31)
				v = [3]byte{m / 4, m / 2, m}
			}
			for c := range 3 {
				peak[c] = max(peak[c], v[c])
				top[c] = max(top[c], v[c])
			}
		}
		copy(raw[24+i*3:], peak[:])
	}
	copy(raw[24+bins*3:], top[:])
	return raw
}

// listWaveState is the builder's part for the list pictures.
type listWaveState struct {
	listMu     sync.Mutex
	listSem    chan struct{}
	listTick   uint64
	listWaves  map[listWaveKey]*listWaveEntry
	listTables map[pinnedMountKey]*listWaveTable
}
