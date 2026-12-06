package webui

// Wi-Fi Drop (#66): the console uploads audio files from a computer straight
// onto a mounted drive, into <drive>/Wi-Fi Drop/<playlist>/. Each file is
// streamed to disk as it arrives (never held in RAM or in /tmp, which is RAM),
// names are cut down to one plain component, existing files are never
// overwritten, and 256 MiB always stays free. FLAC/MP3 dropped on the drive
// whose library stream-sync imports into are analysed and added to that
// playlist like downloads; everything else shows in Engine's file browser and
// is analysed when loaded.

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

const (
	dropDir           = "Wi-Fi Drop"
	dropReserve       = 256 << 20
	maxDropFile       = 4<<30 - 1 // FAT32's limit
	dropCheck         = 64 << 20  // free space is checked again after this many bytes
	defaultDataRoot   = "/data"
	internalDriveName = "az01-internal"
)

var dropTypes = map[string]bool{".mp3": true, ".flac": true, ".wav": true, ".aiff": true, ".aif": true, ".m4a": true, ".aac": true, ".ogg": true, ".opus": true}

type dropDrive struct {
	Name  string `json:"name"`
	Kind  string `json:"kind"` // internal (eMMC), hd (internal SATA), sd, usb, or drive when unknown
	Free  int64  `json:"free"`
	Total int64  `json:"total"`
	Path  string `json:"path"`
}

func readSysfsTrim(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(string(b)))
}

