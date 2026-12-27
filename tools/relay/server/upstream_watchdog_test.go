package server

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/mirror-db/mirror-db/tools/relay/config"
	"github.com/mirror-db/mirror-db/tools/relay/telemetry"
)

type watchdogRoundTripperFunc func(*http.Request) (*http.Response, error)

func (f watchdogRoundTripperFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

type stallCounts struct {
	mu      sync.Mutex
	reasons []telemetry.StallReason
}

func (c *stallCounts) RecordUpstreamStall(reason telemetry.StallReason) {
	c.mu.Lock()
	c.reasons = append(c.reasons, reason)
	c.mu.Unlock()
}

func (c *stallCounts) all() []telemetry.StallReason {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]telemetry.StallReason(nil), c.reasons...)
}

func roundTripWatchdogBody(t *testing.T, ctx context.Context, body io.ReadCloser, cfg config.UpstreamBodyConfig, observer upstreamStallObserver) io.ReadCloser {
	t.Helper()
	rt := newUpstreamWatchdogTransport(watchdogRoundTripperFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: body, Request: req}, nil
	}), cfg, observer)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://upstream.invalid/object", nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := rt.RoundTrip(req)
	if err != nil {
		t.Fatalf("RoundTrip: %v", err)
	}
	return res.Body
}

type blockingWatchdogBody struct {
	entered    chan struct{}
	release    chan struct{}
	late       []byte
	enterOnce  sync.Once
	closeOnce  sync.Once
	closeCalls atomic.Int32
}

func newBlockingWatchdogBody(late []byte) *blockingWatchdogBody {
	b := &blockingWatchdogBody{
		entered: make(chan struct{}),
		release: make(chan struct{}),
		late:    late,
	}
	return b
}

func (b *blockingWatchdogBody) Read(p []byte) (int, error) {
	b.enterOnce.Do(func() { close(b.entered) })
	<-b.release
	if len(b.late) != 0 {
		return copy(p, b.late), nil
	}
	return 0, io.ErrClosedPipe
}

func (b *blockingWatchdogBody) Close() error {
	b.closeCalls.Add(1)
	b.closeOnce.Do(func() { close(b.release) })
	return nil
}

type readResult struct {
	n   int
	err error
}

func TestUpstreamWatchdogReadIdleDiscardsLateBytes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		counts := &stallCounts{}
		body := newBlockingWatchdogBody([]byte("late"))
		wrapped := roundTripWatchdogBody(t, context.Background(), body, config.UpstreamBodyConfig{
			ReadIdleTimeout:     10 * time.Second,
			LowProgressWindow:   60 * time.Second,
			LowProgressMinBytes: 512 << 10,
		}, counts)

		result := make(chan readResult, 1)
		go func() {
			n, err := wrapped.Read(make([]byte, 16))
			result <- readResult{n: n, err: err}
		}()
		<-body.entered
		time.Sleep(10 * time.Second)
		got := <-result
		if got.n != 0 {
			t.Fatalf("post-stall bytes delivered: n=%d", got.n)
		}
		if !errors.Is(got.err, &UpstreamStallError{}) ||
			!errors.Is(got.err, &UpstreamStallError{Reason: telemetry.StallReadIdle}) {
			t.Fatalf("error = %v, want read_idle stall", got.err)
		}
		if errors.Is(got.err, context.Canceled) || errors.Is(got.err, context.DeadlineExceeded) {
			t.Fatalf("stall wraps a context error: %v", got.err)
		}
		if reasons := counts.all(); len(reasons) != 1 || reasons[0] != telemetry.StallReadIdle {
			t.Fatalf("stall observations = %v", reasons)
		}
		if got := body.closeCalls.Load(); got != 1 {
			t.Fatalf("underlying Close calls = %d, want 1", got)
		}
		if err := wrapped.Close(); err != nil {
			t.Fatal(err)
		}
		if err := wrapped.Close(); err != nil {
			t.Fatal(err)
		}
		if got := body.closeCalls.Load(); got != 1 {
			t.Fatalf("idempotent Close reached body %d times", got)
		}
		if n, err := wrapped.Read(make([]byte, 1)); n != 0 || !errors.Is(err, &UpstreamStallError{}) {
			t.Fatalf("read after stall = (%d,%v)", n, err)
		}
	})
}

