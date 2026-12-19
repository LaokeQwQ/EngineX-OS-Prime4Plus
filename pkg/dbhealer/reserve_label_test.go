package dbhealer

import (
	"context"
	"github.com/Cd1s/EngineX-OS/internal/testlibrary"
	"os"
	"path/filepath"
	"testing"
)

func TestR2_ReserveChecksWorkUnderBracketMountLabelPrimeParity(t *testing.T) {
	ctx := context.Background()
	for _, label := range []string{"[2026] DJ SET", "[unclosed-bracket"} {
		t.Run(label, func(t *testing.T) {
			parent := t.TempDir()
			mount := filepath.Join(parent, label)
			dbDir := filepath.Join(mount, "Engine Library", "Database2")
			if err := os.MkdirAll(dbDir, 0o755); err != nil {
				t.Fatal(err)
			}
			// Create a valid Engine m.db inside the bracket-labeled mount.
			srcPath, _, srcDB := testlibrary.Create(t)
			srcDB.Close()
			raw, err := os.ReadFile(srcPath)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dbDir, "m.db"), raw, 0o644); err != nil {
				t.Fatal(err)
			}
			if nonZero, err := anySiblingReserveNonZero(ctx, dbDir, nil); err != nil || nonZero {
				t.Fatalf("anySiblingReserveNonZero(%q) = (%v, %v), want (false, nil)", label, nonZero, err)
			}
			if _, _, err := normalizeDatabase2(ctx, ctx, dbDir, nil, true); err != nil {
				t.Fatalf("normalizeDatabase2(%q) failed: %v", label, err)
			}
			rep, err := HealMountDataOnly(mount, 0)
			if err != nil || !rep.Healthy {
				t.Fatalf("HealMountDataOnly(%q) = (%+v, %v)", label, rep, err)
			}
		})
	}
}
