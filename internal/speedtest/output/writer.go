package output

import (
	"io"
	"sync"
)

type synchronizedWriter struct {
	mu sync.Mutex
	w  io.Writer
}

// Synchronize serializes writes from provider diagnostics and dashboard
// instrumentation. Pass the returned writer to every user of the same stream.
// Nil writers default to io.Discard, and already-synchronized writers are
// returned unchanged.
func Synchronize(w io.Writer) io.Writer {
	if w == nil {
		return io.Discard
	}
	if _, ok := w.(*synchronizedWriter); ok {
		return w
	}
	return &synchronizedWriter{w: w}
}

func (w *synchronizedWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.w.Write(p)
}
