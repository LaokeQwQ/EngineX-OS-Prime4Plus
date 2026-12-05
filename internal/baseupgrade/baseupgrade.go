// Package baseupgrade stages the matching official Engine OS 5.4.0 update image
// on a second-generation deck that is still running an earlier known official base
// (such as 5.3.0), so an OTA upgrade from EngineX 5.3.0.x to 5.4.0.x can flash the
// signed official 5.4.0 system partition and reboot straight into EngineX 5.4.0.x.
//
// Only known older official Engine GNU BuildIDs trigger an upgrade; an unknown or
// newer official build (for example a future 5.5.0) is never downgraded.
package baseupgrade

import (
	"bytes"
	"context"
	"crypto/sha256"
	"debug/elf"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

const (
	// StockReleaseURL is Denon DJ's official Engine OS 5.4.0 CDN directory
	// (same verified URL base used by cmd/enginex-installer/restore_stock.go).
	StockReleaseURL = "https://public.inmusiccdn.com/Engine/5.4.0/RELEASE/dfc200413d8b1d63/"

	maxImageBytes   = 600 << 20 // official Gen-2 5.4.0 images are ~463–473 MiB
	minReserveBytes = 128 << 20 // keep >= 128 MiB free on /data after staging
	defaultNeedSize = 500 << 20 // fallback estimate if Content-Length is absent
)

// Exit codes for `enginex-suite base-upgrade --check`.
const (
	ExitNeedsUpgrade   = 0
	ExitError          = 1
	ExitUsage          = 2
	ExitAlreadyTarget  = 10
	ExitUnknownOrNewer = 11
)

// Official 5.4.0 GNU BuildIDs (hex, lowercase) for all three Engine binary families.
var targetBuildIDs = map[string]bool{
	"cc223c8741b465a49a983619bae9fab0bc132958": true, // 5.4.0 (Gen-1)
	"1e672e735deaef5f96f66a89bd0c22fc7942f47a": true, // 5.4.0-sclive4 (Gen-2 armhf)
	"aa7f6cc4b06396d69a498e5e0228649ad58f9729": true, // 5.4.0-az04 (Gen-2 aarch64)
}

// Known older official Gen-2 GNU BuildIDs eligible for automatic 5.4.0 base upgrade.
// Never add wildcards here: unknown BuildIDs may be a newer official release (e.g. 5.5.0).
var upgradeableBuildIDs = map[string]bool{
	"b946c3b8d99d32998c8197d5dc905a6bddaa5d2f": true, // 5.3.0-sclive4 (Gen-2 armhf)
	"040335918db1144f0c3452d6f23088d3c3a94613": true, // 5.3.0-az04 (Gen-2 aarch64)
}

// Compatible string -> Gen-2 official firmware prefix.
var gen2Boards = map[string]string{
	"inmusic,jp21":  "SCLIVE4",
	"inmusic,jp20":  "SCLIVE2",
	"inmusic,jc11s": "PRIME4PLUS",
	"inmusic,jp11s": "PRIMEGOPLUS",
	"inmusic,nh08s": "MIXSTREAMPROPLUS",
	"inmusic,nh10":  "MIXSTREAMPROGO",
	"inmusic,jp24":  "PRIME4G2",
	"inmusic,rmz2":  "SYSTEMONE",
}

// Verified official Engine OS 5.4.0 image SHA-256 digests for all 8 Gen-2 models.
var gen2StockSHA256 = map[string]string{
	"SCLIVE4":          "d125ea5742619e908a88421b879622333ca5ee7eaa8f870ffb3376ac9a5c394d",
	"SCLIVE2":          "d125ea5742619e908a88421b879622333ca5ee7eaa8f870ffb3376ac9a5c394d",
	"PRIME4PLUS":       "d125ea5742619e908a88421b879622333ca5ee7eaa8f870ffb3376ac9a5c394d",
	"PRIMEGOPLUS":      "d125ea5742619e908a88421b879622333ca5ee7eaa8f870ffb3376ac9a5c394d",
	"MIXSTREAMPROPLUS": "148e6be2198d0221b915ef4698e5051e8c3d1da3da9105747c98c3fb65b50a92",
	"MIXSTREAMPROGO":   "148e6be2198d0221b915ef4698e5051e8c3d1da3da9105747c98c3fb65b50a92",
	"PRIME4G2":         "65d099e3718be18f9ad1cff241c11b9c50f60f10b5b84d9db1cc8c74b54ec004",
	"SYSTEMONE":        "65d099e3718be18f9ad1cff241c11b9c50f60f10b5b84d9db1cc8c74b54ec004",
}

// Env holds system paths and dependencies; tests override these cleanly.
type Env struct {
	EngineBin    string
	Compatible   string
	MediaRoot    string
	BaseURL      string
	HTTP         *http.Client
	AvailBytes   func(dir string) (uint64, error)
	StockDigests map[string]string // optional override for tests
}

// DeckEnv returns the live deck environment, honoring test env overrides.
func DeckEnv() Env {
	engineBin := os.Getenv("ENGINEX_ENGINE_BIN")
	if engineBin == "" {
		engineBin = "/usr/Engine/Engine"
	}
	compat := os.Getenv("ENGINEX_COMPATIBLE")
	if compat == "" {
		compat = "/sys/firmware/devicetree/base/compatible"
	}
	mediaRoot := os.Getenv("ENGINEX_MEDIA_ROOT")
	if mediaRoot == "" {
		mediaRoot = "/media"
	}
	baseURL := os.Getenv("ENGINEX_STOCK_BASE_URL")
	if baseURL == "" {
		baseURL = StockReleaseURL
	}
	return Env{
		EngineBin:  engineBin,
		Compatible: compat,
		MediaRoot:  mediaRoot,
		BaseURL:    baseURL,
		HTTP:       &http.Client{Timeout: 20 * time.Minute},
		AvailBytes: availBytes,
	}
}

// CheckStatus classifies the running stock Engine binary.
type CheckStatus int

const (
	StatusUnknownOrNewer CheckStatus = iota
	StatusAlreadyTarget
	StatusNeedsUpgrade
)

// Check reports whether the running deck is a Gen-2 board on a known older
// official Engine build that needs an upgrade to official 5.4.0.
func Check(env Env) (CheckStatus, string, string, error) {
	prefix, err := detectGen2Prefix(env.Compatible)
	if err != nil {
		return StatusUnknownOrNewer, "", "", err
	}
	if prefix == "" {
		return StatusUnknownOrNewer, "", "", nil
	}
	bid, err := ReadELFBuildID(env.EngineBin)
	if err != nil {
		return StatusUnknownOrNewer, prefix, "", err
	}
	if targetBuildIDs[bid] {
		return StatusAlreadyTarget, prefix, bid, nil
	}
	if upgradeableBuildIDs[bid] {
		return StatusNeedsUpgrade, prefix, bid, nil
	}
	return StatusUnknownOrNewer, prefix, bid, nil
}

// StageResult describes how Stage obtained the verified official 5.4.0 image.
type StageResult struct {
	Prefix    string
	SHA256    string
	Bytes     int64
	Reused    bool
	FromMedia bool
}

// Stage ensures dst holds the verified official 5.4.0 image for this Gen-2 deck.
// Order: reuse existing verified dst -> copy verified file from USB/SD (/media/*) ->
// download from Denon's official CDN. Never modifies /data/enginex and cleans up
// partial files on any error.
func Stage(ctx context.Context, env Env, dst string) (StageResult, error) {
	var res StageResult
	status, prefix, bid, err := Check(env)
	if err != nil {
		return res, err
	}
	if status != StatusNeedsUpgrade {
		return res, fmt.Errorf("deck %q (build %s) does not need automatic 5.4.0 base upgrade", prefix, bid)
	}
	digests := env.StockDigests
	if digests == nil {
		digests = gen2StockSHA256
	}
	want, ok := digests[prefix]
	if !ok || len(want) != 64 {
		return res, fmt.Errorf("no verified official 5.4.0 digest for %s", prefix)
	}
	res.Prefix = prefix
	res.SHA256 = want

	if st, err := os.Lstat(dst); err == nil && st.Mode()&os.ModeSymlink != 0 {
		return res, fmt.Errorf("refusing symlink: %s", dst)
	}
	if f, st, err := openRegularNoFollow(dst); err == nil {
		var got string
		if st.Size() > 0 && st.Size() <= maxImageBytes {
			got, err = streamSHA256(f)
		} else {
			err = errors.New("invalid size")
		}
		_ = f.Close()
		if err == nil && got == want {
			res.Bytes = st.Size()
			res.Reused = true
			return res, nil
		}
	}
	_ = os.Remove(dst)
	if st, err := os.Lstat(dst + ".part"); err == nil && st.Mode()&os.ModeSymlink == 0 {
		_ = os.Remove(dst + ".part")
	}

	dir := filepath.Dir(dst)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return res, err
	}
	availFn := env.AvailBytes
	if availFn == nil {
		availFn = availBytes
	}

	// 1. Offline USB/SD fallback: /media/*/<PREFIX>-5.4.0-Update.img
	imgName := prefix + "-5.4.0-Update.img"
	if env.MediaRoot != "" {
		if entries, err := os.ReadDir(env.MediaRoot); err == nil {
			for _, e := range entries {
				cand := filepath.Join(env.MediaRoot, e.Name(), imgName)
				f, st, err := openRegularNoFollow(cand)
				if err != nil {
					continue
				}
				if st.Size() <= 0 || st.Size() > maxImageBytes {
					_ = f.Close()
					continue
				}
				avail, aerr := availFn(dir)
				if aerr != nil || avail < uint64(st.Size())+minReserveBytes {
					_ = f.Close()
					continue
				}
				n, cerr := writeStreamVerified(f, dst, want, maxImageBytes)
				_ = f.Close()
				if cerr == nil {
					res.Bytes = n
					res.FromMedia = true
					return res, nil
				}
			}
		}
	}

	// 2. Download directly from Denon's official CDN.
	baseURL := env.BaseURL
	if baseURL == "" {
		baseURL = StockReleaseURL
	}
	if !strings.HasSuffix(baseURL, "/") {
		baseURL += "/"
	}
	startsHTTPS := strings.HasPrefix(strings.ToLower(baseURL), "https://")
	if env.BaseURL == "" && !startsHTTPS {
		return res, errors.New("official download URL must use https")
	}
	url := baseURL + imgName
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return res, err
	}
	req.Header.Set("User-Agent", "EngineX-OS")
	hc := env.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: 20 * time.Minute}
	}
	if startsHTTPS {
		c := *hc
		origCheck := c.CheckRedirect
		c.CheckRedirect = func(r *http.Request, via []*http.Request) error {
			if !strings.EqualFold(r.URL.Scheme, "https") {
				return errors.New("refusing HTTPS to non-HTTPS redirect")
			}
			if origCheck != nil {
				return origCheck(r, via)
			}
			if len(via) >= 10 {
				return errors.New("stopped after 10 redirects")
			}
			return nil
		}
		hc = &c
	}
	resp, err := hc.Do(req)
	if err != nil {
		return res, fmt.Errorf("download official %s 5.4.0 failed (connect to Wi-Fi or place %s on USB): %w", prefix, imgName, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return res, fmt.Errorf("download official %s 5.4.0 returned HTTP %d", prefix, resp.StatusCode)
	}
	if resp.ContentLength > maxImageBytes {
		return res, fmt.Errorf("official %s 5.4.0 image exceeds %d MiB limit", prefix, maxImageBytes>>20)
	}
	need := uint64(maxImageBytes)
	if resp.ContentLength > 0 {
		need = uint64(resp.ContentLength)
	}
	avail, err := availFn(dir)
	if err != nil {
		return res, fmt.Errorf("check free space on %s: %w", dir, err)
	}
	if avail < need+minReserveBytes {
		return res, fmt.Errorf("need %d MiB free on %s to upgrade official Engine OS to 5.4.0 (have %d MiB)",
			(need+minReserveBytes)>>20, dir, avail>>20)
	}

	n, err := writeStreamVerified(resp.Body, dst, want, maxImageBytes)
	if err != nil {
		return res, err
	}
	res.Bytes = n
	return res, nil
}

