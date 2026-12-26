package webui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/Cd1s/EngineX-OS/internal/smbclient"
	"github.com/Cd1s/EngineX-OS/pkg/providers"
)

// SystemRunner executes commands on the host or inside test mocks.
type SystemRunner func(ctx context.Context, name string, args ...string) ([]byte, error)

var defaultSystemRunner SystemRunner = func(ctx context.Context, name string, args ...string) ([]byte, error) {
	if err := guardHostCommand(name); err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, name, args...)
	return cmd.CombinedOutput()
}

var (
	sysRunnerMu sync.RWMutex
	sysRunner   = defaultSystemRunner
)

// SetSystemRunner allows tests or callers to mock system command execution.
func SetSystemRunner(r SystemRunner) {
	sysRunnerMu.Lock()
	defer sysRunnerMu.Unlock()
	if r == nil {
		sysRunner = defaultSystemRunner
	} else {
		sysRunner = r
	}
}

func getSystemRunner() SystemRunner {
	sysRunnerMu.RLock()
	defer sysRunnerMu.RUnlock()
	return sysRunner
}

// --------------------------------------------------------------------------
// SSH Management (#114)
// --------------------------------------------------------------------------

// sshPortDropInPath is a var so tests do not write the host's /etc.
var sshPortDropInPath = "/etc/systemd/system/sshd.service.d/51-port.conf"

// sshReservedPorts are EngineX's own listeners (console, console HTTPS, relay, stems).
var sshReservedPorts = []int{8080, 8443, 6595, 13579}

type SSHConfig struct {
	Enabled          bool   `json:"enabled"`
	Port             int    `json:"port"`
	Password         string `json:"-"` // never persisted: only a password hash is stored on the deck
	HasPassword      bool   `json:"hasPassword"`
	HasAuthorizedKey bool   `json:"hasAuthorizedKey"`
}

type SSHStatusView struct {
	Enabled          bool `json:"enabled"`
	Port             int  `json:"port"`
	HasPassword      bool `json:"hasPassword"`
	HasAuthorizedKey bool `json:"hasAuthorizedKey"`
	Running          bool `json:"running"`
	// CanClearPassword: this deck can take the root password away again (first generation, #494).
	CanClearPassword bool `json:"canClearPassword"`
}

type sshPostRequest struct {
	Enabled       *bool   `json:"enabled"`
	Port          *int    `json:"port"`
	Password      *string `json:"password"`
	ClearPassword bool    `json:"clearPassword,omitempty"`
	AuthorizedKey *string `json:"authorizedKey,omitempty"`
}

// sshRunDropInPath is the /run fallback for read-only roots (2nd-gen decks); a var for tests.
var sshRunDropInPath = "/run/systemd/system/sshd.service.d/51-port.conf"

// First-generation EngineX images run their own sshd unit (az01_packer.py): Conflicts=sshd.service,
// keys in /data/enginex, a per-deck host key, and an sshd_config that takes keys only. Starting
// the stock sshd there stopped it (BH-GC2-9). Second-generation decks keep the stock
// sshd.service and its read-only /etc. Both take a root password set here (#299, #494).
const gen1SSHUnit = "enginex-sshd"

var gen1SSHDropInPath = "/etc/systemd/system/enginex-sshd.service.d/51-port.conf"

// gen1SSHRunDropInPath: first-generation 5.3.0 roots are mounted read-only too (no etc.mount),
// so the drop-in goes to /run there; RestoreSSH writes it again on every boot.
var gen1SSHRunDropInPath = "/run/systemd/system/enginex-sshd.service.d/51-port.conf"

// gen1SSHPasswordOptions turn the root password on in the first generation's sshd. Options on
// the command line come before its sshd_config (password off, keys only), and a key keeps working
// beside the password. A login has 30 s to finish instead of 120 s: no key login needs more.
const gen1SSHPasswordOptions = " -o PasswordAuthentication=yes -o PermitRootLogin=yes -o AuthenticationMethods=any -o LoginGraceTime=30"

// gen1SSHDropIn is the first-generation unit's drop-in: the port (-p overrides the Port of
// EngineX's own sshd_config) and, with a password store, the password options and a start
// condition of "a key or a password" in place of the image's "a key". With neither, SSH stays
// off as before (#46).
func gen1SSHDropIn(port int, passwordStore, keyStore string) string {
	unitSection, auth := "", ""
	if passwordStore != "" {
		unitSection = fmt.Sprintf("[Unit]\nConditionFileNotEmpty=\nConditionFileNotEmpty=|%s\nConditionFileNotEmpty=|%s\n", keyStore, passwordStore)
		auth = gen1SSHPasswordOptions
	}
	return fmt.Sprintf("%s[Service]\nExecStart=\nExecStart=/usr/sbin/sshd -D -e -f /usr/share/enginex/sshd_config -p %d%s\n", unitSection, port, auth)
}

// writeSSHDropIn replaces an SSH unit's drop-in atomically (writeAtomic: never a partial unit file,
// also after a power cut): /etc where it is writable, /run otherwise (review of 03cf399: EROFS was
// ignored, the port silently not set). changed is false when the drop-in in force already says the
// same, so a restart of this service in the same boot does not restart sshd and end everyone's SSH
// session, and true only once the new one is in place. A failed write to an /etc that already holds
// one is an error: /etc outranks /run, so a copy in /run would never apply.
func writeSSHDropIn(etcPath, runPath string, dropIn []byte) (changed bool, err error) {
	for _, p := range []string{etcPath, runPath} {
		if old, rerr := os.ReadFile(p); rerr == nil && bytes.Equal(old, dropIn) {
			return false, nil
		}
		if err = writeAtomic(filepath.Dir(p), filepath.Base(p), dropIn); err == nil {
			return true, nil
		}
		if _, serr := os.Lstat(p); serr == nil {
			return false, err
		}
	}
	return false, err
}

// writeGen1SSHDropIn writes the first-generation unit's drop-in (writeSSHDropIn).
func writeGen1SSHDropIn(port int, passwordStore, keyStore string) (changed bool, err error) {
	return writeSSHDropIn(gen1SSHDropInPath, gen1SSHRunDropInPath, []byte(gen1SSHDropIn(port, passwordStore, keyStore)))
}

// gen1BindShadow makes the stored password root's on the first generation: /etc is read-only on
// 5.3.0+, so the store is bind-mounted over /etc/shadow, as on the second generation. A new
// password replaces the store, and the bind of the old one is taken away instead of stacking.
const gen1BindShadow = `cmp -s "$1" "$2" && exit 0
while umount "$2" 2>/dev/null; do :; done
mount --bind "$1" "$2"`

