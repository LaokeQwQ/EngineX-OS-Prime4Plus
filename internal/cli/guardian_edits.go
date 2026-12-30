package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/dbhealer"
	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
)

// guardianEdits applies the edits the Web Console queued while Engine had the library open
// (relocated tracks, Hot Cues, track metadata, beat grids, Traktor imports). The mount heal calls it
// once the library is known to be sound, before the upkeep (#505).
type guardianEdits struct {
	hold  context.Context // holds the volume's lock, without a deadline
	until time.Time       // the end of the run's --timeout, zero without one
	mount string
	log   *healLog
	done  enginedb.Pending // applied on this mount
}

// guardianEditsMargin is what is left of a mount's time when the edits stop: a mount whose edits
// go on at the next one still gets through the rest of its duties in time for the hook.
const guardianEditsMargin = time.Second

func newGuardianEdits(hold context.Context, mount string, log *healLog, start time.Time, deadline time.Duration) *guardianEdits {
	g := &guardianEdits{hold: hold, mount: mount, log: log}
	if deadline > 0 {
		g.until = start.Add(deadline)
	}
	return g
}

// limit is ctx until margin before the run's end. A run whose time is nearly over keeps what it has.
func (g *guardianEdits) limit(ctx context.Context) (context.Context, context.CancelFunc) {
	if g.until.IsZero() {
		return ctx, func() {}
	}
	if time.Until(g.until) <= 2*guardianEditsMargin {
		return context.WithDeadline(ctx, g.until)
	}
	return context.WithDeadline(ctx, g.until.Add(-guardianEditsMargin))
}

func (g *guardianEdits) hooks() *dbhealer.QueuedEdits {
	return &dbhealer.QueuedEdits{
		Waiting: func() bool { return enginedb.HasPending(g.mount) },
		Apply:   g.apply,
		NotApplied: func(why dbhealer.QueuedEditsWhy) {
			switch why {
			case dbhealer.QueuedEditsDamaged:
				g.put(enginedb.PendingDamaged, "")
			case dbhealer.QueuedEditsNotChecked:
				g.put(enginedb.PendingNotReady, "")
			default:
				g.put(enginedb.PendingTime, "")
			}
		},
		PutBack: func() error {
			if err := enginedb.RequeuePending(g.hold, g.mount, g.done); err != nil {
				g.log.queuedErr = fmt.Errorf("applied edits not queued again for the restored library: %w", err)
				return err
			}
			g.done = enginedb.Pending{}
			g.log.queued, g.log.queuedErr = 0, nil
			return nil
		},
	}
}

// put notes on the drive and in the journal why the edits still wait.
func (g *guardianEdits) put(why, detail string) {
	g.log.queuedWhy = queuedWhyText(why, detail)
	if err := enginedb.NotePending(g.hold, g.mount, why, detail); err != nil {
		g.log.queuedWhy += "; not noted on the drive: " + err.Error()
	}
}

// queuedWhyText is a reason in the journal's words.
func queuedWhyText(why, detail string) string {
	text := map[string]string{
		enginedb.PendingTime:     "the mount's time ended, goes on at the next mount",
		enginedb.PendingInUse:    "another program has the library open",
		enginedb.PendingDamaged:  "the library failed its check",
		enginedb.PendingReadOnly: "read-only volume",
		enginedb.PendingNotReady: "the check of the library did not come to an end",
		enginedb.PendingBackup:   "the safety copy could not be made",
		enginedb.PendingNoTrack:  "no such track in the library",
		enginedb.PendingFailed:   "the write failed",
	}[why]
	if detail != "" {
		text += ": " + detail
	}
	return text
}

