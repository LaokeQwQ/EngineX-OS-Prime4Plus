package dbhealer

import (
	"bytes"
	"context"
	"crypto/sha1"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"time"
)

// The official software could save a new song without its cover (#584; tools/ui-mod/track_turns.h has the cause and the
// repair). The song's row then points to the empty cover, as that of a song without one does, and no later load brings the
// cover back, though the file still has it.
//
// It is given back in two steps. While Engine has a library open nobody else may write to it, and Engine's own copy of the row
// would win over ours. So the pictures are made in the background (FindLostCovers: reads the songs and the library, writes only
// next to it), and the next mount, before Engine opens the drive, moves them into place and writes the songs' rows
// (giveBackCovers). A mount makes no picture and opens no song. Nothing but the number of the cover changes in a row.
const (
	lostCoverList   = ".enginex-lost-covers" // in Database2
	lostCoverDir    = ".enginex-covers"      // in Engine Library: Engine clears Artwork of files that no song names
	lostCoverSize   = 256                    // as Engine makes them
	lostCoverListed = 5000                   // at a time; the rest is found after a mount
	lostCoverSave   = 30 * time.Second
	lostCoverTries  = 3 // mounts at which a picture may fail to be moved
	maxLostCoverPic = 256 << 10
	maxLostCoverLen = 4 << 20
	// The numbers of an Engine library go up by one per song that was ever added.
	maxLostCoverSong = 8 << 20
)

// lostCoverTime is what one mount spends on the covers, so that it is a second at most with the saving of the rows and the list. The next
// mount goes on. On exFAT that is 600 to 750 covers; on a stick that takes 4 ms for every read 160, or 95 with every song in a folder of
// its own: then almost half of it is the look at the songs' files.
var lostCoverTime = 850 * time.Millisecond

type lostCover struct {
	Track int64  `json:"track"`
	Path  string `json:"path"`
	Size  int64  `json:"size"` // of the song's file, when its picture was made...
	Time  int64  `json:"time"` // ...and when it had been written, in seconds
	Hash  string `json:"hash"`
	Tries int    `json:"tries,omitempty"` // mounts at which the picture could not be moved
}

// sameFile says whether the song's file is still the one the picture was made from. FAT keeps the time in steps of two seconds.
func (c *lostCover) sameFile(root string) bool {
	full, ok := trackPath(root, c.Path)
	if !ok {
		return false
	}
	st, err := os.Lstat(full)
	if err != nil || !st.Mode().IsRegular() || st.Size() != c.Size {
		return false
	}
	d := st.ModTime().Unix() - c.Time
	return d >= -2 && d <= 2
}

type lostCovers struct {
	UUID   string      `json:"uuid"`   // the library this is about
	Looked []byte      `json:"looked"` // one bit per number of a song: it has been looked at
	Covers []lostCover `json:"covers,omitempty"`
}

func (l *lostCovers) looked(track int64) bool {
	i := track / 8
	return track <= 0 || track >= maxLostCoverSong || i < int64(len(l.Looked)) && l.Looked[i]&(1<<(track%8)) != 0
}

func (l *lostCovers) look(track int64, done bool) {
	if track <= 0 || track >= maxLostCoverSong {
		return
	}
	i := track / 8
	if n := i + 1 - int64(len(l.Looked)); n > 0 {
		l.Looked = append(l.Looked, make([]byte, n)...)
	}
	if done {
		l.Looked[i] |= 1 << (track % 8)
	} else {
		l.Looked[i] &^= 1 << (track % 8)
	}
}

// LostCoverList is the file of the library on root that this package keeps the pictures' list in.
func LostCoverList(root string) string { return lostCoverPath(root) }

func lostCoverPath(root string) string {
	return filepath.Join(root, "Engine Library", "Database2", lostCoverList)
}

func readLostCovers(root, uuid string) lostCovers {
	none := lostCovers{UUID: uuid}
	st, err := os.Lstat(lostCoverPath(root))
	if err != nil || !st.Mode().IsRegular() || st.Size() > maxLostCoverLen {
		return none
	}
	b, err := os.ReadFile(lostCoverPath(root))
	if err != nil {
		return none
	}
	var l lostCovers
	if json.Unmarshal(b, &l) != nil || l.UUID != uuid {
		return none
	}
	return l
}