// gen1UnbindShadow gives /etc/shadow back to the image (its root password cannot be reached).
const gen1UnbindShadow = `while umount "$1" 2>/dev/null; do :; done`

// sha512CryptHash is a whole SHA-512 crypt hash as sshSetPassword's `openssl passwd -6` writes it:
// $6$, an optional rounds=N$, a salt of 1-16 and a hash of exactly 86 characters of [./0-9A-Za-z].
var sha512CryptHash = regexp.MustCompile(`^\$6\$(rounds=[0-9]{1,9}\$)?[./0-9A-Za-z]{1,16}\$[./0-9A-Za-z]{86}$`)

// usableShadowStore: a stored password is used only from a regular file of its own that is a whole
// shadow file with one root line holding a whole hash (sha512CryptHash). It replaces all of
// /etc/shadow: a damaged one (cut off by a power cut, say) could lock root out of key logins too,
// so it is never mounted.
func usableShadowStore(p string) bool {
	st, err := os.Lstat(p)
	if err != nil || !st.Mode().IsRegular() || st.Size() == 0 || st.Size() > 1<<20 {
		return false
	}
	b, err := os.ReadFile(p)
	if err != nil || !bytes.HasSuffix(b, []byte("\n")) {
		return false
	}
	roots := 0
	for _, line := range strings.Split(string(b), "\n") {
		if f := strings.Split(line, ":"); f[0] == "root" {
			if len(f) != 9 || !sha512CryptHash.MatchString(f[1]) {
				return false
			}
			roots++
		}
	}
	return roots == 1
}

// gen1PasswordOn makes a stored password root's on a first-generation deck and returns its
// store for the drop-in; "" (no password, or none stored) leaves password login off.
func (s *Server) gen1PasswordOn(ctx context.Context, runner SystemRunner, cfg SSHConfig) (string, error) {
	store := s.sshShadowStorePath()
	if !cfg.HasPassword || !usableShadowStore(store) {
		return "", nil
	}
	if _, err := runner(ctx, "sh", "-c", gen1BindShadow, "sh", store, "/etc/shadow"); err != nil {
		return "", err
	}
	return store, nil
}

// RestoreSSH applies the console's SSH settings on a first-generation deck after a boot:
// its prepare script starts the key-only unit on port 22 whenever a key is stored and never
// reads them, and /run, where the drop-in and the runtime mask live, is empty after a reboot,
// as is the root password's bind mount. Second-generation decks do this in boot-activate.sh.
// Without saved settings nothing changes (#46, #116).
func (s *Server) RestoreSSH(ctx context.Context) {
	if !onDeck() {
		return
	}
	unit := sshUnit()
	if unit != gen1SSHUnit {
		return
	}
	if _, err := os.Stat(s.sshConfigPath()); err != nil {
		return
	}
	cfg := s.loadSSHConfig()
	runner := getSystemRunner()
	if !cfg.Enabled {
		_, _ = runner(ctx, "systemctl", "stop", unit)
		_, _ = runner(ctx, "systemctl", "mask", "--runtime", unit)
		return
	}
	store, err := s.gen1PasswordOn(ctx, runner, cfg)
	if err != nil {
		log.Printf("ssh: the root password was not restored, keys only: %v", err)
	}
	if cfg.Port == 22 && store == "" {
		return
	}
	changed, err := writeGen1SSHDropIn(cfg.Port, store, s.sshKeyStorePath())
	if err != nil {
		log.Printf("ssh: settings (port %d) not restored: %v", cfg.Port, err)
		return
	}
	if changed {
		_, _ = runner(ctx, "systemctl", "daemon-reload")
		_, _ = runner(ctx, "systemctl", "restart", unit)
	}
}

// sshUnit is the SSH unit this deck runs.
func sshUnit() string {
	if dataBundleBoards[imagePrefix(deviceCompatible())] {
		return "sshd"
	}
	return gen1SSHUnit
}

// sshRunning: only "active" from systemctl is running; inactive, failed or no
// systemctl at all is not (an error used to fall back to "enabled", BH-GC2-9).
func sshRunning(ctx context.Context, runner SystemRunner) bool {
	if !onDeck() {
		return false
	}
	out, err := runner(ctx, "systemctl", "is-active", sshUnit())
	return err == nil && strings.TrimSpace(string(out)) == "active"
}

// sshPersistKeyDir is where authorized_keys survives reboot; falls back to StateDir when absent.
var sshPersistKeyDir = "/data/enginex"

// chpasswd replaces files in /etc, which is read-only on both generations. Keep the shadow
// copy on /data instead; openssl reads the password on stdin and produces crypt(3)'s SHA-512 hash.
// The new copy is on disk before it is renamed over the old one, and the rename before the console
// answers: a power cut leaves the old store or the new one, never part of one.
const sshSetPassword = `set -eu
umask 077
hash=$(openssl passwd -6 -stdin < "$1")
[ -f "$2" ] || cp "$3" "$2"
awk -F: -v hash="$hash" -v day="$(($(date +%s)/86400))" '
BEGIN { OFS=":" }
$1 == "root" { $2=hash; $3=day; found=1 }
{ print }
END { if (!found) exit 1 }
' "$2" > "$2.tmp"
sync
mv "$2.tmp" "$2"
sync`

func (s *Server) sshKeyStorePath() string {
	if st, err := os.Stat(sshPersistKeyDir); err == nil && st.IsDir() {
		return filepath.Join(sshPersistKeyDir, "authorized_keys")
	}
	return filepath.Join(s.cfg.StateDir, "authorized_keys")
}

// sshShadowStorePath is the copy of /etc/shadow with the root password set here, beside the keys
// (0600, only the hash). Both generations bind-mount it over the read-only /etc/shadow.
func (s *Server) sshShadowStorePath() string {
	return filepath.Join(filepath.Dir(s.sshKeyStorePath()), "ssh-shadow")
}

func (s *Server) sshConfigPath() string {
	if s.cfg.StateDir != "" {
		return filepath.Join(s.cfg.StateDir, "ssh-config.json")
	}
	return filepath.Join(s.uiDir(), "ssh-config.json")
}

func (s *Server) loadSSHConfigLocked() SSHConfig {
	cfg := SSHConfig{
		Enabled: true,
		Port:    22,
	}
	if b, err := os.ReadFile(s.sshConfigPath()); err == nil {
		_ = json.Unmarshal(b, &cfg)
	}
	if cfg.Port <= 0 || cfg.Port > 65535 {
		cfg.Port = 22
	}
	return cfg
}

