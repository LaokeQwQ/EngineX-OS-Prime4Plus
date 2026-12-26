//go:build !unix

package stems

import "os/exec"

func configureWorkerCmd(cmd *exec.Cmd) {}