func writeLostCovers(root string, l lostCovers) {
	if b, err := json.Marshal(l); err == nil {
		writeCursorFile(lostCoverPath(root), string(b))
	}
}

func lostCoverUUID(ctx context.Context, q sqlQueryer) string {
	rows, err := q.QueryContext(ctx, `SELECT COALESCE(uuid,'') FROM Information LIMIT 1`)
	if err != nil {
		return ""
	}
	defer rows.Close()
	var u string
	if !rows.Next() || rows.Scan(&u) != nil || !validCursorUUID(u) {
		return ""
	}
	return u
}

// The songs whose row points to the empty cover. Few libraries have more than two empty ones: the index on the cover finds them.
const songsWithEmptyCover = `SELECT t.id, t.path FROM Track t WHERE t.albumArtId IN (SELECT id FROM AlbumArt WHERE hash IS NULL AND albumArt IS NULL)
	AND t.path IS NOT NULL AND t.path<>'' AND COALESCE(t.streamingSource,'')='' ORDER BY t.id`

// FindLostCovers looks through the songs of the library on root that point to the empty cover, each of them once, and puts aside
// a picture for those that have one in their file. The library is only read. yield is asked before each song and while a picture
// is read; an error of it ends the search there, and the next call goes on. more says whether songs are left.
func FindLostCovers(ctx context.Context, root string, extract func(context.Context, string) ([]byte, error), yield func() error) (found int, more bool, err error) {
	uuid, songs, err := songsToLookAt(ctx, root)
	if err != nil || uuid == "" { // without a uuid it cannot be told from another library next time
		return 0, false, err
	}
	l, changed, saved := readLostCovers(root, uuid), false, time.Now()
	save := func() {
		if changed {
			writeLostCovers(root, l)
			changed, saved = false, time.Now()
		}
	}
	defer save()
	for _, c := range songs {
		if l.looked(c.Track) {
			continue
		}
		if err := ctx.Err(); err != nil {
			return found, true, err
		}
		if err := yield(); err != nil || len(l.Covers) >= lostCoverListed {
			return found, true, err
		}
		if err = putCoverAside(ctx, root, &c, extract, yield); err != nil {
			return found, true, err // a deck wants the drive, or it is full, read-only or gone: this song is looked at again
		}
		if c.Hash != "" {
			l.Covers = append(l.Covers, c)
			found++
		}
		l.look(c.Track, true)
		changed = true
		if time.Since(saved) > lostCoverSave {
			save()
		}
	}
	return found, false, nil
}

// songsToLookAt reads the list in one go: no lock on the library is held while the songs are opened.
func songsToLookAt(ctx context.Context, root string) (string, []lostCover, error) {
	db, err := Open(filepath.Join(root, "Engine Library", "Database2", "m.db"), true)
	if err != nil {
		return "", nil, err
	}
	defer db.Close()
	uuid := lostCoverUUID(ctx, db)
	if uuid == "" {
		return "", nil, nil
	}
	rows, err := db.QueryContext(ctx, songsWithEmptyCover)
	if err != nil {
		return "", nil, err
	}
	defer rows.Close()
	var out []lostCover
	for rows.Next() {
		var c lostCover
		if err := rows.Scan(&c.Track, &c.Path); err != nil {
			return "", nil, err
		}
		out = append(out, c)
	}
	return uuid, out, rows.Err()
}