func (s *Server) loadSSHConfig() SSHConfig {
	s.uiMu.Lock()
	defer s.uiMu.Unlock()
	return s.loadSSHConfigLocked()
}

func (s *Server) saveSSHConfigLocked(cfg SSHConfig) error {
	return providers.SaveJSON(s.sshConfigPath(), cfg)
}

// handleUnlockGen2 reports (GET) or sets (POST) the flag that lets a second-generation deck
// take the bundle-carrying *-Update.img through its own updater (#119).
func (s *Server) handleUnlockGen2(w http.ResponseWriter, r *http.Request) {
	prefix := imagePrefix(deviceCompatible())
	gen := 1
	if dataBundleBoards[prefix] {
		gen = 2
	}
	if r.Method == http.MethodPost {
		if gen != 2 {
			fail(w, http.StatusBadRequest, errors.New("only second-generation decks need the .img unlock"))
			return
		}
		dir := s.customDir()
		if err := os.MkdirAll(dir, 0o700); err != nil {
			fail(w, http.StatusInternalServerError, errors.New("cannot write "+dir))
			return
		}
		if err := os.WriteFile(filepath.Join(dir, "gen2-unlocked"), []byte("1\n"), 0o644); err != nil {
			fail(w, http.StatusInternalServerError, errors.New("cannot write gen2-unlocked"))
			return
		}
		if err := os.Remove(filepath.Join(dir, "gen2-locked")); err != nil && !errors.Is(err, os.ErrNotExist) {
			fail(w, http.StatusInternalServerError, errors.New("cannot remove gen2-locked"))
			return
		}
		s.updateMu.Lock()
		if !s.updateCache.Updating {
			s.updateCache.checked = time.Time{}
		}
		s.updateMu.Unlock()
		respond(w, map[string]any{"ok": true, "unlocked": s.isGen2Unlocked(), "prefix": prefix})
		return
	}
	respond(w, map[string]any{"unlocked": s.isGen2Unlocked(), "generation": gen, "prefix": prefix})
}

// modelPrefix returns the board prefix for the current hardware (e.g. "SC5000", "SCLIVE4").
func (s *Server) modelPrefix() string {
	return imagePrefix(deviceCompatible())
}

// handleUninstallGen2 removes the EngineX data bundle from a second-generation deck and reverts to stock (#141).
func (s *Server) handleUninstallGen2(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		fail(w, http.StatusMethodNotAllowed, errors.New("method not allowed"))
		return
	}
	prefix := s.modelPrefix()
	if !dataBundleBoards[prefix] {
		fail(w, http.StatusBadRequest, errors.New("only second-generation decks support uninstall-gen2"))
		return
	}
	customDir := s.customDir()
	uninstallScript := filepath.Join(customDir, "bundle", "uninstall.sh")
	if _, err := os.Stat(uninstallScript); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			fail(w, http.StatusNotFound, errors.New("uninstall.sh not found"))
			return
		}
		fail(w, http.StatusInternalServerError, err)
		return
	}
	runner := getSystemRunner()
	if uninstallOnDeck(customDir) {
		// uninstall.sh stops enginex-stream-sync.service, this very process's
		// unit, and systemd then ends every process of that unit: the script
		// halfway (engine.service left pointing at the removed bundle) and the
		// reboot after it (BH-GC2-2). It runs in a unit of its own instead,
		// which reboots the deck when the script succeeds.
		if out, err := runner(r.Context(), "systemd-run", "--unit=enginex-uninstall-gen2", "--collect", "--no-block", "--quiet",
			"/bin/sh", "-c", `sh "$0" && { systemctl reboot || reboot; }`, uninstallScript); err != nil {
			fail(w, http.StatusInternalServerError, fmt.Errorf("uninstall could not start: %w: %s", err, out))
			return
		}
		respond(w, map[string]any{"ok": true, "prefix": prefix, "rebooting": true})
		return
	}
	// Off a deck (a developer machine, a test): run it here and never reboot.
	if out, err := runner(r.Context(), "sh", uninstallScript); err != nil {
		fail(w, http.StatusInternalServerError, fmt.Errorf("uninstall failed: %w: %s", err, out))
		return
	}
	respond(w, map[string]any{"ok": true, "prefix": prefix})
}

// uninstallOnDeck: the deck's own /data/enginex (or the legacy path).
var uninstallOnDeck = isDeckDataDir

func (s *Server) handleSSH(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		s.handleSSHGet(w, r)
	case http.MethodPost:
		s.handleSSHPost(w, r)
	default:
		fail(w, http.StatusMethodNotAllowed, errors.New("method not allowed"))
	}
}

func (s *Server) handleSSHGet(w http.ResponseWriter, r *http.Request) {
	cfg := s.loadSSHConfig()
	running := sshRunning(r.Context(), getSystemRunner())

	respond(w, SSHStatusView{
		Enabled:          cfg.Enabled,
		Port:             cfg.Port,
		HasPassword:      cfg.HasPassword,
		HasAuthorizedKey: cfg.HasAuthorizedKey,
		Running:          running,
		CanClearPassword: sshUnit() == gen1SSHUnit,
	})
}

