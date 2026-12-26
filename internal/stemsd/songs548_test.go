package stemsd

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// #548: whole songs are offered only when drive_stems.py beside the worker says that this computer can make them. One that came with an older helper does
// not know the question.
func TestSongMakerIsAskedFirst(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is not installed")
	}
	dir := t.TempDir()
	worker, program := filepath.Join(dir, "worker.py"), filepath.Join(dir, "drive_stems.py")
	ask := func(text string) (string, string) {
		if text != "" {
			if err := os.WriteFile(program, []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		cmd, why := songMaker(ctx, python, worker)
		return strings.Join(cmd, " "), why
	}
	if cmd, why := ask(""); cmd != "" || why == "" {
		t.Errorf("not there: %q %q", cmd, why)
	}
	if cmd, why := ask("import argparse\nargparse.ArgumentParser().parse_args()\n"); cmd != "" || !strings.Contains(why, "unrecognized arguments") {
		t.Errorf("an older one: %q %q", cmd, why)
	}
	if cmd, why := ask("import sys\nprint('The model is not installed on this computer.', file=sys.stderr)\nsys.exit(1)\n"); cmd != "" || why != "The model is not installed on this computer." {
		t.Errorf("without the model: %q %q", cmd, why)
	}
	if cmd, _ := ask("import sys\nassert sys.argv[1:] == ['--songs-check']\n"); cmd != python+" -u "+program+" --songs" {
		t.Errorf("ready: %q", cmd)
	}
}
