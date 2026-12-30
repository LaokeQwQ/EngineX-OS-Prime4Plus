// Package release compares EngineX OS versions and release tags, for the deck's updater and
// EngineX-Installer alike.
package release

import (
	"strings"

	"github.com/Cd1s/EngineX-OS/internal/lazyre"
)

var numberRE = lazyre.New(`\d+`)

const dottedVersion = `[0-9]+(?:\.[0-9]+)*`

var plainRE = lazyre.New(`^v?` + dottedVersion + `$`)
var previewRE = lazyre.New(`^v?(` + dottedVersion + `)-(alpha|beta|rc)(?:[.-]?([0-9]+))?(?:-dirty)?$`)

// PreviewOf reports whether tag is a prerelease of the plain version marker.
// Installed images can carry a final-looking version.txt and a separate beta tag.
func PreviewOf(tag, version string) bool {
	m := previewRE.FindStringSubmatch(strings.TrimSpace(tag))
	version = strings.TrimSuffix(strings.TrimSpace(version), "-dirty")
	return m != nil && plainRE.MatchString(version) && compareNumbers(numberRE.FindAllString(m[1], -1), numberRE.FindAllString(version, -1)) == 0
}

// Newer compares numeric release components, without machine-width overflow.
// For equal bases, alpha < beta < rc < final. Re-release and legacy custom
// suffixes retain their previous numeric ordering. Unknown is incomparable.
func Newer(latest, current string) bool {
	lp, cp := previewRE.FindStringSubmatch(strings.TrimSpace(latest)), previewRE.FindStringSubmatch(strings.TrimSpace(current))
	if lp != nil {
		latest = lp[1]
	}
	if cp != nil {
		current = cp[1]
	}
	l, c := numberRE.FindAllString(latest, -1), numberRE.FindAllString(current, -1)
	if len(l) == 0 || len(c) == 0 {
		return false
	}
	if d := compareNumbers(l, c); d != 0 {
		return d > 0
	}
	if lp == nil || cp == nil {
		return lp == nil && cp != nil
	}
	if lp[2] != cp[2] {
		return lp[2] > cp[2] // alpha, beta, rc (in this order)
	}
	return compareNumbers([]string{lp[3]}, []string{cp[3]}) > 0
}

func compareNumbers(l, c []string) int {
	for i := 0; i < len(l) && i < len(c); i++ {
		a, b := strings.TrimLeft(l[i], "0"), strings.TrimLeft(c[i], "0")
		if len(a) != len(b) {
			return len(a) - len(b)
		}
		if a != b {
			return strings.Compare(a, b)
		}
	}
	return len(l) - len(c)
}

// Of is what a release is compared by: its tag when that belongs to its version (a re-release,
// v5.3.0.4-r4), else the version.
func Of(version, tag string) string {
	version, tag = strings.TrimSpace(version), strings.TrimSpace(tag)
	t, v := numberRE.FindAllString(tag, -1), numberRE.FindAllString(version, -1)
	if len(v) == 0 || len(t) < len(v) {
		return version
	}
	for i := range v {
		if strings.TrimLeft(t[i], "0") != strings.TrimLeft(v[i], "0") {
			return version
		}
	}
	return tag
}

// Older reports whether the target release is older than the installed one (#234): then the
// installed release leaves (its own units out of /run) and the deck reboots, instead of running
// the older release's activation in place. Unknown versions are never older.
func Older(installedVersion, installedTag, targetVersion, targetTag string) bool {
	return Newer(Of(installedVersion, installedTag), Of(targetVersion, targetTag))
}