func (s *Server) handleSSHPost(w http.ResponseWriter, r *http.Request) {
	var in sshPostRequest
	r.Body = http.MaxBytesReader(w, r.Body, 16384)
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		fail(w, http.StatusBadRequest, errors.New("invalid JSON request"))
		return
	}

	if in.Port != nil {
		if *in.Port < 1 || *in.Port > 65535 {
			fail(w, http.StatusBadRequest, errors.New("invalid port: must be between 1 and 65535"))
			return
		}
	}

	if in.Port != nil && slices.Contains(sshReservedPorts, *in.Port) {
		fail(w, http.StatusBadRequest, errors.New("invalid port: reserved by EngineX services"))
		return
	}
	setPassword := in.Password != nil && *in.Password != "" && *in.Password != "***"
	if setPassword && strings.ContainsAny(*in.Password, "\r\n\x00") {
		fail(w, http.StatusBadRequest, errors.New("invalid password: line breaks and NUL are not allowed"))
		return
	}
	// OpenSSL passwd silently truncates stdin passwords after 256 bytes.
	if setPassword && len(*in.Password) > 256 {
		fail(w, http.StatusBadRequest, errors.New("invalid password: exceeds 256 bytes"))
		return
	}

	setKey := in.AuthorizedKey != nil && strings.TrimSpace(*in.AuthorizedKey) != ""
	if setKey && strings.ContainsRune(*in.AuthorizedKey, 0) {
		fail(w, http.StatusBadRequest, errors.New("invalid public key: NUL is not allowed"))
		return
	}
	clearPassword := in.ClearPassword
	if clearPassword && setPassword {
		fail(w, http.StatusBadRequest, errors.New("set a new password or remove it, not both"))
		return
	}
	if clearPassword && sshUnit() != gen1SSHUnit {
		fail(w, http.StatusBadRequest, errors.New("this deck cannot remove the password here"))
		return
	}

	s.uiMu.Lock()
	defer s.uiMu.Unlock()

	cfg := s.loadSSHConfigLocked()
	runner := getSystemRunner()
	// Off a deck (a developer machine, a build host running tests) the settings
	// are only saved: never a drop-in for that machine's sshd, never a command (r3).
	deck := onDeck()
	unit := sshUnit()

	if setKey {
		store := s.sshKeyStorePath()
		_ = os.MkdirAll(filepath.Dir(store), 0o700)
		if err := os.WriteFile(store, []byte(strings.TrimSpace(*in.AuthorizedKey)+"\n"), 0o600); err != nil {
			fail(w, http.StatusInternalServerError, errors.New("could not save public key"))
			return
		}
		// Same as boot-activate.sh: copy, else bind-mount over the read-only /root.
		if deck {
			_, _ = runner(r.Context(), "sh", "-c", `{ mkdir -p -m 700 /root/.ssh && cp "$1" /root/.ssh/authorized_keys && chmod 600 /root/.ssh/authorized_keys; } 2>/dev/null || mount --bind "$1" /root/.ssh/authorized_keys 2>/dev/null || :`, "sh", store)
		}
		cfg.HasAuthorizedKey = true
	}

	if in.Port != nil {
		cfg.Port = *in.Port
	}
	shadowStore := s.sshShadowStorePath()
	if setPassword && deck {
		if err := os.MkdirAll(filepath.Dir(shadowStore), 0o700); err != nil {
			fail(w, http.StatusInternalServerError, errors.New("could not set root password"))
			return
		}
		pwFile, err := os.CreateTemp(filepath.Dir(shadowStore), ".ssh-pw-*")
		if err != nil {
			fail(w, http.StatusInternalServerError, errors.New("could not set root password"))
			return
		}
		pwPath := pwFile.Name()
		defer os.Remove(pwPath)
		if err := pwFile.Chmod(0o600); err != nil {
			_ = pwFile.Close()
			fail(w, http.StatusInternalServerError, errors.New("could not set root password"))
			return
		}
		_, werr := pwFile.WriteString(*in.Password + "\n")
		cerr := pwFile.Close()
		if werr != nil || cerr != nil {
			fail(w, http.StatusInternalServerError, errors.New("could not set root password"))
			return
		}
		if _, err := runner(r.Context(), "sh", "-c", sshSetPassword, "sh", pwPath, shadowStore, "/etc/shadow"); err != nil {
			fail(w, http.StatusInternalServerError, errors.New("could not set root password"))
			return
		}
		cfg.HasPassword = true
	}
	if clearPassword {
		cfg.HasPassword = false
	}
	if deck && unit == gen1SSHUnit && (in.Port != nil || setPassword || clearPassword || in.Enabled != nil && *in.Enabled) {
		// First generation (#494): the same password as on the second generation, in EngineX's own unit.
		store, err := s.gen1PasswordOn(r.Context(), runner, cfg)
		if err != nil {
			fail(w, http.StatusInternalServerError, errors.New("could not activate root password"))
			return
		}
		if _, err := writeGen1SSHDropIn(cfg.Port, store, s.sshKeyStorePath()); err != nil {
			fail(w, http.StatusInternalServerError, errors.New("could not configure SSH"))
			return
		}
		_, _ = runner(r.Context(), "systemctl", "daemon-reload") // the drop-in is ignored until reloaded
		if clearPassword {
			// sshd asks for no password any more once restarted below; the image's /etc/shadow comes back
			// and the hash goes.
			_, _ = runner(r.Context(), "sh", "-c", gen1UnbindShadow, "sh", "/etc/shadow")
			if err := os.Remove(shadowStore); err != nil && !errors.Is(err, os.ErrNotExist) {
				fail(w, http.StatusInternalServerError, errors.New("could not remove the root password"))
				return
			}
		}
	} else if deck && unit != gen1SSHUnit && (in.Port != nil || setPassword || in.Enabled != nil && *in.Enabled) {
		auth := ""
		if _, err := os.Stat(shadowStore); cfg.HasPassword && err == nil {
			if _, err := runner(r.Context(), "sh", "-c", `cmp -s "$1" "$2" || mount --bind "$1" "$2"`, "sh", shadowStore, "/etc/shadow"); err != nil {
				fail(w, http.StatusInternalServerError, errors.New("could not activate root password"))
				return
			}
			// Command-line options take precedence over stock 10-az0x.conf.
			auth = " -o PasswordAuthentication=yes -o PermitRootLogin=yes"
		}
		// No -h: boot-activate.sh binds this deck's own host key over the firmware's shared one, where the
		// stock config looks (#494). An -h key comes on top of the one the config names, and sshd offers
		// clients every key it holds.
		portDropIn := fmt.Sprintf("[Service]\nExecStart=\nExecStart=/usr/sbin/sshd -D -e -p %d%s\n", cfg.Port, auth)
		// read-only /etc (2nd-gen decks): /run is honoured by systemd until reboot
		if _, err := writeSSHDropIn(sshPortDropInPath, sshRunDropInPath, []byte(portDropIn)); err != nil {
			fail(w, http.StatusInternalServerError, errors.New("could not configure SSH"))
			return
		}
		_, _ = runner(r.Context(), "systemctl", "daemon-reload") // the drop-in is ignored until reloaded
	}

	if in.Enabled != nil {
		cfg.Enabled = *in.Enabled
	}
	if in.Enabled != nil && deck {
		if cfg.Enabled {
			if unit == gen1SSHUnit { // its mask is a runtime one (read-only /etc), see below
				_, _ = runner(r.Context(), "systemctl", "unmask", "--runtime", unit)
			}
			_, _ = runner(r.Context(), "systemctl", "unmask", unit)
			_, _ = runner(r.Context(), "systemctl", "restart", unit)
		} else {
			_, _ = runner(r.Context(), "systemctl", "stop", unit)
			if unit == gen1SSHUnit { // the prepare script's target would start it again
				_, _ = runner(r.Context(), "systemctl", "mask", "--runtime", unit)
			}
		}
	} else if (in.Port != nil || setPassword || clearPassword) && cfg.Enabled && deck {
		// Without a key the unit's start condition now fails: removing the password stops SSH (#46).
		_, _ = runner(r.Context(), "systemctl", "restart", unit)
	} else if setKey && cfg.Enabled && deck {
		// A first key lets the key-only unit start (ConditionFileNotEmpty); it
		// was saved but SSH never came up until the next boot (BH-GC2-9).
		_, _ = runner(r.Context(), "systemctl", "start", unit)
	}

	if err := s.saveSSHConfigLocked(cfg); err != nil {
		fail(w, http.StatusInternalServerError, errors.New("could not save ssh configuration"))
		return
	}

	respond(w, SSHStatusView{
		Enabled:          cfg.Enabled,
		Port:             cfg.Port,
		HasPassword:      cfg.HasPassword,
		HasAuthorizedKey: cfg.HasAuthorizedKey,
		Running:          sshRunning(r.Context(), runner),
		CanClearPassword: unit == gen1SSHUnit,
	})
}

