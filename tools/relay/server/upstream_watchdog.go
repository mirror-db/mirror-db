package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"sync"
	"time"

	"github.com/mirror-db/mirror-db/tools/relay/config"
	"github.com/mirror-db/mirror-db/tools/relay/telemetry"
)

// UpstreamStallError reports a response body aborted by the liveness watchdog.
// It never wraps context.Canceled or context.DeadlineExceeded: an upstream
// stall and a caller cancellation are different operational facts.
type UpstreamStallError struct {
	Reason telemetry.StallReason
}

func (e *UpstreamStallError) Error() string {
	if e == nil {
		return "upstream body stalled"
	}
	return fmt.Sprintf("upstream body stalled: %s", e.Reason)
}

// Is lets errors.Is match every stall with an empty target reason, or one
// particular reason with a populated target.
func (e *UpstreamStallError) Is(target error) bool {
	t, ok := target.(*UpstreamStallError)
	return ok && t != nil && e != nil && (t.Reason == "" || t.Reason == e.Reason)
}

func isUpstreamStall(err error) bool {
	var stall *UpstreamStallError
	return errors.As(err, &stall)
}

type upstreamStallObserver interface {
	RecordUpstreamStall(telemetry.StallReason)
}

// upstreamWatchdogTransport is deliberately the outermost transport wrapper.
// Byte telemetry stays inside it, so stalls are enforced even when telemetry is
// disabled and a stall is reported by exactly one body state transition.
type upstreamWatchdogTransport struct {
	base     http.RoundTripper
	config   config.UpstreamBodyConfig
	observer upstreamStallObserver
}

func newUpstreamWatchdogTransport(base http.RoundTripper, cfg config.UpstreamBodyConfig, observer upstreamStallObserver) http.RoundTripper {
	if base == nil {
		base = http.DefaultTransport
	}
	if cfg.ReadIdleTimeout <= 0 {
		cfg.ReadIdleTimeout = config.DefaultUpstreamReadIdleTimeout
	}
	if cfg.LowProgressWindow <= 0 {
		cfg.LowProgressWindow = config.DefaultUpstreamLowProgressWindow
	}
	if cfg.LowProgressMinBytes == 0 {
		cfg.LowProgressMinBytes = config.DefaultUpstreamLowProgressMinBytes
	}
	return &upstreamWatchdogTransport{base: base, config: cfg, observer: observer}
}

func (t *upstreamWatchdogTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	res, err := t.base.RoundTrip(req)
	if err != nil || res == nil || res.Body == nil {
		return res, err
	}
	res.Body = &upstreamWatchdogBody{
		body:     res.Body,
		ctx:      req.Context(),
		config:   t.config,
		observer: t.observer,
	}
	return res, nil
}

// upstreamWatchdogBody serializes Read calls while allowing Close and the idle
// timer callback to run concurrently. Only actual pending Read time contributes
// to either liveness check; downstream time between Reads never does.
type upstreamWatchdogBody struct {
	body     io.ReadCloser
	ctx      context.Context
	config   config.UpstreamBodyConfig
	observer upstreamStallObserver

	readMu sync.Mutex
	mu     sync.Mutex

	closed    bool
	stall     *UpstreamStallError
	stallDone chan struct{}
	stallOnce sync.Once
	pending   bool
	readSeq   uint64
	readTimer *time.Timer

	progressElapsed time.Duration
	progressBytes   int64

	closeOnce sync.Once
	closeErr  error
}

