package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
)

//go:embed gui_ui/*
var guiFS embed.FS

type guiLog struct {
	TS    string `json:"ts"`
	ZH    string `json:"zh"`
	EN    string `json:"en"`
	Level string `json:"level"`
}

type guiPrompt struct {
	ID          string `json:"id"`
	Kind        string `json:"kind"`
	Destructive bool   `json:"destructive"`
	TitleZH     string `json:"titleZH"`
	TitleEN     string `json:"titleEN"`
	BodyZH      string `json:"bodyZH"`
	BodyEN      string `json:"bodyEN"`
	Placeholder string `json:"placeholder"`
}

type guiProgress struct {
	Phase   string `json:"phase"`
	Done    int64  `json:"done"`
	Total   int64  `json:"total"`
	Percent int    `json:"percent"`
}

type guiState struct {
	State        string        `json:"state"`
	Action       string        `json:"action"`
	Phase        string        `json:"phase"`
	Progress     *guiProgress  `json:"progress"`
	Logs         []guiLog      `json:"logs"`
	ActivePrompt *guiPrompt    `json:"activePrompt"`
	Error        string        `json:"error,omitempty"`
	Detect       *detectResult `json:"detect,omitempty"`
}

type guiApp struct {
	base                *options
	run                 func(context.Context, *options) error
	mu                  sync.Mutex
	state               guiState
	prompt              map[string]chan string
	clients             map[chan []byte]struct{}
	cancel              context.CancelFunc
	finished            chan struct{}
	shutdown            chan struct{}
	closeOnce           sync.Once
	closing             bool
	session, csrf, host string
	server              *http.Server
}

func tokenBytes() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

func loopback(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	return err == nil && (host == "127.0.0.1" || host == "localhost" || host == "::1")
}

func jsonWrite(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func readGUIBody(w http.ResponseWriter, r *http.Request, dst any) bool {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	d.DisallowUnknownFields()
	if d.Decode(dst) != nil || d.Decode(new(any)) != io.EOF {
		http.Error(w, "Invalid request", http.StatusBadRequest)
		return false
	}
	return true
}

func (a *guiApp) closeShutdown() {
	a.closeOnce.Do(func() { close(a.shutdown) })
}

func (a *guiApp) snapshot() guiState {
	a.mu.Lock()
	defer a.mu.Unlock()
	s := a.state
	s.Logs = append([]guiLog(nil), s.Logs...)
	return s
}

// All updates are serialized. Each client needs only the latest snapshot.
func (a *guiApp) emitLocked() {
	if len(a.clients) == 0 {
		return
	}
	b, _ := json.Marshal(a.state)
	for c := range a.clients {
		select {
		case <-c:
		default:
		}
		c <- b
	}
}

func (a *guiApp) logLocked(zh, en, level string) {
	a.state.Logs = append(a.state.Logs, guiLog{time.Now().Format(time.RFC3339), zh, en, level})
	if len(a.state.Logs) > 300 {
		a.state.Logs = a.state.Logs[len(a.state.Logs)-300:]
	}
}

func (a *guiApp) auth(w http.ResponseWriter, r *http.Request) bool {
	cookie, _ := r.Cookie("enginex_gui_sid")
	valid := cookie != nil && subtle.ConstantTimeCompare([]byte(cookie.Value), []byte(a.session)) == 1
	valid = valid || subtle.ConstantTimeCompare([]byte(r.Header.Get("X-EngineX-Token")), []byte(a.session)) == 1
	if !valid {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return false
	}
	if r.Method == http.MethodPost {
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("X-EngineX-CSRF")), []byte(a.csrf)) != 1 {
			http.Error(w, "Invalid request token", http.StatusForbidden)
			return false
		}
		if origin := r.Header.Get("Origin"); origin != "" {
			u, err := url.Parse(origin)
			if err != nil || u.Scheme != "http" || u.Host != r.Host || u.User != nil || u.RequestURI() != "/" || u.Fragment != "" {
				http.Error(w, "Invalid origin", http.StatusForbidden)
				return false
			}
		}
	}
	return true
}

func (a *guiApp) events(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/event-stream")
	control := http.NewResponseController(w)
	c := make(chan []byte, 1)
	a.mu.Lock()
	initial, _ := json.Marshal(a.state)
	c <- initial
	a.clients[c] = struct{}{}
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		delete(a.clients, c)
		a.mu.Unlock()
	}()
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		var event string
		select {
		case b := <-c:
			event = "data: " + string(b) + "\n\n"
		case <-ticker.C:
			event = ": keepalive\n\n"
		case <-r.Context().Done():
			return
		case <-a.shutdown:
			return
		}
		_ = control.SetWriteDeadline(time.Now().Add(5 * time.Second))
		if _, err := io.WriteString(w, event); err != nil {
			return
		}
		if err := control.Flush(); err != nil {
			return
		}
	}
}