// --------------------------------------------------------------------------
// Remote Mounts Management (#114)
// --------------------------------------------------------------------------

type RemoteMount struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Protocol   string `json:"protocol"` // "sftp", "smb", "webdav"
	Host       string `json:"host"`
	Port       int    `json:"port"`
	RemotePath string `json:"remotePath"`
	Username   string `json:"username,omitempty"`
	Password   string `json:"password,omitempty"`
	MountPoint string `json:"mountPoint"`
	Mounted    bool   `json:"mounted"`
	Enabled    bool   `json:"enabled"`
	Options    string `json:"options,omitempty"`
	Status     string `json:"status,omitempty"`
}

type RemoteMountView struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Protocol    string `json:"protocol"`
	Host        string `json:"host"`
	Port        int    `json:"port"`
	RemotePath  string `json:"remotePath"`
	Username    string `json:"username,omitempty"`
	HasPassword bool   `json:"hasPassword"`
	MountPoint  string `json:"mountPoint"`
	Mounted     bool   `json:"mounted"`
	Enabled     bool   `json:"enabled"`
	Options     string `json:"options,omitempty"`
	Status      string `json:"status,omitempty"`
}

func (s *Server) mountsConfigPath() string {
	if s.cfg.StateDir != "" {
		return filepath.Join(s.cfg.StateDir, "mounts.json")
	}
	return filepath.Join(s.uiDir(), "mounts.json")
}

func (s *Server) loadMountsLocked() []RemoteMount {
	var list []RemoteMount
	if b, err := os.ReadFile(s.mountsConfigPath()); err == nil {
		_ = json.Unmarshal(b, &list)
	}
	return list
}

func (s *Server) loadMounts() []RemoteMount {
	s.uiMu.Lock()
	defer s.uiMu.Unlock()
	return s.loadMountsLocked()
}

func (s *Server) saveMountsLocked(list []RemoteMount) error {
	return providers.SaveJSON(s.mountsConfigPath(), list)
}

func toMountView(m RemoteMount) RemoteMountView {
	return RemoteMountView{
		ID:          m.ID,
		Name:        m.Name,
		Protocol:    m.Protocol,
		Host:        m.Host,
		Port:        m.Port,
		RemotePath:  m.RemotePath,
		Username:    m.Username,
		HasPassword: m.Password != "",
		MountPoint:  m.MountPoint,
		Mounted:     m.Mounted,
		Enabled:     m.Enabled,
		Options:     m.Options,
		Status:      m.Status,
	}
}

var procFilesystems = "/proc/filesystems"
var mountLookPath = exec.LookPath

func kernelCIFS() bool {
	b, err := os.ReadFile(procFilesystems)
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		if len(f) > 0 && f[len(f)-1] == "cifs" {
			return true
		}
	}
	return false
}

func (m RemoteMount) smbURL() string {
	host := m.Host
	if m.Port > 0 {
		host = net.JoinHostPort(strings.Trim(host, "[]"), strconv.Itoa(m.Port))
	}
	return (&url.URL{Scheme: "smb", Host: host, Path: "/" + strings.TrimLeft(m.RemotePath, "/")}).String()
}

func (s *Server) validMountPoint(p string) bool {
	if strings.TrimSpace(p) == "" {
		return false
	}
	clean := filepath.Clean(p)
	root := filepath.Clean(s.mediaRoot())
	return filepath.Dir(clean) == root && plainName(filepath.Base(clean))
}

func sanitizeMountName(raw string) string {
	var b strings.Builder
	for _, r := range raw {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-.")
	if out == "" {
		return "share"
	}
	return out
}

func hasControlOrSpace(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool {
		return unicode.IsControl(r) || unicode.IsSpace(r)
	})
}

func validateMountCred(field, val string) error {
	if strings.ContainsAny(val, ",\r\n\x00") || strings.ContainsFunc(val, unicode.IsControl) {
		return fmt.Errorf("invalid %s: must not contain commas or control characters", field)
	}
	return nil
}

func validateMountHostIP(ctx context.Context, hostname string) error {
	h := strings.ToLower(strings.Trim(strings.TrimSpace(hostname), "[]"))
	if h == "" {
		return errors.New("host cannot be empty")
	}
	if !nasAllowLoopback.Load() && (h == "localhost" || strings.HasSuffix(h, ".localhost")) {
		return errors.New("invalid host: loopback address is not allowed")
	}
	if ip := net.ParseIP(h); ip != nil {
		if disallowedNASIP(ip) {
			return errors.New("invalid host: target address is not allowed")
		}
		return nil
	}
	if ctx != nil {
		lookupCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		if ips, err := net.DefaultResolver.LookupIPAddr(lookupCtx, h); err == nil {
			for _, ipa := range ips {
				if disallowedNASIP(ipa.IP) {
					return errors.New("invalid host: resolved address is not allowed")
				}
			}
		}
	}
	return nil
}

func validateMountHost(ctx context.Context, proto, host string) error {
	host = strings.TrimSpace(host)
	if host == "" {
		return errors.New("host cannot be empty")
	}
	if strings.HasPrefix(host, "-") || hasControlOrSpace(host) {
		return errors.New("invalid host")
	}
	switch strings.ToLower(proto) {
	case "webdav":
		rawURL := host
		if !strings.Contains(rawURL, "://") {
			rawURL = "http://" + rawURL
		}
		u, err := url.Parse(rawURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return errors.New("invalid WebDAV host")
		}
		if strings.HasPrefix(u.Hostname(), "-") {
			return errors.New("invalid WebDAV host")
		}
		return validateMountHostIP(ctx, u.Hostname())
	default:
		if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
			inner := host[1 : len(host)-1]
			if net.ParseIP(inner) == nil {
				return errors.New("invalid host")
			}
			return validateMountHostIP(ctx, inner)
		}
		if strings.ContainsAny(host, "/\\@:") {
			return errors.New("invalid host")
		}
		return validateMountHostIP(ctx, host)
	}
}

