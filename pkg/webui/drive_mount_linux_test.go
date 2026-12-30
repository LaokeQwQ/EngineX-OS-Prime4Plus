package webui

import (
	"bytes"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
	"github.com/Cd1s/EngineX-OS/pkg/rbstate"
	"golang.org/x/sys/unix"
)

func TestDriveMountInsertion(t *testing.T) {
	if os.Getenv("TEST_DRIVE_MOUNTS") == "" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestDriveMountInsertion$", "-test.v")
		cmd.SysProcAttr = &syscall.SysProcAttr{Cloneflags: syscall.CLONE_NEWNS}
		cmd.Env = append(os.Environ(), "TEST_DRIVE_MOUNTS=1")
		out, err := cmd.CombinedOutput()
		if errors.Is(err, syscall.EPERM) {
			t.Skip("needs permission to mount in a private namespace")
		}
		if err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		t.Logf("%s", out)
		return
	}
	if err := unix.Mount("", "/", "", unix.MS_REC|unix.MS_PRIVATE, ""); err != nil {
		t.Fatal(err)
	}
	media := t.TempDir()
	s := New(Config{MediaRoot: media, DataRoot: t.TempDir(), StateDir: t.TempDir()}, nil)
	defer s.Close()
	if got := listedMount(t, s, internalDriveName); got != "internal" {
		t.Fatalf("internal storage: %q", got)
	}
	mount := func(name string) string {
		p := filepath.Join(media, name)
		if err := os.MkdirAll(p, 0755); err != nil {
			t.Fatal(err)
		}
		if err := unix.Mount("tmpfs", p, "tmpfs", 0, "size=1m"); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := unix.Unmount(p, 0); err != nil && !errors.Is(err, unix.EINVAL) {
				t.Error(err)
			}
		})
		return listedMount(t, s, name)
	}
	a, b := mount("CARD"), mount("USB")
	if a == b || a != listedMount(t, s, "CARD") {
		t.Fatal(a, b)
	}
	// Accept the request, then exchange the drive before the writer takes its lock.
	root := filepath.Join(media, "CARD")
	ctx, err := s.guardMount(t.Context(), root, &a)
	if err != nil {
		t.Fatal(err)
	}
	if err := unix.Unmount(root, 0); err != nil {
		t.Fatal(err)
	}
	again := mount("CARD")
	t.Logf("CARD %s USB %s CARD again %s", a, b, again)
	if a == again || b == again {
		t.Fatal("reused mount")
	}
	if _, release, err := enginedb.HoldForEdit(ctx, root); !errors.Is(err, errDriveChanged) {
		if release != nil {
			release()
		}
		t.Fatalf("old request under the new mount's lock: %v", err)
	}

	// Check the ordering itself, and that the rejection released the lock.
	ctx = rbstate.WithMountCheck(t.Context(), func() error {
		if release, err := rbstate.LockVolume(root, 0); !errors.Is(err, rbstate.ErrLocked) {
			if release != nil {
				release()
			}
			t.Fatalf("checked without the volume lock: %v", err)
		}
		return errDriveChanged
	})
	if _, _, err := enginedb.HoldForEdit(ctx, root); !errors.Is(err, errDriveChanged) {
		t.Fatalf("expected refusal under lock: %v", err)
	}
}

type dropBeforeRead struct {
	io.Reader
	inspect func()
}

func (r *dropBeforeRead) Read(p []byte) (int, error) {
	if f := r.inspect; f != nil {
		r.inspect = nil
		f()
	}
	return r.Reader.Read(p)
}

func TestWiFiDropDoesNotPinBeforeFirstFilePart(t *testing.T) {
	media := t.TempDir()
	usb := filepath.Join(media, "CARD")
	if err := os.Mkdir(usb, 0o755); err != nil {
		t.Fatal(err)
	}
	s := New(Config{MediaRoot: media, StateDir: t.TempDir()}, nil)
	t.Cleanup(s.Close)
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	part, err := mw.CreateFormFile("file", "take.mp3")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(part, "synthetic audio"); err != nil {
		t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	var held int
	var observed bool
	probe := &dropBeforeRead{Reader: &body, inspect: func() {
		observed = true
		fds, err := os.ReadDir("/proc/self/fd")
		if err != nil {
			t.Fatal(err)
		}
		for _, fd := range fds {
			path, _ := os.Readlink(filepath.Join("/proc/self/fd", fd.Name()))
			if path == usb {
				held++
			}
		}
	}}
	r := httptest.NewRequest(http.MethodPost, "/api/drop?drive=CARD&mount="+url.QueryEscape(listedMount(t, s, "CARD")), probe)
	r.Header.Set("Content-Type", mw.FormDataContentType())
	w := httptest.NewRecorder()
	s.drop(w, r)
	if !observed || w.Code != http.StatusOK {
		t.Fatalf("did not finish the test upload: HTTP %d %s", w.Code, w.Body.String())
	}
	if held != 0 {
		t.Errorf("open drive descriptors before first file part: %d, want 0", held)
	}
	if got, err := os.ReadFile(filepath.Join(usb, dropDir, dropDir, "take.mp3")); err != nil || string(got) != "synthetic audio" {
		t.Fatalf("upload after first part: %q %v", got, err)
	}
}
