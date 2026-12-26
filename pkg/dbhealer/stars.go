package dbhealer

import (
	"context"
	"database/sql"
)

// healStars makes the stars of rekordbox songs visible in the history. The import before 5.4.0.5 r10 wrote rekordbox's number of stars, 1 to 5,
// into the library, Engine counts 20 for each (enginedb.EngineRating), so it showed none, and Engine copies the row as it is into the history of an
// evening. Engine itself only writes 0, 20, 40 ... 100: a song that the DJ has rated on the unit is never touched. The library's own rows are done by
// pkg/bridge/stars.go, in portions: there can be thousands of them, and this is one transaction with all other repairs of the mount. The row keeps the time of its last edit: a new one would mean that the DJ has changed the
// song, and the write-back and Engine DJ on a computer go by it.
//
// The rating has an index, so a library without such songs costs one look into it.
func healStars(ctx context.Context, tx *sql.Tx, r *Report) error {
	cols, err := columns(ctx, tx, "Track")
	if err != nil || cols["rating"] == "" || cols["pdbimportkey"] == "" || cols["lastedittime"] == "" {
		return err
	}
	const bare = "FROM main.Track WHERE rating BETWEEN 1 AND 5 AND IFNULL(pdbImportKey,0)<>0"
	var some bool
	if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 "+bare+")").Scan(&some); err != nil || !some {
		return err
	}
	for _, q := range []string{
		"CREATE TEMP TABLE IF NOT EXISTS GuardianStars(id INTEGER PRIMARY KEY, edited)",
		"DELETE FROM temp.GuardianStars",
		"INSERT INTO temp.GuardianStars SELECT id,lastEditTime " + bare,
	} {
		if _, err = tx.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	res, err := tx.ExecContext(ctx, "UPDATE main.Track SET rating=rating*20 WHERE id IN (SELECT id FROM temp.GuardianStars)")
	if err != nil {
		return err
	}
	// Engine's trigger has given each row the time of now.
	if _, err = tx.ExecContext(ctx, "UPDATE main.Track SET lastEditTime=(SELECT edited FROM temp.GuardianStars g WHERE g.id=main.Track.id) WHERE id IN (SELECT id FROM temp.GuardianStars)"); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "DROP TABLE temp.GuardianStars"); err != nil {
		return err
	}
	n, err := res.RowsAffected()
	r.Stars = int(n)
	return err
}