// isInternalSATABay identifies PRIME 4+'s internal 2.5" SATA bay, which is wired
// through a JMicron JMS578 (152d:0578) USB-SATA bridge on RK3288 ff500000.usb
// (port 1-1.4, or removable == 0 on ff500000.usb).
func isInternalSATABay(sysPath string) bool {
	if !strings.Contains(sysPath, "ff500000.usb") {
		return false
	}
	isJMS578 := false
	for dir := sysPath; ; {
		if readSysfsTrim(filepath.Join(dir, "idVendor")) == "152d" &&
			readSysfsTrim(filepath.Join(dir, "idProduct")) == "0578" {
			isJMS578 = true
			break
		}
		if filepath.Base(dir) == "ff500000.usb" {
			break
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	if !isJMS578 {
		return false
	}
	if strings.Contains(sysPath, "/1-1.4/") || strings.HasSuffix(sysPath, "/1-1.4") {
		return true
	}
	rem := readSysfsTrim(filepath.Join(sysPath, "removable"))
	if rem == "" {
		rem = readSysfsTrim(filepath.Join(filepath.Dir(sysPath), "removable"))
	}
	return rem == "0"
}

// driveKind tells the deck's drives apart by their block device: mmcblk0 is
// the deck's own eMMC (az01-internal), other mmcblk are SD slots, a SCSI disk
// on PRIME 4+'s internal JMicron JMS578 USB-SATA bay (or native SATA) is "hd",
// and other USB SCSI disks are "usb".
func driveKind(dev, sysPath string) string {
	switch {
	case strings.HasPrefix(dev, "/dev/mmcblk0"):
		return "internal"
	case strings.HasPrefix(dev, "/dev/mmcblk"):
		return "sd"
	case strings.HasPrefix(dev, "/dev/sd") && strings.Contains(sysPath, "/usb"):
		if isInternalSATABay(sysPath) {
			return "hd"
		}
		return "usb"
	case strings.HasPrefix(dev, "/dev/sd") && sysPath != "":
		return "hd"
	}
	return "drive"
}

func mountDevices() map[string]string {
	out := map[string]string{}
	f, err := os.Open("/proc/mounts")
	if err != nil {
		return out
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if fields := strings.Fields(sc.Text()); len(fields) >= 2 {
			out[strings.ReplaceAll(fields[1], `\040`, " ")] = fields[0]
		}
	}
	return out
}

func freeSpace(path string) (free, total int64, readOnly bool, err error) {
	var st syscall.Statfs_t
	if err = syscall.Statfs(path, &st); err != nil {
		return 0, 0, false, err
	}
	return int64(st.Bavail) * int64(st.Bsize), int64(st.Blocks) * int64(st.Bsize), st.Flags&unix_ST_RDONLY != 0, nil
}

const unix_ST_RDONLY = 0x1 // ST_RDONLY from statvfs(3)

func (s *Server) internalDataRoot() string {
	if s.cfg.DataRoot != "" {
		return s.cfg.DataRoot
	}
	if s.cfg.MediaRoot != "" {
		return ""
	}
	return defaultDataRoot
}

// dropDrives lists the writable volumes under the media root, plus the deck's
// internal /data partition when firmware does not bind-mount it under /media
// (AZ04 boards such as PRIME 4 G2 and SYSTEM ONE).
func (s *Server) dropDrives() []dropDrive {
	root := s.mediaRoot()
	entries, _ := os.ReadDir(root)
	devs := mountDevices()
	dataDir := s.internalDataRoot()
	var dataInfo os.FileInfo
	if dataDir != "" {
		if st, err := os.Lstat(dataDir); err == nil && st.IsDir() && st.Mode()&os.ModeSymlink == 0 {
			dataInfo = st
		}
	}
	out := []dropDrive{}
	seenInternal := false
	seenNames := map[string]bool{}
	for _, e := range entries {
		if !e.IsDir() || e.Type()&os.ModeSymlink != 0 || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		p := filepath.Join(root, e.Name())
		free, total, ro, err := freeSpace(p)
		if err != nil || ro {
			continue
		}
		dev := devs[p]
		sys, _ := filepath.EvalSymlinks(filepath.Join("/sys/class/block", filepath.Base(dev)))
		kind := driveKind(dev, sys)
		if dataInfo != nil {
			if fi, err := os.Lstat(p); err == nil && os.SameFile(fi, dataInfo) {
				seenInternal = true
				kind = "internal"
			}
		}
		seenNames[e.Name()] = true
		out = append(out, dropDrive{Name: e.Name(), Kind: kind, Free: free, Total: total, Path: p})
	}
	if !seenInternal && dataInfo != nil {
		if free, total, ro, err := freeSpace(dataDir); err == nil && !ro && total > 0 {
			name := internalDriveName
			if seenNames[name] {
				name = "internal"
			}
			if !seenNames[name] {
				out = append(out, dropDrive{Name: name, Kind: "internal", Free: free, Total: total, Path: dataDir})
			}
		}
	}
	return out
}

func (s *Server) dropDrivesGet(w http.ResponseWriter, r *http.Request) { respond(w, s.dropDrives()) }

const maxFATNameBytes = 255

// unicodePathVariants returns unique NFC and NFD forms of s for SQLite lookups
// across macOS NFD and Linux/Windows NFC filenames.
func unicodePathVariants(s string) []string {
	if s == "" {
		return nil
	}
	nfc := norm.NFC.String(s)
	nfd := norm.NFD.String(s)
	out := []string{s}
	if nfc != s {
		out = append(out, nfc)
	}
	if nfd != s && nfd != nfc {
		out = append(out, nfd)
	}
	return out
}

func isDotOrSpace(r rune) bool {
	return r == '.' || unicode.IsSpace(r)
}

func trimDotSpace(s string) string {
	return strings.TrimFunc(s, isDotOrSpace)
}

func trimRightDotSpace(s string) string {
	return strings.TrimRightFunc(s, isDotOrSpace)
}

func isWindowsReservedBase(name string) bool {
	base := trimRightDotSpace(name)
	if dot := strings.IndexByte(base, '.'); dot >= 0 {
		base = base[:dot]
	}
	switch strings.ToUpper(strings.TrimSpace(base)) {
	case "CON", "PRN", "AUX", "NUL",
		"COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9",
		"LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9":
		return true
	}
	return false
}

func truncateUTF8Bytes(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	n := maxBytes
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// plainName accepts one visible path component that FAT/exFAT can store.
func plainName(n string) bool {
	if n == "" || len(n) > maxFATNameBytes || n[0] == '.' || strings.TrimSpace(n) != n || strings.HasSuffix(n, ".") || isWindowsReservedBase(n) {
		return false
	}
	for _, r := range n {
		if r < 0x20 || r == 0x7f || strings.ContainsRune(`/\:*?"<>|`, r) {
			return false
		}
	}
	return true
}

// dropFileName keeps the base name a browser sent, normalizes to NFC (fixing macOS
// NFD Japanese dakuten / Korean Jamo / Latin diacritics), replaces FAT32/exFAT
// forbidden characters, neutralizes Windows reserved basenames (including post-truncation),
// trims leading/trailing dots and Unicode whitespace (including U+3000), and caps
// total UTF-8 length to <= 255 bytes on a valid rune boundary.
func dropFileName(sent string) string {
	name := filepath.Base(strings.ReplaceAll(sent, `\`, "/"))
	name = norm.NFC.String(name)
	name = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		if strings.ContainsRune(`:*?"<>|`, r) {
			return '_'
		}
		return r
	}, name)
	name = strings.TrimLeftFunc(name, isDotOrSpace)
	name = strings.TrimRightFunc(name, unicode.IsSpace)
	rawExt := filepath.Ext(name)
	ext := strings.TrimRightFunc(rawExt, unicode.IsSpace)
	stem := strings.TrimSuffix(name, rawExt)
	stem = trimDotSpace(stem)
	if stem == "" {
		return ""
	}
	maxStem := maxFATNameBytes - len(ext)
	if maxStem <= 0 {
		return ""
	}
	if len(stem) > maxStem {
		stem = trimRightDotSpace(truncateUTF8Bytes(stem, maxStem))
		if stem == "" {
			return ""
		}
	}
	if isWindowsReservedBase(stem) {
		stem = "_" + stem
		if len(stem) > maxStem {
			stem = trimRightDotSpace(truncateUTF8Bytes(stem, maxStem))
			if stem == "" {
				return ""
			}
		}
	}
	return stem + ext
}

// dropPlaylist normalizes and sanitizes a user-supplied Wi-Fi Drop playlist folder
// name while strictly rejecting path traversal, path separators, or hidden names.
func dropPlaylist(raw string) string {
	if raw == "" {
		return dropDir
	}
	if strings.ContainsAny(raw, `/\`) || strings.HasPrefix(strings.TrimSpace(raw), ".") {
		return ""
	}
	name := norm.NFC.String(raw)
	name = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		if strings.ContainsRune(`:*?"<>|`, r) {
			return '_'
		}
		return r
	}, name)
	name = trimRightDotSpace(strings.TrimSpace(name))
	if name == "" || strings.HasPrefix(name, ".") {
		return ""
	}
	if len(name) > maxFATNameBytes {
		name = trimRightDotSpace(truncateUTF8Bytes(name, maxFATNameBytes))
	}
	if name == "" || strings.HasPrefix(name, ".") {
		return ""
	}
	if isWindowsReservedBase(name) {
		name = "_" + name
		if len(name) > maxFATNameBytes {
			name = trimRightDotSpace(truncateUTF8Bytes(name, maxFATNameBytes))
		}
	}
	return name
}

