package main

// 0.19.0: the phone editor is gone. Older tests set settings up through its API; this test-only stand-in
// answers the few calls they use with the same functions the deck's pop-up uses now.

import (
	"encoding/json"
	"io"
	"net"
	"net/http"

	"track-tags/web"
)

func (s *state) testView(target string) map[string]any {
	cfg, err := s.targetCfgLocked(target)
	if err != nil {
		target, cfg = s.active, s.cfg
	}
	return map[string]any{"rev": s.rev, "config": cfg, "target": target, "active": s.active,
		"sticks": s.stickListLocked(), "pick": s.pick, "looks": s.looksLocked()}
}

func (s *state) editorMux() http.Handler {
	mux := web.NewMux()
	targetOf := func(r *web.Request) string {
		if t, ok := r.URL.Query()["target"]; ok {
			return t[0]
		}
		return s.active
	}
	answer := func(w *web.Writer, target string, err error) {
		if err != nil {
			reply(w, 422, map[string]string{"error": capFirst(err.Error())})
			return
		}
		reply(w, 200, s.testView(target))
	}
	mux.Handle("GET /api/config", func(w *web.Writer, r *web.Request) {
		s.refreshSticks(false)
		s.mu.Lock()
		defer s.mu.Unlock()
		reply(w, 200, s.testView(targetOf(r)))
	})
	mux.Handle("POST /api/config", func(w *web.Writer, r *web.Request) {
		var c Config
		if err := json.NewDecoder(r.Body).Decode(&c); err != nil {
			reply(w, 400, map[string]string{"error": "json"})
			return
		}
		cc, err := clean(c)
		if err != nil {
			reply(w, 400, map[string]string{"error": err.Error()})
			return
		}
		s.refreshSticks(true)
		s.mu.Lock()
		defer s.mu.Unlock()
		t := targetOf(r)
		answer(w, t, s.saveConfigLocked(t, cc))
	})
	mux.Handle("GET /api/sticks", func(w *web.Writer, r *web.Request) {
		s.refreshSticks(false)
		s.mu.Lock()
		defer s.mu.Unlock()
		reply(w, 200, map[string]any{"sticks": s.stickListLocked(), "active": s.active, "pick": s.pick, "rev": s.rev, "looks": s.looksLocked()})
	})
	for _, op := range []string{"default", "todeck", "remove", "undo", "pick"} {
		mux.Handle("POST /api/stick/"+op, func(w *web.Writer, r *web.Request) {
			var req struct {
				Drive string `json:"drive"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			s.refreshSticks(true)
			s.mu.Lock()
			defer s.mu.Unlock()
			var err error
			target := req.Drive
			switch op {
			case "default":
				_, err = s.stickOpLocked(req.Drive, "saveDefault")
			case "todeck":
				_, err = s.stickOpLocked(req.Drive, "todeck")
				target = ""
			case "remove":
				err = s.removeStickLocked(req.Drive)
			case "undo":
				err = s.undoStickLocked(req.Drive)
			case "pick":
				s.pick = req.Drive
				s.recomputeLocked()
				target = s.active
			}
			answer(w, target, err)
		})
	}
	return wire(mux.Serve)
}

// wire puts a handler behind the helper's own web server on a real port and passes requests on to it with net/http's
// client, so every test that asks the helper something also checks the server.
func wire(h web.Handler) http.Handler {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		panic(err)
	}
	go (&web.Server{Handler: h}).Serve(ln)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		out := r.Clone(r.Context())
		out.RequestURI, out.URL.Scheme, out.URL.Host = "", "http", ln.Addr().String()
		resp, err := http.DefaultTransport.RoundTrip(out)
		if err != nil {
			panic(err)
		}
		defer resp.Body.Close()
		for k, v := range resp.Header {
			w.Header()[k] = v
		}
		w.WriteHeader(resp.StatusCode)
		if _, err := io.Copy(w, resp.Body); err != nil {
			panic(err)
		}
	})
}
