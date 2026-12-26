package cli

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestRemountRecognizesOctalEscapesInVolumeName(t *testing.T) {
	old := mountinfoPath
	defer func() { mountinfoPath = old }()
	mountinfoPath = filepath.Join(t.TempDir(), "mountinfo")
	info := `61 17 8:3 / /media/DJ\040Set\134Side\011A rw,noatime - hfsplus /dev/sda3 rw
62 17 8:4 / /media/DJ\040Set\134Side\011B rw,noatime - hfsplus /dev/sda4 ro
`
	if err := os.WriteFile(mountinfoPath, []byte(info), 0600); err != nil {
		t.Fatal(err)
	}
	mount := "/media/DJ Set\\Side\tA"
	if id := mountID(mount); id != "61" {
		t.Errorf("mount ID=%q, want 61", id)
	}
	if dev, num, err := mountDevice(mount); err != nil || dev != "/dev/sda3" || num != unix.Mkdev(8, 3) {
		t.Errorf("device=%q number=%d err=%v", dev, num, err)
	}
	if !rwHFS(mount) {
		t.Error("writable HFS+ mount not identified")
	}
	if rwHFS("/media/DJ Set\\Side\tB") {
		t.Error("read-only HFS+ reported writable")
	}
}
