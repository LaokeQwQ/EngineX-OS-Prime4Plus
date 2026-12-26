package cli

// The r2 RMZ2 gate's "Pro DJ Link loopback API syncs CDJ-3000 to Deck 3 (#51)" failed once: the gate
// turns Pro DJ Link off (share=0), waits until the embedded listener is closed and clean, and 23 ms
// later posts a CDJ-3000 through the loopback API; the answer was empty while stream-sync logged
// "embedded prolink stopped and memory released". The embedded manager's stop runs after share=0 has
// returned, in the reconcile goroutine, and cleared every posted device and the state file, including
// what a POST made after the stop request had added. These tests hold that stop at a seam.

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/prolink"
	"github.com/Cd1s/EngineX-OS/pkg/webui"
)

// stopRace is a stream-sync with the embedded manager on a stand-in runner, whose stop can be held
// after its runner ended and before it clears.
type stopRace struct {
	t        *testing.T
	ui       *webui.Server
	mgr      *embeddedProlink
	stateDir string
	live     string // the runner's own state file (rb-bridge's /tmp/enginex-prolink.json)
	hold     atomic.Bool
	reached  chan struct{}
	release  chan struct{}
	starts   atomic.Int32
	observe  atomic.Bool   // the runner reports a CDJ of its own while it runs
	rbOff    atomic.Bool   // rb-bridge off in hook-disable.conf
	exit     chan struct{} // closed: the runner ends on its own (not cancelled)
}

