//go:build !officialhelper

package dmxstudio

import (
	"context"
	"testing"
)

func TestStageBrightnessIsReadOnly(t *testing.T) {
	state := t.TempDir()
	m, err := newMaestro(state)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.action("maestroDim", map[string]any{"zone": 2, "percent": 70}, state); err == nil {
		t.Fatal("persistent Stage edit accepted")
	}
	client := newMCPClient("127.0.0.1", 1)
	if err := client.call(context.Background(), "update_fixture_attribute", nil, nil); err == nil || err.Error() != `unsupported Maestro feedback tool "update_fixture_attribute"` {
		t.Fatalf("MCP write was not rejected before transport: %v", err)
	}
}