func openRegularNoFollow(path string) (*os.File, os.FileInfo, error) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, nil, err
	}
	f := os.NewFile(uintptr(fd), path)
	st, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, nil, err
	}
	if !st.Mode().IsRegular() {
		_ = f.Close()
		return nil, nil, fmt.Errorf("not a regular file: %s", path)
	}
	return f, st, nil
}

func fsyncDir(dir string) error {
	fd, err := unix.Open(dir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	err = unix.Fsync(fd)
	_ = unix.Close(fd)
	return err
}

func writeStreamVerified(r io.Reader, dst, want string, limit int64) (int64, error) {
	dir := filepath.Dir(dst)
	out, err := os.CreateTemp(dir, ".baseupgrade-*.part")
	if err != nil {
		return 0, err
	}
	part := out.Name()
	cleanup := func() {
		_ = out.Close()
		_ = os.Remove(part)
	}
	sum := sha256.New()
	n, err := io.Copy(io.MultiWriter(out, sum), io.LimitReader(r, limit+1))
	if err != nil {
		cleanup()
		return 0, fmt.Errorf("write official 5.4.0 image: %w", err)
	}
	if n == 0 || n > limit {
		cleanup()
		return 0, fmt.Errorf("official 5.4.0 image size out of range (%d bytes)", n)
	}
	got := hex.EncodeToString(sum.Sum(nil))
	if got != want {
		cleanup()
		return 0, fmt.Errorf("official 5.4.0 SHA-256 mismatch (got %s, want %s)", got[:12], want[:12])
	}
	if err := out.Chmod(0o644); err != nil {
		cleanup()
		return 0, err
	}
	if err := out.Sync(); err != nil {
		cleanup()
		return 0, err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(part)
		return 0, err
	}
	if st, err := os.Lstat(dst); err == nil && st.Mode()&os.ModeSymlink != 0 {
		_ = os.Remove(part)
		return 0, fmt.Errorf("refusing symlink: %s", dst)
	}
	if err := os.Rename(part, dst); err != nil {
		_ = os.Remove(part)
		return 0, err
	}
	_ = fsyncDir(dir)
	return n, nil
}

func detectGen2Prefix(compatPath string) (string, error) {
	b, err := os.ReadFile(compatPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", nil
		}
		return "", err
	}
	for _, token := range strings.Split(strings.TrimRight(string(b), "\x00"), "\x00") {
		if p := gen2Boards[strings.TrimSpace(token)]; p != "" {
			return p, nil
		}
	}
	return "", nil
}

