package webui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// Real deck, an SC5000 behind a Wi-Fi repeater by cable and by Wi-Fi, a kit that set the
// ARP settings only before it put the cable first: at one boot of six Wi-Fi had its
// address 5 s before the route guard's next pass, eth0 and wlan0 asked and answered for
// each other's address until then, and 11 s after the pass Engine logged "online check
// failed Timeout was reached" and disconnected Wi-Fi. At the next boot that wait was
// 1.3 s and Wi-Fi stayed. stream-sync is up about 9 s before connman has an address on
// either interface, so the settings are there before any address is.
func TestEth0AndWiFiSpeakForTheirOwnAddressBeforeEitherHasOne(t *testing.T) {
	dir := t.TempDir()
	conf, table, calls := filepath.Join(dir, "conf"), filepath.Join(dir, "table"), filepath.Join(dir, "calls")
	settings := []string{"eth0/arp_announce", "wlan0/arp_announce", "eth0/arp_ignore", "wlan0/arp_ignore"}
	stock := func(root string, devs ...string) {
		for _, dev := range devs {
			os.MkdirAll(filepath.Join(root, dev), 0o755)
			for _, name := range []string{"arp_announce", "arp_ignore"} {
				os.WriteFile(filepath.Join(root, dev, name), []byte("0\n"), 0o644)
			}
		}
	}
	now := func(names ...string) string {
		var got []string
		for _, name := range names {
			b, _ := os.ReadFile(filepath.Join(conf, name))
			got = append(got, strings.TrimSpace(string(b)))
		}
		return strings.Join(got, " ")
	}
	// ip: prints the table, and records every change with what the two interfaces ask with
	// and answer for at that moment.
	script := "#!/bin/sh\nif [ \"$2\" = show ]; then cat '" + table + "'; exit; fi\ncd '" + conf + "'\n" +
		"echo \"$* | $(for f in " + strings.Join(settings, " ") + "; do printf '%s ' \"$(cat $f)\"; done)\" >> '" + calls + "'\n"
	if err := os.WriteFile(filepath.Join(dir, "ip"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	if err := guardHostCommand("ip"); err != nil {
		t.Fatal(err)
	}
	start := func() (stop func()) {
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() { defer close(done); guardRoutes(ctx, conf, 5*time.Millisecond) }()
		stop = func() { cancel(); <-done }
		t.Cleanup(stop) // after a failed check too: never left running once PATH is the host's again
		return stop
	}
	within := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(3 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
			if time.Now().After(end) {
				b, _ := os.ReadFile(calls)
				t.Fatalf("%s: arp_announce and arp_ignore of eth0 and wlan0 are %q, not 2 2 1 1\n%s", what, now(settings...), b)
			}
		}
	}

	// A boot: both interfaces are there, neither has an address or a route yet.
	stock(conf, "lo", "eth0", "wlan0")
	os.WriteFile(table, nil, 0o644)
	stop := start()
	within("before either interface has an address", func() bool { return now(settings...) == "2 2 1 1" })
	if b, _ := os.ReadFile(calls); len(b) != 0 || now("lo/arp_announce", "lo/arp_ignore") != "0 0" {
		t.Fatalf("a route or another interface was changed: %q %s", b, now("lo/arp_announce", "lo/arp_ignore"))
	}
	// connman gives both an address in one subnet: the cable goes first as it did.
	os.WriteFile(table, []byte("default via 192.168.1.6 dev wlan0 \n192.168.1.0/24 dev wlan0 scope link  src 192.168.1.187 \n192.168.1.0/24 dev eth0 scope link  src 192.168.1.238 \n"), 0o644)
	const first = "route add 192.168.1.0/24 dev wlan0 scope link src 192.168.1.187 metric 600 | 2 2 1 1 \n" +
		"route del 192.168.1.0/24 dev wlan0 scope link src 192.168.1.187 metric 0 | 2 2 1 1 \n"
	within("once both are in one subnet", func() bool { b, _ := os.ReadFile(calls); return len(b) >= len(first) })
	stop()
	if b, _ := os.ReadFile(calls); !strings.HasPrefix(string(b), first) {
		t.Fatalf("the cable does not go first as before:\n%s", b)
	}

	// The Wi-Fi interface appears only after stream-sync has started: set at the next pass.
	os.RemoveAll(conf)
	os.Remove(calls)
	stock(conf, "lo", "eth0")
	os.WriteFile(table, nil, 0o644)
	start()
	within("eth0 while wlan0 is not there", func() bool { return now("eth0/arp_announce", "eth0/arp_ignore") == "2 1" })
	stock(dir, "wlan0") // whole, then in place: the kernel's directory never appears half made
	if err := os.Rename(filepath.Join(dir, "wlan0"), filepath.Join(conf, "wlan0")); err != nil {
		t.Fatal(err)
	}
	within("an interface that came after the start", func() bool { return now(settings...) == "2 2 1 1" })
}

func TestGuardRoutesSkipsIPForkWhenProcRouteUnchangedOrSingleIface(t *testing.T) {
	dir := t.TempDir()
	conf, table, procRoute := filepath.Join(dir, "conf"), filepath.Join(dir, "table"), filepath.Join(dir, "proc_route")
	calls := filepath.Join(dir, "calls")
	for _, dev := range []string{"eth0", "wlan0"} {
		os.MkdirAll(filepath.Join(conf, dev), 0o755)
		for _, name := range []string{"arp_announce", "arp_ignore"} {
			os.WriteFile(filepath.Join(conf, dev, name), []byte("0\n"), 0o644)
		}
	}
	script := "#!/bin/sh\necho \"$*\" >> '" + calls + "'\nif [ \"$2\" = show ]; then cat '" + table + "'; fi\n"
	if err := os.WriteFile(filepath.Join(dir, "ip"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	os.WriteFile(table, []byte("default via 192.168.1.6 dev wlan0 \n"), 0o644)
	// Single interface in /proc/net/route: must not fork `ip`.
	os.WriteFile(procRoute, []byte("Iface\tDestination\tGateway\tFlags\nwlan0\t00000000\t0601A8C0\t0003\n"), 0o644)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		guardRoutesWithRouteTable(ctx, conf, procRoute, 5*time.Millisecond)
	}()
	t.Cleanup(func() { cancel(); <-done })

	time.Sleep(40 * time.Millisecond)
	if b, _ := os.ReadFile(calls); len(b) != 0 {
		t.Fatalf("forked ip with single-interface /proc/net/route: %q", b)
	}

	// Now both eth0 and wlan0 appear in /proc/net/route -> must run ip route show & fix twin route once, then stay silent.
	os.WriteFile(table, []byte("default via 192.168.1.6 dev wlan0 \n192.168.1.0/24 dev wlan0 scope link src 192.168.1.187 \n192.168.1.0/24 dev eth0 scope link src 192.168.1.238 \n"), 0o644)
	os.WriteFile(procRoute, []byte("Iface\tDestination\tGateway\tFlags\nwlan0\t00000000\t0601A8C0\t0003\neth0\t0001A8C0\t00000000\t0001\n"), 0o644)
	deadline := time.Now().Add(2 * time.Second)
	for {
		b, _ := os.ReadFile(calls)
		if strings.Contains(string(b), "route del 192.168.1.0/24 dev wlan0") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("did not fix twin route after /proc/net/route changed: %q", b)
		}
		time.Sleep(5 * time.Millisecond)
	}
	before := string(func() []byte { b, _ := os.ReadFile(calls); return b }())
	time.Sleep(40 * time.Millisecond)
	after := string(func() []byte { b, _ := os.ReadFile(calls); return b }())
	if after != before {
		t.Fatalf("kept forking ip when /proc/net/route was unchanged:\nbefore=%q\nafter=%q", before, after)
	}
}

func TestGuardRoutesReappliesARPAfterInterfaceReset(t *testing.T) {
	dir := t.TempDir()
	conf, table := filepath.Join(dir, "conf"), filepath.Join(dir, "table")
	settings := []string{"eth0/arp_announce", "wlan0/arp_announce", "eth0/arp_ignore", "wlan0/arp_ignore"}
	writeStock := func(dev string) {
		os.MkdirAll(filepath.Join(conf, dev), 0o755)
		for _, name := range []string{"arp_announce", "arp_ignore"} {
			os.WriteFile(filepath.Join(conf, dev, name), []byte("0\n"), 0o644)
		}
	}
	now := func() string {
		var got []string
		for _, name := range settings {
			b, _ := os.ReadFile(filepath.Join(conf, name))
			got = append(got, strings.TrimSpace(string(b)))
		}
		return strings.Join(got, " ")
	}
	if err := os.WriteFile(filepath.Join(dir, "ip"), []byte("#!/bin/sh\nif [ \"$2\" = show ]; then cat '"+table+"'; fi\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	writeStock("lo")
	writeStock("eth0")
	writeStock("wlan0")
	os.WriteFile(table, nil, 0o644)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); guardRoutes(ctx, conf, 5*time.Millisecond) }()
	t.Cleanup(func() { cancel(); <-done })

	within := func(what string, limit time.Duration) {
		t.Helper()
		for end := time.Now().Add(limit); now() != "2 2 1 1"; time.Sleep(5 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("%s: arp settings are %q, want \"2 2 1 1\"", what, now())
			}
		}
	}
	within("initial boot", 2*time.Second)

	// Case 1: fast in-place wlan0 reset within a single pass (defaults 0, 0 restored).
	writeStock("wlan0")
	within("after in-place wlan0 reset", 5*time.Second)

	// Case 2: wlan0 removed during SDIO reset, then recreated with stock 0, 0.
	// Here guardRoutes can make a file in it while it goes, which nothing can in /proc/sys: once more then.
	for end := time.Now().Add(5 * time.Second); ; {
		err := os.RemoveAll(filepath.Join(conf, "wlan0"))
		if err == nil {
			break
		}
		if time.Now().After(end) {
			t.Fatal(err)
		}
	}
	time.Sleep(20 * time.Millisecond)
	writeStock("wlan0")
	within("after remove-and-recreate wlan0 reset", 5*time.Second)

	// Unrelated interface lo stays untouched.
	for _, name := range []string{"lo/arp_announce", "lo/arp_ignore"} {
		if b, _ := os.ReadFile(filepath.Join(conf, name)); strings.TrimSpace(string(b)) != "0" {
			t.Fatalf("%s changed to %q", name, b)
		}
	}
}

