package providers

import "context"

type incomingKey struct{}

// WithIncoming has a download told about while it runs: f gets the file that its bytes are written to, one after the other from the start,
// and how many there will be. It is called again when the download begins anew in the same file. A download that does not know its length,
// one in segments for example, says nothing.
func WithIncoming(ctx context.Context, f func(path string, size int64)) context.Context {
	return context.WithValue(ctx, incomingKey{}, f)
}

// Incoming is what a download says as soon as the answer's head is there.
func Incoming(ctx context.Context, path string, size int64) {
	if f, _ := ctx.Value(incomingKey{}).(func(string, int64)); f != nil && size > 0 && path != "" {
		f(path, size)
	}
}