// dropFolder creates <drive>/Wi-Fi Drop/<playlist>, refusing symlinks on the way.
func dropFolder(drive, playlist string) (string, error) {
	dir := drive
	for _, name := range []string{dropDir, playlist} {
		dir = filepath.Join(dir, name)
		st, err := os.Lstat(dir)
		if errors.Is(err, os.ErrNotExist) {
			if err = os.Mkdir(dir, 0o755); err == nil {
				continue
			}
			if st, err = os.Lstat(dir); err != nil { // made meanwhile by another upload
				return "", err
			}
		} else if err != nil {
			return "", err
		}
		if !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("%s is not a folder", name)
		}
	}
	return dir, nil
}

type dropWriter struct {
	f                  *os.File
	drive              string
	written, nextCheck int64
}

func (d *dropWriter) Write(b []byte) (int, error) {
	if d.written+int64(len(b)) > maxDropFile {
		return 0, errDropLarge
	}
	if d.written >= d.nextCheck {
		if free, _, _, err := freeSpace(d.drive); err != nil || free-int64(len(b)) < dropReserve {
			return 0, errDropFull
		}
		d.nextCheck += dropCheck
	}
	n, err := d.f.Write(b)
	d.written += int64(n)
	return n, err
}

var (
	errDropFull  = errors.New("not enough free space on the drive (256 MiB stays free)")
	errDropLarge = errors.New("file larger than 4 GiB")
)