// dripWatchdogBody emits one byte per interval, or exits at once when Close
// aborts a pending timer. It models an adapter or tiered reader that always has
// another Read pending.
type dripWatchdogBody struct {
	interval time.Duration
	chunk    int
	closed   chan struct{}
	once     sync.Once
}

func (b *dripWatchdogBody) Read(p []byte) (int, error) {
	timer := time.NewTimer(b.interval)
	defer timer.Stop()
	select {
	case <-timer.C:
		n := min(b.chunk, len(p))
		for i := 0; i < n; i++ {
			p[i] = byte(i)
		}
		return n, nil
	case <-b.closed:
		return 0, io.ErrClosedPipe
	}
}

func (b *dripWatchdogBody) Close() error {
	b.once.Do(func() { close(b.closed) })
	return nil
}

func TestUpstreamWatchdogLowProgressCatchesContinuousDrip(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		counts := &stallCounts{}
		body := &dripWatchdogBody{interval: 5 * time.Second, chunk: 1, closed: make(chan struct{})}
		wrapped := roundTripWatchdogBody(t, context.Background(), body, config.UpstreamBodyConfig{
			ReadIdleTimeout:     10 * time.Second,
			LowProgressWindow:   60 * time.Second,
			LowProgressMinBytes: 32,
		}, counts)
		result := make(chan readResult, 1)
		go func() {
			total := 0
			for {
				n, err := wrapped.Read(make([]byte, 8))
				total += n
				if err != nil {
					result <- readResult{n: total, err: err}
					return
				}
			}
		}()
		got := <-result
		if got.n >= 32 {
			t.Fatalf("low-progress threshold was reached: %d bytes", got.n)
		}
		if !errors.Is(got.err, &UpstreamStallError{Reason: telemetry.StallLowProgress}) {
			t.Fatalf("drip error = %v, want low_progress", got.err)
		}
		if reasons := counts.all(); len(reasons) != 1 || reasons[0] != telemetry.StallLowProgress {
			t.Fatalf("stall observations = %v", reasons)
		}
		_ = wrapped.Close()
	})
}

func TestUpstreamWatchdogHealthyStreamAndBackpressure(t *testing.T) {
	t.Run("rolling progress windows do not kill a healthy slow stream", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			counts := &stallCounts{}
			body := &dripWatchdogBody{interval: 5 * time.Second, chunk: 16, closed: make(chan struct{})}
			wrapped := roundTripWatchdogBody(t, context.Background(), body, config.UpstreamBodyConfig{
				ReadIdleTimeout:     10 * time.Second,
				LowProgressWindow:   60 * time.Second,
				LowProgressMinBytes: 32,
			}, counts)
			result := make(chan readResult, 1)
			go func() {
				total := 0
				for i := 0; i < 4; i++ {
					n, err := wrapped.Read(make([]byte, 16))
					total += n
					if err != nil {
						result <- readResult{n: total, err: err}
						return
					}
				}
				result <- readResult{n: total}
			}()
			got := <-result
			if got.err != nil || got.n != 64 {
				t.Fatalf("healthy stream = (%d,%v), want (64,nil)", got.n, got.err)
			}
			_ = wrapped.Close()
			if reasons := counts.all(); len(reasons) != 0 {
				t.Fatalf("healthy stream stalls = %v", reasons)
			}
		})
	})

	t.Run("no pending read means client backpressure", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			counts := &stallCounts{}
			wrapped := roundTripWatchdogBody(t, context.Background(), io.NopCloser(strings.NewReader("ok")), config.UpstreamBodyConfig{
				ReadIdleTimeout:     10 * time.Second,
				LowProgressWindow:   60 * time.Second,
				LowProgressMinBytes: 32,
			}, counts)
			n, err := wrapped.Read(make([]byte, 2))
			if n != 2 || err != nil {
				t.Fatalf("first Read = (%d,%v)", n, err)
			}
			// The downstream is not asking for bytes while a slow writer drains.
			// Wall time elapses without adding any pending-read time.
			time.Sleep(2 * time.Minute)
			n, err = wrapped.Read(make([]byte, 2))
			if n != 0 || !errors.Is(err, io.EOF) {
				t.Fatalf("Read after backpressure = (%d,%v)", n, err)
			}
			_ = wrapped.Close()
			if reasons := counts.all(); len(reasons) != 0 {
				t.Fatalf("backpressure stalls = %v", reasons)
			}
		})
	})
}

