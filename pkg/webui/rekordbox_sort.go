package webui

// #579: a linked player's list sorted by Date Added, Genre, Comment or Year too, as a stick in the unit is. A player's
// medium has all four in its export, so they cost no request. A computer with rekordbox names three of them in a sort
// order of its own (prolink.Column), asked for only when a list is sorted by one; it has none for the year.
// Engine's own rows of such a list carry none of the four, so the column beside the title asks the gateway for them.

import (
	"cmp"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/prolink"
)

// rbxValueRoles are the sort roles (lower case, as a request names them) that sort by one of those values, and the name
// the sort menu and the column give each.
var rbxValueRoles = map[string]string{"genre": "genre", "comment": "comment", "year": "year", "dateimported": "dateImported"}

// rbxColumns is what a link that is only asked for a value when a list is sorted by it offers (a computer).
type rbxColumnLink interface {
	Column(playlist uint32, collection bool, column string) (map[uint32]string, error)
}

// rbxFillColumn asks for the value a list is sorted by and puts it in its rows. A value that is not given leaves them
// as they are.
func rbxFillColumn(l rbxColumnLink, list, role string, rows []prolink.RekordboxTrack) {
	column := rbxValueRoles[role]
	if column == "" || column == "year" {
		return
	}
	id, _ := strconv.ParseUint(list, 10, 32)
	values, _ := l.Column(uint32(id), list == "all", column)
	for i := range rows {
		switch v := values[rows[i].ID]; column {
		case "genre":
			rows[i].Genre = v
		case "comment":
			rows[i].Comment = v
		case "dateImported":
			rows[i].Added = v
		}
	}
}

// rbxSortValue is what a row is sorted by, for text in the form it is compared in ("" for a row without one).
func rbxSortValue(t prolink.RekordboxTrack, role string) string {
	switch role {
	case "genre":
		return strings.ToLower(strings.TrimSpace(t.Genre))
	case "comment":
		return strings.ToLower(strings.TrimSpace(t.Comment))
	case "year":
		if t.Year > 0 {
			return strconv.Itoa(1000000 + t.Year) // the same width, so that as text they order as numbers
		}
	case "dateimported":
		return strings.TrimSpace(t.Added) // YYYY-MM-DD
	}
	return ""
}

// sortRbxValues orders rows by one of the four values. Rows with the same value keep the list's order, rows without
// one are last in both directions, and a list in which none has one stays as it is.
func sortRbxValues(rows []prolink.RekordboxTrack, role string, desc bool) {
	slices.SortStableFunc(rows, func(a, b prolink.RekordboxTrack) int {
		x, y := rbxSortValue(a, role), rbxSortValue(b, role)
		switch {
		case x == "" || y == "":
			return cmp.Compare(y, x) // the one with a value first
		case desc:
			return cmp.Compare(y, x)
		}
		return cmp.Compare(x, y)
	})
}

// rbxColumnText is the value as the column beside the title shows it: a date as Engine writes the ones of its own lists.
func rbxColumnText(t prolink.RekordboxTrack, column string) string {
	switch column {
	case "genre":
		return t.Genre
	case "comment":
		return t.Comment
	case "year":
		if t.Year > 0 {
			return strconv.Itoa(t.Year)
		}
	case "dateImported":
		if day, err := time.Parse(time.DateOnly, t.Added); err == nil {
			return day.Format("02/01/2006")
		}
		return t.Added
	}
	return ""
}

// rbxShownMax bounds the values kept for the column: more rows than any screen shows before the list is asked for again.
const rbxShownMax = 40000

// rbxShownList is what the sort menu and the column beside a title need of the rekordbox list that was answered last:
// Engine shows one list at a time, and asks for it (and for each further page of it) before it shows its rows.
type rbxShownList struct {
	sync.Mutex
	list     string // the library and the list
	playlist bool   // it has a play order of its own
	year     bool   // its library says the year
	column   string // the value it is sorted by, as the column names it ("": none of the four)
	values   map[int64]string
}

// note keeps what a page of a list, or of what a search found, needs: its rows by the gateway's numbers.
func (s *rbxShownList) note(list string, playlist, year bool, role string, rows map[int64]prolink.RekordboxTrack) {
	column := rbxValueRoles[role]
	s.Lock()
	defer s.Unlock()
	if list != s.list || column != s.column || len(s.values) > rbxShownMax {
		s.list, s.column, s.values = list, column, map[int64]string{}
	}
	s.playlist, s.year = playlist, year
	if column == "" {
		return
	}
	for id, t := range rows {
		s.values[id] = rbxColumnText(t, column)
	}
}

// rbxShownRows are a page's rows by the gateway's numbers of them.
func rbxShownRows(rows []prolink.RekordboxTrack, ids []rbxPrefetchTarget) map[int64]prolink.RekordboxTrack {
	byID := make(map[uint32]prolink.RekordboxTrack, len(rows))
	for _, t := range rows {
		byID[t.ID] = t
	}
	out := make(map[int64]prolink.RekordboxTrack, len(ids))
	for _, id := range ids {
		out[id.id] = byID[id.tid]
	}
	return out
}

// rbxShownGet answers the deck's screen (GET /v1/enginex/rekordbox/list?column=genre&ids=1,2): whether the list shown
// has a play order and years, and the values of the rows it asks about.
func (g *tidalGateway) rbxShownGet(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	s := &g.rbxShown
	s.Lock()
	defer s.Unlock()
	values := map[string]string{}
	if column := q.Get("column"); column != "" && column == s.column {
		for i, raw := range strings.Split(q.Get("ids"), ",") {
			if i >= 500 {
				break
			}
			if id, err := strconv.ParseInt(raw, 10, 64); err == nil {
				if v, ok := s.values[id]; ok {
					values[raw] = v
				}
			}
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	respond(w, map[string]any{"playOrder": s.playlist, "year": s.year, "values": values})
}