// putCoverAside makes the picture of one song and notes it in c. No hash and no error: the song has none, or it cannot be read.
func putCoverAside(ctx context.Context, root string, c *lostCover, extract func(context.Context, string) ([]byte, error), yield func() error) error {
	full, ok := trackPath(root, c.Path)
	if !ok {
		return nil
	}
	st, err := os.Lstat(full) // before it is read: one that is replaced meanwhile is another file at the mount
	if err != nil || !st.Mode().IsRegular() {
		return nil
	}
	c.Size, c.Time = st.Size(), st.ModTime().Unix()
	raw, err := extract(ctx, full)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil || len(raw) == 0 || len(raw) > maxBlobSize {
		return nil
	}
	pic, err := smallCover(ctx, raw, yield)
	if err != nil || len(pic) == 0 || len(pic) > maxLostCoverPic {
		return err
	}
	sum := sha1.Sum(pic)
	dir := filepath.Join(root, "Engine Library", lostCoverDir)
	if err := os.Mkdir(dir, 0o755); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	if st, err := os.Lstat(dir); err != nil || !st.IsDir() {
		return errors.New(lostCoverDir + " is not a directory")
	}
	if err := writeArtworkFileAtomic(dir, artworkFileName(sum[:]), pic); err != nil {
		return err
	}
	c.Hash = hex.EncodeToString(sum[:])
	return nil
}

// yieldReader asks yield at every block that is read: a large picture takes the unit a second or more.
type yieldReader struct {
	r     *bytes.Reader
	yield func() error
	err   error
}

func (y *yieldReader) Read(p []byte) (int, error) {
	if y.err == nil {
		y.err = y.yield()
	}
	if y.err != nil {
		return 0, y.err
	}
	return y.r.Read(p)
}

// smallCover makes the picture as Engine keeps them. Nothing and no error: these are no picture. An error is one of yield.
func smallCover(ctx context.Context, raw []byte, yield func() error) ([]byte, error) {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || !artworkDimsWithinBudget(cfg) {
		return nil, nil
	}
	if format == "jpeg" && cfg.Width <= lostCoverSize && cfg.Height <= lostCoverSize && len(raw) <= 64<<10 {
		return raw, nil
	}
	r := &yieldReader{r: bytes.NewReader(raw), yield: yield}
	src, _, err := image.Decode(r)
	if err != nil {
		return nil, r.err
	}
	small, err := thumbnail(ctx, src, lostCoverSize)
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	if jpeg.Encode(&out, small, &jpeg.Options{Quality: 90}) != nil {
		return nil, nil
	}
	return out.Bytes(), nil
}

// isCover says whether the file is the picture of this SHA-1, whole and unchanged. An error: it is there and cannot be read.
func isCover(file string, sum []byte) (bool, error) {
	st, err := os.Lstat(file)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !st.Mode().IsRegular() || st.Size() == 0 || st.Size() > maxLostCoverPic {
		return false, nil
	}
	b, err := os.ReadFile(file)
	if err != nil {
		return false, err
	}
	got := sha1.Sum(b)
	return bytes.Equal(got[:], sum), nil
}

type coverMoved int

const (
	coverInPlace coverMoved = iota // the picture is in Artwork, unchanged
	coverGone                      // there is none, or not the one that was made
	coverStuck                     // it is there and could not be read or moved: the drive fails, is full or goes away
)

func moveCover(aside, artwork string, sum []byte) coverMoved {
	from, to := filepath.Join(aside, artworkFileName(sum)), filepath.Join(artwork, artworkFileName(sum))
	ok, err := isCover(from, sum)
	if ok && os.Rename(from, to) == nil {
		return coverInPlace
	}
	stuck := ok || err != nil
	if !stuck {
		_ = os.Remove(from) // another program's, or half of it
	}
	if ok, err := isCover(to, sum); ok { // two songs of one album have one picture, and a mount may have been cut off
		return coverInPlace
	} else if stuck || err != nil {
		return coverStuck
	}
	return coverGone
}

