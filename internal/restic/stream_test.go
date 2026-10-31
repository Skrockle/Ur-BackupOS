package restic

import (
	"context"
	"errors"
	"io"
	"testing"
	"time"
)

func TestNativeStreamJoinsProducerAfterConsumerRefusal(t *testing.T) {
	joined := make(chan struct{})
	result, err := consumeNativeStream(context.Background(), func(_ context.Context, w io.Writer) (nativeResult, error) {
		defer close(joined)
		_, _ = w.Write(make([]byte, 8<<20))
		return nativeResult{Started: true, Quiet: true, Exit: 1}, ErrEngine
	}, func(io.Reader) error { return ErrIdentity })
	if !errors.Is(err, ErrIdentity) || !result.Quiet {
		t.Fatal("consumer refusal or native quiescence lost", err)
	}
	select {
	case <-joined:
	default:
		t.Fatal("native producer not joined")
	}
}

func TestNativeStreamDoesNotTrustConsumerWithoutQuietProducer(t *testing.T) {
	_, err := consumeNativeStream(context.Background(), func(_ context.Context, w io.Writer) (nativeResult, error) {
		_, _ = w.Write([]byte("synthetic"))
		return nativeResult{Started: true, Quiet: false, Exit: -1}, ErrEngine
	}, func(r io.Reader) error { _, err := io.Copy(io.Discard, r); return err })
	if !errors.Is(err, ErrUncertain) {
		t.Fatal("unconfirmed native process granted content success", err)
	}
}

func TestNativeStreamCancellationUnblocksBothPipeOwners(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	entered := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		_, err := consumeNativeStream(ctx, func(ctx context.Context, w io.Writer) (nativeResult, error) {
			close(entered)
			<-ctx.Done()
			_, _ = w.Write([]byte("never accepted"))
			return nativeResult{Started: true, Quiet: true, Exit: 1}, ErrEngine
		}, func(r io.Reader) error { _, err := io.Copy(io.Discard, r); return err })
		done <- err
	}()
	<-entered
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("canceled content accepted")
		}
	case <-time.After(time.Second):
		t.Fatal("cancellation did not join pipe owners")
	}
}

func TestNativeStreamRefusesUnreadOutputAndRetainsStartFailure(t *testing.T) {
	_, err := consumeNativeStream(context.Background(), func(_ context.Context, w io.Writer) (nativeResult, error) {
		_, _ = w.Write([]byte("unread"))
		return nativeResult{Started: true, Quiet: true}, nil
	}, func(io.Reader) error { return nil })
	if !errors.Is(err, ErrProtocol) {
		t.Fatal("unread output silently accepted", err)
	}
	_, err = consumeNativeStream(context.Background(), func(context.Context, io.Writer) (nativeResult, error) {
		return nativeResult{Quiet: true, Exit: -1}, ErrUnavailable
	}, func(r io.Reader) error { _, err := io.Copy(io.Discard, r); return err })
	if !errors.Is(err, ErrUnavailable) {
		t.Fatal("empty EOF replaced native start failure", err)
	}
}
