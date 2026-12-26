//go:build officialhelper

package dmxstudio

import (
	"sync"
	"time"

	"github.com/Cd1s/EngineX-OS/docs/mods/src/modkit"
)

const hasMaestro = false

const stockPlanPoll = 250 * time.Millisecond

type stockPlanProbe struct{ confirmed bool }

func (*Feature) matchStockPlan([]deckSnapshot) bool { return false }

type maestro struct {
	mu        sync.Mutex
	smoke     struct{ revision uint64 }
	done      chan struct{}
	planError string
}

func newMaestro(string) (*maestro, error)          { return &maestro{}, nil }
func (*maestro) loadPlans(...string) error         { return nil }
func (*maestro) observe([]deckSnapshot, time.Time) {}
func (*maestro) status() map[string]any            { return nil }
func (*maestro) stop()                             {}
func (*maestro) close()                            {}
func (m *maestro) run(<-chan struct{})             { close(m.done) }
func (*maestro) action(string, map[string]any, string) error {
	return modkit.Bad("Unknown DMX Studio action")
}
