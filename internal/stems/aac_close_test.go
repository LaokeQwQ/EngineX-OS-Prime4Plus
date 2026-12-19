package stems

import (
	"testing"
	"time"
)

// close() waits for the sender, but only for aacDrainWait: a hook that stopped reading must not hold the helper's
// exit. After the wait, giveUp() closes the connection, which frees the sender blocked in Write.
func TestLinkCloseWaitIsBoundedWhenTheHookStoppedReading(t *testing.T) {
	old := aacDrainWait
	aacDrainWait = 200 * time.Millisecond
	defer func() { aacDrainWait = old }()
	link, _ := hookPair(t) // nobody reads the hook's end
	link.message(aacSession(44100))
	for i := 0; i < 2000; i++ {
		link.message(aacPacket(int64(i-1)*1024, 1024, 1500))
	}
	start := time.Now()
	link.close()
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("close waited %v for a hook that does not read, want about %v", d, aacDrainWait)
	}
	link.giveUp()
	select {
	case <-link.sent:
	case <-time.After(5 * time.Second):
		t.Fatal("the sender is still blocked after giveUp closed the connection")
	}
}

// With nothing blocked, close() returns as soon as the sender has written the queue.
func TestLinkCloseReturnsOnceTheQueueIsWritten(t *testing.T) {
	link, hook := hookPair(t)
	got := readHook(hook)
	link.message(aacSession(44100))
	link.message(aacPacket(-1024, 1024, 64))
	link.message(aacEnd(0))
	start := time.Now()
	link.close()
	if d := time.Since(start); d > time.Second {
		t.Fatalf("close took %v with a reading hook", d)
	}
	link.giveUp()
	if msgs := <-got; len(msgs) != 3 {
		t.Fatalf("the hook got %d messages, want 3", len(msgs))
	}
}
