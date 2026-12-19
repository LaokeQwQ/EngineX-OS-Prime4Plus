//go:build !linux

package usb4ch

import "errors"

const tap4DefaultPath = "/dev/shm/enginex-tap4.shm"

type Tap4Status struct {
	Available   bool   `json:"available"`
	WriterAlive bool   `json:"writerAlive"`
	SampleRate  uint32 `json:"sampleRate"`
	ActiveChans uint32 `json:"activeChannels"`
	Callbacks   uint32 `json:"callbacks"`
	Overruns    uint64 `json:"overruns"`
	Hint        string `json:"hint,omitempty"`
}

type Tap4Reader struct{}

func OpenTap4(path string) (*Tap4Reader, error) { return nil, errors.New("tap4 shm requires Linux") }
func (r *Tap4Reader) Arm()                      {}
func (r *Tap4Reader) Disarm()                   {}
func (r *Tap4Reader) Heartbeat()                {}
func (r *Tap4Reader) Status() Tap4Status {
	return Tap4Status{Available: false, Hint: "Linux Engine deck required"}
}
func (r *Tap4Reader) ReadAvailable(dst []float32, maxFrames int) int { return 0 }
func (r *Tap4Reader) Close()                                         {}
