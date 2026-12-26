package webui

import (
	"context"
	"errors"
	"log"
	"sync"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/dbhealer"
	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
	"github.com/Cd1s/EngineX-OS/pkg/resourceguard"
)

// Songs whose cover the official software lost when it saved them (#584) get it back from their file. The pictures are made
// here, in the background: each song that points to the empty cover is opened once, one at a time, on the thread of the
// other background work, and only while no deck plays, loads or previews and nobody browses. The next time the drive is
// plugged in, or the unit is switched on, pkg/dbhealer writes them into the library, before Engine opens it.

const lostCoverSpare = 64 << 20 // the free space a drive keeps

var (
	lostCoverTick = time.Minute
	errCoverYield = errors.New("a deck or the DJ needs the drive")
)

type lostCoverState struct {
	wg   sync.WaitGroup
	seen map[string][2]fileSig // the libraries that were looked through, as they and their lists were then
}

// startLostCovers runs until the server closes (on the deck only).
func (s *Server) startLostCovers() {
	st := &s.lostCovers
	st.wg.Add(1)
	go func() {
		defer st.wg.Done()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		go func() {
			select {
			case <-s.closed:
				cancel()
			case <-ctx.Done():
			}
		}()
		tick := time.NewTicker(lostCoverTick)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				s.lostCoversPass(ctx)
			}
		}
	}()
}

func (s *Server) stopLostCovers() { s.lostCovers.wg.Wait() }

// lostCoversPass looks through the libraries that changed since the last time, or whose list a mount changed: it puts songs back
// there that are to be looked at again. One that did not change costs two stats.
func (s *Server) lostCoversPass(ctx context.Context) {
	if PerfModeBlocksOptionalServices(s.PerformanceMode()) {
		return
	}
	for _, mdb := range streamedRowLibraries(s.shadow.dataRoot, s.shadow.mediaRoot) {
		sig := fileSigOf(mdb)
		list := dbhealer.LostCoverList(loudnessDriveRoot(mdb))
		if !sig.exists || s.lostCovers.seen[mdb] == [2]fileSig{sig, fileSigOf(list)} || s.lostCoverYield(mdb) != nil || s.loudnessDriveWritable(loudnessDriveRoot(mdb), lostCoverSpare) != "" {
			continue
		}
		g := resourceguard.New(resourceguard.DefaultConfig())
		if s.jobs != nil && s.jobs.p.Guard != nil {
			g = s.jobs.p.Guard
		}
		err := g.Run(ctx, func(t *resourceguard.Throttle) error {
			found, more, err := dbhealer.FindLostCovers(ctx, loudnessDriveRoot(mdb), enginedb.ExtractEmbeddedArtworkContext, func() error {
				if err := t.Tick(); err != nil {
					return err
				}
				return s.lostCoverYield(mdb)
			})
			if found > 0 {
				log.Printf("stream-sync: %d songs of %s get their cover back when the drive is used next", found, loudnessDriveRoot(mdb))
			}
			if err == nil && !more || err != nil && ctx.Err() == nil && !errors.Is(err, errCoverYield) { // an error is said once, not every minute
				if s.lostCovers.seen == nil {
					s.lostCovers.seen = map[string][2]fileSig{}
				}
				s.lostCovers.seen[mdb] = [2]fileSig{sig, fileSigOf(list)}
			}
			return err
		})
		if err != nil && ctx.Err() == nil && !errors.Is(err, errCoverYield) {
			log.Printf("stream-sync: looking for lost covers in %s: %v", loudnessDriveRoot(mdb), err)
		}
	}
}

// lostCoverYield says no while a deck or the DJ needs the drive, and while it is being ejected.
func (s *Server) lostCoverYield(mdb string) error {
	if busy, _ := s.trackGainBusy(true); busy || s.onEjectingDrive(mdb) {
		return errCoverYield
	}
	return nil
}
