package cli

import (
	"bytes"
	"github.com/Cd1s/EngineX-OS/internal/testfixture"
	"github.com/Cd1s/EngineX-OS/pkg/bridge/bridgetest"
	"os"
	"path/filepath"
	"testing"
)

// TestMain already substitutes the normal systemd import. Never start its verify variant on the host either.
func init() { startVerify = func(string) error { return nil } }
func TestRBBridgeANLZVerificationKeepsSettledReinsertSilent(t *testing.T) {
	root := t.TempDir()
	testfixture.Export(t, root)
	bridgetest.Import(t, root)
	status := filepath.Join(t.TempDir(), "preparing")
	t.Setenv("ENGINEX_USB_PREPARING_PATH", status)
	old := startVerify
	defer func() { startVerify = old }()
	calls := 0
	startVerify = func(string) error { calls++; return nil }
	if e := RBBridge([]string{"--mount-path", root}, new(bytes.Buffer)); e != nil {
		t.Fatal(e)
	}
	if calls != 1 {
		t.Fatalf("silent worker starts=%d", calls)
	}
	if _, e := os.Stat(status); !os.IsNotExist(e) {
		t.Fatalf("foreground reporter not cleared: %v", e)
	}
}

func TestRBBridgeSilentWorkerDoesNotTouchAnotherJobsReporter(t *testing.T) {
	mount := t.TempDir()
	testfixture.Export(t, mount)
	bridgetest.Import(t, mount)
	status := filepath.Join(t.TempDir(), "preparing")
	t.Setenv("ENGINEX_USB_PREPARING_PATH", status)
	const other = "{\"state\":\"importing\",\"owner\":\"a different stick\"}"
	if err := os.WriteFile(status, []byte(other), 0600); err != nil {
		t.Fatal(err)
	}
	old, oldPoke := mounted, pokeStreamSyncUI
	mounted = func(string) bool { return true }
	pokeStreamSyncUI = func() { t.Error("quiet worker poked foreground UI") }
	defer func() { mounted = old; pokeStreamSyncUI = oldPoke }()
	if e := RBBridge([]string{"--import-path", mount, "--verify-anlz"}, new(bytes.Buffer)); e != nil {
		t.Fatal(e)
	}
	b, e := os.ReadFile(status)
	if e != nil || string(b) != other {
		t.Fatalf("quiet worker modified status: %s %v", b, e)
	}
}
