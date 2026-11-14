package restic

import (
	"context"
	"io"
	"time"
)

// consumeNativeStream joins both owners even when the consumer refuses a
// partial stream. Cancellation closes both pipe ends, so Cmd.Wait cannot be
// left waiting for a copy goroutine blocked in an abandoned PipeWriter.
func consumeNativeStream(ctx context.Context, produce func(context.Context, io.Writer) (nativeResult, error), consume func(io.Reader) error) (nativeResult, error) {
	operation, cancel := context.WithCancel(ctx)
	r, w := io.Pipe()
	closed := make(chan struct{})
	stop := context.AfterFunc(operation, func() { _ = r.CloseWithError(ErrUnavailable); _ = w.CloseWithError(ErrUnavailable); close(closed) })
	defer func() {
		if !stop() {
			<-closed
		}
		cancel()
		_ = r.Close()
		_ = w.Close()
	}()
	type outcome struct {
		result nativeResult
		err    error
	}
	done := make(chan outcome, 1)
	go func() { result, err := produce(operation, w); _ = w.Close(); done <- outcome{result, err} }()
	consumerErr := consume(r)
	if consumerErr == nil {
		var extra [1]byte
		n, err := r.Read(extra[:])
		if n != 0 || err != io.EOF {
			consumerErr = ErrProtocol
		}
	}
	if consumerErr != nil {
		_ = r.CloseWithError(consumerErr)
		cancel()
	}
	finished := <-done
	if !finished.result.Quiet {
		return finished.result, ErrUncertain
	}
	if ctx.Err() != nil {
		return finished.result, ErrUnavailable
	}
	if !finished.result.Started && finished.err != nil {
		return finished.result, finished.err
	}
	if consumerErr != nil {
		return finished.result, consumerErr
	}
	return finished.result, finished.err
}

func (e *engine) invokeStream(ctx context.Context, b Binding, password []byte, creds *s3Credentials, consume func(io.Reader) error, args ...string) (nativeResult, error) {
	return consumeNativeStream(ctx, func(operation context.Context, w io.Writer) (nativeResult, error) {
		return e.invokeOutput(operation, b, password, creds, time.Time{}, w, args...)
	}, consume)
}
