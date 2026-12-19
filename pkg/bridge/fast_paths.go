package bridge

import (
	"golang.org/x/text/unicode/norm"
)

// normalizeFastPaths repairs the spelling used by the first library published at insert time.
// Rekordbox exports made on macOS can carry decomposed Unicode names, and a slash in a title is
// represented by a colon on the volume. The export spelling is still useful as the join key, but
// Engine must receive the composed name that macOS stores on the stick before it opens the row.
// This is a string-only pass, so it does not add a media stat or directory walk to the insert.
func normalizeFastPaths(view *View) {
	for i := range view.Tracks {
		rel := view.Tracks[i].Rel
		if !norm.NFC.IsNormalString(rel) {
			view.Tracks[i].Rel = norm.NFC.String(rel)
		}
	}
}