// giveBackCovers writes the covers FindLostCovers put aside into the library: at the mount, before Engine opens it. A song that
// has a cover by now, or is another one, keeps what it has.
func giveBackCovers(ctx context.Context, db *sql.DB, root string, r *Report) error {
	if _, err := os.Lstat(lostCoverPath(root)); err != nil || ctx.Err() != nil {
		return nil
	}
	uuid := lostCoverUUID(ctx, db)
	if uuid == "" {
		return nil
	}
	l := readLostCovers(root, uuid)
	if len(l.Covers) == 0 {
		return nil
	}
	aside, artwork := filepath.Join(root, "Engine Library", lostCoverDir), filepath.Join(root, "Engine Library", "Artwork")
	if err := os.Mkdir(artwork, 0o755); err != nil && !errors.Is(err, os.ErrExist) {
		return nil // nothing can be written: the list stays
	}
	until := time.Now().Add(lostCoverTime)
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	done, given := 0, 0
	var later []lostCover
	inPlace := map[string]bool{}
	for _, c := range l.Covers {
		if time.Now().After(until) || ctx.Err() != nil {
			break
		}
		done++
		sum, err := hex.DecodeString(c.Hash)
		if err != nil || len(sum) != sha1.Size || !c.sameFile(root) {
			l.look(c.Track, false) // the picture of another file, if of any: the song is looked at again
			continue
		}
		if !inPlace[c.Hash] {
			switch moveCover(aside, artwork, sum) {
			case coverGone:
				l.look(c.Track, false)
				continue
			case coverStuck:
				// It stays in the list. To forget it and have the song looked at again would bring the cover back as well, but
				// opens the song and makes the picture once more for every mount that fails. After the last try it is left alone.
				if c.Tries++; c.Tries < lostCoverTries {
					later = append(later, c)
				}
				continue
			}
			inPlace[c.Hash] = true
		}
		n, err := giveCover(ctx, tx, c, sum)
		if err != nil {
			return ignoreCanceled(ctx, err)
		}
		given += n
		l.look(c.Track, false) // should the official software lose it again, it is found again
	}
	if err := tx.Commit(); err != nil {
		return ignoreCanceled(ctx, err)
	}
	r.ArtworkReconciled += given
	if l.Covers = append(later, l.Covers[done:]...); len(l.Covers) == 0 {
		_ = os.RemoveAll(aside)
	}
	if done > 0 {
		writeLostCovers(root, l)
	}
	return nil
}

// LostCoversWait says whether covers wait for the library on root.
func LostCoversWait(root string) bool {
	b, err := os.ReadFile(lostCoverPath(root))
	var l lostCovers
	return err == nil && json.Unmarshal(b, &l) == nil && len(l.Covers) > 0
}

// GiveBackLostCovers is that step for the internal library, which no mount repair sees. Engine must not run.
func GiveBackLostCovers(ctx context.Context, root string) (int, error) {
	db, err := OpenContext(ctx, filepath.Join(root, "Engine Library", "Database2", "m.db"), false)
	if err != nil {
		return 0, err
	}
	defer db.Close()
	var r Report
	err = giveBackCovers(ctx, db, root, &r)
	return r.ArtworkReconciled, err
}

func giveCover(ctx context.Context, tx *sql.Tx, c lostCover, sum []byte) (int, error) {
	const empty = `albumArtId IN (SELECT id FROM AlbumArt WHERE hash IS NULL AND albumArt IS NULL)`
	var one int
	err := tx.QueryRowContext(ctx, `SELECT 1 FROM Track WHERE id=? AND path=? AND `+empty, c.Track, c.Path).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	var art int64
	err = tx.QueryRowContext(ctx, `SELECT id FROM AlbumArt WHERE hash=? ORDER BY id LIMIT 1`, sum).Scan(&art)
	if errors.Is(err, sql.ErrNoRows) {
		var res sql.Result
		if res, err = tx.ExecContext(ctx, `INSERT INTO AlbumArt(hash,albumArt) VALUES(?,NULL)`, sum); err == nil {
			art, err = res.LastInsertId()
		}
	}
	if err != nil {
		return 0, err
	}
	_, err = tx.ExecContext(ctx, `UPDATE Track SET albumArtId=? WHERE id=?`, art, c.Track)
	return 1, err
}

func ignoreCanceled(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return nil
	}
	return err
}

// reconcileLibraryArtwork is the artwork step of m.db: the covers the library knows, then the ones its songs lost.
func reconcileLibraryArtwork(ctx context.Context, db *sql.DB, mount string, resizedIDs map[int64]bool, extract func(context.Context, string) ([]byte, error), cache *artworkDirCache, r *Report) error {
	if err := giveBackCovers(ctx, db, mount, r); err != nil {
		return err
	}
	return reconcileArtwork(ctx, db, mount, resizedIDs, extract, cache, r)
}
