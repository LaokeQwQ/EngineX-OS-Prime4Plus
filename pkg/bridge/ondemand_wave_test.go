package bridge

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
	"github.com/Cd1s/EngineX-OS/pkg/rbstate"
)

// The detail waveform comes from the .2EX (PWV7), or from the .EXT (PWV5) where rekordbox 5 wrote no .2EX.
func TestOnDemandWave(t *testing.T) {
	ctx := context.Background()
	stick, tr, _ := piecesStick(t)
	req := OnDemandRequest{Mount: stick, EnginePath: "../" + tr.Rel}
	b := NewOnDemandBuilder()
	w, err := b.Wave(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if want := []byte{26, 46, 64, 102, 116, 128, 179, 185, 191, 255, 255, 255}; !bytes.Equal(w.Bands, want) {
		t.Fatalf("bands %v, want each band stretched to its own highest entry: %v", w.Bands, want)
	}
	raw := w.Encode()
	f := func(at int) float64 { return math.Float64frombits(binary.LittleEndian.Uint64(raw[at:])) }
	if string(raw[:5]) != "RBXW1" || binary.LittleEndian.Uint32(raw[5:]) != 4 || f(9) != 150 || f(17) != 44100 || f(25) != -float64(w.Offset) ||
		f(33) != w.Peaks[0] || f(49) != w.Peaks[2] || !bytes.Equal(raw[57:], w.Bands) {
		t.Fatalf("reply % x", raw)
	}
	// PWV7 says how loud the track is: the peaks are the ones its row gets.
	res, err := b.Build(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	perf, err := rbstate.DecodePerf(res.RBXA1)
	if err != nil {
		t.Fatal(err)
	}
	track, err := enginedb.QUncompress(perf.TrackData, 4096)
	if err != nil {
		t.Fatal(err)
	}
	for c, p := range w.Peaks {
		if row := math.Float64frombits(binary.BigEndian.Uint64(track[20+8*c:])); row != p || p <= 0 {
			t.Fatalf("band %d: peak %v, the row's %v", c, p, row)
		}
	}
	if err := os.Remove(filepath.Join(stick, "PIONEER/USBANLZ/P001/ANLZ0000.2EX")); err != nil {
		t.Fatal(err)
	}
	if w, err = b.Wave(ctx, req); err != nil || len(w.Bands) != 12 || w.Peaks != [3]float64{0.68, 0.40, 0.18} {
		t.Fatalf("without a .2EX: %+v, %v", w, err)
	}
	if err := os.Remove(filepath.Join(stick, "PIONEER/USBANLZ/P001/ANLZ0000.EXT")); err != nil {
		t.Fatal(err)
	}
	if _, err = b.Wave(ctx, req); !errors.Is(err, ErrOnDemandDegraded) {
		t.Fatalf("without any detail waveform: %v", err)
	}
}

// Two linked players with shadow decks ask one stick for many detail waveforms at a time. However slow they are, the row of a
// load, which has the cues, does not wait behind them.
func TestWaveformsDoNotHoldUpALoadsCues(t *testing.T) {
	stick, tr, _ := piecesStick(t)
	reading := make(chan struct{}, 8)
	slow := make(chan struct{})
	old := loadOnDemandBuildHook()
	t.Cleanup(func() { storeOnDemandBuildHook(old) })
	storeOnDemandBuildHook(func(ctx context.Context, stage, _ string) error {
		if stage != "wave" {
			return nil
		}
		reading <- struct{}{}
		select {
		case <-slow:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	})
	b := NewOnDemandBuilder()
	req := OnDemandRequest{Mount: stick, EnginePath: "../" + tr.Rel}
	waves := make(chan error, 8)
	for range cap(waves) {
		go func() { _, err := b.Wave(context.Background(), req); waves <- err }()
	}
	for range onDemandVolumeConcurrency {
		<-reading
	}
	ctx, cancel := context.WithTimeout(context.Background(), 750*time.Millisecond)
	defer cancel()
	if _, err := b.Build(ctx, req); err != nil {
		t.Errorf("the row of a load waits behind the pictures: %v", err)
	}
	if n := len(reading); n != 0 {
		t.Errorf("%d waveforms more than %d at a time are read from one stick", n, onDemandVolumeConcurrency)
	}
	close(slow)
	for range cap(waves) {
		if err := <-waves; err != nil {
			t.Errorf("waveform: %v", err)
		}
	}
}