func (a *guiApp) handler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
	if a.host != "" && a.host != r.Host {
		http.Error(w, "Invalid host", http.StatusForbidden)
		return
	}
	if r.Method == http.MethodGet && r.URL.Path == "/" && r.URL.Query().Has("token") {
		if subtle.ConstantTimeCompare([]byte(r.URL.Query().Get("token")), []byte(a.session)) != 1 {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		http.SetCookie(w, &http.Cookie{Name: "enginex_gui_sid", Value: a.session, HttpOnly: true, SameSite: http.SameSiteStrictMode, Path: "/"})
		http.Redirect(w, r, "/", http.StatusFound)
		return
	}
	if !a.auth(w, r) {
		return
	}
	method := http.MethodGet
	switch r.URL.Path {
	case "/api/detect", "/api/job/start", "/api/job/prompt", "/api/job/cancel", "/api/pick-file", "/api/backend/check", "/api/backend/save", "/api/quit":
		method = http.MethodPost
	}
	if r.Method != method {
		w.Header().Set("Allow", method)
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	switch r.URL.Path {
	case "/", "/static/app.js", "/static/style.css", "/static/mark.png":
		asset := strings.TrimPrefix(r.URL.Path, "/static/")
		if r.URL.Path == "/" {
			asset = "index.html"
		}
		http.ServeFileFS(w, r, guiFS, "gui_ui/"+asset)
	case "/favicon.ico":
		w.WriteHeader(http.StatusNoContent)
	case "/api/events":
		a.events(w, r)
	case "/api/state":
		jsonWrite(w, a.snapshot())
	case "/api/bootstrap":
		jsonWrite(w, map[string]any{"version": guiVersion(), "prime4plus": primeInstaller(), "os": runtime.GOOS, "arch": runtime.GOARCH, "workDir": a.base.WorkDir, "csrfToken": a.csrf, "models": guiModels(), "localFiles": findLocalFiles(a.base), "state": a.snapshot()})
	case "/api/detect":
		a.startDetect(w)
	case "/api/job/start":
		a.startJob(w, r)
	case "/api/job/prompt":
		a.answerPrompt(w, r)
	case "/api/job/cancel":
		a.cancelJob(w)
	case "/api/pick-file":
		var x struct {
			Kind string `json:"kind"`
		}
		if !readGUIBody(w, r, &x) {
			return
		}
		switch x.Kind {
		case "bundle", "image", "backup", "key":
		default:
			http.Error(w, "Unknown file type", http.StatusBadRequest)
			return
		}
		p, cancelled, unsupported, err := pickLocalFile(r.Context(), x.Kind)
		jsonWrite(w, map[string]any{"path": p, "cancelled": cancelled, "unsupported": unsupported, "error": errString(err)})
	case "/api/backend/check", "/api/backend/save":
		a.backend(w, r)
	case "/api/quit":
		a.mu.Lock()
		if a.finished != nil || a.closing {
			a.mu.Unlock()
			http.Error(w, "Wait until the current operation finishes", http.StatusConflict)
			return
		}
		a.closing = true
		a.mu.Unlock()
		jsonWrite(w, map[string]bool{"ok": true})
		a.closeShutdown()
	default:
		http.NotFound(w, r)
	}
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func redactGUI(s string, values ...string) string {
	for _, v := range values {
		if v != "" {
			s = strings.ReplaceAll(s, v, "[hidden]")
		}
	}
	return s
}

// guiOptions returns fresh job state: never copy live mutexes or retain
// previous jobs' credentials, confirmations, discovery or release metadata.
func (o *options) guiOptions() *options {
	return &options{
		Repo: o.Repo, API: o.API, Mirror: o.Mirror, MirrorBase: o.MirrorBase,
		GeoIPURLs: slices.Clone(o.GeoIPURLs), SSHHostKey: o.SSHHostKey,
		HTTP: o.HTTP, USB: o.USB, ListUSB: o.ListUSB,
		AirDAddr: o.AirDAddr, EAASAddr: o.EAASAddr, AirDWait: o.AirDWait,
		Subnets: slices.Clone(o.Subnets), UIPort: o.UIPort, SSHPort: o.SSHPort,
		WorkDir: o.WorkDir, WaitUSB: o.WaitUSB, Out: o.Out, In: o.In,
	}
}

func (a *guiApp) backend(w http.ResponseWriter, r *http.Request) {
	var x struct{ Address, Code, Backend, Password string }
	if !readGUIBody(w, r, &x) {
		return
	}
	o := a.base.guiOptions()
	o.defaults()
	current, err := readDeckRelay(r.Context(), o, x.Address, x.Code)
	if r.URL.Path == "/api/backend/check" {
		jsonWrite(w, map[string]any{"backend": redactGUI(current, x.Code, x.Password), "error": redactGUI(errString(err), x.Code, x.Password)})
		return
	}
	if err == nil && current != x.Backend && x.Password == "" {
		err = errors.New("Enter the password for the new backend")
	}
	if err == nil {
		err = writeDeckRelay(r.Context(), o, x.Address, x.Code, x.Backend, x.Password)
	}
	jsonWrite(w, map[string]any{"ok": err == nil, "error": redactGUI(errString(err), x.Code, x.Password)})
}

func (a *guiApp) begin(w http.ResponseWriter, action string) (context.Context, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.finished != nil || a.closing {
		http.Error(w, "Another operation is in progress", http.StatusConflict)
		return nil, false
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.cancel = cancel
	a.finished = make(chan struct{})
	a.state = guiState{State: "running", Action: action, Phase: "detect", Detect: a.state.Detect}
	a.emitLocked()
	return ctx, true
}

func (a *guiApp) finish(ctx context.Context, err error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	switch {
	case ctx.Err() != nil || errors.Is(err, context.Canceled):
		a.state.State = "cancelled"
	case err != nil:
		a.state.State, a.state.Error = "error", err.Error()
		a.logLocked("", err.Error(), "error")
	default:
		a.state.State, a.state.Phase = "done", "done"
	}
	a.cancel()
	close(a.finished)
	a.cancel, a.finished = nil, nil
	a.emitLocked()
}

func (a *guiApp) startDetect(w http.ResponseWriter) {
	ctx, ok := a.begin(w, "detect")
	if !ok {
		return
	}
	go func() {
		scan, stop := context.WithTimeout(ctx, 30*time.Second)
		defer stop()
		o := a.base.guiOptions()
		o.Out = io.Discard
		d := detectSnapshot(scan, o)
		a.mu.Lock()
		a.state.Detect = &d
		a.mu.Unlock()
		a.finish(ctx, scan.Err())
	}()
	jsonWrite(w, map[string]bool{"started": true})
}

func (a *guiApp) startJob(w http.ResponseWriter, r *http.Request) {
	var x struct {
		Action, BundlePath, BackupPath, SSHKey, SSHPassword string
		LocalOnly                                           bool
	}
	if !readGUIBody(w, r, &x) {
		return
	}
	switch x.Action {
	case "install", "restore_stock", "uninstall":
	default:
		http.Error(w, "Invalid action", http.StatusBadRequest)
		return
	}
	if x.LocalOnly && (x.Action != "install" || strings.TrimSpace(x.BundlePath) == "") {
		http.Error(w, "Choose a local package", http.StatusBadRequest)
		return
	}
	if primeInstaller() && x.Action != "install" && x.BundlePath != "" {
		http.Error(w, "PRIME 4+ restore uses LAN only, without an image", http.StatusBadRequest)
		return
	}
	ctx, ok := a.begin(w, x.Action)
	if !ok {
		return
	}
	o := a.base.guiOptions()
	o.Bundle, o.Backup, o.Key, o.Password = x.BundlePath, x.BackupPath, x.SSHKey, x.SSHPassword
	o.Yes, o.SetupBackend, o.Detect = false, false, false
	o.RestoreStock, o.Uninstall = x.Action == "restore_stock", x.Action == "uninstall"
	o.Out, o.In = io.Discard, strings.NewReader("")
	redact := func(s string) string { return redactGUI(s, x.SSHPassword) }
	o.OnSay = func(zh, en string) {
		a.mu.Lock()
		defer a.mu.Unlock()
		a.logLocked(redact(zh), redact(en), "info")
		a.emitLocked()
	}
	o.OnProgress = func(phase string, done, total int64) {
		var percent int
		if total > 0 {
			percent = min(100, int(100*done/total))
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		a.state.Phase = "flash"
		if phase == "download" {
			a.state.Phase = phase
		}
		a.state.Progress = &guiProgress{phase, done, total, percent}
		a.emitLocked()
	}
	o.OnPrompt = func(ctx context.Context, req promptRequest) (string, error) {
		req.BodyZH, req.BodyEN = redact(req.BodyZH), redact(req.BodyEN)
		return a.ask(ctx, req)
	}
	go func() {
		err := a.run(ctx, o)
		if err != nil && !errors.Is(err, context.Canceled) {
			err = errors.New(redact(err.Error()))
		}
		a.finish(ctx, err)
	}()
	jsonWrite(w, map[string]bool{"started": true})
}

func (a *guiApp) ask(ctx context.Context, req promptRequest) (string, error) {
	id, err := tokenBytes()
	if err != nil {
		return "", err
	}
	ch := make(chan string, 1)
	a.mu.Lock()
	a.prompt[id] = ch
	a.state.State, a.state.Phase = "prompt", "confirm"
	a.state.ActivePrompt = &guiPrompt{id, req.Kind, req.Destructive, req.TitleZH, req.TitleEN, req.BodyZH, req.BodyEN, req.Placeholder}
	a.emitLocked()
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		delete(a.prompt, id)
		a.state.ActivePrompt = nil
		a.state.State = "running"
		a.emitLocked()
	}()
	select {
	case answer := <-ch:
		return answer, ctx.Err()
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

func (a *guiApp) answerPrompt(w http.ResponseWriter, r *http.Request) {
	var x struct {
		ID, Answer           string
		Cancel, Acknowledged bool
	}
	if !readGUIBody(w, r, &x) {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	ch := a.prompt[x.ID]
	if ch == nil {
		http.Error(w, "Prompt already answered or expired", http.StatusConflict)
		return
	}
	if !x.Cancel && a.state.ActivePrompt.Destructive && !x.Acknowledged {
		http.Error(w, "Confirm that you understand the storage warning", http.StatusBadRequest)
		return
	}
	delete(a.prompt, x.ID)
	if x.Cancel {
		a.cancel()
	} else {
		select {
		case ch <- x.Answer:
		default:
		}
	}
	jsonWrite(w, map[string]bool{"ok": true})
}

func (a *guiApp) cancelJob(w http.ResponseWriter) {
	a.mu.Lock()
	defer a.mu.Unlock()
	// Outside a pending question or a read-only scan the backend may be writing.
	if a.cancel == nil || (a.state.Action != "detect" && (a.state.ActivePrompt == nil || a.prompt[a.state.ActivePrompt.ID] == nil)) {
		http.Error(w, "Wait until the current operation finishes", http.StatusConflict)
		return
	}
	a.cancel()
	jsonWrite(w, map[string]bool{"ok": true})
}

func runGUI(ctx context.Context, o *options) error {
	if o.GUIAddr == "" {
		o.GUIAddr = "127.0.0.1:0"
	}
	if !loopback(o.GUIAddr) {
		return errors.New("GUI address must be loopback")
	}
	listUSB := o.ListUSB
	o.defaults()
	o.ListUSB = listUSB // default callback captures its options; construct it per operation.
	session, err := tokenBytes()
	if err != nil {
		return err
	}
	csrf, err := tokenBytes()
	if err != nil {
		return err
	}
	bind := strings.Replace(o.GUIAddr, "localhost:", "127.0.0.1:", 1)
	ln, err := net.Listen("tcp", bind)
	if err != nil {
		return err
	}
	defer ln.Close()
	a := &guiApp{base: o, run: run, state: guiState{State: "idle"}, prompt: map[string]chan string{}, clients: map[chan []byte]struct{}{}, session: session, csrf: csrf, host: ln.Addr().String(), shutdown: make(chan struct{})}
	a.server = &http.Server{Handler: http.HandlerFunc(a.handler), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, IdleTimeout: 60 * time.Second}
	pageURL := "http://" + a.host + "/?token=" + session
	fmt.Fprintf(o.Out, "EngineX Installer GUI: %s\n", pageURL)
	if !o.NoOpen {
		if err := openGUIWindow(pageURL); err != nil {
			fmt.Fprintln(o.Out, "Open the address above in your browser.")
		}
	}
	serveDone := make(chan struct{})
	shutdownDone := make(chan struct{})
	go func() {
		defer close(shutdownDone)
		select {
		case <-serveDone:
			return
		case <-a.shutdown:
		case <-ctx.Done():
			a.mu.Lock()
			a.closing = true
			finished := a.finished
			if a.cancel != nil && (a.state.Action == "detect" || (a.state.ActivePrompt != nil && a.prompt[a.state.ActivePrompt.ID] != nil)) {
				a.cancel()
			}
			a.mu.Unlock()
			if finished != nil {
				<-finished
			}
			a.closeShutdown()
		}
		stop, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		if a.server.Shutdown(stop) != nil {
			_ = a.server.Close()
		}
	}()
	err = a.server.Serve(ln)
	close(serveDone)
	<-shutdownDone
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}
