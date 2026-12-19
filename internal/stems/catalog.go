package stems

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	// RenderHistoryName stores recent stems-processor render receipts in StateDir.
	RenderHistoryName = "stems-render-history.json"
	// RenderedLogName stores atomic append-only .stems creation/rename events
	// written by libengine-ui-hook when Engine places a rendered stems file.
	RenderedLogName = "stems-rendered.log"

	EngineHTDemucs       = "htdemucs"
	EngineOfficial       = "engine"
	EngineHPSS           = "hpss"
	EngineStock          = "stock"
	EngineDesktop        = "desktop"
	BackendLocalFallback = "local-fallback"

	maxRenderReceipts     = 64
	maxRenderedLogEntries = maxRenderReceipts * 2
	maxRenderedLogBytes   = 256 << 10
	fatMTimeToleranceSec  = 2
	receiptWindowSec      = 120
	maxProvenanceTagLen   = 64
	dbQueryChunkSize      = 400
)

// RenderReceipt records which actual separation engine produced a render.
type RenderReceipt struct {
	ID               string `json:"id,omitempty"`
	Identifier       string `json:"identifier,omitempty"`       // "<libRoot>/<originTrackId> <originDatabaseUuid>" when known
	Engine           string `json:"engine"`                     // canonical: htdemucs | engine | hpss | stock
	Backend          string `json:"backend,omitempty"`          // raw renderer backend id
	RequestedBackend string `json:"requestedBackend,omitempty"` // original remote backend when Fallback=true
	Model            string `json:"model,omitempty"`            // e.g. htdemucs, official, local-stft
	Target           string `json:"target,omitempty"`           // official | auto | lan | server | local
	Host             string `json:"host,omitempty"`             // LAN hostname, redacted endpoint host, or "deck"
	Fallback         bool   `json:"fallback,omitempty"`         // remote renderer fell back to on-deck local separator
	StartedAt        int64  `json:"startedAt,omitempty"`        // unix seconds
	CompletedAt      int64  `json:"completedAt"`                // unix seconds
	FileSize         int64  `json:"fileSize,omitempty"`         // placed .stems byte size when known
	FileMTime        int64  `json:"fileMtime,omitempty"`        // placed .stems unix mtime when known
}

// RenderedEvent records one Engine .stems placement observed by libengine-ui-hook.
type RenderedEvent struct {
	Timestamp  int64
	SizeBytes  int64
	MTimeUnix  int64
	Identifier string
}

// StemFileInfo describes one .stems file on disk merged with m.db metadata,
// EngineX provenance, and live playback/open-FD safety status.
type StemFileInfo struct {
	// A locally named output can still belong to an exported track. Keep the
	// database origin distinct from the filename's origin for identity checks.
	TrackOriginID      int64  `json:"-"`
	TrackOriginUUID    string `json:"-"`
	Drive              string `json:"drive"`
	DriveKind          string `json:"driveKind,omitempty"`
	LibraryRoot        string `json:"libraryRoot"`
	Filename           string `json:"filename"`
	OriginTrackID      int64  `json:"originTrackId,omitempty"`
	OriginDatabaseUUID string `json:"originDatabaseUuid,omitempty"`
	TrackID            int64  `json:"trackId,omitempty"`
	Title              string `json:"title,omitempty"`
	Artist             string `json:"artist,omitempty"`
	Album              string `json:"album,omitempty"`
	TrackPath          string `json:"trackPath,omitempty"`
	Resolved           bool   `json:"resolved"`
	// LibraryUUID is the databaseUuid of the m.db the stem lives in (the current
	// library, not the origin of a copied track). Renderable is true only when
	// the stem resolved to a Track row of that very database, so that
	// (LibraryUUID, TrackID) names one track without guessing.
	LibraryUUID string `json:"libraryUuid,omitempty"`
	Renderable  bool   `json:"renderable"`
	// BlockedReason is a machine code for a row that is not actionable although
	// its track may be known: "twin_library" (two listed libraries report the
	// same database UUID) or "linked_database" (Database2 or m.db is a symlink).
	BlockedReason string `json:"blockedReason,omitempty"`
	// SharedOrigin: the file is named after an origin (track id and database UUID) that two or more tracks of this
	// library carry, so the name points at all of them and this row shows only one, chosen by row order. The Stems
	// Manager does not act on it (BlockedSharedOrigin); the deck's labels still read it.
	SharedOrigin     bool   `json:"sharedOrigin,omitempty"`
	SizeBytes        int64  `json:"sizeBytes"`
	MTimeUnix        int64  `json:"mtimeUnix"`
	Engine           string `json:"engine"`
	Backend          string `json:"backend,omitempty"`
	RequestedBackend string `json:"requestedBackend,omitempty"`
	Model            string `json:"model,omitempty"`
	Target           string `json:"target,omitempty"`
	Host             string `json:"host,omitempty"`
	Fallback         bool   `json:"fallback,omitempty"`
	EngineLabel      string `json:"engineLabel"`
	CreatedAt        string `json:"createdAt,omitempty"`
	// Token is the Stems Manager's opaque identity of the row's track (pkg/webui stems_manager.go, stemsTokenOf): the page sends it
	// back with a request, and the server acts only while the track still yields the same token. Empty on rows that are not
	// actionable and outside the Stems Manager.
	Token string `json:"token,omitempty"`
}

