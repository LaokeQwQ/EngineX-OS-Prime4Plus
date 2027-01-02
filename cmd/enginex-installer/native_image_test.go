package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"errors"
	"fmt"
	"github.com/Cd1s/EngineX-OS/internal/migration"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/Cd1s/EngineX-OS/internal/installer/ext4"
)

func rewriteBundleFile(t *testing.T, src, member, replacement string) string {
	t.Helper()
	f, err := os.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	defer gz.Close()
	var out bytes.Buffer
	zw := gzip.NewWriter(&out)
	tw := tar.NewWriter(zw)
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasSuffix(h.Name, "/"+member) {
			if replacement == "" {
				continue
			}
			h.Name = strings.TrimSuffix(h.Name, member) + replacement
		}
		if strings.HasSuffix(h.Name, "/SHA256SUMS") {
			var keep []string
			for _, line := range strings.Split(string(data), "\n") {
				if strings.HasSuffix(line, "  "+member) {
					if replacement != "" {
						keep = append(keep, strings.TrimSuffix(line, member)+replacement)
					}
				} else {
					keep = append(keep, line)
				}
			}
			data = []byte(strings.Join(keep, "\n"))
			h.Size = int64(len(data))
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(t.TempDir(), filepath.Base(src))
	if err := os.WriteFile(dest, out.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return dest
}

// Exercise the verified archive and native ext4 writer without root, USB,
// debugfs or a firmware lab. Synthetic bytes cross a 4 KiB boundary and
// deliberately carry execute bits in the tar, never in the installed file.
func TestNativeImagePrimeBootError(t *testing.T) {
	const name = "boot-error.mp4"
	const target = "enginex/bundle/" + name
	if nativeBundleMode("SCLIVE4", name) != 0 || nativeBundleMode("PRIME4PLUS", "other/"+name) != 0 {
		t.Fatal("the cards belong only to the root of the JC11S bundle")
	}
	ctx := ctxT(t)
	dir := t.TempDir()
	card := bytes.Repeat([]byte{0x5a}, 4097)
	var payload bytes.Buffer
	gz := gzip.NewWriter(&payload)
	tw := tar.NewWriter(gz)
	var sums strings.Builder
	add := func(path string, data []byte) {
		t.Helper()
		h := tar.Header{Name: "PRIME4PLUS-5.4.0.6-EngineX-OS-Data-Bundle/" + path, Typeflag: tar.TypeReg, Size: int64(len(data)), Mode: 0o755}
		if err := tw.WriteHeader(&h); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(data); err != nil {
			t.Fatal(err)
		}
		if path != "SHA256SUMS" {
			fmt.Fprintf(&sums, "%x  %s\n", sha256.Sum256(data), path)
		}
	}
	add("model", []byte("PRIME4PLUS\n"))
	add("version.txt", []byte("5.4.0.6\n"))
	for _, path := range []string{"bin/enginex-suite", "lib/libengine-ui-hook.so", "boot-activate.sh", "99-enginex.conf"} {
		add(path, []byte("fixture"))
	}
	add(name, card)
	add("SHA256SUMS", []byte(sums.String()))
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	packaged := func(filename string, data []byte) string {
		t.Helper()
		path := filepath.Join(dir, filename)
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	read := func(path string) (*bundleInfo, int64) {
		t.Helper()
		b, err := readBundle(ctx, path)
		if err != nil {
			t.Fatal(err)
		}
		n, err := nativePayloadBytes(ctx, b)
		if err != nil {
			t.Fatal(err)
		}
		return b, n
	}
	bundle := packaged("data.tar.gz", payload.Bytes())
	old, before := read(rewriteBundleFile(t, bundle, name, ""))
	modern, after := read(bundle)
	if after-before != 8192 {
		t.Fatalf("boot card allocation: +%d bytes, want 8192", after-before)
	}
	o := &options{WorkDir: dir, Key: filepath.Join(dir, "no-test-key")}
	img, _, err := buildImage(ctx, o, old, azDataSize, "old.img", "az01-data")
	if err != nil {
		t.Fatalf("old bundle without cards: %v", err)
	}
	want := ext4.ChangeSet{Files: []ext4.Entry{imageBytes(target, card, 0o644)}}
	header := make([]byte, gen2ImgHeader)
	copy(header, fmt.Sprintf("ENGINEX_DATA_BUNDLE_IMG_V1\n%x\nPRIME4PLUS\n5.4.0.6\n", sha256.Sum256(payload.Bytes())))
	wrapped, _ := read(packaged("Update.img", append(header, payload.Bytes()...)))
	for _, tc := range []struct {
		b      *bundleInfo
		backup string
	}{{modern, ""}, {wrapped, img}} {
		o.Backup = tc.backup
		out, _, err := buildImage(ctx, o, tc.b, azDataSize, "data.img", "az01-data")
		if err != nil {
			t.Fatal(err)
		}
		if err := ext4.VerifyFile(ctx, out, want); err != nil {
			t.Fatalf("installed boot cards for %s: %v", tc.b.Path, err)
		}
	}
}

func TestNativeImageRequiresCompleteBundle(t *testing.T) {
	bundle := buildBundle(t, "SCLIVE4", "5.3.0.5")
	for _, member := range []string{"bin/enginex-suite", "lib/libengine-ui-hook.so", "boot-activate.sh", "99-enginex.conf"} {
		t.Run(member, func(t *testing.T) {
			fb := newFastboot(t, "jp21", true)
			o := testOpts(t)
			o.USB, o.Bundle = fb.Bin, rewriteBundleFile(t, bundle.Path, member, "")
			err := run(ctxT(t), o)
			if err == nil || !strings.Contains(err.Error(), member) || !strings.HasSuffix(err.Error(), "nothing flashed") {
				t.Fatalf("missing %s: %v", member, err)
			}
			if flashed := fb.Flashed(); len(flashed) != 0 {
				t.Fatalf("flashed incomplete bundle: %v", flashed)
			}
		})
	}
}

func TestNativeImagePreservesLegacyDirectoryForMigration(t *testing.T) {
	bundle := buildBundle(t, "PRIME4PLUS", "5.3.0.5")
	ctx := ctxT(t)
	backup := filepath.Join(t.TempDir(), "backup.img")
	fs, err := ext4.Create(ctx, backup, ext4.CreateOptions{Size: 64 << 20, Label: "az01-data"})
	if err != nil {
		t.Fatal(err)
	}
	defer fs.Close()
	if err := fs.Apply(ctx, ext4.ChangeSet{
		Directories: []string{"enginex", migration.DataName},
		Files: []ext4.Entry{
			imageBytes(migration.DataName+"/bundle/boot-activate.sh", []byte("stale"), 0o755),
			imageBytes(migration.DataName+"/bundle/lib/libengine-ui-hook.so", []byte("stale"), 0o755),
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := fs.Close(); err != nil {
		t.Fatal(err)
	}
	fb := newFastboot(t, "JC11S", true)
	o := testOpts(t)
	o.USB, o.Bundle, o.Backup = fb.Bin, bundle.Path, backup
	if err = run(ctx, o); err != nil {
		t.Fatal(err)
	}
	prepared, err := ext4.Open(filepath.Join(fb.Dir, "flashed-data.img"))
	if err != nil {
		t.Fatal(err)
	}
	defer prepared.Close()
	if b, err := prepared.ReadFile(migration.DataName+"/bundle/boot-activate.sh", 1<<20); err != nil || string(b) != "stale" {
		t.Fatal("legacy user data changed")
	}
	if b, err := prepared.ReadFile("enginex/bundle/boot-activate.sh", 1<<20); err != nil || len(b) == 0 {
		t.Fatal("new activation missing")
	}

}

func TestNativeImageRefusesOversizedBackup(t *testing.T) {
	bundle := buildBundle(t, "SCLIVE4", "5.3.0.5")
	backup := filepath.Join(t.TempDir(), "backup.img")
	fs, err := ext4.Create(ctxT(t), backup, ext4.CreateOptions{Size: 128 << 20, Label: "az01-data"})
	if err != nil {
		t.Fatal(err)
	}
	if err := fs.Close(); err != nil {
		t.Fatal(err)
	}
	fb := newFastboot(t, "jp21", true)
	o := testOpts(t)
	o.USB, o.Bundle, o.Backup = fb.Bin, bundle.Path, backup
	err = run(ctxT(t), o)
	if err == nil || !strings.Contains(err.Error(), "backup exceeds the verified data partition") {
		t.Fatalf("oversized backup: %v", err)
	}
	if flashed := fb.Flashed(); len(flashed) != 0 {
		t.Fatalf("flashed oversized backup: %v", flashed)
	}
}

func TestNativeImageWithoutHostTools(t *testing.T) {
	bundle := buildBundle(t, "PRIME4PLUS", "5.3.0.5")
	b, err := readBundle(ctxT(t), bundle.Path)
	if err != nil {
		t.Fatal(err)
	}
	o := testOpts(t)
	o.defaults()
	o.Key = filepath.Join(t.TempDir(), "no-host-key")
	t.Setenv("PATH", t.TempDir())
	img, fresh, err := buildImage(ctxT(t), o, b, 64<<20, "data.img", "az01-data")
	if err != nil || !fresh {
		t.Fatalf("native fresh image: fresh=%t err=%v", fresh, err)
	}
	fs, err := ext4.Open(img)
	if err != nil {
		t.Fatal(err)
	}
	got, err := fs.ReadFile("enginex/gen2-unlocked", 2)
	fs.Close()
	if err != nil || string(got) != "1\n" {
		t.Fatalf("unlock marker: %q, %v", got, err)
	}
	before := sha(t, img)
	o.Backup = img // Even the usual output basename must remain untouched.
	if _, fresh, err := buildImage(ctxT(t), o, b, 64<<20, "data.img", "az01-data"); err != nil || fresh {
		t.Fatalf("native backup image: fresh=%t err=%v", fresh, err)
	}
	if sha(t, img) != before {
		t.Fatal("original backup changed")
	}
}

// Native image installation must accept a renamed bundle and an explicitly selected older bundle.
func TestRename234NativeImageAcceptsBothSuiteNames(t *testing.T) {
	bundle := buildBundle(t, "SCLIVE4", "5.3.0.5")
	for _, suite := range []string{"bin/enginex-suite", "bin/enginex-suite"} {
		t.Run(suite, func(t *testing.T) {
			path := bundle.Path
			if suite != "bin/enginex-suite" {
				path = rewriteBundleFile(t, path, "bin/enginex-suite", suite)
			}
			b, err := readBundle(ctxT(t), path)
			if err != nil {
				t.Fatal(err)
			}
			fs, err := ext4.Create(ctxT(t), filepath.Join(t.TempDir(), "data.img"), ext4.CreateOptions{Size: 64 << 20})
			if err != nil {
				t.Fatal(err)
			}
			defer fs.Close()
			changes, err := imageChanges(ctxT(t), testOpts(t), b, fs)
			if err != nil {
				t.Fatal(err)
			}
			if err := fs.Apply(ctxT(t), changes); err != nil {
				t.Fatal(err)
			}
			if typ, err := fs.Lstat("enginex/bundle/" + suite); err != nil || typ != ext4.Regular {
				t.Fatalf("suite was not installed: %v %v", typ, err)
			}
		})
	}
}

func TestNativeImageBackupClearsSafeModeOnRevisionOrVersionUpgrade(t *testing.T) {
	ctx := ctxT(t)
	r2 := buildBundle(t, "PRIME4PLUS", "5.4.0.1", "v5.4.0.1-r2")
	r3 := buildBundle(t, "PRIME4PLUS", "5.4.0.1", "v5.4.0.1-r3")
	bR2, err := readBundle(ctx, r2.Path)
	if err != nil {
		t.Fatal(err)
	}
	bR3, err := readBundle(ctx, r3.Path)
	if err != nil {
		t.Fatal(err)
	}

	// Build initial backup at v5.4.0.1-r2 and seed persistent safe-mode + crash markers.
	o := testOpts(t)
	o.defaults()
	o.Key = filepath.Join(t.TempDir(), "no-key")
	baseImg, _, err := buildImage(ctx, o, bR2, azDataSize, "base.img", "az01-data")
	if err != nil {
		t.Fatal(err)
	}
	seedPath := filepath.Join(t.TempDir(), "seeded-r2.img")
	src, closer, err := ext4.OpenFileSource(baseImg)
	if err != nil {
		t.Fatal(err)
	}
	rw, err := ext4.OpenCopy(ctx, src, seedPath)
	closer.Close()
	if err != nil {
		t.Fatal(err)
	}
	if err := rw.Apply(ctx, ext4.ChangeSet{
		Files: []ext4.Entry{
			imageBytes("enginex/ui/safe-mode", []byte("ui-ready-timeout\n"), 0o600),
			imageBytes("enginex/ui/boot-failures", []byte("3\n"), 0o600),
			imageBytes("enginex/ui/mods-quarantined", []byte(""), 0o600),
		},
	}); err != nil {
		rw.Close()
		t.Fatal(err)
	}
	if err := rw.Close(); err != nil {
		t.Fatal(err)
	}

	// A same-release repair must not restart a crash loop. Either the
	// revision or the pack version changing gives the new UI another try.
	next := buildBundle(t, "PRIME4PLUS", "5.4.0.2")
	bNext, err := readBundle(ctx, next.Path)
	if err != nil {
		t.Fatal(err)
	}
	o.Backup = seedPath
	for _, tc := range []struct {
		name string
		in   *bundleInfo
		want ext4.Kind
	}{
		{"same", bR2, ext4.Regular},
		{"revision", bR3, ext4.Missing},
		{"version", bNext, ext4.Missing},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, _, err := buildImage(ctx, o, tc.in, azDataSize, tc.name+".img", "az01-data")
			if err != nil {
				t.Fatal(err)
			}
			ro, err := ext4.Open(out)
			if err != nil {
				t.Fatal(err)
			}
			defer ro.Close()
			for _, marker := range []string{"safe-mode", "boot-failures", "mods-quarantined"} {
				if kind, err := ro.Lstat("enginex/ui/" + marker); err != nil || kind != tc.want {
					t.Fatalf("ui/%s: got kind=%v err=%v, want %v", marker, kind, err, tc.want)
				}
			}
			if got, err := ro.ReadFile("enginex/ui/.pack-version", 64); err != nil || string(got) != tc.in.Version+"\n" {
				t.Fatalf("pack version readback: %q, %v", got, err)
			}
			if tc.in.Tag != "" {
				if got, err := ro.ReadFile("enginex/bundle/release-tag", 64); err != nil || string(got) != tc.in.Tag+"\n" {
					t.Fatalf("release-tag readback: %q, %v", got, err)
				}
			}
		})
	}
}

// Mode C must fit realistic deduplicated Gen-2 armhf (~64 MiB allocated) and AZ04 (~58 MiB)
// payloads inside azDataSize with >= 8 MiB free margin, and reject an oversized bundle cleanly.
func TestModeCImageBudgetMarginAndOverflowRefusal(t *testing.T) {
	const minMargin = 8 << 20
	makePayload := func(size int) []byte {
		b := make([]byte, size)
		for i := range b {
			b[i] = byte(i*31 + 7)
		}
		return b
	}
	t.Run("fits realistic Gen-2 payload with margin", func(t *testing.T) {
		bundle := buildBundle(t, "SCLIVE4", "5.4.0.4")
		path := rewriteBundleFile(t, bundle.Path, "bin/enginex-suite", "bin/enginex-suite")
		b, err := readBundle(ctxT(t), path)
		if err != nil {
			t.Fatal(err)
		}
		fs, err := ext4.Create(ctxT(t), filepath.Join(t.TempDir(), "modec-ok.img"), ext4.CreateOptions{Size: azDataSize, Label: "data"})
		if err != nil {
			t.Fatal(err)
		}
		defer fs.Close()
		changes, err := imageChanges(ctxT(t), testOpts(t), b, fs)
		if err != nil {
			t.Fatal(err)
		}
		// Simulate real Gen-2 armhf binaries + deduplicated v2.1 UI pack (~64 MiB allocated).
		blob := makePayload(64 << 20)
		changes.Files = append(changes.Files, ext4.Entry{
			Path: "enginex/ui/packs/shared/sim-payload.bin", Mode: 0o644, Size: int64(len(blob)),
			SHA256: sha256.Sum256(blob),
			Open:   func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(blob)), nil },
		})
		if err := fs.Apply(ctxT(t), changes); err != nil {
			t.Fatalf("realistic 64 MiB payload did not fit in %d MiB Mode C image: %v", azDataSize>>20, err)
		}
		prof := fs.Profile()
		freeBytes := int64(prof.FreeBlocks) * int64(prof.BlockSize)
		if freeBytes < minMargin {
			t.Fatalf("Mode C free margin = %.2f MiB, want >= %.2f MiB", float64(freeBytes)/(1<<20), float64(minMargin)/(1<<20))
		}
	})
	t.Run("rejects oversized bundle", func(t *testing.T) {
		fs, err := ext4.Create(ctxT(t), filepath.Join(t.TempDir(), "modec-over.img"), ext4.CreateOptions{Size: azDataSize, Label: "data"})
		if err != nil {
			t.Fatal(err)
		}
		defer fs.Close()
		// Exceed usable blocks of azDataSize.
		tooBig := makePayload(int(azDataSize))
		cs := ext4.ChangeSet{
			Directories: []string{"enginex/ui"},
			Files: []ext4.Entry{{
				Path: "enginex/ui/oversized.bin", Mode: 0o644, Size: int64(len(tooBig)),
				SHA256: sha256.Sum256(tooBig),
				Open:   func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(tooBig)), nil },
			}},
		}
		if err := fs.Apply(ctxT(t), cs); !errors.Is(err, ext4.ErrNoSpace) {
			t.Fatalf("oversized Mode C payload err = %v, want ext4.ErrNoSpace", err)
		}
	})
}

