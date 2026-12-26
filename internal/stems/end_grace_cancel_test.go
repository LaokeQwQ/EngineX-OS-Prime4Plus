package stems

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"syscall"
	"testing"
)

// After the end grace the helper cancels the request itself. The transport then closes the connection and the
// response read already in flight returns either the context's error or "use of closed network connection",
// depending on which side of the transport's read loop gets there first. Both are the helper's own cancel; the
// second one used to fail a render that Engine already had every frame of (about 1 run in 15 of
// TestProxyDoesNotWaitForAStalledRendererOnceEngineHasEveryFrame, on the base as well as on the Stems fix tip).
func TestEndGraceCancelReadsAsOurOwnCancel(t *testing.T) {
	closed := &net.OpError{Op: "read", Net: "tcp", Err: net.ErrClosed}
	for name, e := range map[string]error{
		"context cancelled":          context.Canceled,
		"wrapped context cancelled":  fmt.Errorf("renderer stream ended early: %w", context.Canceled),
		"connection closed by us":    fmt.Errorf("renderer stream ended early: %w", closed),
		"bare closed-connection err": net.ErrClosed,
	} {
		if !endGraceCancelled(e) {
			t.Errorf("%s: %v is the helper's own cancel", name, e)
		}
	}
	for name, e := range map[string]error{
		"nil":                nil,
		"early EOF":          fmt.Errorf("renderer stream ended early: %w", io.ErrUnexpectedEOF),
		"plain EOF":          io.EOF,
		"connection reset":   fmt.Errorf("renderer stream ended early: %w", &net.OpError{Op: "read", Net: "tcp", Err: syscall.ECONNRESET}),
		"renderer failure":   errors.New("remote renderer failed"),
		"deadline exceeded":  context.DeadlineExceeded,
		"unrelated net fail": &net.OpError{Op: "read", Net: "tcp", Err: errors.New("i/o timeout")},
	} {
		if endGraceCancelled(e) {
			t.Errorf("%s: %v must stay a failure", name, e)
		}
	}
}
