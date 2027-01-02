package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"github.com/Cd1s/EngineX-OS/internal/migration"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/Cd1s/EngineX-OS/internal/installer/azimg"
	"github.com/Cd1s/EngineX-OS/internal/installer/ext4"
)

type bundleInfo struct {
	Path, Top, Version string
	Tag                string
	TarGz              []byte
	bundle             *azimg.Bundle
}

const azDataSafetyMargin = 16 << 20
const az04DataPartitionBytes = 21812719 << 10

// A single allowlist for both sizing and installation. Use only the
// verified bundle's model and member name, never the archive's permissions.
// A zero mode means host-only or not applicable to this model.
func nativeBundleMode(prefix, path string) uint32 {
	switch {
	case strings.HasPrefix(path, "bin/"), strings.HasPrefix(path, "lib/"),
		path == "boot-activate.sh", path == "install.sh", path == "uninstall.sh":
		return 0o755
	case path == "version.txt", path == "release-tag", path == "model",
		path == "alsa-dir", path == "SHA256SUMS", path == "99-enginex.conf":
		return 0o644
	case prefix == "PRIME4PLUS" && path == "boot-error.mp4":
		return 0o644 // optional: earlier JC11S bundles have no error cards
	}
	return 0
}

func nativePayloadBytes(ctx context.Context, b *bundleInfo) (int64, error) {
	var bytes int64
	add := func(n int64) { bytes += (n + 4095) &^ 4095 }
	err := b.bundle.Walk(ctx, func(e azimg.Entry) error {
		if nativeBundleMode(b.bundle.Model().Prefix, e.Path) != 0 {
			add(e.Size)
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	if err := b.bundle.WalkUI(ctx, func(e azimg.Entry) error { add(e.Size); return nil }); err != nil {
		return 0, err
	}
	return bytes, nil
}

// azDataImageSize returns a fresh transfer image size from the verified
// payload.  The old 64 MiB profile left only about 14,287 free 4 KiB blocks
// before injection; r5 could need 14,328 on that profile.  Keep the proven
// 96 MiB minimum, and grow in 4 KiB units if a later bundle exceeds it.
func azDataImageSize(ctx context.Context, b *bundleInfo) (int64, error) {
	bytes, err := nativePayloadBytes(ctx, b)
	if err != nil {
		return 0, err
	}
	// Data blocks plus directory/inode metadata.  The Mode-C build gate uses
	// the same 4 KiB accounting; this extra margin covers ext4 metadata and
	// leaves room for the install markers and ALSA copies.
	bytes += int64(96*4096) + azDataSafetyMargin
	if bytes < azDataSize {
		return azDataSize, nil
	}
	return (bytes + 4095) &^ 4095, nil
}

var verifyImage = ext4.VerifyFile

func readBundle(ctx context.Context, path string) (*bundleInfo, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, bundleMaxDown+gen2ImgHeader+1))
	if err != nil {
		return nil, err
	}
	im, err := azimg.Open(ctx, bytes.NewReader(raw), int64(len(raw)), azimg.Limits{})
	if err != nil {
		return nil, fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	b, err := im.Bundle(ctx)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	payload := raw
	if im.Format() == azimg.FormatGen2Image {
		payload = raw[gen2ImgHeader:]
	}
	return &bundleInfo{Path: path, Top: b.Top(), Version: b.Version(), Tag: b.ReleaseTag(), TarGz: payload, bundle: b}, nil
}

// buildImage prepares a private output; the caller removes its directory after use.
// The supplied backup is only opened read-only, even when it has the output name.
func buildImage(ctx context.Context, o *options, b *bundleInfo, size int64, name, label string) (string, bool, error) {
	if size <= 0 {
		return "", false, errors.New("cannot read the data partition size; nothing flashed")
	}
	dir, err := os.MkdirTemp(o.WorkDir, ".enginex-image-")
	if err != nil {
		return "", false, err
	}
	keep := false
	defer func() {
		if !keep {
			os.RemoveAll(dir)
		}
	}()
	path := filepath.Join(dir, name)
	fresh := o.Backup == ""
	var fs *ext4.Image
	if fresh {
		fs, err = ext4.Create(ctx, path, ext4.CreateOptions{Size: size, Label: label})
	} else {
		var source ext4.Source
		var closer io.Closer
		source, closer, err = ext4.OpenFileSource(o.Backup)
		if err != nil {
			return "", false, err
		}
		defer closer.Close()
		if source.Size() > size {
			return "", false, errors.New("backup exceeds the verified data partition; nothing flashed")
		}
		fs, err = ext4.OpenCopy(ctx, source, path)
	}
	if err != nil {
		return "", false, err
	}
	defer fs.Close()
	changes, err := imageChanges(ctx, o, b, fs)
	if err != nil {
		return "", false, err
	}
	if err := fs.Apply(ctx, changes); err != nil {
		return "", false, err
	}
	if err := fs.Close(); err != nil {
		return "", false, err
	}
	if err := verifyImage(ctx, path, changes); err != nil {
		return "", false, fmt.Errorf("image readback: %w; nothing flashed", err)
	}
	keep = true
	return path, fresh, nil
}

func imageChanges(ctx context.Context, o *options, b *bundleInfo, fs *ext4.Image) (ext4.ChangeSet, error) {
	root, links, err := fs.ChooseRuntimeDir()
	if err != nil {
		return ext4.ChangeSet{}, err
	}

	cs := ext4.ChangeSet{
		Directories: []string{root + "/bundle/bin", root + "/bundle/lib", root + "/ui"},
		Links:       links, Remove: []string{root + "/gen2-locked"},
	}
	add := func(e azimg.Entry, path string, mode uint32) {
		cs.Files = append(cs.Files, ext4.Entry{Path: path, Mode: mode, Size: e.Size, SHA256: e.SHA256, Open: e.Open})
	}
	missing := map[string]bool{"bin/enginex-suite": true, "lib/libengine-ui-hook.so": true, "boot-activate.sh": true, "99-enginex.conf": true}
	err = b.bundle.Walk(ctx, func(e azimg.Entry) error {
		delete(missing, e.Path)
		if e.Path == "bin/"+migration.Suite {
			delete(missing, "bin/enginex-suite") // A bundle installed before the rename.
		}
		mode := nativeBundleMode(b.bundle.Model().Prefix, e.Path)
		if mode == 0 {
			return nil
		}
		if e.Path == "99-enginex.conf" {
			for _, dir := range []string{"system/var/overlay/lib/alsa/conf.d", "system/var-lib/alsa/conf.d"} {
				add(e, dir+"/"+e.Path, mode)
			}
		}
		add(e, root+"/bundle/"+e.Path, mode)
		return nil
	})
	if err != nil {
		return cs, err
	}
	for path := range missing {
		return cs, fmt.Errorf("bundle lacks %s; nothing flashed", path)
	}
	for _, dir := range []string{"system/var/overlay/lib/alsa/conf.d", "system/var-lib/alsa/conf.d"} {
		path := dir + "/" + migration.AlsaFile
		if kind, err := fs.Lstat(path); err != nil {
			return cs, err
		} else if kind == ext4.Regular || kind == ext4.Symlink {
			cs.Remove = append(cs.Remove, path)
		}
	}
	// As in install.sh and host-install-userdata.py, retry a failed boot only
	// once a different pack version or signed release revision is installed.
	prevVer := readImageTrimmed(fs, root+"/ui/.pack-version")
	prevTag := readImageTrimmed(fs, root+"/bundle/release-tag")
	if prevVer != b.Version || (b.Tag != "" && prevTag != b.Tag) {
		for _, marker := range bootFallbackMarkers {
			path := root + "/ui/" + marker
			if kind, err := fs.Lstat(path); err != nil {
				return cs, err
			} else if kind == ext4.Regular || kind == ext4.Symlink {
				cs.Remove = append(cs.Remove, path)
			}
		}
	}
	for _, dir := range b.bundle.UIDirs() {
		cs.Directories = append(cs.Directories, root+"/ui/"+dir)
	}
	if err := b.bundle.WalkUI(ctx, func(e azimg.Entry) error {
		add(e, root+"/ui/"+e.Path, 0o644)
		return nil
	}); err != nil {
		return cs, err
	}
	cs.Files = append(cs.Files,
		imageBytes(root+"/version.txt", []byte(b.Version+"\n"), 0o644),
		imageBytes(root+"/gen2-unlocked", []byte("1\n"), 0o644))
	if b.bundle.HasUIPacks() {
		cs.Files = append(cs.Files,
			imageBytes(root+"/ui/.pack-version", []byte(b.Version+"\n"), 0o644),
			imageBytes(root+"/ui/.pack-id", []byte(b.bundle.PackID()+"\n"), 0o644))
	}
	if key := sshPublicKey(o); key != "" {
		data, err := os.ReadFile(key)
		if err != nil {
			return cs, err
		}
		cs.Files = append(cs.Files, imageBytes(root+"/authorized_keys", data, 0o600))
	}
	return cs, nil
}

var bootFallbackMarkers = []string{
	"safe-mode", "mods-quarantined", "boot-count", "boot-token", "boot-ready",
	"last-crash", "boot-failures", "boot-window", "boot-progress", "boot-stage", "boot-report-latest",
}

func readImageTrimmed(fs *ext4.Image, path string) string {
	kind, err := fs.Lstat(path)
	if err != nil || kind != ext4.Regular {
		return ""
	}
	b, err := fs.ReadFile(path, 256)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func imageBytes(path string, data []byte, mode uint32) ext4.Entry {
	return ext4.Entry{Path: path, Mode: mode, Size: int64(len(data)), SHA256: sha256.Sum256(data),
		Open: func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(data)), nil }}
}