func validateMountFields(ctx context.Context, m RemoteMount) error {
	if err := validateMountHost(ctx, m.Protocol, m.Host); err != nil {
		return err
	}
	if strings.ContainsFunc(m.RemotePath, unicode.IsControl) || strings.HasPrefix(strings.TrimSpace(m.RemotePath), "-") {
		return errors.New("invalid remotePath")
	}
	if strings.HasPrefix(m.Username, "-") {
		return errors.New("invalid username")
	}
	if err := validateMountCred("username", m.Username); err != nil {
		return err
	}
	if err := validateMountCred("password", m.Password); err != nil {
		return err
	}
	if strings.ContainsFunc(m.Options, unicode.IsControl) {
		return errors.New("invalid mount options")
	}
	return nil
}

func (s *Server) mountRemote(ctx context.Context, m *RemoteMount) error {
	if !s.validMountPoint(m.MountPoint) {
		return errors.New("invalid mount point")
	}
	if err := validateMountFields(ctx, *m); err != nil {
		return err
	}
	mountPoint := filepath.Clean(m.MountPoint)
	if !filepath.IsAbs(mountPoint) || strings.Contains(mountPoint, "..") {
		return errors.New("invalid mount point")
	}
	runner := getSystemRunner()
	if err := os.MkdirAll(mountPoint, 0o755); err != nil {
		return err
	}

	switch strings.ToLower(m.Protocol) {
	case "sftp", "sshfs":
		if _, err := mountLookPath("sshfs"); err != nil {
			return errors.New("SFTP mount unavailable: sshfs is not installed on this deck")
		}
		portStr := "22"
		if m.Port > 0 {
			portStr = strconv.Itoa(m.Port)
		}
		target := fmt.Sprintf("%s:%s", m.Host, m.RemotePath)
		if m.Username != "" {
			target = fmt.Sprintf("%s@%s:%s", m.Username, m.Host, m.RemotePath)
		}
		args := []string{"-p", portStr, "-o", "reconnect,ServerAliveInterval=15", "--", target, m.MountPoint}
		if _, err := runner(ctx, "sshfs", args...); err != nil {
			return err
		}
	case "smb", "cifs":
		if !kernelCIFS() {
			m.Mounted = false
			ctx, cancel := context.WithTimeout(ctx, rbxProbeTime)
			defer cancel()
			c, err := smbclient.Dial(ctx, m.smbURL(), m.Username, m.Password, nil)
			if err != nil {
				return fmt.Errorf("SMB login/share verification failed: %w", err)
			}
			defer c.Close()
			if _, err := c.Session.ListSharenames(); err != nil {
				return fmt.Errorf("SMB share listing failed: %w", err)
			}
			m.Status = "SMB last verified when saved for userspace access; kernel CIFS unavailable, no filesystem mount"
			return nil
		}
		share := fmt.Sprintf("//%s/%s", m.Host, strings.TrimPrefix(m.RemotePath, "/"))
		opts := []string{"ro"}
		if m.Port > 0 {
			opts = append(opts, fmt.Sprintf("port=%d", m.Port))
		}
		if m.Username != "" || m.Password != "" {
			credDir := s.cfg.StateDir
			if credDir == "" {
				credDir = os.TempDir()
			}
			if err := os.MkdirAll(credDir, 0o700); err != nil {
				return err
			}
			cf, err := os.CreateTemp(credDir, ".cifs-cred-*")
			if err != nil {
				return err
			}
			credPath := cf.Name()
			defer os.Remove(credPath)
			if err := cf.Chmod(0o600); err != nil {
				_ = cf.Close()
				return err
			}
			var credBuf strings.Builder
			if m.Username != "" {
				credBuf.WriteString("username=")
				credBuf.WriteString(m.Username)
				credBuf.WriteByte('\n')
			}
			if m.Password != "" {
				credBuf.WriteString("password=")
				credBuf.WriteString(m.Password)
				credBuf.WriteByte('\n')
			}
			_, werr := cf.WriteString(credBuf.String())
			cerr := cf.Close()
			if werr != nil || cerr != nil {
				return errors.New("could not prepare CIFS credentials")
			}
			opts = append(opts, "credentials="+credPath)
		} else {
			opts = append(opts, "guest")
		}
		args := []string{"-t", "cifs", share, m.MountPoint, "-o", strings.Join(opts, ",")}
		if _, err := runner(ctx, "mount", args...); err != nil {
			return err
		}
	case "webdav":
		if _, err := mountLookPath("mount.davfs"); err != nil {
			return errors.New("WebDAV mount unavailable: mount.davfs is not installed; use the NAS source instead")
		}
		scheme := "http"
		if m.Port == 443 || strings.HasPrefix(m.Host, "https://") {
			scheme = "https"
		}
		cleanHost := strings.TrimPrefix(strings.TrimPrefix(m.Host, "http://"), "https://")
		urlStr := fmt.Sprintf("%s://%s", scheme, cleanHost)
		if m.Port > 0 && m.Port != 80 && m.Port != 443 && !strings.Contains(cleanHost, ":") {
			urlStr = fmt.Sprintf("%s://%s:%d", scheme, cleanHost, m.Port)
		}
		urlStr = fmt.Sprintf("%s/%s", strings.TrimSuffix(urlStr, "/"), strings.TrimPrefix(m.RemotePath, "/"))
		args := []string{"-t", "davfs", urlStr, m.MountPoint}
		if m.Username != "" && m.Password != "" {
			credDir := s.cfg.StateDir
			if credDir == "" {
				credDir = os.TempDir()
			}
			if err := os.MkdirAll(credDir, 0o700); err != nil {
				return err
			}
			sf, err := os.CreateTemp(credDir, ".davfs-secrets-*")
			if err != nil {
				return err
			}
			secretsPath := sf.Name()
			defer os.Remove(secretsPath)
			if err := sf.Chmod(0o600); err != nil {
				_ = sf.Close()
				return err
			}
			secLine := fmt.Sprintf("%s %s %s\n", davfsQuote(urlStr), davfsQuote(m.Username), davfsQuote(m.Password))
			_, swErr := sf.WriteString(secLine)
			scErr := sf.Close()
			if swErr != nil || scErr != nil {
				return errors.New("could not prepare WebDAV credentials")
			}

			cf, err := os.CreateTemp(credDir, ".davfs-conf-*")
			if err != nil {
				return err
			}
			confPath := cf.Name()
			defer os.Remove(confPath)
			if err := cf.Chmod(0o600); err != nil {
				_ = cf.Close()
				return err
			}
			confBody := fmt.Sprintf("secrets %s\nask_auth 0\n", secretsPath)
			_, cwErr := cf.WriteString(confBody)
			ccErr := cf.Close()
			if cwErr != nil || ccErr != nil {
				return errors.New("could not prepare WebDAV mount configuration")
			}
			args = append(args, "-o", "conf="+confPath)
		}
		if _, err := runner(ctx, "mount", args...); err != nil {
			return err
		}
	}
	m.Mounted = true
	return nil
}

