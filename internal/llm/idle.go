package llm

import (
	"context"
	"fmt"
	"io"
	"time"
)

// idleTimeout is how long a provider may stay silent before a request is given
// up. Reasoning models can think for minutes before the first token.
const idleTimeout = 5 * time.Minute

// idleWatch cancels a request when nothing has arrived for a while. A reply may
// take any length of time as long as data keeps coming.
type idleWatch struct {
	timer  *time.Timer
	limit  time.Duration
	cancel context.CancelCauseFunc
	err    error
}

func watchIdle(ctx context.Context, provider string, limit time.Duration) (context.Context, *idleWatch) {
	ctx, cancel := context.WithCancelCause(ctx)
	w := &idleWatch{limit: limit, cancel: cancel}
	w.err = &APIError{Provider: provider, Message: fmt.Sprintf("no data received for %s, so the request was stopped; try again or pick another model", limit)}
	w.timer = time.AfterFunc(limit, func() { cancel(w.err) })
	return ctx, w
}

func (w *idleWatch) touch() { w.timer.Reset(w.limit) }

func (w *idleWatch) stop() {
	w.timer.Stop()
	w.cancel(nil)
}

// reader reports every read that returns data to the watch.
func (w *idleWatch) reader(r io.Reader) io.Reader { return &idleReader{r, w} }

type idleReader struct {
	r io.Reader
	w *idleWatch
}

func (i *idleReader) Read(p []byte) (int, error) {
	n, err := i.r.Read(p)
	if n > 0 {
		i.w.touch()
	}
	return n, err
}