// ReadELFBuildID extracts the lowercase hex GNU BuildID from an ELF binary's
// PT_NOTE program headers (works on both 32-bit and 64-bit stripped ELFs).
func ReadELFBuildID(path string) (string, error) {
	f, err := elf.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	for _, p := range f.Progs {
		if p.Type != elf.PT_NOTE || p.Filesz == 0 || p.Filesz > 1<<20 {
			continue
		}
		data := make([]byte, p.Filesz)
		if _, err := p.ReadAt(data, 0); err != nil {
			continue
		}
		if id := parseGNUBuildIDNote(data, f.ByteOrder); id != "" {
			return id, nil
		}
	}
	return "", fmt.Errorf("no GNU BuildID note in %s", path)
}

func parseGNUBuildIDNote(data []byte, order binary.ByteOrder) string {
	total := uint64(len(data))
	for off := uint64(0); off+12 <= total; {
		namesz := uint64(order.Uint32(data[off : off+4]))
		descsz := uint64(order.Uint32(data[off+4 : off+8]))
		ntype := order.Uint32(data[off+8 : off+12])
		off += 12
		nameAligned := (namesz + 3) &^ 3
		descAligned := (descsz + 3) &^ 3
		if nameAligned < namesz || descAligned < descsz || nameAligned > total-off || descAligned > total-off-nameAligned {
			break
		}
		name := data[off : off+namesz]
		desc := data[off+nameAligned : off+nameAligned+descsz]
		off += nameAligned + descAligned
		if ntype == 3 && bytes.Equal(name, []byte("GNU\x00")) && descsz > 0 {
			return hex.EncodeToString(desc)
		}
	}
	return ""
}