// The build of a package stops when an installation in mode C would leave less than 8 MiB free. The number it goes by for a fresh
// image (tools/az01-packer/build-data-bundle.py) is the one this image has.
func TestTheBuildKnowsHowMuchAFreshImageHolds(t *testing.T) {
	src, err := os.ReadFile("../../tools/az01-packer/build-data-bundle.py")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^MODE_C_USABLE_BYTES = (\d+) \* 4096$`).FindSubmatch(src)
	if m == nil {
		t.Fatal("build-data-bundle.py says it in another way")
	}
	fs, err := ext4.Create(ctxT(t), filepath.Join(t.TempDir(), "fresh.img"), ext4.CreateOptions{Size: azDataSize, Label: "data"})
	if err != nil {
		t.Fatal(err)
	}
	defer fs.Close()
	if p := fs.Profile(); fmt.Sprint(p.FreeBlocks) != string(m[1]) || p.BlockSize != 4096 {
		t.Fatalf("a fresh image has %d free blocks of %d bytes, the build goes by %s of 4096", p.FreeBlocks, p.BlockSize, m[1])
	}
}

// ENGINEX_RELEASE_IMAGES: finished *-Update.img files of the second generation (":" between them), installed the way mode C does it.
func TestARealPackageLeavesRoomAfterModeC(t *testing.T) {
	images := os.Getenv("ENGINEX_RELEASE_IMAGES")
	if images == "" {
		t.Skip("set ENGINEX_RELEASE_IMAGES to the finished packages of a build")
	}
	for _, path := range filepath.SplitList(images) {
		b, err := readBundle(ctxT(t), path)
		if err != nil {
			t.Fatal(err)
		}
		size, err := azDataImageSize(ctxT(t), b)
		if err != nil {
			t.Fatal(err)
		}
		fs, err := ext4.Create(ctxT(t), filepath.Join(t.TempDir(), "data.img"), ext4.CreateOptions{Size: size, Label: "data"})
		if err != nil {
			t.Fatal(err)
		}
		changes, err := imageChanges(ctxT(t), testOpts(t), b, fs)
		if err == nil {
			err = fs.Apply(ctxT(t), changes)
		}
		if err != nil {
			t.Fatal(err)
		}
		p := fs.Profile()
		free := float64(p.FreeBlocks) * float64(p.BlockSize) / (1 << 20)
		t.Logf("%s: image %d MiB, %.2f MiB free after the installation", filepath.Base(path), size>>20, free)
		if free < 8 {
			t.Errorf("%s leaves %.2f MiB free, want 8", filepath.Base(path), free)
		}
		fs.Close()
	}
}

func TestAZDataImageSizeHasFreshMinimumAndPayloadMargin(t *testing.T) {
	bundle := buildBundle(t, "SYSTEMONE", "5.4.0.3")
	b, err := readBundle(ctxT(t), bundle.Path)
	if err != nil {
		t.Fatal(err)
	}
	size, err := azDataImageSize(ctxT(t), b)
	if err != nil {
		t.Fatal(err)
	}
	if size < azDataSize || size%4096 != 0 {
		t.Fatalf("fresh AZ04 image size = %d, want >= %d and 4 KiB aligned", size, azDataSize)
	}
}

func TestLegacy64MiBModeCIsOneBlockShort(t *testing.T) {
	const blocks = 14328
	data := make([]byte, blocks*4096)
	entry := ext4.Entry{Path: "enginex/ui/r5-payload.bin", Mode: 0o644, Size: int64(len(data)),
		SHA256: sha256.Sum256(data), Open: func() (io.ReadCloser, error) {
			return io.NopCloser(bytes.NewReader(data)), nil
		}}
	legacy, err := ext4.Create(ctxT(t), filepath.Join(t.TempDir(), "legacy-64.img"), ext4.CreateOptions{Size: 64 << 20, Label: "data"})
	if err != nil {
		t.Fatal(err)
	}
	defer legacy.Close()
	if err := legacy.Apply(ctxT(t), ext4.ChangeSet{Directories: []string{"enginex", "enginex/ui"}, Files: []ext4.Entry{entry}}); !errors.Is(err, ext4.ErrNoSpace) {
		t.Fatalf("legacy 64 MiB image error = %v, want ErrNoSpace", err)
	}
	fresh, err := ext4.Create(ctxT(t), filepath.Join(t.TempDir(), "fresh.img"), ext4.CreateOptions{Size: azDataSize, Label: "data"})
	if err != nil {
		t.Fatal(err)
	}
	defer fresh.Close()
	if err := fresh.Apply(ctxT(t), ext4.ChangeSet{Directories: []string{"enginex", "enginex/ui"}, Files: []ext4.Entry{entry}}); err != nil {
		t.Fatalf("fresh %d MiB image: %v", azDataSize>>20, err)
	}
}
