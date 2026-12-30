package webui

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/testfixture"
	"github.com/Cd1s/EngineX-OS/pkg/prolink"
)

// A CDJ is MASTER and plays at 128. Our deck has a song of 124 and SYNC on: it gets the CDJ's tempo and beat, in the Stock layout and in the
// 4-deck layout, and nothing at all with SYNC off or when the CDJ gives MASTER up.
func TestSyncOnOurDeckFollowsACDJ(t *testing.T) {
	t.Run("stock", func(t *testing.T) { syncBesideACDJ(t, false) })
	t.Run("four decks", func(t *testing.T) { syncBesideACDJ(t, true) })
}

func syncBesideACDJ(t *testing.T, four bool) {
	const leadBPM, track = 128.0, 124.0
	root := t.TempDir()
	testfixture.Export(t, root)
	lan := ownNet(t)
	at := func(port int) string { return lan.at(1, port) }
	cdj, err := net.ListenUDP("udp4", &net.UDPAddr{IP: lan.ip(2), Port: 50002})
	if err != nil {
		t.Fatal(err)
	}
	defer cdj.Close()
	s := New(Config{UIDir: t.TempDir(), StateDir: t.TempDir(), ProlinkExport: prolink.ExportConfig{Root: root, IP: lan.ip(1), MAC: net.HardwareAddr{2, 0, 0, 0, 6, 1}, Name: "EngineX SC6000",
		DBAddr: at(0), PortmapAddr: at(0), DiscoveryAddr: at(0), StatusAddr: at(0), BeatAddr: at(50001), AnnounceAddr: at(9), ProbeDuration: 20 * time.Millisecond}}, nil)
	defer endsWithin(t, 30*time.Second, "the service", s.Close)
	s.prolinkShareOn.Store(true)
	if err := s.prolinkExport.SetEnabled(true); err != nil {
		t.Fatal(err)
	}
	for until := time.Now().Add(3 * time.Second); s.prolinkExport.Status().Number == 0; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(until) {
			t.Fatal("no player number")
		}
	}
	st := s.prolinkExport.Status()
	discovery, _ := net.ResolveUDPAddr("udp4", st.DiscoveryAddress)
	status, _ := net.ResolveUDPAddr("udp4", st.StatusAddress)
	var master atomic.Bool
	master.Store(true)
	began := time.Now()
	leadAt := func(now time.Time) float64 { return now.Sub(began).Seconds() * leadBPM / 60 } // beats
	stop := make(chan struct{})
	var wg sync.WaitGroup
	defer func() { close(stop); wg.Wait() }()
	wg.Add(1)
	go func() {
		defer wg.Done()
		packet := func(kind byte, n, name int) []byte {
			b := make([]byte, n)
			copy(b, "Qspt1WmJOL")
			b[10] = kind
			copy(b[name:], "CDJ-3000")
			b[0x21] = 2
			return b
		}
		hello, says, beat := packet(6, 0x36, 12), packet(0x0a, 0x200, 11), packet(0x28, 0x60, 11)
		hello[0x24], hello[0x21] = 2, 3
		copy(hello[0x26:], []byte{2, 0, 0, 0, 6, 2})
		says[0x7b], says[0x9f] = 3, 0xff
		copy(says[0x7c:], "3.22")
		binary.BigEndian.PutUint32(says[0x8c:], 0x100000)
		binary.BigEndian.PutUint16(says[0x92:], leadBPM*100)
		binary.BigEndian.PutUint32(beat[0x54:], 0x100000)
		binary.BigEndian.PutUint16(beat[0x5a:], leadBPM*100)
		last := 0
		for i := 0; ; i++ {
			if i%20 == 0 {
				if says[0x89] = 0xc4; master.Load() {
					says[0x89] = 0xe4
				}
				_, _ = cdj.WriteToUDP(hello, discovery)
				_, _ = cdj.WriteToUDP(says, status)
			}
			if n := int(leadAt(time.Now())); n != last {
				last, beat[0x5c] = n, byte(n%4)+1
				_, _ = cdj.WriteToUDP(beat, &net.UDPAddr{IP: lan.ip(1), Port: 50001})
			}
			select {
			case <-stop:
				return
			case <-time.After(5 * time.Millisecond):
			}
		}
	}()

	// Our deck, as Engine plays it. The song's first beat is at 0.
	var ms, pitch float64
	at0, jumped, jumps := time.Now(), 0, 0
	run := func(now time.Time) {
		ms += now.Sub(at0).Seconds() * 1000 * (1 + pitch/100)
		at0 = now
	}
	plays := false
	report := func(syncTo int, alive bool) *followOrder {
		t.Helper()
		now := time.Now()
		run(now)
		w := httptest.NewRecorder()
		if alive {
			s.decksAlive(w, httptest.NewRequest("POST", "/v1/enginex/decks/alive", nil))
		} else {
			row := fmt.Sprintf(`[{"deck":1,"playing":%v,"master":true,"lead":true,"bpm":%f,"currentBpm":%f,"pitch":%f,"beat":%f,"positionMs":%f,"at":%d,"jumps":%d,"syncTo":%d,"masterPress":0}]`,
				plays, track, track*(1+pitch/100), pitch, math.Mod(ms*track/60000, 4), ms, now.UnixMilli(), jumps, syncTo)
			post := s.deckClockPost
			if four {
				post = s.decksPost
			}
			post(w, httptest.NewRequest("POST", "/v1/enginex/clock", strings.NewReader(row)))
		}
		if w.Code == http.StatusNoContent {
			return nil
		}
		var v struct{ Follow *followOrder }
		if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil || w.Code != 200 {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		return v.Follow
	}
	obey := func(o *followOrder) {
		now := time.Now()
		run(now)
		if pitch = o.Pitch; o.Jump != 0 && o.Jump != jumped {
			jumped = o.Jump
			jumps++
			ms = o.PositionMS + float64(now.UnixMilli()-o.At)*(1+pitch/100)
		}
	}
	off := func() float64 { // ms our deck is ahead of the CDJ's beat
		now := time.Now()
		run(now)
		d := math.Mod(ms*track/60000-leadAt(now), 1)
		return (d - math.Round(d)) * 60000 / leadBPM
	}

	for until := time.Now().Add(3 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if d := s.mergedDevices(); len(d) == 1 && d[0].Master {
			break
		} else if time.Now().After(until) {
			t.Fatalf("the CDJ is not MASTER here: %+v", d)
		}
	}
	report(0, false) // it stands, and the CDJ is MASTER already
	time.Sleep(300 * time.Millisecond)
	plays = true
	for until := time.Now().Add(700 * time.Millisecond); time.Now().Before(until); time.Sleep(100 * time.Millisecond) {
		if o := report(0, false); o != nil {
			t.Fatalf("SYNC is off, and the deck is told what to do: %+v", o)
		}
	}
	ms += 170 // surely beside the beat
	told := 0
	for until, i := time.Now().Add(9*time.Second), 0; time.Now().Before(until); i++ {
		if o := report(syncBeat, four && i%3 == 2); o != nil {
			if told++; o.Deck != 1 || o.Leads != "CDJ 2" {
				t.Fatalf("deck %d is told to follow %q", o.Deck, o.Leads)
			}
			obey(o)
		}
		time.Sleep(100 * time.Millisecond)
	}
	if told < 40 {
		t.Fatalf("told %d times what to do", told)
	}
	if bpm := track * (1 + pitch/100); math.Abs(bpm-leadBPM) > 1.6 {
		t.Errorf("our deck plays at %.2f beside a CDJ at %.0f", bpm, leadBPM)
	}
	sum := 0.0
	for range 10 {
		if o := report(syncBeat, false); o != nil {
			obey(o)
		}
		sum += off()
		time.Sleep(100 * time.Millisecond)
	}
	// What Engine says of its place in the Stock layout is heard linkSound later; the CDJ says its beat when it is heard.
	want := 0.0
	if !four {
		want = float64(linkSound.Milliseconds())
	}
	t.Logf("%.1f ms ahead of the CDJ's beat, %d jumps", sum/10, jumps)
	if math.Abs(sum/10-want) > 12 {
		t.Errorf("our deck is %.1f ms ahead of the CDJ's beat, %.0f expected", sum/10, want)
	}
	if jumps < 1 || jumps > 3 {
		t.Errorf("our deck jumped %d times", jumps)
	}
	// PLAY with SYNC on: on the beat at once, not after half a second beside it.
	plays = false
	run(time.Now())
	report(syncBeat, false)
	ms += 170
	time.Sleep(700 * time.Millisecond)
	at0, plays = time.Now(), true // it stood
	o := report(syncBeat, false)
	if o == nil {
		t.Fatal("PLAY with SYNC on, and nothing is said")
	}
	obey(o)
	if d := off(); math.Abs(d-want) > 15 {
		t.Errorf("PLAY with SYNC on: %.1f ms beside the CDJ's beat, %.0f expected; told %+v", d, want, o)
	}
	// Keep the page's last applied order across two fresh stream-sync followers.
	jumped = 0
	for restart := range 2 {
		time.Sleep(20 * time.Millisecond) // separate service starts on the clock
		s.shadow.mu.Lock()
		s.shadow.follow = linkFollow{}
		s.shadow.mu.Unlock()
		at0 = time.Now()
		ms = (leadAt(at0) + .32) * 60000 / track
		order := report(syncBeat, false)
		if order == nil || order.Jump == 0 {
			t.Fatalf("service run %d sent no first jump: %+v", restart, order)
		}
		last, n := jumped, jumps
		obey(order)
		obey(order) // a second copy of this actual order must not move the song again
		if jumps != n+1 {
			t.Fatalf("service run %d sent jump %d after the page last applied %d; applied %d times, want 1", restart, order.Jump, last, jumps-n)
		}
	}
	// Without the CDJ's MASTER the deck is on its own again, at the CDJ's tempo.
	ms -= 20
	for until := time.Now().Add(3 * time.Second); time.Now().Before(until) && math.Abs(track*(1+pitch/100)-leadBPM) < 0.01; time.Sleep(100 * time.Millisecond) {
		if o := report(syncBeat, false); o != nil {
			obey(o)
		}
	}
	if math.Abs(track*(1+pitch/100)-leadBPM) < 0.01 {
		t.Errorf("our deck was put 20 ms beside the beat, and nothing brings it back: %.3f %%", pitch)
	}
	master.Store(false)
	time.Sleep(300 * time.Millisecond)
	if o := report(syncBeat, false); o == nil || o.Leads != "" {
		t.Errorf("the CDJ is gone, and our deck keeps the tempo that was there to bring its beat back: %+v", o)
	} else if obey(o); math.Abs(track*(1+pitch/100)-leadBPM) > 0.001 {
		t.Errorf("the CDJ is gone, and our deck plays at %.3f", track*(1+pitch/100))
	}
	if o := report(syncBeat, false); o != nil {
		t.Errorf("the CDJ has given MASTER up, and our deck still follows it: %+v", o)
	}
}
