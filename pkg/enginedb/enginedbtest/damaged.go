// Package enginedbtest has what the tests of Engine's library fields share: one valid PerformanceData row and the ways such a
// row arrives damaged (a converter that writes a wrong count, a cut field, a bad card). Every reader of these fields is
// tried with all of them; tools/shadow-twin/check_damaged_library.py puts the same ones in front of the real Engine.
package enginedbtest

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"io"
	"math"

	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
)

// The columns of PerformanceData a Field stands for.
const (
	Beats    = "beatData"
	Cues     = "quickCues"
	Loops    = "loops"
	Overview = "overviewWaveFormData"
	Track    = "trackData"
)

// Field is the good row with one column damaged.
type Field struct {
	Name, Column string
	Row          enginedb.Performance
}

func unz(blob []byte) []byte {
	z, err := zlib.NewReader(bytes.NewReader(blob[4:]))
	if err != nil {
		panic(err)
	}
	raw, err := io.ReadAll(z)
	if err != nil {
		panic(err)
	}
	return raw
}

// Pack is Qt's qCompress of raw.
func Pack(raw []byte) []byte {
	var out bytes.Buffer
	_ = binary.Write(&out, binary.BigEndian, uint32(len(raw)))
	z := zlib.NewWriter(&out)
	_, _ = z.Write(raw)
	_ = z.Close()
	return out.Bytes()
}

func be(n uint64) []byte { return binary.BigEndian.AppendUint64(nil, n) }

func beFloat(v float64) []byte { return be(math.Float64bits(v)) }

func leFloat(v float64) []byte { return binary.LittleEndian.AppendUint64(nil, math.Float64bits(v)) }

func join(parts ...[]byte) []byte { return bytes.Join(parts, nil) }

// beat is beatData with other counts or other markers. A negative count keeps the true one.
func beat(blob []byte, n1, n2 int64, edit func([]byte)) []byte {
	raw := unz(blob)
	c1 := int(binary.BigEndian.Uint64(raw[17:]))
	at := 25 + 24*c1
	c2 := int(binary.BigEndian.Uint64(raw[at:]))
	g1, g2 := bytes.Clone(raw[25:at]), bytes.Clone(raw[at+8:at+8+24*c2])
	if edit != nil {
		edit(g1)
		edit(g2)
	}
	if n1 < 0 {
		n1 = int64(c1)
	}
	if n2 < 0 {
		n2 = int64(c2)
	}
	return Pack(join(raw[:17], be(uint64(n1)), g1, be(uint64(n2)), g2, raw[at+8+24*c2:]))
}

func markers(at int, value []byte) func([]byte) {
	return func(g []byte) {
		for i := at; i+len(value) <= len(g); i += 24 {
			copy(g[i:], value)
		}
	}
}

