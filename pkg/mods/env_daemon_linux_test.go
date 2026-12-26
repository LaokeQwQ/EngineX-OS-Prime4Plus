//go:build linux

package mods

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// readEnvFile parses `env` output into a map.
func readEnvFile(t *testing.T, path string) map[string]string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("the Mod script did not run: %v", err)
	}
	env := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if k, v, ok := strings.Cut(line, "="); ok {
			env[k] = v
		}
	}
	return env
}

// stream-sync loads /data/enginex/cloud.env (cloud credentials) and its own Go limits into its
// environment, and Mod scripts used to inherit all of it. A Mod script, community Mods included,
// must start with a clean environment: only the documented allowlist plus the launcher's
// ENGINEX_MOD_* variables, never a cloud credential or stream-sync's GOMEMLIMIT / GOGC.
func TestModScriptGetsNoCloudCredentialsOrStreamSyncLimits(t *testing.T) {
	// As stream-sync's unit gives them: EnvironmentFile=-/data/enginex/cloud.env and Environment=.
	t.Setenv("ENGINEX_CLOUD_TOKEN", "secret-from-cloud-env")
	t.Setenv("WEBDAV_PASSWORD", "secret-from-cloud-env")
	t.Setenv("GOMEMLIMIT", "48MiB")
	t.Setenv("GOGC", "50")
	t.Setenv("LANG", "C.UTF-8")

	dir := t.TempDir()
	out := filepath.Join(dir, "env.txt")
	if err := os.WriteFile(filepath.Join(dir, "start.sh"), []byte("#!/bin/sh\nenv > "+out+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := (&Manager{}).lifecycle(Mod{ID: "probe-mod", Dir: dir, Script: "start.sh"}, "start"); err != nil {
		t.Fatal(err)
	}
	env := readEnvFile(t, out)
	for _, leaked := range []string{"ENGINEX_CLOUD_TOKEN", "WEBDAV_PASSWORD", "GOMEMLIMIT", "GOGC"} {
		if _, ok := env[leaked]; ok {
			t.Fatalf("%s from stream-sync's environment reached the Mod script", leaked)
		}
	}
	for k, v := range env {
		if strings.Contains(v, "secret-from-cloud-env") {
			t.Fatalf("a cloud credential reached the Mod script as %s", k)
		}
	}
	want := map[string]string{"LANG": "C.UTF-8", "ENGINEX_MOD_ID": "probe-mod", "ENGINEX_MOD_DIR": dir, "ENGINEX_MOD_ACTION": "start"}
	for k, v := range want {
		if env[k] != v {
			t.Fatalf("%s = %q, want %q (env %v)", k, env[k], v, env)
		}
	}
	if env["PATH"] == "" || env["HOME"] == "" {
		t.Fatalf("PATH and HOME must be set: %v", env)
	}
	// Nothing outside the allowlist, the launcher's variables and what sh sets itself.
	allowed := map[string]bool{"PATH": true, "HOME": true, "LANG": true, "LC_ALL": true, "LC_CTYPE": true, "TZ": true,
		"TMPDIR": true, "ENGINEX_MOD_STATE": true, "ENGINEX_MOD_ID": true, "ENGINEX_MOD_DIR": true, "ENGINEX_MOD_ACTION": true,
		"PWD": true, "OLDPWD": true, "SHLVL": true, "_": true}
	for k := range env {
		if !allowed[k] {
			t.Fatalf("variable %s outside the allowlist reached the Mod script", k)
		}
	}
}
