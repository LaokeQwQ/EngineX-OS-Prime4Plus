package webui

import (
	"os"
	"path/filepath"
	"testing"
)

type mockThermalSys struct {
	root        string
	reserveZone string
	cpuZone     string
	gpuZone     string
	coolingDir  string
}

func newMockThermalSys(t *testing.T, withCoolingDevice bool) *mockThermalSys {
	t.Helper()
	root := t.TempDir()
	m := &mockThermalSys{
		root:        root,
		reserveZone: filepath.Join(root, "class", "thermal", "thermal_zone0"),
		cpuZone:     filepath.Join(root, "class", "thermal", "thermal_zone1"),
		gpuZone:     filepath.Join(root, "class", "thermal", "thermal_zone2"),
		coolingDir:  filepath.Join(root, "class", "thermal", "cooling_device0"),
	}
	write := func(path, value string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(value), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(m.reserveZone, "type"), "reserve-thermal\n")
	write(filepath.Join(m.reserveZone, "temp"), "99000\n")
	write(filepath.Join(m.reserveZone, "policy"), "step_wise\n")
	write(filepath.Join(m.reserveZone, "mode"), "enabled\n")
	write(filepath.Join(m.cpuZone, "type"), "cpu-thermal\n")
	write(filepath.Join(m.cpuZone, "temp"), "52000\n")
	write(filepath.Join(m.cpuZone, "policy"), "step_wise\n")
	write(filepath.Join(m.cpuZone, "mode"), "enabled\n")
	write(filepath.Join(m.gpuZone, "type"), "gpu-thermal\n")
	write(filepath.Join(m.gpuZone, "temp"), "48000\n")
	write(filepath.Join(m.gpuZone, "policy"), "step_wise\n")
	write(filepath.Join(m.gpuZone, "mode"), "enabled\n")
	if withCoolingDevice {
		write(filepath.Join(m.coolingDir, "type"), "pwm-fan\n")
		write(filepath.Join(m.coolingDir, "max_state"), "6\n")
		write(filepath.Join(m.coolingDir, "cur_state"), "2\n")
	}
	return m
}
