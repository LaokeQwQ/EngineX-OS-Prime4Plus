package analyzer

import (
	"fmt"
	"testing"

	"github.com/Cd1s/EngineX-OS/internal/testaudio"
)

// keyKind says how a detected key relates to the true one, in the MIREX key-detection sense.
type keyKind int

const (
	keyExact keyKind = iota
	keyFifth
	keyRelative
	keyParallel
	keyOther
)

var keyKindNames = [...]string{"exact", "fifth", "relative", "parallel", "other"}
var keyKindWeights = [...]float64{1, 0.5, 0.3, 0.2, 0}

func classifyKey(truthTonic int, truthMinor bool, gotTonic int, gotMinor bool) keyKind {
	switch {
	case truthTonic == gotTonic && truthMinor == gotMinor:
		return keyExact
	case truthMinor == gotMinor && ((gotTonic-truthTonic+12)%12 == 7 || (truthTonic-gotTonic+12)%12 == 7):
		return keyFifth
	case !truthMinor && gotMinor && gotTonic == (truthTonic+9)%12, truthMinor && !gotMinor && gotTonic == (truthTonic+3)%12:
		return keyRelative
	case truthTonic == gotTonic:
		return keyParallel
	}
	return keyOther
}

// engineKeyTonic reads an Engine Track.key id (0..23, fifths order, even major, odd the relative minor) as
// a tonic and a mode, the mapping KeyFromEngineID encodes.
func engineKeyTonic(id int) (tonic int, minor bool, ok bool) {
	if id < 0 || id > 23 {
		return 0, false, false
	}
	root := (7 * (id / 2)) % 12
	if id%2 == 1 {
		return (root + 9) % 12, true, true
	}
	return root, false, true
}

type keySummary struct {
	n      int
	counts [5]int
	score  float64
}

func (s *keySummary) add(k keyKind) {
	s.n++
	s.counts[k]++
	s.score += keyKindWeights[k]
}

func (s keySummary) String() string {
	return fmt.Sprintf("n=%d exact %d fifth %d relative %d parallel %d other %d | exact %.1f%% score %.3f", s.n,
		s.counts[keyExact], s.counts[keyFifth], s.counts[keyRelative], s.counts[keyParallel], s.counts[keyOther],
		100*float64(s.counts[keyExact])/float64(max(1, s.n)), s.score/float64(max(1, s.n)))
}

// keyTonicMinor is the inverse of keyFromRoot.
func keyTonicMinor(k Key) (int, bool) {
	t, m, _ := engineKeyTonic(k.EngineID)
	return t, m
}

type generatedKey struct {
	name          string
	tonic         int
	minor         bool
	variant       int
	engineKeyID   int
	haveEngineKey bool
}

func generatedKeys() []generatedKey {
	var out []generatedKey
	for tonic := 0; tonic < 12; tonic++ {
		for _, minor := range []bool{false, true} {
			for v := 0; v < referenceKeyVariants; v++ {
				out = append(out, generatedKey{name: referenceKeyName(tonic, minor, v), tonic: tonic, minor: minor, variant: v})
			}
		}
	}
	return out
}

// detectedKeyDefault is what Analyze's key detection says about a generated stereo track.
func detectedKeyDefault(l, r []float32) (int, bool, error) {
	mono := make([]float32, len(l))
	for i := range l {
		mono[i] = 0.5 * (l[i] + r[i])
	}
	tick := func(int) error { return nil }
	low, lowSR, err := decimate(mono, testaudio.StyleRate, analysisRate, tick)
	if err != nil {
		return 0, false, err
	}
	k, _, err := detectKey(low, lowSR, tick)
	if err != nil {
		return 0, false, err
	}
	tonic, minor := keyTonicMinor(k)
	return tonic, minor, nil
}

// Stock Engine 5.4.0, run in the real-Engine sandbox on 87 of these 120 generated tracks (2026-12-11, the
// lane report r5): 81 exact, 6 wrong (it answered C major), MIREX score 0.931.
const (
	engineGeneratedExact = 0.931
	engineGeneratedScore = 0.931
)

// TestKeyAccuracyFloor holds the key detector to the accuracy it was brought to in r5: on 120 generated
// progressions (24 keys x 5 compositions, see testaudio.Key) at least as accurate as stock Engine was on the
// same generator, and per composition not below the detector it replaced (which named a wrong key for the proof
// video's track: 11B where Engine says 8B). The old detector scored 86.7% exact, 0.890 on this set.
func TestKeyAccuracyFloor(t *testing.T) {
	keys := generatedKeys()
	got := make([][2]int, len(keys))
	errs := make(chan error, 4)
	workers := 4
	for w := 0; w < workers; w++ {
		go func(w int) {
			var first error
			for i := w; i < len(keys); i += workers {
				k := keys[i]
				l, r := testaudio.Key(k.tonic, k.minor, k.variant, referenceKeySeconds)
				tonic, minor, err := detectedKeyDefault(l, r)
				if err != nil && first == nil {
					first = fmt.Errorf("%s: %w", k.name, err)
				}
				got[i] = [2]int{tonic, map[bool]int{false: 0, true: 1}[minor]}
			}
			errs <- first
		}(w)
	}
	for w := 0; w < workers; w++ {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	var all keySummary
	var perVariant [referenceKeyVariants]keySummary
	for i, k := range keys {
		kind := classifyKey(k.tonic, k.minor, got[i][0], got[i][1] == 1)
		all.add(kind)
		perVariant[k.variant].add(kind)
		if kind != keyExact {
			t.Logf("%s: true %s%s, detected %s%s (%s)", k.name, pitchNames[k.tonic], map[bool]string{true: "m", false: ""}[k.minor],
				pitchNames[got[i][0]], map[bool]string{true: "m", false: ""}[got[i][1] == 1], keyKindNames[kind])
		}
	}
	t.Logf("%s", all)
	exact := float64(all.counts[keyExact]) / float64(all.n)
	score := all.score / float64(all.n)
	if exact < engineGeneratedExact || score < engineGeneratedScore {
		t.Errorf("key accuracy %.1f%% exact, score %.3f: below stock Engine's %.1f%% / %.3f on this generator", 100*exact, score, 100*engineGeneratedExact, engineGeneratedScore)
	}
	if exact < 0.95 || score < 0.975 {
		t.Errorf("key accuracy %.1f%% exact, score %.3f: below the r5 floor of 95%% / 0.975", 100*exact, score)
	}
	// Composition 3 (ii-V-I turnarounds, chromatic passing tones, +45 cents) is the hardest: the old
	// detector scored 0.58 exact there.
	if v3 := float64(perVariant[3].counts[keyExact]) / float64(perVariant[3].n); v3 < 0.85 {
		t.Errorf("composition 3 (turnarounds): %.1f%% exact, floor 85%%", 100*v3)
	}
}

// Several tracks at once, as the library analysis runs them: the test above does this over all keys, but the suite
// runner builds it without race detection.
func TestKeyDetectionOfSeveralTracksAtOnce(t *testing.T) {
	keys := generatedKeys()
	done := make(chan error, 4)
	for w := 0; w < 4; w++ {
		go func(k generatedKey) {
			l, r := testaudio.Key(k.tonic, k.minor, k.variant, referenceKeySeconds/4)
			_, _, err := detectedKeyDefault(l, r)
			done <- err
		}(keys[w*len(keys)/4])
	}
	for w := 0; w < 4; w++ {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
}
