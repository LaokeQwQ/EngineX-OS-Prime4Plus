package stemsd

import (
	"errors"
	"os/exec"
	"time"
)

// holdAwake lets systemd-inhibit hold the sleep off for as long as a program reads from us: it ends with this one, however that ends.
// Not every session may forbid sleep; then idle is asked for, which is what sends an untouched desktop to sleep. A computer without
// systemd (WSL, a container) does not go to sleep on its own.
func holdAwake() (func(), error) {
	path, err := exec.LookPath("systemd-inhibit")
	if err != nil {
		return func() {}, nil
	}
	for _, what := range []string{"idle:sleep", "idle"} {
		cmd := exec.Command(path, "--what="+what, "--who=EngineX Stems", "--why=Stems are made for a deck", "--mode=block", "cat")
		in, e := cmd.StdinPipe()
		if e != nil {
			return nil, e
		}
		if e := cmd.Start(); e != nil {
			return nil, e
		}
		ended := make(chan struct{})
		go func() { err = cmd.Wait(); close(ended) }()
		select {
		case <-ended: // refused
		case <-time.After(inhibitAnswer):
			return func() { _ = in.Close(); <-ended }, nil
		}
	}
	if err == nil {
		err = errors.New("systemd-inhibit ended at once")
	}
	return nil, err
}

// inhibitAnswer is how long systemd-inhibit may take to say no.
var inhibitAnswer = 500 * time.Millisecond
