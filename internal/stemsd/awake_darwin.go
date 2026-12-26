package stemsd

import (
	"os"
	"os/exec"
	"strconv"
)

// holdAwake starts macOS' own caffeinate: -i keeps the system from idle sleep, also on battery; -w ends it with this program, however that ends.
func holdAwake() (func(), error) {
	cmd := exec.Command("/usr/bin/caffeinate", "-i", "-w", strconv.Itoa(os.Getpid()))
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}, nil
}
