package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// A read-only view of EngineX's queue of library edits (Engine Library/Database2/enginex-pending.json),
// which EngineX applies at the drive's next mount. Nothing here ever writes.

const (
	pendingFileName = "enginex-pending.json"
	pendingMaxBytes = 8 << 20
)

type pendingEdit struct {
	TrackID int64  `json:"trackId"`
	Title   string `json:"title"`
	Artist  string `json:"artist"`
	Path    string `json:"path"` // drive-root path, if known
	Genre   string `json:"genre"`
	Comment string `json:"comment"`
	Label   string `json:"label"`
}

type pendingDrive struct {
	Drive      string        `json:"drive"` // folder name under mediaRoot
	Edits      []pendingEdit `json:"edits"`
	OtherItems int           `json:"otherItems"` // hot cues + relocations etc. queued too
	Error      string        `json:"error,omitempty"`
}

// pendingQueue mirrors EngineX's enginedb.Pending; only the metadata edits are read in full.
type pendingQueue struct {
	Relocate      []json.RawMessage `json:"relocate"`
	HotCues       []json.RawMessage `json:"hotCues"`
	TrackMetadata []struct {
		TrackID int64  `json:"trackId"`
		Genre   string `json:"genre"`
		Comment string `json:"comment"`
		Label   string `json:"label"`
	} `json:"trackMetadata"`
}

// Parsed queue files, so the QML's polls don't re-read and re-parse them from the stick. An entry is
// used while the file's size, modification time, inode and change time are the same, and for at most
// pendingCacheMax (a FAT clock ticks in 2 s steps, so a same-size rewrite could look the same).
// EngineX writes the queue to a temporary file and renames it over the old one.
var (
	pendingCacheMu  sync.Mutex
	pendingCache    = map[string]*pendingCached{}
	pendingCacheMax = 15 * time.Second
	pendingReads    int // full reads, for tests
)

type pendingCached struct {
	stamp  string
	at     time.Time
	q      pendingQueue
	exists bool
	err    error
}

// pendingRead reads and parses one queue file (or returns the cached parse of the same file).
// exists is false when there is no queue. The returned queue is shared: treat it as read-only.
func pendingRead(p string) (q pendingQueue, exists bool, err error) {
	st, serr := os.Lstat(p)
	stamp := ""
	if serr == nil {
		stamp = fileStamp(st)
	}
	pendingCacheMu.Lock()
	if c := pendingCache[p]; c != nil && serr == nil && c.stamp == stamp && time.Since(c.at) < pendingCacheMax {
		pendingCacheMu.Unlock()
		return c.q, c.exists, c.err
	}
	pendingCacheMu.Unlock()
	q, exists, err = pendingReadFile(p)
	pendingCacheMu.Lock()
	pendingReads++
	if serr == nil {
		if len(pendingCache) > 16 {
			pendingCache = map[string]*pendingCached{}
		}
		pendingCache[p] = &pendingCached{stamp: stamp, at: time.Now(), q: q, exists: exists, err: err}
	} else {
		delete(pendingCache, p)
	}
	pendingCacheMu.Unlock()
	return q, exists, err
}

func pendingReadFile(p string) (q pendingQueue, exists bool, err error) {
	st, err := os.Lstat(p)
	if errors.Is(err, os.ErrNotExist) {
		return q, false, nil
	}
	if err != nil {
		return q, true, err
	}
	if !st.Mode().IsRegular() {
		return q, true, errors.New("the queue isn't a regular file")
	}
	if st.Size() > pendingMaxBytes {
		return q, true, fmt.Errorf("the queue is too large (%d bytes)", st.Size())
	}
	f, err := os.Open(p)
	if err != nil {
		return q, true, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, pendingMaxBytes+1))
	if err != nil {
		return q, true, err
	}
	if len(b) > pendingMaxBytes {
		return q, true, errors.New("the queue is too large")
	}
	if err := json.Unmarshal(b, &q); err != nil {
		return pendingQueue{}, true, fmt.Errorf("the queue is unreadable: %v", err)
	}
	return q, true, nil
}

// pendingEdits lists the comment/genre/label edits EngineX has queued on each drive under mediaRoot
// (each subfolder of mediaRoot that has "Engine Library/Database2/enginex-pending.json"), with titles
// from the drive's Engine library via idIndexInfo. Also returns counts of other queued work
// (hot cues, relocations) so the UI can mention them. Never writes anything.
// A drive whose queue can't be read is listed with Error set and no edits.
func pendingEdits(mediaRoot string) (drives []pendingDrive, err error) {
	entries, err := os.ReadDir(mediaRoot)
	if err != nil {
		return nil, err
	}
	drives = []pendingDrive{}
	for _, e := range entries {
		driveDir := filepath.Join(mediaRoot, e.Name())
		if st, err := os.Stat(driveDir); err != nil || !st.IsDir() {
			continue
		}
		q, exists, err := pendingRead(filepath.Join(driveDir, "Engine Library", "Database2", pendingFileName))
		if !exists {
			continue
		}
		d := pendingDrive{Drive: e.Name(), Edits: []pendingEdit{}}
		if err != nil {
			d.Error = err.Error()
			drives = append(drives, d)
			continue
		}
		d.OtherItems = len(q.Relocate) + len(q.HotCues)
		ids := make([]int64, len(q.TrackMetadata))
		for i, m := range q.TrackMetadata {
			ids[i] = m.TrackID
		}
		info := idIndexInfoMany(driveDir, ids) // one library check for the whole queue; a slightly old index is fine
		for _, m := range q.TrackMetadata {
			pe := pendingEdit{TrackID: m.TrackID, Genre: m.Genre, Comment: m.Comment, Label: m.Label}
			if t, ok := info[m.TrackID]; ok {
				pe.Title, pe.Artist, pe.Path = t.title, t.artist, t.relPath
			}
			d.Edits = append(d.Edits, pe)
		}
		drives = append(drives, d)
	}
	return drives, nil
}
