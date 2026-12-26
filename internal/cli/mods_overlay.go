package cli

import (
	"flag"
	"fmt"
	"io"
	"log"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/mods"
)

// ModsOverlay makes the interface pages of the enabled Mods for the interface pack that is installed (pkg/mods, carry.go).
// engine-ui-guard calls it before Engine starts, when they were made for another pack: Engine reads them only once, and until the
// console's service came to it the first start after an update had none of the Mods, or the ones for the old screens.
func ModsOverlay(args []string, stderr io.Writer) int {
	fs := flag.NewFlagSet("mods-overlay", flag.ContinueOnError)
	fs.SetOutput(stderr)
	ui := fs.String("ui-dir", "/data/enginex/ui", "the interface folder")
	media := fs.String("media-root", "/media", "where drives are mounted")
	limit := fs.Duration("timeout", 20*time.Second, "give up after this long: Engine is waiting")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		return 2
	}
	log.SetOutput(stderr)
	log.SetFlags(0)
	done := make(chan error, 1)
	start := time.Now()
	go func() { done <- mods.NewManager(*media, *ui).ApplyActiveOverlay("") }()
	select {
	case err := <-done:
		if err != nil {
			fmt.Fprintln(stderr, "mods-overlay:", err)
			return 1
		}
		fmt.Fprintf(stderr, "mods-overlay: the Mods' screens are made for this interface (%d ms)\n", time.Since(start).Milliseconds())
		return 0
	case <-time.After(*limit):
		fmt.Fprintf(stderr, "mods-overlay: not done after %v\n", *limit)
		return 1
	}
}
