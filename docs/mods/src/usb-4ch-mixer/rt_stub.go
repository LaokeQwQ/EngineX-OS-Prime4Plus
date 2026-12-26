//go:build !linux

package usb4ch

import (
	"net"
	"time"
)

const rtAudioPriority = 10

type rtReport struct {
	Policy       string `json:"policy"`
	Priority     int    `json:"priority,omitempty"`
	Threads      int    `json:"threads"`
	Failed       int    `json:"failed"`
	MemoryLocked bool   `json:"memoryLocked"`
	Error        string `json:"error,omitempty"`
}

type rtToken struct{}

func currentRTReport() rtReport { return rtReport{Policy: "unsupported"} }

func enterRealtimeAudioThread() (rtToken, rtReport) { return rtToken{}, currentRTReport() }

func leaveRealtimeAudioThread(rtToken) rtReport { return currentRTReport() }

func sleepThread(d time.Duration) { time.Sleep(d) }

type udpDest struct{}

func newUDPDest(net.IP, int) *udpDest { return &udpDest{} }

type sockSource struct{ fd int }

func (s *sockSource) Wait() bool                      { time.Sleep(100 * time.Millisecond); return false }
func (s *sockSource) Recv([]byte) (int, uint32, bool) { return 0, 0, false }

type sockSink struct{}

func (sockSink) Send(*senderTarget, []byte) bool { return false }
