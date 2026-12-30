package webui

import (
	"encoding/json"
	"fmt"
	"strings"
)

// dvsLogHeader says in the head of a downloaded log what arrives on each turntable input at this moment and what is read from it. A deck that stands beside
// its record is mostly a matter of that, and no line of the journal had it: a PRIME 4 owner sent four logs, and none could tell (#506). "" while DVS is off.
func dvsLogHeader() string {
	b, _ := readDVSStatus() // of a reader that is gone: no rate
	var st struct {
		Rate            int
		CaptureBound    bool
		CaptureRefused  string
		CaptureChannels []int
		Ch3, Missing    string
		RingDropped     int64
		Decks           []struct {
			Deck, Pair, CarrierHz       int
			Mode, Profile, Why          string
			Active, Signal, Locked      bool
			Swapped, NoPreamp, Turned   bool
			Speed, PositionMs, SignalDb float64
		}
	}
	if json.Unmarshal(b, &st) != nil || st.Rate == 0 {
		return ""
	}
	var out strings.Builder
	fmt.Fprintf(&out, "# dvs: rate=%d channels=", st.Rate)
	for i, c := range st.CaptureChannels {
		if i > 0 {
			out.WriteString(map[bool]string{true: "/", false: " "}[i%2 == 1])
		}
		fmt.Fprintf(&out, "%d", c)
	}
	for _, note := range [][2]string{{"refused", st.CaptureRefused}, {"ch3", st.Ch3}, {"missing", st.Missing}} {
		if note[1] != "" {
			fmt.Fprintf(&out, " %s=%s", note[0], sanitizeDiagField(note[1]))
		}
	}
	if !st.CaptureBound {
		out.WriteString(" input=closed")
	}
	if st.RingDropped != 0 {
		fmt.Fprintf(&out, " lost=%d", st.RingDropped)
	}
	for _, d := range st.Decks {
		if !d.Active || d.Deck < 1 || d.Deck > 4 {
			continue
		}
		fmt.Fprintf(&out, " | deck %d %s", d.Deck, sanitizeDiagField(d.Mode))
		if d.Pair >= 1 && d.Pair <= 4 {
			fmt.Fprintf(&out, " input %d/%d", 2*d.Pair-1, 2*d.Pair)
		}
		switch {
		case !d.Signal:
			out.WriteString(" silent")
		case d.Locked:
			fmt.Fprintf(&out, " %.0f dB reads %s at %.1f s speed %.3f", d.SignalDb, sanitizeDiagField(d.Profile), d.PositionMs/1000, d.Speed)
		case d.CarrierHz != 0:
			fmt.Fprintf(&out, " %.0f dB knows %s, no place", d.SignalDb, sanitizeDiagField(d.Profile))
		default:
			fmt.Fprintf(&out, " %.0f dB, no record recognised", d.SignalDb)
		}
		if d.Why != "" {
			fmt.Fprintf(&out, " why=%s", sanitizeDiagField(d.Why))
		}
		for _, f := range []struct {
			on   bool
			name string
		}{{d.Swapped, "swapped"}, {d.NoPreamp, "no-preamp"}, {d.Turned, "one-plug-turned"}} {
			if f.on {
				out.WriteString(" " + f.name)
			}
		}
	}
	out.WriteString("\n")
	return out.String()
}