func newStopRace(t *testing.T) *stopRace {
	t.Helper()
	oldOff := rbBridgeOff
	t.Cleanup(func() { rbBridgeOff = oldOff })
	uiDir := t.TempDir()
	r := &stopRace{t: t, stateDir: t.TempDir(), live: filepath.Join(t.TempDir(), "enginex-prolink.json"),
		reached: make(chan struct{}), release: make(chan struct{}), exit: make(chan struct{})}
	rbBridgeOff = func() bool { return r.rbOff.Load() }
	if err := os.WriteFile(filepath.Join(uiDir, "settings.conf"), []byte("prolink_share=0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r.ui = webui.New(webui.Config{AccessToken: "tok", UIDir: uiDir, StateDir: r.stateDir}, nil)
	t.Cleanup(r.ui.Close)
	r.mgr = newEmbeddedProlink(true, net.IPv4(127, 0, 0, 1), r.live, t.TempDir(), "", r.ui.SettingsConfPath(), r.ui)
	r.mgr.externalBusy = func() bool { return false }
	r.mgr.runLoop = func(ctx context.Context, opts prolinkRunOpts) error {
		r.starts.Add(1)
		_ = os.WriteFile(opts.StateFile, []byte(`{"devices":[]}`), 0o644)
		if r.observe.Load() && opts.OnDevice != nil {
			opts.OnDevice(prolink.Device{Number: 2, Name: "CDJ-2000NXS2", Address: "192.0.2.22", Title: "Seen By The Runner", LastSeen: time.Now()})
		}
		select {
		case <-ctx.Done():
		case <-r.exit:
		}
		return nil
	}
	r.mgr.beforeStopClear = func() {
		if r.hold.Load() {
			r.reached <- struct{}{}
			<-r.release
		}
	}
	t.Cleanup(r.mgr.Stop)
	return r
}

func (r *stopRace) serve(method, target, body string) *httptest.ResponseRecorder {
	r.t.Helper()
	var req *http.Request
	if body == "" {
		req = httptest.NewRequest(method, target, nil)
	} else {
		req = httptest.NewRequest(method, target, strings.NewReader(body))
	}
	req.RemoteAddr = "127.0.0.1:4000"
	rec := httptest.NewRecorder()
	r.ui.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		r.t.Fatalf("%s %s: %d %s", method, target, rec.Code, rec.Body.String())
	}
	return rec
}

func (r *stopRace) share(on bool) {
	r.t.Helper()
	v := "0"
	if on {
		v = "1"
	}
	r.serve(http.MethodPost, "/v1/enginex/prolink?share="+v, "")
}

// The gate's device.
const gateCDJ = `{"number":1,"name":"CDJ-3000","track_id":77,"bpm":128.0,"playing":true,"title":"Prolink Gate"}`

func titles(body []byte) []string {
	var resp struct {
		Devices []prolink.Device `json:"devices"`
	}
	_ = json.Unmarshal(body, &resp)
	var out []string
	for _, d := range resp.Devices {
		out = append(out, d.Title)
	}
	return out
}

func (r *stopRace) titles() []string {
	r.t.Helper()
	return titles(r.serve(http.MethodGet, "/v1/enginex/prolink", "").Body.Bytes())
}

func has(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

// running starts the embedded runner (share=1, then the reconcile share=1 fires).
func (r *stopRace) running() {
	r.t.Helper()
	r.share(true)
	r.mgr.Reconcile()
	waitFor(r.t, "the embedded runner did not start", func() bool { return r.mgr.Running() && r.starts.Load() >= 1 })
}

// heldStop turns Pro DJ Link off and starts the reconcile it fires, held after its runner ended.
func (r *stopRace) heldStop() (finished chan struct{}) {
	r.t.Helper()
	r.share(false)
	r.hold.Store(true)
	finished = make(chan struct{})
	go func() { r.mgr.Reconcile(); close(finished) }()
	select {
	case <-r.reached:
	case <-time.After(5 * time.Second):
		r.t.Fatal("the stop never reached the point after its runner ended")
	}
	return finished
}

func (r *stopRace) finish(finished chan struct{}) {
	r.t.Helper()
	r.hold.Store(false)
	close(r.release)
	select {
	case <-finished:
	case <-time.After(5 * time.Second):
		r.t.Fatal("the stop did not finish")
	}
}

func (r *stopRace) snapshotTitles() []string {
	r.t.Helper()
	b, err := os.ReadFile(filepath.Join(r.stateDir, "prolink.json"))
	if err != nil {
		return nil
	}
	return titles(b)
}

// The gate's sequence: share=0, then the device POST while the stop has not cleared yet, then the stop
// completes. The device and the snapshot holding it stay.
func TestEmbeddedProlinkStopKeepsADevicePostedAfterIt_51(t *testing.T) {
	r := newStopRace(t)
	r.running()
	finished := r.heldStop()
	if got := titles(r.serve(http.MethodPost, "/v1/enginex/prolink", gateCDJ).Body.Bytes()); !has(got, "Prolink Gate") {
		t.Fatalf("the POST's own answer lacks the device: %v", got)
	}
	r.finish(finished)
	if got := r.titles(); !has(got, "Prolink Gate") {
		t.Fatalf("the stop requested before the POST wiped the posted device: %v", got)
	}
	if got := r.snapshotTitles(); !has(got, "Prolink Gate") {
		t.Fatalf("the state file does not hold the device posted after the stop request: %v", got)
	}
	if r.mgr.Running() {
		t.Fatal("the embedded runner is still running after share=0")
	}
}

// A stop followed at once by a restart (share off, then on) while the stop has not cleared yet: the
// engine ends running, the device posted meanwhile and its state file stay.
func TestEmbeddedProlinkStopThenQuickRestart_51(t *testing.T) {
	r := newStopRace(t)
	r.running()
	finished := r.heldStop()
	r.share(true)
	r.serve(http.MethodPost, "/v1/enginex/prolink", gateCDJ)
	r.finish(finished)
	r.mgr.Reconcile() // the reconcile share=1 fired
	waitFor(t, "the embedded runner did not start again after share=1", func() bool { return r.mgr.Running() && r.starts.Load() == 2 })
	if got := r.titles(); !has(got, "Prolink Gate") {
		t.Fatalf("a stop and a quick restart wiped the device posted in between: %v", got)
	}
	if got := r.snapshotTitles(); !has(got, "Prolink Gate") {
		t.Fatalf("a stop and a quick restart left no state file with the device: %v", got)
	}
}

// After the stop, any later reconcile while Pro DJ Link stays off (the settings file's own watch fires
// one for share=0 too, and every hook, mod or performance change fires one) keeps a device posted since.
func TestEmbeddedProlinkLaterReconcileKeepsAPostedDevice_51(t *testing.T) {
	r := newStopRace(t)
	r.running()
	r.share(false)
	r.mgr.Reconcile()
	r.serve(http.MethodPost, "/v1/enginex/prolink", gateCDJ)
	r.mgr.Reconcile()
	if got := r.titles(); !has(got, "Prolink Gate") {
		t.Fatalf("a reconcile after the stop wiped the device posted since: %v", got)
	}
	if got := r.snapshotTitles(); !has(got, "Prolink Gate") {
		t.Fatalf("a reconcile after the stop removed the state file: %v", got)
	}
}

// What the stop releases stays as it was: the runner's own devices, its state file and the devices
// posted before the stop request are gone after it.
func TestEmbeddedProlinkStopStillReleasesWhatCameBefore_51(t *testing.T) {
	r := newStopRace(t)
	r.observe.Store(true)
	r.running()
	r.serve(http.MethodPost, "/v1/enginex/prolink", `{"number":3,"name":"CDJ-3000","title":"Posted Before The Stop"}`)
	waitFor(t, "the runner's device never showed", func() bool { return has(r.titles(), "Seen By The Runner") })
	finished := r.heldStop()
	r.finish(finished)
	got := r.titles()
	if has(got, "Seen By The Runner") || has(got, "Posted Before The Stop") {
		t.Fatalf("the stop kept devices from before its request: %v", got)
	}
	if _, err := os.Stat(r.live); !os.IsNotExist(err) {
		t.Fatalf("the runner's state file stayed after the stop: %v", err)
	}
	if _, err := os.Stat(filepath.Join(r.stateDir, "prolink.json")); !os.IsNotExist(err) {
		t.Fatalf("the snapshot written before the stop request stayed: %v", err)
	}
}

// Review of 3f61ba3e5: a runner that ended on its own (not stopped), then rb-bridge switched off in
// hook-disable.conf (no console request): that reconcile is a real stop and its own request, so the
// device posted while the runner ran and its snapshot go, as they would had the runner still run.
func TestEmbeddedProlinkStopAfterTheRunnerEndedOnItsOwn_51(t *testing.T) {
	r := newStopRace(t)
	r.running()
	r.serve(http.MethodPost, "/v1/enginex/prolink", gateCDJ)
	close(r.exit)
	waitFor(t, "the runner did not end on its own", func() bool { return !r.mgr.Running() })
	r.rbOff.Store(true)
	r.mgr.Reconcile()
	if got := r.titles(); has(got, "Prolink Gate") {
		t.Fatalf("rb-bridge switched off after the runner ended kept the device posted while it ran: %v", got)
	}
	if _, err := os.Stat(filepath.Join(r.stateDir, "prolink.json")); !os.IsNotExist(err) {
		t.Fatalf("rb-bridge switched off after the runner ended kept the snapshot written while it ran: %v", err)
	}
}

// A boot with Pro DJ Link off never starts a runner: its reconciles (one at start, more for every hook,
// mod or performance change) are not stop requests, so a device posted through the loopback API stays.
func TestEmbeddedProlinkDisabledBootReconcilesKeepAPostedDevice_51(t *testing.T) {
	r := newStopRace(t)
	r.mgr.Reconcile()
	r.serve(http.MethodPost, "/v1/enginex/prolink", gateCDJ)
	r.mgr.Reconcile()
	r.mgr.Reconcile()
	if r.starts.Load() != 0 {
		t.Fatal("a runner started with Pro DJ Link off")
	}
	if got := r.titles(); !has(got, "Prolink Gate") {
		t.Fatalf("a reconcile at a disabled boot wiped a posted device: %v", got)
	}
	if got := r.snapshotTitles(); !has(got, "Prolink Gate") {
		t.Fatalf("a reconcile at a disabled boot removed the snapshot: %v", got)
	}
}