// saveDrop streams src into dir/name, or "name (2).ext" and so on when the
// name is taken. Total filename length never exceeds 255 UTF-8 bytes even with
// the collision suffix. Nothing is left behind on failure.
func saveDrop(drive, dir, name string, src io.Reader) (string, error) {
	tmp, err := os.CreateTemp(dir, ".wifi-drop-*.part")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name())
	w := &dropWriter{f: tmp, drive: drive}
	_, err = io.CopyBuffer(w, src, make([]byte, 1<<20))
	if err == nil && w.written == 0 {
		err = errors.New("empty file")
	}
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return "", err
	}
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	for i := 1; i < 1000; i++ {
		final := name
		if i > 1 {
			suffix := fmt.Sprintf(" (%d)", i)
			maxStem := maxFATNameBytes - len(suffix) - len(ext)
			if maxStem <= 0 {
				return "", errors.New("filename too long")
			}
			s := stem
			if len(s) > maxStem {
				s = trimRightDotSpace(truncateUTF8Bytes(s, maxStem))
				if s == "" {
					s = "_"
				}
			}
			if isWindowsReservedBase(s) {
				s = "_" + s
				if len(s) > maxStem {
					s = trimRightDotSpace(truncateUTF8Bytes(s, maxStem))
					if s == "" {
						s = "_"
					}
				}
			}
			final = s + suffix + ext
		}
		// shortcut: check-then-rename can race a second upload of the same name; FAT has no link(2) to make it atomic.
		if _, err := os.Lstat(filepath.Join(dir, final)); errors.Is(err, os.ErrNotExist) {
			return final, os.Rename(tmp.Name(), filepath.Join(dir, final))
		}
	}
	return "", errors.New("too many files with this name")
}

type dropResult struct {
	Saved    []string `json:"saved"`
	Imported int      `json:"imported"`
	Error    string   `json:"error,omitempty"`
}

// drop is POST /api/drop?drive=<name>&playlist=<name> with multipart files.
func (s *Server) drop(w http.ResponseWriter, r *http.Request) {
	// stream-sync's 30 s ReadTimeout is for API calls, not a large WAV over Wi-Fi.
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Now().Add(2 * time.Hour))
	_ = rc.SetWriteDeadline(time.Now().Add(2 * time.Hour))
	q := r.URL.Query()
	var d *dropDrive
	for _, v := range s.dropDrives() {
		if v.Name == q.Get("drive") {
			v := v
			d = &v
			break
		}
	}
	if d == nil {
		w.Header().Set("Connection", "close")
		fail(w, 400, errors.New("unknown or read-only drive"))
		return
	}
	playlist := dropPlaylist(q.Get("playlist"))
	if !plainName(playlist) {
		w.Header().Set("Connection", "close")
		fail(w, 400, errors.New("invalid playlist name"))
		return
	}
	if r.ContentLength > 0 && d.Free-r.ContentLength < dropReserve {
		w.Header().Set("Connection", "close")
		fail(w, 507, errDropFull)
		return
	}
	mr, err := r.MultipartReader()
	if err != nil {
		w.Header().Set("Connection", "close")
		fail(w, 400, errors.New("multipart upload required"))
		return
	}
	dir, err := dropFolder(d.Path, playlist)
	if err != nil {
		w.Header().Set("Connection", "close")
		fail(w, 500, err)
		return
	}
	res := dropResult{Saved: []string{}}
	status := 200
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			status, res.Error = 400, "upload interrupted"
			break
		}
		if part.FormName() != "file" || part.FileName() == "" {
			part.Close()
			continue
		}
		name := dropFileName(part.FileName())
		if !plainName(name) || !dropTypes[strings.ToLower(filepath.Ext(name))] {
			part.Close()
			status, res.Error = 400, "not an audio file: "+name
			break
		}
		final, err := saveDrop(d.Path, dir, name, part)
		part.Close()
		if err != nil {
			status, res.Error = 500, name+": "+err.Error()
			if errors.Is(err, errDropFull) {
				status = 507
			} else if errors.Is(err, errDropLarge) {
				status = 413
			}
			break
		}
		res.Saved = append(res.Saved, filepath.ToSlash(filepath.Join(dropDir, playlist, final)))
		if s.jobs != nil {
			if _, ok, _ := s.jobs.SubmitFile(filepath.Join(dir, final), playlist); ok {
				res.Imported++
			}
		}
	}
	if status != 200 {
		w.Header().Set("Connection", "close")
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(res)
}
