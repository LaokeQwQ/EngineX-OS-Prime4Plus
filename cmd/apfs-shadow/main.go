// apfs-shadow serves a read-only APFS volume through the kernel's ext4 (internal/shadowmount). It is
// the APFS driver the edisksd hook starts on AZ04 decks, where the kernel has no FUSE.
//
//	apfs-shadow mount [flags] <source> <mountpoint>   mount, then stay until the volume is unmounted
//	apfs-shadow scan <source>                         print what a mount would serve, as JSON
//	apfs-shadow cleanup                               remove mappers of ours left by a crash
//
// mount exits 0 once the volume has been unmounted, 3 for a volume it refuses (encrypted, snapshots,
// several volumes, damaged), 1 for any other failure. Nothing is ever written to the source.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"strings"
	"syscall"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/apfsro"
	"github.com/Cd1s/EngineX-OS/internal/shadowmount"
)

func fail(err error) {
	fmt.Fprintln(os.Stderr, "apfs-shadow:", err)
	if apfsro.IsRefusal(err) {
		os.Exit(3)
	}
	os.Exit(1)
}

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: apfs-shadow mount [flags] <source> <mountpoint> | scan <source> | cleanup")
		os.Exit(2)
	}
	debug.SetMemoryLimit(192 << 20)
	switch os.Args[1] {
	case "scan":
		if len(os.Args) != 3 {
			fmt.Fprintln(os.Stderr, "usage: apfs-shadow scan <source>")
			os.Exit(2)
		}
		rep, err := shadowmount.Scan(os.Args[2], apfsro.DefaultLimits())
		if err != nil {
			fail(err)
		}
		json.NewEncoder(os.Stdout).Encode(rep)
	case "cleanup":
		removed, err := shadowmount.Cleanup()
		for _, n := range removed {
			fmt.Println("removed", n)
		}
		if err != nil {
			fail(err)
		}
	case "mount":
		fs := flag.NewFlagSet("mount", flag.ExitOnError)
		metaDir := fs.String("meta-dir", "/data/enginex/apfs-shadow", "directory for the metadata image")
		timeout := fs.Duration("timeout", 8*time.Second, "scan and build budget")
		reserve := fs.Int64("reserve-mib", 512, "free space to leave in the metadata directory")
		status := fs.String("status", "", "write the mount report (JSON) to this file (default: last-mount.json in the metadata directory)")
		opts := fs.String("o", "", "mount options; only noexec is read, the mount is always ro,nosuid,nodev")
		noWait := fs.Bool("no-wait", false, "exit as soon as the volume is mounted")
		fs.Parse(os.Args[2:])
		if fs.NArg() != 2 {
			fmt.Fprintln(os.Stderr, "usage: apfs-shadow mount [flags] <source> <mountpoint>")
			os.Exit(2)
		}
		if *status == "" {
			*status = filepath.Join(*metaDir, "last-mount.json")
		}
		// The report is the lab's record of a mount: what was skipped, how long each step took, or why
		// the volume was refused. The hook sends the driver's stderr to /dev/null.
		report := func(v any) {
			if raw, err := json.Marshal(v); err == nil && os.MkdirAll(filepath.Dir(*status), 0o700) == nil {
				os.WriteFile(*status, append(raw, '\n'), 0o644)
			}
		}
		cfg := shadowmount.Config{Source: fs.Arg(0), Target: fs.Arg(1), MetaDir: *metaDir, Timeout: *timeout,
			ReserveBytes: *reserve << 20, Limits: apfsro.DefaultLimits()}
		for _, o := range strings.Split(*opts, ",") {
			cfg.NoExec = cfg.NoExec || o == "noexec"
		}
		// A hard stop for a scan that hangs on a dying stick: nothing has touched the kernel yet.
		mounted := make(chan struct{})
		if *timeout > 0 {
			go func() {
				select {
				case <-mounted:
				case <-time.After(*timeout + 2*time.Second):
					report(map[string]string{"source": fs.Arg(0), "error": "timed out"})
					fmt.Fprintln(os.Stderr, "apfs-shadow: timed out")
					os.Exit(1)
				}
			}()
		}
		m, err := shadowmount.Mount(cfg)
		if err != nil {
			report(map[string]any{"source": fs.Arg(0), "error": err.Error(), "refused": apfsro.IsRefusal(err)})
			fail(err)
		}
		close(mounted)
		report(m.Report)
		fmt.Fprintf(os.Stderr, "apfs-shadow: %q mounted read-only on %s: %d files, %d directories, skipped %+v; scan %d ms, build %d ms, mount %d ms\n",
			m.Report.Volume, cfg.Target, m.Report.Files, m.Report.Dirs, m.Report.Skipped, m.Report.ScanMs, m.Report.BuildMs, m.Report.MountMs)
		if *noWait {
			return
		}
		debug.FreeOSMemory()
		stop := make(chan struct{})
		sig := make(chan os.Signal, 1)
		signal.Notify(sig, syscall.SIGTERM, syscall.SIGINT)
		go func() { <-sig; close(stop) }()
		m.Wait(stop)
	default:
		fmt.Fprintln(os.Stderr, "apfs-shadow: unknown command", os.Args[1])
		os.Exit(2)
	}
}
