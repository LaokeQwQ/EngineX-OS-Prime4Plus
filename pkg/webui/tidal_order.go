package webui

import (
	"net/http"
	"strings"

	"github.com/Cd1s/EngineX-OS/internal/lazyre"
)

// tidalOrdered are the lists TIDAL hands out in an order of one's choice: its playlists, whoever made them, and the liked tracks.
var tidalOrdered = lazyre.New(`^/v1/(?:playlists/[^/]+/(?:items|tracks)|users/\d+/favorites/tracks)$`)

// tidalOrders is what TIDAL calls the choices of the sort menu it knows. Tempo, key and rating are not among them: such a list
// stays in the playlist's own order.
var tidalOrders = map[string]string{"song": "NAME", "title": "NAME", "artist": "ARTIST", "length": "LENGTH", "duration": "LENGTH", "dateimported": "DATE"}

// tidalOrderTransport asks TIDAL for a list as the sort menu was set. Engine's client asks for the playlist's own order whatever
// was chosen (streamSortRequest). An order TIDAL refuses is not asked for: the list comes as Engine wanted it.
type tidalOrderTransport struct {
	base             http.RoundTripper
	order, direction string
}

func (t *tidalOrderTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	sorted := r.Clone(r.Context())
	q := sorted.URL.Query()
	q.Set("order", t.order)
	q.Set("orderDirection", t.direction)
	sorted.URL.RawQuery = q.Encode()
	resp, err := t.base.RoundTrip(sorted)
	if err != nil || resp.StatusCode != http.StatusBadRequest && resp.StatusCode != http.StatusUnprocessableEntity {
		return resp, err
	}
	resp.Body.Close()
	return t.base.RoundTrip(r)
}

// tidalOrder is send with that in front of it, for the lists TIDAL can order and the choices it knows.
func (g *tidalGateway) tidalOrder(r *http.Request, clean string, send http.RoundTripper) http.RoundTripper {
	if r.Method != http.MethodGet || !tidalOrdered.MatchString(clean) {
		return send
	}
	role, order := g.streamSort(r)
	name, direction := tidalOrders[role], "ASC"
	if order == "desc" {
		direction = "DESC"
	}
	if role == "default" && order == "desc" && !strings.HasSuffix(clean, "/favorites/tracks") { // turned round; liked tracks have no order of their own
		name = "INDEX"
	}
	if name == "" {
		return send
	}
	return &tidalOrderTransport{send, name, direction}
}