func TestUpstreamWatchdogLongGapPausesLowProgress(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		counts := &stallCounts{}
		body := &dripWatchdogBody{interval: 0, chunk: 1, closed: make(chan struct{})}
		wrapped := roundTripWatchdogBody(t, context.Background(), body, config.UpstreamBodyConfig{
			ReadIdleTimeout:     10 * time.Second,
			LowProgressWindow:   60 * time.Second,
			LowProgressMinBytes: 32,
		}, counts)
		for i := 0; i < 8; i++ {
			if n, err := wrapped.Read(make([]byte, 1)); n != 1 || err != nil {
				t.Fatalf("Read %d = (%d,%v)", i, n, err)
			}
			// Long gaps are downstream demand too; like short gaps, they add zero
			// pending-read time to the low-progress accounting.
			time.Sleep(10 * time.Second)
		}
		_ = wrapped.Close()
		if reasons := counts.all(); len(reasons) != 0 {
			t.Fatalf("long-gap stalls = %v", reasons)
		}
	})
}

func TestUpstreamWatchdogShortGapsExcludeClientBackpressure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		counts := &stallCounts{}
		// Every upstream Read has a small delay, while the client waits only
		// 3-9s between reads. The old wall-clock window accumulated those gaps
		// and eventually called this low progress despite tiny pending time.
		body := &dripWatchdogBody{interval: 100 * time.Millisecond, chunk: 1, closed: make(chan struct{})}
		wrapped := roundTripWatchdogBody(t, context.Background(), body, config.UpstreamBodyConfig{
			ReadIdleTimeout:     10 * time.Second,
			LowProgressWindow:   60 * time.Second,
			LowProgressMinBytes: 32,
		}, counts)
		gaps := []time.Duration{3 * time.Second, 6 * time.Second, 9 * time.Second}
		for i := 0; i < 24; i++ {
			if n, err := wrapped.Read(make([]byte, 1)); n != 1 || err != nil {
				t.Fatalf("Read %d = (%d,%v)", i, n, err)
			}
			time.Sleep(gaps[i%len(gaps)])
		}
		_ = wrapped.Close()
		if reasons := counts.all(); len(reasons) != 0 {
			t.Fatalf("short-gap client backpressure stalls = %v", reasons)
		}
	})
}

func TestUpstreamWatchdogCloseAndCancellationAreNotStalls(t *testing.T) {
	t.Run("close releases a blocked read", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			counts := &stallCounts{}
			body := newBlockingWatchdogBody(nil)
			wrapped := roundTripWatchdogBody(t, context.Background(), body, config.UpstreamBodyConfig{
				ReadIdleTimeout:     10 * time.Second,
				LowProgressWindow:   60 * time.Second,
				LowProgressMinBytes: 32,
			}, counts)
			result := make(chan readResult, 1)
			go func() {
				n, err := wrapped.Read(make([]byte, 1))
				result <- readResult{n: n, err: err}
			}()
			<-body.entered
			_ = wrapped.Close()
			got := <-result
			if got.n != 0 || !errors.Is(got.err, io.ErrClosedPipe) {
				t.Fatalf("Close Read = (%d,%v)", got.n, got.err)
			}
			if reasons := counts.all(); len(reasons) != 0 {
				t.Fatalf("Close stalls = %v", reasons)
			}
		})
	})

	t.Run("client cancellation suppresses the timer", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			counts := &stallCounts{}
			body := newBlockingWatchdogBody(nil)
			wrapped := roundTripWatchdogBody(t, ctx, body, config.UpstreamBodyConfig{
				ReadIdleTimeout:     10 * time.Second,
				LowProgressWindow:   60 * time.Second,
				LowProgressMinBytes: 32,
			}, counts)
			result := make(chan readResult, 1)
			go func() {
				n, err := wrapped.Read(make([]byte, 1))
				result <- readResult{n: n, err: err}
			}()
			<-body.entered
			cancel()
			time.Sleep(time.Minute)
			if reasons := counts.all(); len(reasons) != 0 {
				t.Fatalf("cancellation stalls = %v", reasons)
			}
			_ = wrapped.Close()
			<-result
		})
	})
}