func (b *upstreamWatchdogBody) Read(p []byte) (int, error) {
	b.readMu.Lock()
	defer b.readMu.Unlock()

	b.mu.Lock()
	if b.stall != nil {
		err, done := b.stall, b.stallDone
		b.mu.Unlock()
		if done != nil {
			<-done
		}
		return 0, err
	}
	if b.closed {
		b.mu.Unlock()
		return 0, io.ErrClosedPipe
	}
	if len(p) == 0 {
		b.mu.Unlock()
		return 0, nil
	}

	readStarted := time.Now()

	b.pending = true
	b.readSeq++
	seq := b.readSeq
	b.readTimer = time.AfterFunc(b.config.ReadIdleTimeout, func() { b.expireRead(seq) })
	b.mu.Unlock()

	n, err := b.body.Read(p)

	var observed *telemetry.StallReason
	b.mu.Lock()
	if b.pending && b.readSeq == seq {
		finished := time.Now()
		if b.stall == nil && !b.contextDone() && finished.Sub(readStarted) >= b.config.ReadIdleTimeout {
			// The timer and a racing Read may wake at the same instant. The
			// pending-Read duration is authoritative even if the Read acquires
			// the mutex first.
			if b.setStallLocked(telemetry.StallReadIdle) {
				reason := telemetry.StallReadIdle
				observed = &reason
			}
		}
		if b.stall == nil && !b.contextDone() && err == nil && b.config.LowProgressMinBytes >= 0 {
			// Only this underlying Read's latency is upstream demand time.
			// Every inter-Read interval belongs to the downstream and is
			// excluded, however short or long it is.
			b.progressElapsed += max(finished.Sub(readStarted), 0)
			b.progressBytes += int64(n)
			switch {
			case b.progressBytes >= b.config.LowProgressMinBytes:
				// Reaching the threshold rolls the accounting window at once.
				b.resetProgressLocked()
			case b.progressElapsed >= b.config.LowProgressWindow:
				if b.setStallLocked(telemetry.StallLowProgress) {
					reason := telemetry.StallLowProgress
					observed = &reason
				}
			}
		} else if b.contextDone() {
			b.resetProgressLocked()
		}
		b.pending = false
		if b.readTimer != nil {
			b.readTimer.Stop()
			b.readTimer = nil
		}
	}
	stall := b.stall
	stallDone := b.stallDone
	b.mu.Unlock()
	if observed != nil {
		b.recordStall(*observed)
		b.markStallRecorded()
		b.closeBody()
	}
	if stall != nil {
		if stallDone != nil {
			<-stallDone
		}
		// Closing the underlying body can make a racing Read return bytes.
		// Those bytes arrived after the abort decision and are not deliverable.
		return 0, stall
	}
	return n, err
}

func (b *upstreamWatchdogBody) expireRead(seq uint64) {
	b.mu.Lock()
	if !b.pending || b.readSeq != seq || b.closed || b.stall != nil || b.contextDone() {
		b.mu.Unlock()
		return
	}
	stall := b.setStallLocked(telemetry.StallReadIdle)
	b.mu.Unlock()
	if stall {
		b.recordStall(telemetry.StallReadIdle)
		b.markStallRecorded()
		b.closeBody()
	}
}

// setStallLocked performs the only stall transition. The caller records and
// closes after releasing mu, so observer code and Body.Close never run under
// the watchdog lock.
func (b *upstreamWatchdogBody) setStallLocked(reason telemetry.StallReason) bool {
	if b.stall != nil || b.closed {
		return false
	}
	b.stall = &UpstreamStallError{Reason: reason}
	if b.stallDone == nil {
		b.stallDone = make(chan struct{})
	}
	if b.readTimer != nil {
		b.readTimer.Stop()
		b.readTimer = nil
	}
	b.resetProgressLocked()
	return true
}

func (b *upstreamWatchdogBody) recordStall(reason telemetry.StallReason) {
	log.Printf("upstream body stall: reason=%s", reason)
	if b.observer != nil {
		func() {
			defer func() { _ = recover() }()
			b.observer.RecordUpstreamStall(reason)
		}()
	}
}

func (b *upstreamWatchdogBody) markStallRecorded() {
	b.stallOnce.Do(func() { close(b.stallDone) })
}

func (b *upstreamWatchdogBody) resetProgressLocked() {
	b.progressElapsed = 0
	b.progressBytes = 0
}

func (b *upstreamWatchdogBody) contextDone() bool {
	return b.ctx != nil && b.ctx.Err() != nil
}

// Close is idempotent, disarms the idle timer and closes the underlying body to
// release a pending Read. It deliberately does not create a stall observation.
func (b *upstreamWatchdogBody) Close() error {
	b.mu.Lock()
	b.closed = true
	b.readSeq++
	if b.readTimer != nil {
		b.readTimer.Stop()
		b.readTimer = nil
	}
	b.resetProgressLocked()
	b.mu.Unlock()
	return b.closeBody()
}

func (b *upstreamWatchdogBody) closeBody() error {
	b.closeOnce.Do(func() { b.closeErr = b.body.Close() })
	return b.closeErr
}
