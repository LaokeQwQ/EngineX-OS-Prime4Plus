package cli

import (
	"os"
	"path/filepath"
	"runtime/debug"
	"testing"
)

func TestAdaptiveMemLimitBytes(t *testing.T) {
	old := memInfoPath
	t.Cleanup(func() { memInfoPath = old })

	for _, tc := range []struct {
		name    string
		content string
		want    int64
	}{
		{"missing", "", defaultMemLimitBytes},
		{"malformed", "MemTotal: invalid kB\n", defaultMemLimitBytes},
		{"invalid unit", "MemTotal: 2054320 MB\n", defaultMemLimitBytes},
		{"byte shift overflow", "MemTotal: 18014398511579136 kB\n", defaultMemLimitBytes},
		{"1GB deck", "MemTotal:       1014200 kB\nMemFree: 500000 kB\n", defaultMemLimitBytes},
		{"exact 1GiB", "MemTotal:       1048576 kB\n", defaultMemLimitBytes},
		{"1.25GiB", "MemTotal:       1310720 kB\n", midMemLimitBytes},
		{"1.5GiB threshold", "MemTotal:       1572864 kB\n", highMemLimitBytes},
		{"2GB PRIME 4+", "MemTotal:       2054320 kB\n", highMemLimitBytes},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.content == "" {
				memInfoPath = filepath.Join(t.TempDir(), "missing")
			} else {
				p := filepath.Join(t.TempDir(), "meminfo")
				if err := os.WriteFile(p, []byte(tc.content), 0o600); err != nil {
					t.Fatal(err)
				}
				memInfoPath = p
			}
			if got := adaptiveMemLimitBytes(); got != tc.want {
				t.Fatalf("adaptiveMemLimitBytes() = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestApplyDefaultMemLimitRespectsEnvOverride(t *testing.T) {
	t.Setenv("GOMEMLIMIT", "")
	restore := applyDefaultMemLimit(highMemLimitBytes)
	got := debug.SetMemoryLimit(-1)
	restore()
	if got != highMemLimitBytes {
		t.Fatalf("applied memory limit = %d, want %d", got, highMemLimitBytes)
	}

	t.Setenv("GOMEMLIMIT", "128MiB")
	before := debug.SetMemoryLimit(-1)
	restoreEnv := applyDefaultMemLimit(highMemLimitBytes)
	after := debug.SetMemoryLimit(-1)
	restoreEnv()
	if after != before {
		t.Fatalf("GOMEMLIMIT env override ignored: before=%d after=%d", before, after)
	}
}