// TrackMeta holds read-only track metadata resolved from m.db or fallback maps.
type TrackMeta struct {
	TrackID            int64
	OriginTrackID      int64
	OriginDatabaseUUID string
	Title              string
	Artist             string
	Album              string
	TrackPath          string
}

// ScanOptions configures ScanLibrary.
type ScanOptions struct {
	LibraryRoot       string
	DriveName         string
	DriveKind         string
	DriveRoot         string // mount root for making track paths drive-relative when applicable
	Receipts          []RenderReceipt
	Now               time.Time
	FallbackTrackMeta func(info StemFileInfo) (TrackMeta, bool)
}

// IsSafeStemFilename reports whether name is a single plain .stems filename
// with no path separators, traversal components, control characters, or
// non-.stems extensions (such as .stems_temp).
func IsSafeStemFilename(name string) bool {
	if name == "" || name == "." || name == ".." {
		return false
	}
	if strings.HasPrefix(name, "._") {
		return false
	}
	if strings.ContainsAny(name, `/\`) {
		return false
	}
	if filepath.Base(name) != name {
		return false
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return strings.HasSuffix(strings.ToLower(name), ".stems")
}

// ParseStemFilename parses Engine OS's "<originTrackId> <originDatabaseUuid>.stems"
// naming convention. Returns ok=false for non-.stems or non-standard names.
func ParseStemFilename(name string) (originTrackID int64, originUUID string, ok bool) {
	if !IsSafeStemFilename(name) {
		return 0, "", false
	}
	base := name[:len(name)-len(".stems")]
	idPart, uuidPart, found := strings.Cut(base, " ")
	if !found {
		return 0, "", false
	}
	id, err := strconv.ParseInt(idPart, 10, 64)
	// Only the canonical decimal spelling names a track: Engine never pairs
	// "010 <uuid>.stems" or "+10 <uuid>.stems" with track 10.
	if err != nil || id <= 0 || strconv.FormatInt(id, 10) != idPart {
		return 0, "", false
	}
	uuidPart = strings.TrimSpace(uuidPart)
	if uuidPart == "" {
		return 0, "", false
	}
	return id, uuidPart, true
}

// SanitizeProvenanceTag strips control characters, trims whitespace, and caps
// untrusted remote backend/model/target labels to maxProvenanceTagLen runes.
func SanitizeProvenanceTag(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	var b strings.Builder
	count := 0
	for _, r := range raw {
		if r < 0x20 || r == 0x7f {
			continue
		}
		if r == '|' {
			r = '/'
		}
		b.WriteRune(r)
		count++
		if count >= maxProvenanceTagLen {
			break
		}
	}
	return strings.TrimSpace(b.String())
}

// NormalizeEngine maps backend/engine strings onto canonical identifiers
// aligned with EngineX stems backends (htdemucs, engine, hpss, stock).
func NormalizeEngine(raw string) string {
	clean := strings.ToLower(SanitizeProvenanceTag(raw))
	switch clean {
	case "", "stock", "unknown", "untracked":
		return EngineStock
	case "desktop":
		return EngineDesktop
	case "htdemucs", "demucs", "neural":
		return EngineHTDemucs
	case "engine", "official", "official-engine", "enginedj":
		return EngineOfficial
	case "hpss", "local", "local-stft", "local-fallback", "on-deck", "deck":
		return EngineHPSS
	default:
		return clean
	}
}

// EngineLabel formats a concise human-readable engine/provenance label.
func EngineLabel(engine, model, target, host string, fallback bool) string {
	eng := NormalizeEngine(engine)
	var base string
	switch eng {
	case EngineHTDemucs:
		base = "htdemucs"
		if model != "" && !strings.EqualFold(model, "htdemucs") {
			base += " / " + model
		}
	case EngineOfficial:
		base = "Engine (Official)"
	case EngineHPSS:
		base = "On Deck (hpss)"
	case EngineStock:
		return "Deck (stock Engine)"
	case EngineDesktop:
		return "Engine DJ Desktop"
	default:
		base = eng
	}
	var loc string
	switch strings.ToLower(strings.TrimSpace(target)) {
	case "lan":
		if host != "" && host != "deck" {
			loc = "LAN: " + host
		} else {
			loc = "LAN"
		}
	case "server":
		if host != "" && host != "deck" {
			loc = "Server: " + host
		} else {
			loc = "Server"
		}
	case "official":
		if eng != EngineOfficial {
			loc = "Official"
		}
	}
	if loc != "" {
		base += " (" + loc + ")"
	}
	if fallback {
		base += " +deck fallback"
	}
	return base
}

// RedactHost strips scheme credentials, paths, and query parameters from an
// endpoint URL so provenance files never leak secrets.
func RedactHost(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if strings.Contains(raw, "://") {
		if u, err := url.Parse(raw); err == nil && u.Host != "" {
			return u.Host
		}
	}
	if at := strings.LastIndex(raw, "@"); at >= 0 {
		raw = raw[at+1:]
	}
	if i := strings.IndexAny(raw, "/?#"); i >= 0 {
		raw = raw[:i]
	}
	return strings.TrimSpace(raw)
}

// AppendRenderReceipt appends r to <stateDir>/stems-render-history.json,
// keeping the newest maxRenderReceipts entries atomically.
func normalizeReceipt(r RenderReceipt) RenderReceipt {
	if r.Fallback {
		if r.RequestedBackend == "" && r.Backend != "" && !strings.EqualFold(r.Backend, BackendLocalFallback) {
			r.RequestedBackend = SanitizeProvenanceTag(r.Backend)
		}
		r.Engine = EngineHPSS
		r.Backend = BackendLocalFallback
		if r.Model == "" || strings.EqualFold(r.Model, EngineHTDemucs) {
			r.Model = "local-stft"
		}
	} else {
		r.Engine = NormalizeEngine(cmp.Or(r.Engine, r.Backend))
		r.Backend = SanitizeProvenanceTag(cmp.Or(r.Backend, r.Engine))
	}
	r.RequestedBackend = SanitizeProvenanceTag(r.RequestedBackend)
	r.Model = SanitizeProvenanceTag(r.Model)
	r.Target = SanitizeProvenanceTag(r.Target)
	r.Host = SanitizeProvenanceTag(RedactHost(r.Host))
	return r
}

func sameStemIdent(a, b string) bool {
	na := filepath.Clean(strings.TrimSuffix(strings.TrimSpace(a), ".stems"))
	nb := filepath.Clean(strings.TrimSuffix(strings.TrimSpace(b), ".stems"))
	if na == "" || nb == "" {
		return false
	}
	return na == nb || strings.EqualFold(filepath.Base(na), filepath.Base(nb))
}

func loadRawRenderReceipts(stateDir string) []RenderReceipt {
	stateDir = strings.TrimSpace(stateDir)
	if stateDir == "" {
		return nil
	}
	b, err := os.ReadFile(filepath.Join(stateDir, RenderHistoryName))
	if err != nil {
		return nil
	}
	var out []RenderReceipt
	if err := json.Unmarshal(b, &out); err != nil {
		return nil
	}
	return out
}

// LoadRenderedEvents reads <stateDir>/stems-rendered.log and coalesces same-file
// open+rename pairs from one Engine placement. Missing or unsafe files return nil.
func LoadRenderedEvents(stateDir string) []RenderedEvent {
	stateDir = strings.TrimSpace(stateDir)
	if stateDir == "" {
		return nil
	}
	p := filepath.Join(stateDir, RenderedLogName)
	fi, err := os.Lstat(p)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() <= 0 || fi.Size() > maxRenderedLogBytes {
		return nil
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return nil
	}
	var raw []RenderedEvent
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(strings.TrimRight(line, "\r"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Split(line, "\t")
		var ts, sz, mt int64
		var ident string
		switch len(fields) {
		case 4:
			var err1, err2, err3 error
			ts, err1 = strconv.ParseInt(strings.TrimSpace(fields[0]), 10, 64)
			sz, err2 = strconv.ParseInt(strings.TrimSpace(fields[1]), 10, 64)
			mt, err3 = strconv.ParseInt(strings.TrimSpace(fields[2]), 10, 64)
			if err1 != nil || err2 != nil || err3 != nil {
				continue
			}
			ident = fields[3]
		case 2:
			var err1 error
			ts, err1 = strconv.ParseInt(strings.TrimSpace(fields[0]), 10, 64)
			if err1 != nil {
				continue
			}
			ident = fields[1]
		default:
			continue
		}
		ident = strings.TrimSpace(ident)
		if ts <= 0 || ident == "" || !strings.HasPrefix(ident, "/") || strings.ContainsAny(ident, "\x00\\") {
			continue
		}
		clean := filepath.Clean(strings.TrimSuffix(ident, ".stems"))
		if _, _, ok := ParseStemFilename(filepath.Base(clean) + ".stems"); !ok {
			continue
		}
		ev := RenderedEvent{
			Timestamp:  ts,
			SizeBytes:  max(0, sz),
			MTimeUnix:  mt,
			Identifier: clean,
		}
		if len(raw) > 0 {
			prev := &raw[len(raw)-1]
			dt := ev.Timestamp - prev.Timestamp
			if prev.SizeBytes == 0 && ev.SizeBytes > 0 && dt >= 0 && dt <= 5 && strings.EqualFold(prev.Identifier, ev.Identifier) {
				*prev = ev
				continue
			}
		}
		raw = append(raw, ev)
	}
	return raw
}

// BindRenderedIdentifiers pairs untagged stems-processor receipts with
// hook-recorded Engine .stems placement events one-to-one without mutating input.
func BindRenderedIdentifiers(receipts []RenderReceipt, events []RenderedEvent) []RenderReceipt {
	if len(receipts) == 0 {
		return nil
	}
	out := slices.Clone(receipts)
	if len(events) == 0 {
		return out
	}

	usedReceipt := make([]bool, len(out))
	usedEvent := make([]bool, len(events))

	// First retire events already owned by receipts that already carry an Identifier.
	for ri := range out {
		if out[ri].Identifier == "" {
			continue
		}
		usedReceipt[ri] = true
		bestEI := -1
		bestDelta := int64(1<<62 - 1)
		for ei, ev := range events {
			if usedEvent[ei] || !sameStemIdent(out[ri].Identifier, ev.Identifier) {
				continue
			}
			stampMatch := out[ri].FileSize > 0 && ev.SizeBytes > 0 && sameFileStamp(out[ri].FileSize, out[ri].FileMTime, ev.SizeBytes, ev.MTimeUnix)
			if !stampMatch && out[ri].CompletedAt != 0 && !receiptTimeMatches(out[ri], ev.Timestamp) {
				continue
			}
			d := ev.Timestamp - out[ri].CompletedAt
			if d < 0 {
				d = -d
			}
			if d < bestDelta {
				bestDelta = d
				bestEI = ei
			}
		}
		if bestEI >= 0 {
			usedEvent[bestEI] = true
			if out[ri].FileSize == 0 && events[bestEI].SizeBytes > 0 {
				out[ri].FileSize = events[bestEI].SizeBytes
				out[ri].FileMTime = events[bestEI].MTimeUnix
			}
		}
	}

	type candidate struct {
		ri        int
		ei        int
		post      bool
		afterExit bool
		delta     int64
		hasStat   bool
	}
	var cands []candidate
	for ri, r := range out {
		if usedReceipt[ri] {
			continue
		}
		for ei, ev := range events {
			if usedEvent[ei] || !receiptTimeMatches(r, ev.Timestamp) {
				continue
			}
			d := ev.Timestamp - r.CompletedAt
			if d < 0 {
				d = -d
			}
			cands = append(cands, candidate{
				ri:        ri,
				ei:        ei,
				post:      ev.Timestamp >= r.CompletedAt-fatMTimeToleranceSec,
				afterExit: ev.Timestamp >= r.CompletedAt,
				delta:     d,
				hasStat:   ev.SizeBytes > 0,
			})
		}
	}
	sort.Slice(cands, func(i, j int) bool {
		a, b := cands[i], cands[j]
		if a.post != b.post {
			return a.post
		}
		if a.afterExit != b.afterExit {
			return a.afterExit
		}
		if a.delta != b.delta {
			return a.delta < b.delta
		}
		if a.hasStat != b.hasStat {
			return a.hasStat
		}
		if a.ri != b.ri {
			return a.ri > b.ri
		}
		return a.ei > b.ei
	})
	for _, c := range cands {
		if usedReceipt[c.ri] || usedEvent[c.ei] {
			continue
		}
		usedReceipt[c.ri] = true
		usedEvent[c.ei] = true
		ev := events[c.ei]
		out[c.ri].Identifier = ev.Identifier
		if ev.SizeBytes > 0 {
			out[c.ri].FileSize = ev.SizeBytes
			out[c.ri].FileMTime = ev.MTimeUnix
		}
	}
	return out
}

func AppendRenderReceipt(stateDir string, r RenderReceipt) error {
	stateDir = strings.TrimSpace(stateDir)
	if stateDir == "" {
		return nil
	}
	r = normalizeReceipt(r)
	if r.CompletedAt == 0 {
		r.CompletedAt = time.Now().UTC().Unix()
	}
	if r.StartedAt == 0 || r.StartedAt > r.CompletedAt {
		r.StartedAt = r.CompletedAt
	}
	lockPath := filepath.Join(stateDir, ".enginex-stems-history.lock")
	return withFileLock(lockPath, func() error {
		if err := os.MkdirAll(stateDir, 0o755); err != nil {
			return err
		}
		events := LoadRenderedEvents(stateDir)
		existing := BindRenderedIdentifiers(loadRawRenderReceipts(stateDir), events)
		existing = append(existing, r)
		if len(existing) > maxRenderReceipts {
			existing = existing[len(existing)-maxRenderReceipts:]
		}
		data, err := json.MarshalIndent(existing, "", "  ")
		if err != nil {
			return err
		}
		if err := writeFileAtomic(filepath.Join(stateDir, RenderHistoryName), append(data, '\n'), 0o644); err != nil {
			return err
		}
		if len(events) > maxRenderedLogEntries {
			kept := events[len(events)-maxRenderedLogEntries:]
			var buf strings.Builder
			for _, ev := range kept {
				fmt.Fprintf(&buf, "%d\t%d\t%d\t%s\n", ev.Timestamp, ev.SizeBytes, ev.MTimeUnix, ev.Identifier)
			}
			_ = writeFileAtomic(filepath.Join(stateDir, RenderedLogName), []byte(buf.String()), 0o644)
		}
		return nil
	})
}

// LoadRenderReceipts reads <stateDir>/stems-render-history.json and binds
// hook-recorded .stems placement identifiers from stems-rendered.log.
// Missing or unreadable files return nil cleanly.
func LoadRenderReceipts(stateDir string) []RenderReceipt {
	stateDir = strings.TrimSpace(stateDir)
	if stateDir == "" {
		return nil
	}
	return BindRenderedIdentifiers(loadRawRenderReceipts(stateDir), LoadRenderedEvents(stateDir))
}

// ScanLibrary scans <opts.LibraryRoot>/Stems/*.stems, resolves track metadata
// read-only from Database2/m.db, reconciles provenance with
// enginex-stems-index.json and recent render receipts, and optionally writes
// enginex-stems-index.json + enginex-stems-map.txt when changed.
func ScanLibrary(ctx context.Context, opts ScanOptions) ([]StemFileInfo, error) {
	if opts.LibraryRoot == "" {
		return nil, nil
	}
	now := opts.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}
	stemsDir := filepath.Join(opts.LibraryRoot, "Stems")
	if err := VerifyStemsDir(opts.LibraryRoot, stemsDir); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	dirEntries, err := os.ReadDir(stemsDir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}

	type diskStem struct {
		name      string
		fullPath  string
		sizeBytes int64
		mtimeUnix int64
	}
	var onDisk []diskStem
	for _, de := range dirEntries {
		name := de.Name()
		if !IsSafeStemFilename(name) {
			continue
		}
		if de.Type()&os.ModeSymlink != 0 || de.IsDir() {
			continue
		}
		fi, err := de.Info()
		if err != nil || !fi.Mode().IsRegular() {
			continue
		}
		onDisk = append(onDisk, diskStem{
			name:      name,
			fullPath:  filepath.Join(stemsDir, name),
			sizeBytes: fi.Size(),
			mtimeUnix: fi.ModTime().UTC().Unix(),
		})
	}

	linked := LibraryDatabaseLinked(opts.LibraryRoot)
	neededIDs := make([]int64, 0, len(onDisk))
	for _, d := range onDisk {
		if oid, _, ok := ParseStemFilename(d.name); ok && oid > 0 {
			neededIDs = append(neededIDs, oid)
		}
	}
	var dbLookup *trackLookup
	if !linked {
		dbLookup = loadTrackMetadataReadOnly(ctx, opts.LibraryRoot, opts.DriveRoot, neededIDs)
	}

	files := make([]StemFileInfo, 0, len(onDisk))
	for _, d := range onDisk {
		originID, originUUID, parsed := ParseStemFilename(d.name)
		info := StemFileInfo{
			Drive:              opts.DriveName,
			DriveKind:          opts.DriveKind,
			LibraryRoot:        opts.LibraryRoot,
			Filename:           d.name,
			OriginTrackID:      originID,
			OriginDatabaseUUID: originUUID,
			SizeBytes:          d.sizeBytes,
			MTimeUnix:          d.mtimeUnix,
			Engine:             EngineStock,
		}
		if dbLookup != nil {
			info.LibraryUUID = dbLookup.dbUUID
		}
		if linked {
			info.BlockedReason = BlockedLinkedDatabase
		}
		resolveStemTrack(&info, dbLookup, opts)

		// Provenance: a render receipt written by stems-processor on this deck
		// names the EngineX renderer. A stem whose file name carries another
		// database's UUID was exported by Engine DJ Desktop. The rest was made
		// by the deck's own stock Engine.
		// A receipt without an identifier matches by time window only and carries
		// no track id, so it must not relabel a file that provably came from
		// another database (Engine DJ Desktop).
		foreign := parsed && info.LibraryUUID != "" && !strings.EqualFold(originUUID, info.LibraryUUID)
		if rec, ok := matchReceipt(opts.Receipts, opts.LibraryRoot, d.name, d.sizeBytes, d.mtimeUnix); ok && !(foreign && rec.Identifier == "") {
			rec = normalizeReceipt(rec)
			info.Engine = rec.Engine
			info.Backend = rec.Backend
			info.RequestedBackend = rec.RequestedBackend
			info.Model = rec.Model
			info.Target = rec.Target
			info.Host = rec.Host
			info.Fallback = rec.Fallback
			info.CreatedAt = time.Unix(cmp.Or(rec.CompletedAt, d.mtimeUnix), 0).UTC().Format(time.RFC3339)
		} else {
			info.CreatedAt = time.Unix(d.mtimeUnix, 0).UTC().Format(time.RFC3339)
			if foreign {
				info.Engine = EngineDesktop
			}
		}
		info.EngineLabel = EngineLabel(info.Engine, info.Model, info.Target, info.Host, info.Fallback)

		files = append(files, info)
	}

	sort.Slice(files, func(i, j int) bool {
		if files[i].MTimeUnix != files[j].MTimeUnix {
			return files[i].MTimeUnix > files[j].MTimeUnix
		}
		return files[i].Filename < files[j].Filename
	})

	return files, nil
}

// ResolveRemovedStem resolves a removed output's original name against the live
// Track table, not a directory listing. It never infers an identity from audio
// metadata alone. The caller checks the returned library, row and shared origin.
func ResolveRemovedStem(ctx context.Context, opts ScanOptions, name string, localID int64) (StemFileInfo, bool) {
	oid, uuid, ok := ParseStemFilename(name)
	if !ok || LibraryDatabaseLinked(opts.LibraryRoot) {
		return StemFileInfo{}, false
	}
	l := loadTrackMetadataReadOnly(ctx, opts.LibraryRoot, opts.DriveRoot, []int64{localID, oid})
	if l == nil || l.incomplete || l.dbUUID == "" {
		return StemFileInfo{}, false
	}
	info := StemFileInfo{LibraryRoot: opts.LibraryRoot, LibraryUUID: l.dbUUID, OriginTrackID: oid, OriginDatabaseUUID: uuid}
	resolveStemTrack(&info, l, opts)
	return info, info.Renderable
}

func resolveStemTrack(info *StemFileInfo, dbLookup *trackLookup, opts ScanOptions) {
	if info.OriginTrackID > 0 {
		if tm, ok := dbLookup.resolve(info.OriginTrackID, info.OriginDatabaseUUID); ok {
			info.Renderable = tm.TrackID > 0 && dbLookup.dbUUID != ""
			// Shared either way: the file's own name points at several tracks, or the track it resolved to carries an origin
			// another track of the library carries too (Engine acts on the track, so its removal would reach that origin's
			// file, whichever file this row is).
			info.SharedOrigin = dbLookup.originShared(info.OriginTrackID, info.OriginDatabaseUUID) || dbLookup.trackOriginShared(tm)
			info.TrackID = tm.TrackID
			info.TrackOriginID = tm.OriginTrackID
			info.TrackOriginUUID = strings.ToLower(tm.OriginDatabaseUUID)
			info.Title = tm.Title
			info.Artist = tm.Artist
			info.Album = tm.Album
			info.TrackPath = tm.TrackPath
			info.Resolved = true
		}
	}
	if (!info.Resolved || (info.Title == "" && info.Artist == "")) && opts.FallbackTrackMeta != nil {
		if tm, ok := opts.FallbackTrackMeta(*info); ok {
			if info.TrackID == 0 && tm.TrackID > 0 {
				info.TrackID = tm.TrackID
			}
			if info.Title == "" {
				info.Title = tm.Title
			}
			if info.Artist == "" {
				info.Artist = tm.Artist
			}
			if info.Album == "" {
				info.Album = tm.Album
			}
			if info.TrackPath == "" {
				info.TrackPath = tm.TrackPath
			}
			if info.Title != "" || info.TrackPath != "" {
				info.Resolved = true
			}
		}
	}
}

func sameFileStamp(szA, mtA, szB, mtB int64) bool {
	if szA != szB {
		return false
	}
	diff := mtA - mtB
	if diff < 0 {
		diff = -diff
	}
	return diff <= fatMTimeToleranceSec
}

func matchReceipt(receipts []RenderReceipt, libRoot, stemFilename string, sizeBytes, mtimeUnix int64) (RenderReceipt, bool) {
	if len(receipts) == 0 {
		return RenderReceipt{}, false
	}
	stemBase := strings.TrimSuffix(stemFilename, filepath.Ext(stemFilename))
	wantIdent := filepath.Clean(filepath.Join(libRoot, stemBase))

	// Pass 1: exact stem identifier match (prefer newest).
	for i := len(receipts) - 1; i >= 0; i-- {
		r := receipts[i]
		if r.Identifier == "" {
			continue
		}
		cand := filepath.Clean(strings.TrimSuffix(r.Identifier, ".stems"))
		if cand == wantIdent || strings.EqualFold(filepath.Base(cand), stemBase) {
			if r.CompletedAt == 0 || receiptTimeMatches(r, mtimeUnix) || (r.FileSize > 0 && sameFileStamp(r.FileSize, r.FileMTime, sizeBytes, mtimeUnix)) {
				return r, true
			}
		}
	}

	// Pass 2: timestamp window match for untagged receipts (e.g. stems-processor
	// wrote a receipt without knowing the track identifier). Never cross-match a
	// receipt explicitly bound to a different track identifier.
	bestIdx := -1
	bestDelta := int64(1<<62 - 1)
	for i := len(receipts) - 1; i >= 0; i-- {
		r := receipts[i]
		if r.Identifier != "" {
			continue
		}
		if !receiptTimeMatches(r, mtimeUnix) {
			continue
		}
		delta := mtimeUnix - r.CompletedAt
		if delta < 0 {
			delta = -delta
		}
		if delta < bestDelta {
			bestDelta = delta
			bestIdx = i
		}
	}
	if bestIdx >= 0 {
		return receipts[bestIdx], true
	}
	return RenderReceipt{}, false
}

func receiptTimeMatches(r RenderReceipt, mtimeUnix int64) bool {
	if r.CompletedAt <= 0 {
		return false
	}
	start := r.StartedAt
	if start <= 0 || start > r.CompletedAt {
		start = r.CompletedAt - receiptWindowSec
	}
	return mtimeUnix >= start-fatMTimeToleranceSec && mtimeUnix <= r.CompletedAt+receiptWindowSec
}

// VerifyStemsDir ensures <libRoot>/Stems exists as a real directory (never a
// symlink) and that resolving it stays directly beneath EvalSymlinks(libRoot).
func VerifyStemsDir(libRoot, stemsDir string) error {
	fi, err := os.Lstat(stemsDir)
	if err != nil {
		return err
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
		return errors.New("stems directory must not be a symlink")
	}
	evalLib, err := filepath.EvalSymlinks(libRoot)
	if err != nil {
		return err
	}
	evalStems, err := filepath.EvalSymlinks(stemsDir)
	if err != nil {
		return err
	}
	if evalStems != filepath.Join(evalLib, "Stems") {
		return errors.New("stems directory escapes library root")
	}
	return nil
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".enginex-stems-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	ok := false
	defer func() {
		if !ok {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		// FAT32/exFAT ignores chmod; ignore permission-change errors on non-POSIX mounts.
		_ = err
	}
	if err := tmp.Sync(); err != nil {
		// Some virtual/network filesystems reject fsync; ignore non-fatal errors.
		_ = err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	ok = true
	return nil
}

// Codes for StemFileInfo.BlockedReason.
const (
	BlockedTwinLibrary    = "twin_library"
	BlockedLinkedDatabase = "linked_database"
	// BlockedReadOnly: the library's drive is mounted read-only (an APFS stick, a drive the deck mounted read-only after
	// errors). Engine can neither delete nor write its Stems, so Recalculate and Delete are not offered.
	BlockedReadOnly = "read_only"
	// BlockedSharedOrigin: two or more tracks of the library carry the origin the file is named after (one Engine DJ
	// Desktop track exported twice), so a Delete or Recalculate for one would change the other's Stems as well.
	BlockedSharedOrigin = "shared_origin"
	// BlockedAudioMissing: the track's audio file is not there or is not a regular file. The Stems Manager pins a track by its
	// audio file, so a track whose file cannot be checked is never acted on.
	BlockedAudioMissing = "audio_missing"
	// BlockedDriveUnverified: the drive the library is on cannot be identified (its mount instance could not be read), so a
	// request could not tell this drive from another one mounted at the same place later.
	BlockedDriveUnverified = "drive_unverified"
)

// LibraryDatabaseLinked reports whether <libRoot>/Database2 or its m.db is a
// symlink. Such a library could borrow another library's tracks, so its rows
// are never actionable (the same rule VerifyStemsDir applies to Stems/).
func LibraryDatabaseLinked(libRoot string) bool {
	dir := filepath.Join(libRoot, "Database2")
	for _, p := range []string{dir, filepath.Join(dir, "m.db")} {
		if fi, err := os.Lstat(p); err == nil && fi.Mode()&os.ModeSymlink != 0 {
			return true
		}
	}
	return false
}

// ReadLibraryUUID returns the lower-cased databaseUuid of <libRoot>/Database2/m.db,
// opened strictly read-only, or "" when it cannot be read.
func ReadLibraryUUID(ctx context.Context, libRoot string) string {
	mdb := filepath.Join(libRoot, "Database2", "m.db")
	if LibraryDatabaseLinked(libRoot) {
		return ""
	}
	if _, err := os.Stat(mdb); err != nil {
		return ""
	}
	if !slices.Contains(sql.Drivers(), "sqlite") {
		return ""
	}
	dsn := (&url.URL{Scheme: "file", Path: mdb}).String() + "?mode=ro&_pragma=query_only(1)&_pragma=busy_timeout(500)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return ""
	}
	defer db.Close()
	var u sql.NullString
	if err := db.QueryRowContext(ctx, `SELECT uuid FROM Information LIMIT 1`).Scan(&u); err != nil {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(u.String))
}

type trackLookup struct {
	incomplete bool // partial results can label a list, but cannot verify a removed output
	dbUUID     string
	byOrigin   map[string]TrackMeta
	// sharedOrigin holds the byOrigin keys that two or more distinct tracks carry: such a key names no single track.
	sharedOrigin map[string]bool
	byLocal      map[string]TrackMeta
	byID         map[int64]TrackMeta
}

// originShared reports whether the stem name (originID, originUUID) resolves through an origin that several tracks of the
// library carry. resolve tries byOrigin first, so such a name always resolves to one of them, picked by row order.
func (l *trackLookup) originShared(originID int64, originUUID string) bool {
	if l == nil {
		return false
	}
	return l.sharedOrigin[fmt.Sprintf("%d %s", originID, strings.ToLower(strings.TrimSpace(originUUID)))]
}

// trackOriginShared reports whether the track's own origin (an Engine DJ Desktop export's track id and database UUID) is
// carried by another track of the library as well. Every such track is affected by a Delete or Recalculate of one of them,
// whatever its Stems files are named.
func (l *trackLookup) trackOriginShared(tm TrackMeta) bool {
	if l == nil || tm.OriginTrackID <= 0 || strings.TrimSpace(tm.OriginDatabaseUUID) == "" {
		return false
	}
	return l.sharedOrigin[fmt.Sprintf("%d %s", tm.OriginTrackID, strings.ToLower(strings.TrimSpace(tm.OriginDatabaseUUID)))]
}

func (l *trackLookup) resolve(originID int64, originUUID string) (TrackMeta, bool) {
	if l == nil {
		return TrackMeta{}, false
	}
	normUUID := strings.ToLower(strings.TrimSpace(originUUID))
	key := fmt.Sprintf("%d %s", originID, normUUID)
	if tm, ok := l.byOrigin[key]; ok {
		return tm, true
	}
	if tm, ok := l.byLocal[key]; ok {
		return tm, true
	}
	if l.dbUUID != "" && (normUUID == "" || strings.EqualFold(normUUID, l.dbUUID)) {
		if tm, ok := l.byID[originID]; ok {
			return tm, true
		}
	}
	return TrackMeta{}, false
}

// loadTrackMetadataReadOnly opens <libRoot>/Database2/m.db strictly read-only.
// It never creates or modifies m.db, and degrades gracefully if the sqlite
// driver is absent, m.db does not exist, or Engine holds an exclusive lock.
func loadTrackMetadataReadOnly(ctx context.Context, libRoot, driveRoot string, neededIDs []int64) *trackLookup {
	if len(neededIDs) == 0 {
		return nil
	}
	mdb := filepath.Join(libRoot, "Database2", "m.db")
	if _, err := os.Stat(mdb); err != nil {
		return nil
	}
	if !slices.Contains(sql.Drivers(), "sqlite") {
		return nil
	}
	dsn := (&url.URL{Scheme: "file", Path: mdb}).String() + "?mode=ro&_pragma=query_only(1)&_pragma=busy_timeout(500)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil
	}
	defer db.Close()

	l := &trackLookup{
		byOrigin:     map[string]TrackMeta{},
		sharedOrigin: map[string]bool{},
		byLocal:      map[string]TrackMeta{},
		byID:         map[int64]TrackMeta{},
	}
	var dbUUID sql.NullString
	_ = db.QueryRowContext(ctx, `SELECT uuid FROM Information LIMIT 1`).Scan(&dbUUID)
	l.dbUUID = strings.ToLower(strings.TrimSpace(dbUUID.String))

	// Deduplicate requested track/origin IDs and query only those rows in bounded
	// chunks (avoiding full-table scans of large 50k-track USB libraries).
	uniq := make([]int64, 0, len(neededIDs))
	seen := make(map[int64]struct{}, len(neededIDs))
	for _, id := range neededIDs {
		if id <= 0 {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		uniq = append(uniq, id)
	}
	if len(uniq) == 0 {
		return l
	}

	// originTracks counts the distinct tracks seen per origin key: two or more make the key shared.
	originTracks := map[string]map[int64]bool{}
	countOrigin := func(id, originID int64, originUUID string) {
		originUUID = strings.ToLower(strings.TrimSpace(originUUID))
		if id <= 0 || originID <= 0 || originUUID == "" {
			return
		}
		key := fmt.Sprintf("%d %s", originID, originUUID)
		if originTracks[key] == nil {
			originTracks[key] = map[int64]bool{}
		}
		originTracks[key][id] = true
		if len(originTracks[key]) > 1 {
			l.sharedOrigin[key] = true
		}
	}
	for start := 0; start < len(uniq); start += dbQueryChunkSize {
		end := start + dbQueryChunkSize
		if end > len(uniq) {
			end = len(uniq)
		}
		chunk := uniq[start:end]
		ph := strings.Repeat("?,", len(chunk))
		ph = ph[:len(ph)-1]
		args := make([]any, 0, len(chunk)*2)
		for _, id := range chunk {
			args = append(args, id)
		}
		for _, id := range chunk {
			args = append(args, id)
		}
		query := `
			SELECT id,
			       IFNULL(originTrackId, 0),
			       IFNULL(originDatabaseUuid, ''),
			       IFNULL(title, ''),
			       IFNULL(artist, ''),
			       IFNULL(album, ''),
			       IFNULL(path, ''),
			       IFNULL(filename, '')
			FROM Track
			WHERE id IN (` + ph + `) OR originTrackId IN (` + ph + `)
		`
		rows, err := db.QueryContext(ctx, query, args...)
		if err != nil {
			l.incomplete = true
			continue
		}
		for rows.Next() {
			var (
				id, originID int64
				originUUID   string
				title        string
				artist       string
				album        string
				relPath      string
				filename     string
			)
			if err := rows.Scan(&id, &originID, &originUUID, &title, &artist, &album, &relPath, &filename); err != nil {
				l.incomplete = true
				continue
			}
			resolvedPath := resolveDBTrackPath(libRoot, driveRoot, relPath, filename)
			tm := TrackMeta{
				TrackID:            id,
				OriginTrackID:      originID,
				OriginDatabaseUUID: strings.TrimSpace(originUUID),
				Title:              strings.TrimSpace(title),
				Artist:             strings.TrimSpace(artist),
				Album:              strings.TrimSpace(album),
				TrackPath:          resolvedPath,
			}
			if originID > 0 && tm.OriginDatabaseUUID != "" {
				key := fmt.Sprintf("%d %s", originID, strings.ToLower(tm.OriginDatabaseUUID))
				// Count collisions by distinct track: one row can come back in two chunks (by id and by origin).
				if prev, ok := l.byOrigin[key]; ok && prev.TrackID != id {
					l.sharedOrigin[key] = true
				}
				l.byOrigin[key] = tm
				countOrigin(id, originID, tm.OriginDatabaseUUID)
			}
			if id > 0 && l.dbUUID != "" {
				l.byLocal[fmt.Sprintf("%d %s", id, l.dbUUID)] = tm
			}
			if id > 0 {
				l.byID[id] = tm
			}
		}
		if rows.Close() != nil || rows.Err() != nil {
			l.incomplete = true
		}
	}
	// A track found above can carry an origin whose number was not asked for (its Stems file is named after the track itself):
	// the tracks sharing that origin were not returned. Ask for them, so every track of a shared origin is known as shared.
	var extra []int64
	for _, tm := range l.byID {
		if _, asked := seen[tm.OriginTrackID]; tm.OriginTrackID > 0 && tm.OriginDatabaseUUID != "" && !asked && !slices.Contains(extra, tm.OriginTrackID) {
			extra = append(extra, tm.OriginTrackID)
		}
	}
	slices.Sort(extra)
	for start := 0; start < len(extra); start += dbQueryChunkSize {
		chunk := extra[start:min(start+dbQueryChunkSize, len(extra))]
		ph := strings.TrimSuffix(strings.Repeat("?,", len(chunk)), ",")
		args := make([]any, 0, len(chunk))
		for _, id := range chunk {
			args = append(args, id)
		}
		rows, err := db.QueryContext(ctx, `SELECT id, IFNULL(originTrackId, 0), IFNULL(originDatabaseUuid, '') FROM Track WHERE originTrackId IN (`+ph+`)`, args...)
		if err != nil {
			l.incomplete = true
			continue
		}
		for rows.Next() {
			var id, originID int64
			var originUUID string
			if rows.Scan(&id, &originID, &originUUID) == nil {
				countOrigin(id, originID, originUUID)
			} else {
				l.incomplete = true
			}
		}
		if rows.Close() != nil || rows.Err() != nil {
			l.incomplete = true
		}
	}
	return l
}

func resolveDBTrackPath(libRoot, driveRoot, relPath, filename string) string {
	relPath = strings.TrimSpace(relPath)
	if relPath == "" {
		return strings.TrimSpace(filename)
	}
	abs := relPath
	if !filepath.IsAbs(abs) {
		abs = filepath.Clean(filepath.Join(libRoot, filepath.FromSlash(relPath)))
	} else {
		abs = filepath.Clean(abs)
	}
	if driveRoot != "" {
		cleanDrive := filepath.Clean(driveRoot)
		if rel, err := filepath.Rel(cleanDrive, abs); err == nil && rel != "." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && rel != ".." {
			return filepath.ToSlash(rel)
		}
	}
	return filepath.ToSlash(abs)
}