func streamSHA256(r io.Reader) (string, error) {
	h := sha256.New()
	if _, err := io.Copy(h, r); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func availBytes(dir string) (uint64, error) {
	var st unix.Statfs_t
	if err := unix.Statfs(dir, &st); err != nil {
		return 0, err
	}
	return uint64(st.Bavail) * uint64(st.Bsize), nil
}

// Main is the `enginex-suite base-upgrade` CLI entrypoint.
func Main(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "usage: enginex-suite base-upgrade {--check|--stage <path>}")
		return ExitUsage
	}
	env := DeckEnv()
	switch args[0] {
	case "--check":
		if len(args) != 1 {
			fmt.Fprintln(stderr, "usage: enginex-suite base-upgrade --check")
			return ExitUsage
		}
		st, prefix, bid, err := Check(env)
		if err != nil {
			fmt.Fprintln(stderr, "base-upgrade:", err)
			return ExitError
		}
		switch st {
		case StatusNeedsUpgrade:
			fmt.Fprintf(stdout, "base-upgrade: %s (%s) needs official Engine OS 5.4.0\n", prefix, bid)
			return ExitNeedsUpgrade
		case StatusAlreadyTarget:
			fmt.Fprintf(stdout, "base-upgrade: %s (%s) already on official 5.4.0\n", prefix, bid)
			return ExitAlreadyTarget
		default:
			fmt.Fprintf(stdout, "base-upgrade: %s (%s) unknown or newer build, skipping\n", prefix, bid)
			return ExitUnknownOrNewer
		}
	case "--stage":
		if len(args) != 2 || args[1] == "" {
			fmt.Fprintln(stderr, "usage: enginex-suite base-upgrade --stage <path>")
			return ExitUsage
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
		defer cancel()
		res, err := Stage(ctx, env, args[1])
		if err != nil {
			fmt.Fprintln(stderr, "base-upgrade:", err)
			return ExitError
		}
		src := "official CDN"
		if res.Reused {
			src = "cached file"
		} else if res.FromMedia {
			src = "USB media"
		}
		fmt.Fprintf(stdout, "base-upgrade: staged official %s 5.4.0 (%d MiB from %s)\n",
			res.Prefix, res.Bytes>>20, src)
		return 0
	default:
		fmt.Fprintln(stderr, "usage: enginex-suite base-upgrade {--check|--stage <path>}")
		return ExitUsage
	}
}