// davfsQuote quotes a token for davfs2's secrets file, escaping backslashes and quotes.
func davfsQuote(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 2)
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '\\', '"':
			b.WriteByte('\\')
			b.WriteRune(r)
		case '\n', '\r':
			// control newlines are already rejected by mount validation; omit defensively
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

func (s *Server) unmountRemote(ctx context.Context, m *RemoteMount) error {
	if !s.validMountPoint(m.MountPoint) {
		return errors.New("invalid mount point")
	}
	runner := getSystemRunner()
	_, err := runner(ctx, "umount", m.MountPoint)
	if err == nil {
		m.Mounted = false
	}
	return err
}

// mountTarget is where a mount's credentials go: its protocol, the scheme of a WebDAV
// mount, its server, port and remote path (a trailing or doubled slash does not count).
func mountTarget(m RemoteMount) string {
	host := strings.ToLower(strings.TrimSpace(m.Host))
	scheme := ""
	if strings.EqualFold(m.Protocol, "webdav") {
		scheme = "http"
		if m.Port == 443 || strings.HasPrefix(host, "https://") {
			scheme = "https"
		}
	}
	host = strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(host, "http://"), "https://"), "/")
	return strings.Join([]string{strings.ToLower(m.Protocol), scheme, host, strconv.Itoa(m.Port), path.Clean("/" + strings.TrimSpace(m.RemotePath))}, "\x00")
}

// mountWebDAVURL is the address of a WebDAV mount.
func mountWebDAVURL(m RemoteMount) string {
	scheme := "http"
	if m.Port == 443 || strings.HasPrefix(m.Host, "https://") {
		scheme = "https"
	}
	cleanHost := strings.TrimPrefix(strings.TrimPrefix(m.Host, "http://"), "https://")
	urlStr := fmt.Sprintf("%s://%s", scheme, cleanHost)
	if m.Port > 0 && m.Port != 80 && m.Port != 443 && !strings.Contains(cleanHost, ":") {
		urlStr = fmt.Sprintf("%s://%s:%d", scheme, cleanHost, m.Port)
	}
	return fmt.Sprintf("%s/%s", strings.TrimSuffix(urlStr, "/"), strings.TrimPrefix(m.RemotePath, "/"))
}

func (s *Server) syncMountToNAS(m RemoteMount) {
	if strings.ToLower(m.Protocol) == "webdav" {
		urlStr := mountWebDAVURL(m)
		nasCfg := providers.NASConfig{
			Protocol: "webdav",
			URL:      urlStr,
			Username: m.Username,
			Password: m.Password,
			Enabled:  m.Enabled,
		}
		f, err := s.readNASFileLocked() // the server lists stay
		if err != nil {
			log.Printf("webui: mount not synced to the network sources: %v", err)
			return // a file that cannot be read is never overwritten
		}
		if nasTarget(nasCfg) != nasTarget(f.NASConfig) {
			f.Name = ""
		}
		f.NASConfig = nasCfg
		_ = s.saveNASFileLocked(&f)
	}
}

func (s *Server) handleMounts(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		s.handleMountsGet(w, r)
	case http.MethodPost:
		s.handleMountsPost(w, r)
	case http.MethodDelete:
		s.handleMountsDelete(w, r)
	default:
		fail(w, http.StatusMethodNotAllowed, errors.New("method not allowed"))
	}
}

func (s *Server) handleMountsGet(w http.ResponseWriter, r *http.Request) {
	list := s.loadMounts()
	views := make([]RemoteMountView, 0, len(list))
	for _, m := range list {
		// What is mounted now, not the flag saved when it was: nothing remounts a share after a
		// reboot, and a mount can drop (BH-GC2-14).
		m.Mounted = mountedAt(m.MountPoint)
		views = append(views, toMountView(m))
	}
	respond(w, views)
}

