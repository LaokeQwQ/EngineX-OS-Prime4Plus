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
	"sync"
	"sync/atomic"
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
	// Queued are the library edits that wait for the drive's next insertion (queued_edits.go).
	Queued *queuedEdits `json:"queued,omitempty"`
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

func (s *Server) dropDrivesGet(w http.ResponseWriter, r *http.Request) {
	drives := s.dropDrives()
	for i := range drives {
		drives[i].Queued = driveQueue(drives[i])
	}
	respond(w, drives)
}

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
func plainName(n string) bool { return plainNameWithin(n, 200) }

func plainNameWithin(n string, limit int) bool {
	if n == "" || len(n) > limit || n[0] == '.' || strings.TrimSpace(n) != n {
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
	name = strings.TrimLeft(strings.TrimSpace(name), ".")
	ext := filepath.Ext(name)
	return portableAudioStem(strings.TrimSuffix(name, ext), 255-len(ext)) + ext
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

// dropPart is the name of a file while it arrives.
const dropPart = ".wifi-drop-*.part"

// dropRunning are the parts of this program's own uploads.
var dropRunning sync.Map

// sweepDropParts removes the parts of uploads that a power cut or a pulled drive has ended: hidden files that nobody else removes, as
// large as the song was so far. Ten minutes old at least, for a program that is just being replaced. A drive is looked through once in ten
// minutes at most: a phone sends many songs one after the other.
func (s *Server) sweepDropParts(drive string, now time.Time) {
	if last, ok := s.dropSwept.Load(drive); ok && now.Sub(last.(time.Time)) < 10*time.Minute {
		return
	}
	s.dropSwept.Store(drive, now)
	folders, _ := os.ReadDir(filepath.Join(drive, dropDir))
	for _, folder := range folders {
		if !folder.IsDir() {
			continue
		}
		dir := filepath.Join(drive, dropDir, folder.Name())
		files, _ := os.ReadDir(dir)
		for _, f := range files {
			if part, _ := filepath.Match(dropPart, f.Name()); !part || !f.Type().IsRegular() {
				continue
			}
			path := filepath.Join(dir, f.Name())
			if _, mine := dropRunning.Load(path); mine {
				continue
			}
			if st, err := f.Info(); err == nil && now.Sub(st.ModTime()) > 10*time.Minute {
				os.Remove(path)
			}
		}
	}
}

var (
	errDropFull  = errors.New("not enough free space on the drive (256 MiB stays free)")
	errDropLarge = errors.New("file larger than 4 GiB")
)

// saveDrop streams src into dir/name, or "name (2).ext" and so on when the
// name is taken. Nothing is left behind on failure.
func saveDrop(_ string, dir, name string, src io.Reader) (string, error) {
	tmp, err := os.CreateTemp(dir, dropPart)
	if err != nil {
		return "", dropStorageError(err)
	}
	dropRunning.Store(tmp.Name(), true)
	defer dropRunning.Delete(tmp.Name())
	defer os.Remove(tmp.Name())
	volume, release, err := retainDropVolume(tmp)
	if err != nil {
		tmp.Close()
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

// stopUploadOnShutdown ends r's upload when its server starts to shut down (Turn Off, restart, update): the read
// fails at once and saveDrop removes its temporary file while the process is still there. Without it the stop
// waited for its deadline and the half-written file stayed on the DJ's drive (#508). The returned function ends
// the watch; stopped tells whether the shutdown cut the upload.
func (s *Server) stopUploadOnShutdown(r *http.Request, rc *http.ResponseController) (end func(), stopped *atomic.Bool) {
	stopped = new(atomic.Bool)
	srv, ok := r.Context().Value(http.ServerContextKey).(*http.Server)
	if !ok {
		return func() {}, stopped
	}
	if _, watched := s.dropServers.LoadOrStore(srv, true); !watched {
		srv.RegisterOnShutdown(func() { s.dropStopOnce.Do(func() { close(s.dropStop) }) })
	}
	quit, gone := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(gone)
		select {
		case <-s.dropStop:
			stopped.Store(true)
			_ = rc.SetReadDeadline(time.Now())
		case <-quit:
		}
	}()
	return func() { close(quit); <-gone }, stopped
}

// drop is POST /api/drop?drive=<name>&playlist=<name> with multipart files.
func (s *Server) drop(w http.ResponseWriter, r *http.Request) {
	// stream-sync's 30 s ReadTimeout is for API calls, not a large WAV over Wi-Fi.
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Now().Add(2 * time.Hour))
	_ = rc.SetWriteDeadline(time.Now().Add(2 * time.Hour))
	endWatch, stopped := s.stopUploadOnShutdown(r, rc)
	defer endWatch()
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
	s.sweepDropParts(d.Path, time.Now())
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
		if !plainNameWithin(name, 255) || !dropTypes[strings.ToLower(filepath.Ext(name))] {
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
		if stopped.Load() {
			status, res.Error = 503, "the deck is turning off or restarting; upload the file again"
		}
		w.Header().Set("Connection", "close")
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(res)
}
