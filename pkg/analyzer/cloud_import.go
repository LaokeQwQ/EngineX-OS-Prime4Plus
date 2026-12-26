package analyzer

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// ImportCloudUnanalyzed registers media playable by Engine but not decodable by
// the host analyzer. Never synthesize cues, tempo or performance data. For an
// existing path, only ensure membership; the deck owns the existing track.
func (l *Library) ImportCloudUnanalyzed(ctx context.Context, in Import, expected os.FileInfo) (int64, error) {
	switch strings.ToLower(filepath.Ext(in.Path)) {
	case ".aac", ".alac", ".m4a", ".aif", ".aiff":
	default:
		return 0, errors.New("library: unsupported metadata-only format")
	}
	p, enginePath, st, err := l.importFile(in)
	if err != nil {
		return 0, err
	}
	if expected == nil || !os.SameFile(expected, st) || expected.Size() != st.Size() || expected.ModTime() != st.ModTime() {
		return 0, errors.New("library: cloud file changed before import")
	}
	tx, err := l.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var id int64
	err = tx.QueryRowContext(ctx, "SELECT id FROM Track WHERE path=?", enginePath).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		row, e := tx.ExecContext(ctx, `INSERT INTO Track(path,filename,title,artist,album,comment,key,fileBytes,fileType,isAnalyzed,isAvailable,isMetadataImported,isBeatGridLocked,dateCreated,dateAdded,lastEditTime)
		VALUES(?,?,?,?,?,?,?,?,?,0,1,1,0,strftime('%s'),strftime('%s'),strftime('%s'))`, enginePath, filepath.Base(p), in.Title, in.Artist, in.Album, in.Comment, unknownKey, st.Size(), in.Format)
		if e != nil {
			return 0, e
		}
		id, err = row.LastInsertId()
	}
	if err != nil {
		return 0, err
	}
	return l.finishImport(ctx, tx, id, in.Playlist)
}

func (l *Library) importFile(in Import) (p, enginePath string, st os.FileInfo, err error) {
	if in.Playlist == "" {
		return "", "", nil, errors.New("library: playlist is required")
	}
	p, err = filepath.EvalSymlinks(in.Path)
	if err != nil {
		return "", "", nil, err
	}
	p, err = filepath.Abs(p)
	if err != nil {
		return "", "", nil, err
	}
	root, err := filepath.EvalSymlinks(l.root)
	if err != nil {
		return "", "", nil, err
	}
	rel, err := filepath.Rel(root, p)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", "", nil, errors.New("library: audio must reside on the same SD volume")
	}
	// Engine resolves Track.path from Engine Library, not the volume root.
	engineRel, err := filepath.Rel(filepath.Join(root, "Engine Library"), p)
	if err != nil {
		return "", "", nil, err
	}
	enginePath = filepath.ToSlash(engineRel)
	st, err = os.Stat(p)
	if err != nil {
		return "", "", nil, err
	}
	if !st.Mode().IsRegular() {
		return "", "", nil, errors.New("library: audio is not a regular file")
	}
	return p, enginePath, st, nil
}

// The verified-analysis and metadata-only paths commit identical playlist links.
func (l *Library) finishImport(ctx context.Context, tx *sql.Tx, id int64, playlist string) (int64, error) {
	var listID int64
	err := tx.QueryRowContext(ctx, "SELECT id FROM Playlist WHERE title=? AND parentListId=0", playlist).Scan(&listID)
	if errors.Is(err, sql.ErrNoRows) {
		// Original BEFORE/AFTER INSERT triggers splice the new list at the tail.
		rr, e := tx.ExecContext(ctx, `INSERT INTO Playlist(title,parentListId,isPersisted,nextListId,isExplicitlyExported,lastEditTime) VALUES(?,0,1,0,1,strftime('%s'))`, playlist)
		if e != nil {
			return 0, e
		}
		listID, err = rr.LastInsertId()
	}
	if err != nil {
		return 0, err
	}
	var exists int
	err = tx.QueryRowContext(ctx, "SELECT count(*) FROM PlaylistEntity WHERE listId=? AND trackId=? AND databaseUuid=?", listID, id, l.uuid).Scan(&exists)
	if err != nil {
		return 0, err
	}
	if exists == 0 {
		rr, e := tx.ExecContext(ctx, "INSERT INTO PlaylistEntity(listId,trackId,databaseUuid,nextEntityId,membershipReference) VALUES(?,?,?,0,0)", listID, id, l.uuid)
		if e != nil {
			return 0, e
		}
		entityID, e := rr.LastInsertId()
		if e != nil {
			return 0, e
		}
		// A list is a singly linked chain ending at nextEntityId=0 (or NULL in some
		// databases). Link exactly one tail, the newest, even in a damaged list (#34).
		if _, err = tx.ExecContext(ctx, "UPDATE PlaylistEntity SET nextEntityId=? WHERE id=(SELECT max(id) FROM PlaylistEntity WHERE listId=? AND coalesce(nextEntityId,0)=0 AND id<>?)", entityID, listID, entityID); err != nil {
			return 0, err
		}
	}
	if err = tx.Commit(); err != nil {
		return 0, err
	}
	return id, nil
}
