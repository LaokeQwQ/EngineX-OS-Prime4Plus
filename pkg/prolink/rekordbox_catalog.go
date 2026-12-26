package prolink

// #580: a computer's collection read once, for a search while the DJ types: its database has a search request, but one
// for every letter, and of the titles. The collection is read a chunk at a time and can be put down and taken up again,
// so that a load or a list gets the session in between.

import "strings"

// rbxCatalogLists are the lists that give a collection's rows what a search looks at and a result shows: the plain one
// (titles, the rows of the result), then the columns by their sort orders. The first rbxNamedLists are what a search
// waits for.
var rbxCatalogLists = []struct {
	sort, kind uint32
	set        func(*RekordboxTrack, RekordboxItem)
}{
	{0, 0, nil},
	{2, 0x07, rbxColumns[0].set}, // artist
	{3, 0x02, func(t *RekordboxTrack, r RekordboxItem) { t.Album = r.Second }},
	{4, 0x0d, rbxColumns[1].set}, // tempo and key
	{8, 0x0b, rbxColumns[2].set}, // duration
	{6, 0x06, func(t *RekordboxTrack, r RekordboxItem) { t.Genre = r.Second }},
	{0x0a, 0x0e, func(t *RekordboxTrack, r RekordboxItem) { t.Label = strings.TrimSpace(r.Second) }},
}

const rbxNamedLists = 3 // titles, artists, albums

// RekordboxCatalog is a collection as far as it has been read. The zero value is one that was not read at all.
type RekordboxCatalog struct {
	Tracks   []RekordboxTrack
	list, at int // the list being read, and the row it is at
	byID     map[uint32][]int
}

// Named is whether every row has its title, artist and album: what a search looks at.
func (c *RekordboxCatalog) Named() bool { return c.list >= rbxNamedLists }

// Done is whether all of it was read.
func (c *RekordboxCatalog) Done() bool { return c.list >= len(rbxCatalogLists) }

// Complete makes c a whole collection: for a link that has its rows with all their values at once.
func (c *RekordboxCatalog) Complete(tracks []RekordboxTrack) {
	c.Tracks, c.list, c.at, c.byID = tracks, len(rbxCatalogLists), 0, nil
}

// ReadCatalog reads the collection into c, from where it stopped, until it is all there or pause says to put it down.
// A column the computer refuses is left out; the plain list must be there.
func (l *RekordboxLink) ReadCatalog(c *RekordboxCatalog, pause func() bool) error {
	for !c.Done() {
		list := rbxCatalogLists[c.list]
		paused := false
		args := []uint32{list.sort}
		err := l.menuFrom(0x1004, c.at, func(rows []RekordboxItem) bool {
			for _, r := range rows {
				if list.set == nil {
					if c.byID == nil {
						c.byID = map[uint32][]int{}
					}
					c.byID[r.ID] = append(c.byID[r.ID], len(c.Tracks))
					c.Tracks = append(c.Tracks, RekordboxTrack{ID: r.ID, Art: r.Art, Title: r.Label})
				} else if (r.Kind&0xffff)>>8 == list.kind {
					for _, i := range c.byID[r.ID] {
						list.set(&c.Tracks[i], r)
					}
				}
			}
			c.at += len(rows)
			paused = pause()
			return !paused
		}, args...)
		switch {
		case paused:
			return nil
		case err != nil && list.set == nil:
			return err
		case err != nil:
			// The session is not to be trusted after a failed request: the next list starts on a new one.
			c.list, c.at = c.list+1, 0
			return err
		}
		c.list, c.at = c.list+1, 0
	}
	return nil
}
