package webui

import (
	"bytes"
	"context"
	"runtime/pprof"
	"strconv"
	"strings"
	"testing"
	"time"
)

// labelledGoroutines returns the stacks of the goroutines that carry the pprof label key=value, and how many there are. A goroutine
// gets its creator's labels, so these are the ones started under the label and everything they started.
func labelledGoroutines(t *testing.T, key, value string) (int, string) {
	t.Helper()
	var all bytes.Buffer
	if err := pprof.Lookup("goroutine").WriteTo(&all, 1); err != nil {
		t.Fatal(err)
	}
	label := strconv.Quote(key) + ":" + strconv.Quote(value)
	n, stacks := 0, []string{}
	for _, g := range strings.Split(all.String(), "\n\n") {
		if !strings.Contains(g, label) {
			continue
		}
		// The block begins "<count> @ <addresses>"; the first one follows the profile's title line.
		for _, line := range strings.Split(g, "\n") {
			if count, _, ok := strings.Cut(line, " @"); ok {
				c, err := strconv.Atoi(count)
				if err != nil {
					t.Fatalf("goroutine profile: %q", line)
				}
				n += c
				break
			}
		}
		stacks = append(stacks, g)
	}
	return n, strings.Join(stacks, "\n\n")
}

// BH-GC2-16: Server.Close left this server's Broadcaster running (worker and beacon goroutines,
// sockets) and its entries in the package maps.
func TestServerCloseStopsItsBroadcaster(t *testing.T) {
	// Only what this server starts is looked at. A count of all goroutines also saw the ones of the package's other tests come and
	// go, and failed by chance ("109 goroutines after Close, 108 before").
	const key = "enginex-close-test"
	value := t.TempDir()
	var s *Server
	pprof.Do(context.Background(), pprof.Labels(key, value), func(context.Context) {
		s = New(Config{StateDir: t.TempDir(), UIDir: t.TempDir()}, nil)
		if err := s.SetBroadcastEnabled(true); err != nil {
			t.Fatal(err)
		}
		s.usbAudioManager()
		s.RegisterBroadcastRoutes()
	})
	if _, stacks := labelledGoroutines(t, key, value); !strings.Contains(stacks, "/pkg/broadcast.") {
		t.Fatal("the broadcaster started no goroutine; the test cannot see a leak")
	}
	s.Close()
	for _, m := range []interface{ Load(any) (any, bool) }{&broadcasters, &usbAudioManagers, &broadcastRoutesRegistered} {
		if _, ok := m.Load(s); ok {
			t.Fatal("a closed server is still in a package map")
		}
	}
	// A goroutine Close told to stop may still be on its way out.
	n, stacks := labelledGoroutines(t, key, value)
	for deadline := time.Now().Add(30 * time.Second); n > 0 && time.Now().Before(deadline); n, stacks = labelledGoroutines(t, key, value) {
		time.Sleep(20 * time.Millisecond)
	}
	if n > 0 {
		t.Fatalf("%d goroutines of this server after Close:\n%s", n, stacks)
	}
}