func (g *guardianEdits) apply(ctx context.Context) error {
	ctx, cancel := g.limit(ctx)
	defer cancel()
	began := time.Now()
	res, err := enginedb.ApplyPendingEdits(ctx, g.mount)
	h := g.log
	h.queuedRan, h.queuedErr = true, err
	h.queued += res.Applied
	h.queuedLeft, h.queuedWhy = res.Left.Total(), queuedWhyText(res.Why, res.Detail)
	h.queuedTook += time.Since(began)
	g.done = res.Done
	if res.Left.Total() > 0 {
		if nerr := enginedb.NotePending(g.hold, g.mount, res.Why, res.Detail); nerr != nil {
			h.queuedWhy += "; not noted on the drive: " + nerr.Error()
		}
	}
	if errors.Is(err, enginedb.ErrLibraryInUse) {
		return err
	}
	return nil // a fault of the queue is in the log; the library's own upkeep goes on
}

// settle closes the edits' part of a finished heal: with nothing queued the journal says
// "applied=0" as ever, and edits the heal never came to say why.
func (g *guardianEdits) settle(r dbhealer.Report, err error) {
	h := g.log
	if h.queuedRan || h.queuedWhy != "" {
		return
	}
	if !enginedb.HasPending(g.mount) {
		h.queuedRan = err == nil && !r.ReadOnly
		return
	}
	switch {
	case r.ReadOnly:
		h.queuedWhy = queuedWhyText(enginedb.PendingReadOnly, "") // nothing can be noted there
	case err != nil:
		g.put(enginedb.PendingNotReady, "")
	default:
		g.put(enginedb.PendingTime, "")
	}
}

// beforeEngine applies them to the internal library while Engine is stopped. This path has no heal
// around it, so the library is checked here; a damaged one is left alone. before is the error of the
// step before it.
func (g *guardianEdits) beforeEngine(before error, errOut io.Writer) {
	if !enginedb.HasPending(g.mount) {
		return
	}
	ctx, cancel := g.limit(g.hold)
	defer cancel()
	err := before // what came before the edits has read the library too
	if err == nil {
		err = enginedb.CheckLibrary(ctx, g.mount)
	}
	switch {
	case ctx.Err() != nil:
		g.put(enginedb.PendingTime, "")
	case errors.Is(err, enginedb.ErrLibraryDamaged):
		g.put(enginedb.PendingDamaged, "")
	case err != nil:
		g.put(enginedb.PendingNotReady, err.Error())
	default:
		_ = g.apply(ctx)
	}
	h := g.log
	switch {
	case h.queuedErr != nil:
		fmt.Fprintln(errOut, "engine-guardian: queued edits:", h.queuedErr)
	default:
		fmt.Fprintf(errOut, "engine-guardian: queued edits: applied=%d left=%d %s\n", h.queued, h.queuedLeft, h.queuedWhy)
	}
}

// lostCovers gives the songs of the internal library the covers that wait for them (pkg/dbhealer/lost_covers.go), on the same terms.
func (g *guardianEdits) lostCovers(before error, errOut io.Writer) {
	if before != nil || !dbhealer.LostCoversWait(g.mount) {
		return
	}
	ctx, cancel := g.limit(g.hold)
	defer cancel()
	err := enginedb.CheckLibrary(ctx, g.mount)
	n := 0
	if err == nil {
		n, err = dbhealer.GiveBackLostCovers(ctx, g.mount)
	}
	if err != nil {
		fmt.Fprintln(errOut, "engine-guardian: lost covers:", err)
		return
	}
	fmt.Fprintf(errOut, "engine-guardian: lost covers: given back=%d\n", n)
}

// history gives the songs of the history in the unit's own memory the analysis that came after they had been played (pkg/dbhealer/history_analysis.go),
// on the same terms.
func (g *guardianEdits) history(before error, errOut io.Writer) {
	if before != nil {
		return
	}
	ctx, cancel := g.limit(g.hold)
	defer cancel()
	n, err := dbhealer.HealInternalHistory(ctx, g.mount)
	if n > 0 {
		fmt.Fprintf(errOut, "engine-guardian: history: analysis given to songs=%d\n", n)
	}
	if err != nil {
		fmt.Fprintln(errOut, "engine-guardian: history: songs without their analysis wait for the next start:", err)
	}
}
