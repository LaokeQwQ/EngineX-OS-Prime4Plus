package mods

import (
	"os"
	"strings"
)

// A Mod script, official or community, starts with a clean environment built from this list, not
// with stream-sync's. stream-sync's environment holds what its own unit loads: /data/enginex/
// cloud.env (cloud credentials, EnvironmentFile=) and its Go runtime limits (GOMEMLIMIT=48MiB,
// GOGC=50); none of that may reach third-party code, and stream-sync's memory limit is no
// limit for a Mod. Only these names are copied, when stream-sync has them:
//
//	PATH, HOME, LANG, LC_ALL, LC_CTYPE, TZ, TMPDIR  the ordinary shell environment
//	ENGINEX_MOD_STATE                              where official helpers keep their PID file and
//	                                               settings (start.sh defaults to
//	                                               /data/enginex/mods-state; tests and sandboxes
//	                                               move it)
//
// and the launcher adds ENGINEX_MOD_ID, ENGINEX_MOD_DIR and ENGINEX_MOD_ACTION. The official Mods
// read nothing else from the environment when started this way (their other ENGINEX_* variables
// are developer overrides with built-in defaults). A Mod that wants Go runtime settings or other
// variables sets them itself in its own script.
var modEnvAllow = []string{"PATH", "HOME", "LANG", "LC_ALL", "LC_CTYPE", "TZ", "TMPDIR", "ENGINEX_MOD_STATE"}

const (
	modDefaultPath = "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"
	// A system service without User= has no HOME; /tmp is RAM-backed and writable on every deck.
	modDefaultHome = "/tmp"
)

// modScriptEnv returns the complete environment of a Mod lifecycle script.
func modScriptEnv(mod Mod, action string) []string {
	env := make([]string, 0, len(modEnvAllow)+3)
	have := map[string]bool{}
	for _, name := range modEnvAllow {
		if v, ok := os.LookupEnv(name); ok && !strings.ContainsRune(v, 0) {
			env = append(env, name+"="+v)
			have[name] = true
		}
	}
	if !have["PATH"] {
		env = append(env, "PATH="+modDefaultPath)
	}
	if !have["HOME"] {
		env = append(env, "HOME="+modDefaultHome)
	}
	return append(env, "ENGINEX_MOD_ID="+mod.ID, "ENGINEX_MOD_DIR="+mod.Dir, "ENGINEX_MOD_ACTION="+action)
}