// mountedAt reports whether path is a mount point now. A var for the tests.
var mountedAt = func(path string) bool {
	b, err := os.ReadFile("/proc/self/mounts")
	if err != nil {
		return false
	}
	escaped := strings.NewReplacer(`\`, `\134`, " ", `\040`, "\t", `\011`, "\n", `\012`).Replace(filepath.Clean(path))
	for _, line := range strings.Split(string(b), "\n") {
		if f := strings.Fields(line); len(f) > 1 && f[1] == escaped {
			return true
		}
	}
	return false
}

func (s *Server) handleMountsPost(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID         string `json:"id"`
		Name       string `json:"name"`
		Protocol   string `json:"protocol"`
		Host       string `json:"host"`
		Port       int    `json:"port"`
		RemotePath string `json:"remotePath"`
		Username   string `json:"username"`
		Password   string `json:"password"`
		MountPoint string `json:"mountPoint"`
		Enabled    *bool  `json:"enabled"`
		Options    string `json:"options"`
	}

	r.Body = http.MaxBytesReader(w, r.Body, 16384)
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		fail(w, http.StatusBadRequest, errors.New("invalid JSON request"))
		return
	}

	proto := strings.ToLower(strings.TrimSpace(in.Protocol))
	if proto == "sshfs" {
		proto = "sftp"
	}
	if proto == "cifs" {
		proto = "smb"
	}
	if proto != "sftp" && proto != "smb" && proto != "webdav" {
		fail(w, http.StatusBadRequest, errors.New("invalid protocol: must be sftp, smb, or webdav"))
		return
	}

	host := strings.TrimSpace(in.Host)
	if err := validateMountHost(r.Context(), proto, host); err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}

	port := in.Port
	if port < 0 || port > 65535 {
		fail(w, http.StatusBadRequest, errors.New("invalid port: must be between 1 and 65535"))
		return
	}
	if port == 0 {
		switch proto {
		case "sftp":
			port = 22
		case "smb":
			port = 445
		case "webdav":
			if strings.HasPrefix(host, "https://") {
				port = 443
			} else {
				port = 80
			}
		}
	}

	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = fmt.Sprintf("%s-%s", proto, sanitizeMountName(host))
	}
	if !plainName(name) || strings.HasPrefix(name, "-") {
		fail(w, http.StatusBadRequest, errors.New("invalid mount name"))
		return
	}

	mountPoint := filepath.Join(s.mediaRoot(), name)
	if custom := strings.TrimSpace(in.MountPoint); custom != "" && filepath.Clean(custom) != filepath.Clean(mountPoint) {
		fail(w, http.StatusBadRequest, errors.New("custom mountPoint is not allowed"))
		return
	}

	pass := in.Password
	if pass == "***" {
		pass = ""
	}
	candidate := RemoteMount{
		Protocol:   proto,
		Host:       host,
		Port:       port,
		RemotePath: strings.TrimSpace(in.RemotePath),
		Username:   strings.TrimSpace(in.Username),
		Password:   pass,
		MountPoint: mountPoint,
		Options:    strings.TrimSpace(in.Options),
	}
	if err := validateMountFields(r.Context(), candidate); err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}

	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}

	s.uiMu.Lock()
	defer s.uiMu.Unlock()
	// A WebDAV mount is synced to nas.json: nothing changes when that cannot be read
	// (WebDAV round 4), so the two files never disagree.
	nf, nasErr := s.readNASFileLocked()
	if nasErr != nil && strings.EqualFold(proto, "webdav") {
		fail(w, http.StatusInternalServerError, errNASFile)
		return
	}
	defer s.resetNASIfMoved(nf.NASConfig)

	list := s.loadMountsLocked()
	id := in.ID
	if id == "" {
		id = providers.RandomID()
	}

	// Check if already exists
	var existingIdx = -1
	for i, m := range list {
		if m.ID == id || m.Name == name {
			existingIdx = i
			id = m.ID
			break
		}
	}

	m := RemoteMount{
		ID:         id,
		Name:       name,
		Protocol:   proto,
		Host:       host,
		Port:       port,
		RemotePath: candidate.RemotePath,
		Username:   candidate.Username,
		Password:   pass,
		MountPoint: mountPoint,
		Enabled:    enabled,
		Options:    candidate.Options,
	}
	// An empty or "***" password keeps the saved one only for the same server, port and
	// path (the rule of every other editor): a mount moved to another address never takes
	// the old one's password along, and neither does the NAS source it syncs to.
	if pass == "" && existingIdx >= 0 && mountTarget(list[existingIdx]) == mountTarget(m) {
		m.Password = list[existingIdx].Password
	}

	// BH-GC2-14: a share switched off is unmounted, a changed one is mounted afresh, and a mount
	// that fails is reported (the settings are kept) instead of answering 200 with mounted: true.
	if existingIdx >= 0 && mountedAt(list[existingIdx].MountPoint) {
		old := list[existingIdx]
		if err := s.unmountRemote(r.Context(), &old); err != nil {
			// Never stack another share on a busy mount or switch its NAS record.
			fail(w, http.StatusConflict, errors.New("could not unmount share; release it and retry"))
			return
		}
	}
	var mountErr error
	if enabled {
		mountErr = s.mountRemote(r.Context(), &m)
		if mountErr != nil {
			m.Status = mountErr.Error()
		}
	}

	if existingIdx >= 0 {
		list[existingIdx] = m
	} else {
		list = append(list, m)
	}

	if err := s.saveMountsLocked(list); err != nil {
		fail(w, http.StatusInternalServerError, errors.New("could not save mounts configuration"))
		return
	}

	// Synchronize to OmniSource NAS list
	s.syncMountToNAS(m)

	if mountErr != nil {
		fail(w, http.StatusBadGateway, fmt.Errorf("saved, but mounting %s failed: %w", m.Name, mountErr))
		return
	}
	respond(w, toMountView(m))
}

func (s *Server) handleMountsDelete(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" {
		id = r.URL.Query().Get("id")
	}
	if id == "" && r.Body != nil {
		var in struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		}
		r.Body = http.MaxBytesReader(w, r.Body, jsonBodyLimit)
		_ = json.NewDecoder(r.Body).Decode(&in)
		id = in.ID
		if id == "" {
			id = in.Name
		}
	}
	if id == "" {
		fail(w, http.StatusBadRequest, errors.New("mount id is required"))
		return
	}

	s.uiMu.Lock()
	defer s.uiMu.Unlock()
	nf, nasErr := s.readNASFileLocked()
	defer s.resetNASIfMoved(nf.NASConfig)

	list := s.loadMountsLocked()
	found := -1
	for i, m := range list {
		if m.ID == id || m.Name == id {
			found = i
			break
		}
	}
	if found < 0 {
		fail(w, http.StatusNotFound, errors.New("mount not found"))
		return
	}

	target := list[found]
	if nasErr != nil && strings.EqualFold(target.Protocol, "webdav") {
		fail(w, http.StatusInternalServerError, errNASFile) // its NAS source cannot be dropped: nothing changes
		return
	}
	// Keep the entry for retry on a busy mount. A userspace-only share
	// or one already gone after a reboot can still be forgotten.
	if err := s.unmountRemote(r.Context(), &target); err != nil && mountedAt(target.MountPoint) {
		fail(w, http.StatusConflict, errors.New("could not unmount share; release it and retry"))
		return
	}
	list = append(list[:found], list[found+1:]...)

	if err := s.saveMountsLocked(list); err != nil {
		fail(w, http.StatusInternalServerError, errors.New("could not save mounts configuration"))
		return
	}

	// Drop the OmniSource NAS credentials that belonged to the deleted WebDAV mount.
	if strings.ToLower(target.Protocol) == "webdav" {
		var left *RemoteMount
		for i := range list {
			if strings.ToLower(list[i].Protocol) == "webdav" {
				left = &list[i]
			}
		}
		if left != nil {
			s.syncMountToNAS(*left)
		} else if f, err := s.readNASFileLocked(); err == nil { // the server lists stay
			f.NASConfig, f.Name = providers.NASConfig{}, ""
			_ = s.saveNASFileLocked(&f)
		}
	}

	respond(w, map[string]any{"ok": true, "deleted": target.ID})
}
