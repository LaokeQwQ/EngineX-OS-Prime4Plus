package releasesig

import (
	"strings"

	"github.com/Cd1s/EngineX-OS/internal/lazyre"
	"github.com/Cd1s/EngineX-OS/internal/release"
)

// The deck's version comparison, shared with the installer so both decide "older" the same way.

var versionNumberRE = lazyre.New(`\d+`)

// NewerVersion uses the same update order as the leave/rollback path.
func NewerVersion(latest, current string) bool {
	return release.Newer(latest, current)
}

// TagOfVersion reports whether tag starts with the numbers of version.
func TagOfVersion(tag, version string) bool {
	t, v := versionNumberRE.FindAllString(tag, -1), versionNumberRE.FindAllString(version, -1)
	if len(v) == 0 || len(t) < len(v) {
		return false
	}
	for i := range v {
		if strings.TrimLeft(t[i], "0") != strings.TrimLeft(v[i], "0") {
			return false
		}
	}
	return true
}

// InstalledRelease is what a release tag is compared with: the newest tag of the installed
// version that the installed image or bundle carries, else the version. A same-version re-release
// (v5.3.0.4-r2) is newer than version 5.3.0.4 and must not be offered to itself. A tag of another
// version (a bundle downgraded by hand) is ignored.
func InstalledRelease(version string, tags []string) string {
	var best string
	for _, tag := range tags {
		if TagOfVersion(tag, version) && (best == "" || NewerVersion(tag, best)) {
			best = tag
		}
	}
	// A release tag is more precise than its plain version.txt. Consider all
	// matching tags first so an explicit stable tag wins over a stale preview.
	if NewerVersion(best, version) || release.PreviewOf(best, version) {
		return best
	}
	return version
}