// All returns every damaged form of good, which must be a row with beats, hot cues, a main cue and a loop.
func All(good enginedb.Performance) []Field {
	var out []Field
	add := func(name, column string, blob []byte) {
		row := good
		switch column {
		case Beats:
			row.Beats = blob
		case Cues:
			row.QuickCues = blob
		case Loops:
			row.Loops = blob
		case Overview:
			row.Overview = blob
		case Track:
			row.TrackData = blob
		}
		out = append(out, Field{name, column, row})
	}

	b := unz(good.Beats)
	cut := 25 + 24*int(binary.BigEndian.Uint64(b[17:])) + 8 + 30
	add("count-more", Beats, beat(good.Beats, -1, 1000, nil))
	add("count-2e30", Beats, beat(good.Beats, -1, 1<<30, nil))
	add("count-high", Beats, beat(good.Beats, -1, 1<<32|1, nil))
	add("first-high", Beats, beat(good.Beats, 1<<32, -1, nil))
	add("count-max", Beats, beat(good.Beats, math.MaxInt64, -1, nil))
	add("zero-data", Beats, beat(good.Beats, 0, -1, nil))
	add("zero-both", Beats, beat(good.Beats, 0, 0, nil))
	add("two-extra", Beats, Pack(join(b[:17], []byte{0, 0}, b[17:])))
	add("cut", Beats, Pack(b[:len(b)-7]))
	add("cut-grid", Beats, Pack(b[:cut]))
	add("nan", Beats, beat(good.Beats, -1, -1, markers(0, leFloat(math.NaN()))))
	add("huge-pos", Beats, beat(good.Beats, -1, -1, markers(0, leFloat(-1e300))))
	add("not-rising", Beats, beat(good.Beats, -1, -1, markers(0, leFloat(0))))
	add("same-beat", Beats, beat(good.Beats, -1, -1, markers(8, make([]byte, 8))))
	add("far-beats", Beats, beat(good.Beats, -1, -1, func(g []byte) {
		for i := 0; i+24 <= len(g); i += 24 {
			binary.LittleEndian.PutUint64(g[i+8:], uint64(i)*(1<<50))
		}
	}))
	add("empty", Beats, []byte{})
	add("one-byte", Beats, []byte{0})
	add("blob-half", Beats, good.Beats[:len(good.Beats)/2])
	add("length-huge", Beats, join([]byte{0xff, 0xff, 0xff, 0xff}, good.Beats[4:]))

	q := unz(good.QuickCues)
	label := int(q[8])
	add("count-9", Cues, Pack(join(be(9), q[8:])))
	add("count-0", Cues, Pack(join(be(0), q[8:])))
	add("count-7", Cues, Pack(join(be(7), q[8:])))
	add("count-high", Cues, Pack(join(be(1<<32|8), q[8:])))
	add("count-max", Cues, Pack(join(be(math.MaxUint64), q[8:])))
	add("cut", Cues, Pack(q[:len(q)/2]))
	add("label-255", Cues, Pack(join(q[:8], []byte{255}, q[9:])))
	add("nan", Cues, Pack(join(q[:9+label], beFloat(math.NaN()), q[17+label:len(q)-17], beFloat(math.NaN()), q[len(q)-9:])))
	add("huge", Cues, Pack(join(q[:9+label], beFloat(1e308), q[17+label:])))
	add("inf", Cues, Pack(join(q[:9+label], beFloat(math.Inf(1)), q[17+label:])))
	add("empty", Cues, []byte{})
	add("one-byte", Cues, []byte{0})
	add("blob-half", Cues, good.QuickCues[:len(good.QuickCues)/2])
	add("length-huge", Cues, join([]byte{0xff, 0xff, 0xff, 0xff}, good.QuickCues[4:]))

	l := good.Loops
	count := func(n uint64) []byte { return join(binary.LittleEndian.AppendUint64(nil, n), l[8:]) }
	add("count-64", Loops, count(64))
	add("count-0", Loops, count(0))
	add("count-7", Loops, count(7))
	add("count-high", Loops, count(1<<32|8))
	add("count-max", Loops, count(math.MaxUint64))
	add("cut", Loops, bytes.Clone(l[:len(l)/2]))
	add("label-255", Loops, join(l[:8], []byte{255}, l[9:]))
	add("nan", Loops, join(l[:9+int(l[8])], leFloat(math.NaN()), leFloat(math.NaN()), []byte{1, 1}, l[9+int(l[8])+18:]))
	add("empty", Loops, []byte{})
	add("one-byte", Loops, []byte{8})

	o := unz(good.Overview)
	two := func(a, b uint64) []byte { return Pack(join(be(a), be(b), o[16:])) }
	add("count-2e30", Overview, two(1<<30, 1<<30))
	add("count-more", Overview, two(2024, 2024))
	add("count-high", Overview, two(1<<32|1024, 1<<32|1024))
	add("count-max", Overview, two(math.MaxUint64, math.MaxUint64))
	add("first-only", Overview, two(1<<30, 1024))
	add("count-0", Overview, two(0, 1024))
	add("cut", Overview, Pack(o[:len(o)/2]))
	add("empty", Overview, []byte{})
	add("one-byte", Overview, []byte{0})

	t := unz(good.TrackData)
	add("empty", Track, []byte{})
	add("cut", Track, Pack(t[:10]))
	add("samples-0", Track, Pack(join(t[:8], be(0), t[16:])))
	add("samples-huge", Track, Pack(join(t[:8], be(1<<62-1), t[16:])))
	add("rate-nan", Track, Pack(join(beFloat(math.NaN()), t[8:])))
	return out
}