func TestOwnARPAndRPFilterAppliedAndRestoredAfterReset(t *testing.T) {
	dir := t.TempDir()
	conf, table := filepath.Join(dir, "conf"), filepath.Join(dir, "table")
	writeStock := func(dev string) {
		os.MkdirAll(filepath.Join(conf, dev), 0o755)
		os.WriteFile(filepath.Join(conf, dev, "arp_announce"), []byte("0\n"), 0o644)
		os.WriteFile(filepath.Join(conf, dev, "arp_ignore"), []byte("0\n"), 0o644)
		os.WriteFile(filepath.Join(conf, dev, "rp_filter"), []byte("1\n"), 0o644)
	}
	readVal := func(rel string) string {
		b, _ := os.ReadFile(filepath.Join(conf, rel))
		return strings.TrimSpace(string(b))
	}
	if err := os.WriteFile(filepath.Join(dir, "ip"), []byte("#!/bin/sh\nif [ \"$2\" = show ]; then cat '"+table+"'; fi\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	writeStock("lo")
	writeStock("eth0")
	writeStock("wlan0")
	os.WriteFile(table, nil, 0o644)

	if ownARPReady(conf) {
		t.Fatal("ownARPReady returned true while arp/rp_filter still at stock defaults")
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); guardRoutes(ctx, conf, 5*time.Millisecond) }()
	t.Cleanup(func() { cancel(); <-done })

	wantAll := func(what string) {
		t.Helper()
		for end := time.Now().Add(2 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
			if readVal("eth0/arp_announce") == "2" && readVal("eth0/arp_ignore") == "1" && readVal("eth0/rp_filter") == "2" &&
				readVal("wlan0/arp_announce") == "2" && readVal("wlan0/arp_ignore") == "1" && readVal("wlan0/rp_filter") == "2" {
				return
			}
		}
		t.Fatalf("%s: eth0=(%s,%s,%s) wlan0=(%s,%s,%s), want (2,1,2) on both",
			what,
			readVal("eth0/arp_announce"), readVal("eth0/arp_ignore"), readVal("eth0/rp_filter"),
			readVal("wlan0/arp_announce"), readVal("wlan0/arp_ignore"), readVal("wlan0/rp_filter"))
	}

	wantAll("initial boot")
	if !ownARPReady(conf) {
		t.Fatal("ownARPReady returned false after rp_filter=2 applied")
	}
	// Unrelated lo must stay untouched.
	if got := readVal("lo/rp_filter"); got != "1" {
		t.Fatalf("lo/rp_filter changed to %q, want 1", got)
	}

	// Case 1: Only eth0/rp_filter reverts to strict (1) while ARP knobs remain 2/1 -> must be detected and restored!
	os.WriteFile(filepath.Join(conf, "eth0/rp_filter"), []byte("1\n"), 0o644)
	if ownARPReady(conf) {
		t.Fatal("ownARPReady returned true when eth0/rp_filter reverted to 1")
	}
	wantAll("after eth0 rp_filter reset to 1")

	// Case 2: wlan0 removed and recreated with stock 0/0/1 -> must restore 2/1/2.
	if err := os.RemoveAll(filepath.Join(conf, "wlan0")); err != nil {
		t.Fatal(err)
	}
	time.Sleep(20 * time.Millisecond)
	writeStock("wlan0")
	wantAll("after wlan0 remove-and-recreate reset")
}

func TestOnBatteryPowerMatchesPerfTunePolicy(t *testing.T) {
	writeSupply := func(root, name string, files map[string]string) {
		dir := filepath.Join(root, name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		for k, v := range files {
			if err := os.WriteFile(filepath.Join(dir, k), []byte(v+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	cases := []struct {
		name     string
		setup    func(root string)
		wantBatt bool
	}{
		{"no power_supply entries (mains-only deck)", func(string) {}, false},
		{"AC only offline (mains-only deck)", func(r string) {
			writeSupply(r, "ac", map[string]string{"type": "Mains", "online": "0"})
		}, false},
		{"battery Charging on AC", func(r string) {
			writeSupply(r, "ac", map[string]string{"type": "Mains", "online": "1"})
			writeSupply(r, "bat", map[string]string{"type": "Battery", "status": "Charging"})
		}, false},
		{"battery Full on AC", func(r string) {
			writeSupply(r, "ac", map[string]string{"type": "Mains", "online": "1"})
			writeSupply(r, "bat", map[string]string{"type": "Battery", "status": "Full"})
		}, false},
		{"battery Discharging", func(r string) {
			writeSupply(r, "ac", map[string]string{"type": "Mains", "online": "0"})
			writeSupply(r, "bat", map[string]string{"type": "Battery", "status": "Discharging"})
		}, true},
		{"battery Not charging with AC offline", func(r string) {
			writeSupply(r, "ac", map[string]string{"type": "Mains", "online": "0"})
			writeSupply(r, "bat", map[string]string{"type": "Battery", "status": "Not charging"})
		}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			tc.setup(root)
			if got := onBatteryPower(root); got != tc.wantBatt {
				t.Fatalf("onBatteryPower = %v, want %v", got, tc.wantBatt)
			}
		})
	}
}

func TestGuardWiFiPowerSaveTracksMainsBatteryAndResets(t *testing.T) {
	var mu sync.Mutex
	st := wifiInterfaceState{up: true, index: 3}
	battery := false
	curPS := true
	var calls []bool

	readState := func() wifiInterfaceState {
		mu.Lock()
		defer mu.Unlock()
		return st
	}
	isBatt := func() bool {
		mu.Lock()
		defer mu.Unlock()
		return battery
	}
	getPS := func() (bool, bool) {
		mu.Lock()
		defer mu.Unlock()
		return curPS, true
	}
	setPS := func(enable bool) error {
		mu.Lock()
		defer mu.Unlock()
		curPS = enable
		calls = append(calls, enable)
		return nil
	}
	snapshot := func() []bool {
		mu.Lock()
		defer mu.Unlock()
		return append([]bool(nil), calls...)
	}
	waitLen := func(n int) []bool {
		t.Helper()
		for end := time.Now().Add(2 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
			if got := snapshot(); len(got) >= n {
				return got
			}
		}
		t.Fatalf("timed out waiting for %d calls, got %v", n, snapshot())
		return nil
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		guardWiFiPowerSave(ctx, 5*time.Millisecond, readState, isBatt, getPS, setPS)
	}()
	t.Cleanup(func() { cancel(); <-done })

	// 1. Mains boot disables power_save (false), steady state does zero extra calls.
	got := waitLen(1)
	if got[0] != false {
		t.Fatalf("initial mains call = %v, want false", got)
	}
	time.Sleep(30 * time.Millisecond)
	if n := len(snapshot()); n != 1 {
		t.Fatalf("steady mains made %d calls, want 1", n)
	}

	// 2. Kernel / wpa_supplicant flips wdev->ps back on -> re-disabled automatically.
	mu.Lock()
	curPS = true
	mu.Unlock()
	got = waitLen(2)
	if got[1] != false {
		t.Fatalf("re-disable call = %v, want false", got)
	}

	// 3. SDIO interface reset (new ifindex) -> re-disabled automatically.
	mu.Lock()
	st.index = 7
	mu.Unlock()
	got = waitLen(3)
	if got[2] != false {
		t.Fatalf("interface reset call = %v, want false", got)
	}

	// 4. Unplugged onto battery -> enables power_save (true) to preserve battery life.
	mu.Lock()
	battery = true
	mu.Unlock()
	got = waitLen(4)
	if got[3] != true {
		t.Fatalf("battery switch call = %v, want true", got)
	}

	// 5. Plugged back into AC -> disables power_save (false) again for full Wi-Fi speed.
	mu.Lock()
	battery = false
	mu.Unlock()
	got = waitLen(5)
	if got[4] != false {
		t.Fatalf("mains restore call = %v, want false", got)
	}
}

// #577: an SC LIVE 2 has no network socket. An adapter in a USB socket is enu1u2 there, not eth0, so the guard never looked at
// it: a cable to a computer or a CDJ took the internet away from Wi-Fi, and on one network with Wi-Fi the songs came by radio.
func TestAnAdapterInAUSBSocketIsLookedAfterLikeTheCable(t *testing.T) {
	dir := t.TempDir()
	conf, table, procRoute, calls := filepath.Join(dir, "conf"), filepath.Join(dir, "table"), filepath.Join(dir, "proc_route"), filepath.Join(dir, "calls")
	for _, dev := range []string{"lo", "wlan0", "enu1u2"} {
		os.MkdirAll(filepath.Join(conf, dev), 0o755)
		for _, name := range []string{"arp_announce", "arp_ignore"} {
			os.WriteFile(filepath.Join(conf, dev, name), []byte("0\n"), 0o644)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "ip"), []byte("#!/bin/sh\nif [ \"$2\" = show ]; then cat '"+table+"'; else echo \"$*\" >> '"+calls+"'; fi\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	const wifi = "default via 192.168.77.6 dev wlan0 \n192.168.77.0/24 dev wlan0 scope link  src 192.168.77.187 \n"
	pass := func(routes, kernel string) string {
		t.Helper()
		os.Remove(calls)
		os.WriteFile(table, []byte(routes), 0o644)
		os.WriteFile(procRoute, []byte("Iface\tDestination\tGateway\tFlags\nwlan0\t00000000\t064DA8C0\t0003\n"+kernel), 0o644)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		done := make(chan struct{})
		go func() { defer close(done); guardRoutesWithRouteTable(ctx, conf, procRoute, time.Hour) }()
		time.Sleep(200 * time.Millisecond)
		cancel()
		<-done
		b, _ := os.ReadFile(calls)
		return string(b)
	}
	if got := pass(wifi+"default dev enu1u2 scope link \n169.254.0.0/16 dev enu1u2 scope link  src 169.254.31.7 \n", "enu1u2\t00000000\t00000000\t0001\n"); got != "route del default dev enu1u2 scope link\n" {
		t.Errorf("a cable straight to a CDJ keeps the internet away from Wi-Fi: %q", got)
	}
	if got := pass(wifi+"192.168.77.0/24 dev enu1u2 scope link  src 192.168.77.238 \n", "enu1u2\t004DA8C0\t00000000\t0001\n"); got !=
		"route add 192.168.77.0/24 dev wlan0 scope link src 192.168.77.187 metric 600\nroute del 192.168.77.0/24 dev wlan0 scope link src 192.168.77.187 metric 0\n" {
		t.Errorf("on one network with Wi-Fi the cable does not go first: %q", got)
	}
	for name, want := range map[string]string{"enu1u2/arp_announce": "2", "enu1u2/arp_ignore": "1", "wlan0/arp_announce": "2", "wlan0/arp_ignore": "1", "lo/arp_announce": "0"} {
		if b, _ := os.ReadFile(filepath.Join(conf, name)); strings.TrimSpace(string(b)) != want {
			t.Errorf("%s = %q, want %s", name, b, want)
		}
	}
	// Taken out: nothing is asked for and nothing left to do.
	os.RemoveAll(filepath.Join(conf, "enu1u2"))
	if got := pass(wifi, ""); got != "" || ownARPReady(conf) {
		t.Errorf("without the adapter: %q", got)
	}
}
