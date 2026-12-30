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
)

const (
	dropDir           = "Wi-Fi Drop"
	dropReserve       = 256 << 20
	maxDropFile       = 4<<30 - 1 // FAT32's limit
	defaultDataRoot   = "/data"
	internalDriveName = "az01-internal"
)

var dropTypes = map[string]bool{".mp3": true, ".flac": true, ".wav": true, ".aiff": true, ".aif": true, ".m4a": true, ".aac": true, ".ogg": true, ".opus": true}

type dropDrive struct {
	Name  string `json:"name"`
	Mount string `json:"mount"`
	Kind  string `json:"kind"` // internal (eMMC), hd (internal SATA), sd, usb, or drive when unknown
	Free  int64  `json:"free"`
	Total int64  `json:"total"`
	Path  string `json:"path"`
	// Queued are the library edits that wait for the drive's next insertion (queued_edits.go).
	Queued *queuedEdits `json:"queued,omitempty"`
}

// driveKind tells the deck's drives apart by their block device: mmcblk0 is
// the deck's own eMMC (az01-internal), other mmcblk are SD slots, and a SCSI disk is USB when its sysfs path runs through a USB host.
func driveKind(dev, sysPath string) string {
	switch {
	case strings.HasPrefix(dev, "/dev/mmcblk0"):
		return "internal"
	case strings.HasPrefix(dev, "/dev/mmcblk"):
		return "sd"
	case strings.HasPrefix(dev, "/dev/sd") && strings.Contains(sysPath, "/usb"):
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
		mount := "internal"
		if kind != "internal" {
			mount = driveMount(p)
		}
		out = append(out, dropDrive{Name: e.Name(), Mount: mount, Kind: kind, Free: free, Total: total, Path: p})
	}
	if !seenInternal && dataInfo != nil {
		if free, total, ro, err := freeSpace(dataDir); err == nil && !ro && total > 0 {
			name := internalDriveName
			if seenNames[name] {
				name = "internal"
			}
			if !seenNames[name] {
				out = append(out, dropDrive{Name: name, Mount: "internal", Kind: "internal", Free: free, Total: total, Path: dataDir})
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

// plainName accepts one visible path component that FAT/exFAT can store.
func plainName(n string) bool { return plainNameWithin(n, 200) }

func plainNameWithin(n string, limit int) bool {
	if n == "" || len(n) > limit || n[0] == '.' || strings.TrimSpace(n) != n {
		return false
	}
	for _, r := range n {
		if r < 0x20 || strings.ContainsRune(`/\:*?"<>|`, r) {
			return false
		}
	}
	return true
}

// dropFileName keeps the base name a browser sent and replaces what FAT/exFAT
// cannot store, so "Artist: Track.mp3" from a Mac still uploads.
func dropFileName(sent string) string {
	name := filepath.Base(strings.ReplaceAll(sent, `\`, "/"))
	name = strings.Map(func(r rune) rune {
		if r < 0x20 || strings.ContainsRune(`:*?"<>|`, r) {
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
func (s *Server) sweepDropParts(drive, key string, now time.Time) {
	if last, ok := s.dropSwept.Load(key); ok && now.Sub(last.(time.Time)) < 10*time.Minute {
		return
	}
	s.dropSwept.Store(key, now)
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
			if _, mine := dropRunning.Load(filepath.Join(key, dropDir, folder.Name(), f.Name())); mine {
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
func saveDrop(drive, dir, name string, src io.Reader) (string, error) {
	tmp, err := os.CreateTemp(dir, dropPart)
	if err != nil {
		return "", dropStorageError(err)
	}
	// The directory may be reached through a different fd on the next upload.
	key := filepath.Join(drive, dropDir, filepath.Base(dir), filepath.Base(tmp.Name()))
	dropRunning.Store(key, true)
	defer dropRunning.Delete(key)
	defer os.Remove(tmp.Name())
	volume, release, err := retainDropVolume(tmp)
	if err != nil {
		tmp.Close()
		return "", err
	}
	defer release()
	w := &dropWriter{f: tmp, volume: volume}
	_, err = io.CopyBuffer(w, src, make([]byte, 1<<20))
	if err == nil && w.written == 0 {
		err = errors.New("empty file")
	}
	if err == nil {
		err = dropStorageError(tmp.Sync())
	}
	if cerr := tmp.Close(); err == nil {
		err = dropStorageError(cerr)
	}
	if err != nil {
		return "", err
	}
	return publishDrop(tmp.Name(), dir, name, renameDropNoReplace, os.Link)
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
	mount := queryMount(q)
	if mount != nil && (d == nil || *mount == "" || *mount != d.Mount) {
		w.Header().Set("Connection", "close")
		refuseChangedDrive(w)
		return
	}
	if d == nil {
		w.Header().Set("Connection", "close")
		fail(w, 400, errors.New("unknown or read-only drive"))
		return
	}
	playlist := q.Get("playlist")
	if playlist == "" {
		playlist = dropDir
	}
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
	root := d.Path
	var dir string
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
		if dir == "" {
			// Do not pin the drive while a client has not supplied a file part.
			if mount != nil {
				f, err := os.Open(root)
				if err != nil {
					refuseChangedDrive(w)
					return
				}
				defer f.Close()
				root = dropRoot(f)
				if s.mountOf(d.Path) != *mount || !sameDropMount(f, *mount) {
					refuseChangedDrive(w)
					return
				}
			}
			var err error
			dir, err = dropFolder(root, playlist)
			if err != nil {
				w.Header().Set("Connection", "close")
				fail(w, 500, err)
				return
			}
			s.sweepDropParts(root, d.Path, time.Now())
		}
		if mount != nil && s.mountOf(d.Path) != *mount {
			status, res.Error = http.StatusConflict, errDriveChanged.Error()
			break
		}
		final, err := saveDrop(d.Path, dir, name, part)
		if err != nil {
			// Part.Close drains to the boundary. We close the connection on
			// errors; do not wait up to the upload deadline for rejected bytes.
			_ = rc.SetReadDeadline(time.Now())
			_ = r.Body.Close()
			_ = part.Close()
			status, res.Error = 500, name+": "+err.Error()
			if errors.Is(err, errDropFull) {
				status = 507
			} else if errors.Is(err, errDropLarge) {
				status = 413
			}
			break
		}
		part.Close()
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
