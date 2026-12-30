package webui

import (
	"context"
	"fmt"
	"github.com/Cd1s/EngineX-OS/internal/migration"
	"os"
	"path/filepath"
	"testing"
)

// TestMain keeps every test of this package off the machine it runs on: the
// host paths the server writes point into a private directory, and the device
// tree is absent (a test that wants a deck points deviceCompatiblePath at a
// file of its own). System commands are refused by guardHostCommand unless a
// stand-in under the temporary directory is used. r3: a test that wrote the
// build host's sshd drop-in cost that host its SSH access.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "webui-host-")
	if err != nil {
		panic(err)
	}
	at := func(parts ...string) string { return filepath.Join(append([]string{dir}, parts...)...) }
	uiScaleEnvPath = at("data", migration.DataName, "ui-scale.env")
	uiRevDefaultDir = at("data", migration.DataName, "ui")
	copyMidiURL = "http://127.0.0.1:1/action" // never a Mapper helper of the host
	sshPortDropInPath = at("etc", "systemd", "system", "sshd.service.d", "51-port.conf")
	sshRunDropInPath = at("run", "systemd", "system", "sshd.service.d", "51-port.conf")
	gen1SSHDropInPath = at("etc", "systemd", "system", "enginex-sshd.service.d", "51-port.conf")
	gen1SSHRunDropInPath = at("run", "systemd", "system", "enginex-sshd.service.d", "51-port.conf")
	sshPersistKeyDir = at("data", "enginex-absent")
	tlsPersistDir = at("data", "enginex-absent")
	deviceCompatiblePath = at("sys", "compatible-absent")
	fourDeckRolePath = at("run", "enginex-assignments", "role")
	samplerDataDir = at("data", "enginex", "samples")
	rbxAnalysisDir = at("run", "enginex-rbx-analysis-v3")
	audioXrunsStatePath = at("run", "enginex", "audio-xruns")
	stemsAgainPath = at("run", "enginex", "stems-again")
	stemsPairsDir = at("data", "enginex", "state", "stems-pairs")
	stemsCarryDir = at("data", "enginex", "state", "stems-carry")
	stemsCarriedDir = at("data", "enginex", "state", "stems-carried")
	procAsoundDir = at("proc", "asound-absent")
	// The update keeps updateReserve free for Engine; the tests run on whatever disk the host has.
	freeBytes = func(string) (int64, bool) { return 1 << 40, true }
	// A build host runs other sandboxes' Engines: no test follows them (#451's watcher tests use a
	// stand-in process of their own).
	logEngineStops = func(context.Context) <-chan engineStop { return nil }
	// Nor does a pass wait for the analysis of a real Engine beside it (the tests of that wait have a stand-in).
	engineAnalysers = func() []int { return nil }
	// stream-sync's journal place for the catch-up after its own restart (the watcher's tests give the
	// guard's crash record a path of their own).
	logWatchPosPath = at("run", "enginex", "stream-sync", "log-watch.pos")
	setCopyWaveTestWaits()
	role := fourDeckRolePath
	xrunState, asound := audioXrunsStatePath, procAsoundDir
	code := m.Run()
	if code == 0 && fourDeckRolePath != role {
		// A test that sets the path must put the old value back, not the deck's real path.
		fmt.Fprintln(os.Stderr, "a test left fourDeckRolePath at", fourDeckRolePath)
		code = 1
	}
	if code == 0 && (audioXrunsStatePath != xrunState || procAsoundDir != asound) {
		fmt.Fprintln(os.Stderr, "a test left audioXrunsStatePath or procAsoundDir modified")
		code = 1
	}
	os.RemoveAll(dir)
	os.Exit(code)
}
