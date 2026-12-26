package bridge

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCopyAndRecordingGuardsFollowEMain(t *testing.T) {
	mount := t.TempDir()
	pid, restore := setupFakeEngineProc(t, filepath.Join(mount, "1234_copy.wav"), "0100001")
	defer restore()
	oldCopies, oldArtProc, oldArtCopies := engineCopiesDir, artworkProcDir, artworkCopiesDir
	defer func() { engineCopiesDir, artworkProcDir, artworkCopiesDir = oldCopies, oldArtProc, oldArtCopies }()
	engineCopiesDir, artworkProcDir, artworkCopiesDir = mount+"/", engineProcDir, mount+"/"
	for _, tc := range []struct {
		comm, cmd string
		want      bool
	}{
		{"EMain", "/usr/Engine/Engine\x00-d0\x00", true},
		{"EMain", "", true},
		{"qemu-arm", "/usr/bin/qemu-arm\x00-L\x00/rootfs\x00/usr/Engine/Engine\x00", true},
		{"EMain", "/bin/other\x00/usr/Engine/Engine\x00", false},
		{"qemu-arm", "/usr/bin/qemu-arm\x00/bin/other\x00/usr/Engine/Engine\x00", false},
	} {
		if err := os.WriteFile(filepath.Join(pid, "comm"), []byte(tc.comm+"\n"), 0644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(pid, "cmdline"), []byte(tc.cmd), 0644); err != nil {
			t.Fatal(err)
		}
		if IsEngineCopying() != tc.want || isEngineCopyingForArtwork() != tc.want || IsEngineRecording(mount) != tc.want {
			t.Errorf("%q %q: copy=%v artwork=%v recording=%v, want all %v", tc.comm, tc.cmd, IsEngineCopying(), isEngineCopyingForArtwork(), IsEngineRecording(mount), tc.want)
		}
	}
}
