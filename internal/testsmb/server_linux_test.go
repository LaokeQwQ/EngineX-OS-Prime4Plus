package testsmb

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/smbclient"
)

func TestSMBFixtureCleanup(t *testing.T) {
	var conf string
	if !t.Run("share", func(t *testing.T) {
		s := Start(t)
		conf = filepath.Join(filepath.Dir(s.Root), "smb.conf")
		c, err := smbclient.Dial(t.Context(), s.URL, s.User, s.Password, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		// Like the mount check, request srvsvc over IPC$ to start RPC helpers.
		if _, err := c.Session.ListSharenames(); err != nil {
			t.Fatal(err)
		}
	}) || conf == "" {
		return
	}

	// The subtest has run all cleanups, including the fixture's Stop.
	deadline := time.Now().Add(time.Second)
	for {
		var left []string
		paths, err := filepath.Glob("/proc/[0-9]*/cmdline")
		if err != nil || len(paths) == 0 {
			t.Fatalf("cannot scan /proc: %v", err)
		}
		for _, path := range paths {
			cmd, err := os.ReadFile(path)
			if os.IsNotExist(err) || os.IsPermission(err) {
				continue
			}
			if err != nil {
				t.Fatal(err)
			}
			if bytes.Contains(cmd, []byte(conf)) {
				left = append(left, path+":"+string(bytes.SplitN(cmd, []byte{0}, 2)[0]))
			}
		}
		if len(left) == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("processes still using %s: %v", conf, left)
		}
		time.Sleep(25 * time.Millisecond)
	}
}
