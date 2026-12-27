package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/geektr-cloud/go-cloudflare-fastest-transport/engine"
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

type upstreamEdgeFailureReporter interface {
	ReportBodyFailure(engine.Edge)
}

// upstreamEdgeSelection belongs to one outbound request and remains reachable
// from its response body after the engine's synchronous callback has returned.
type upstreamEdgeSelection struct {
	edge atomic.Pointer[engine.Edge]
}

func (s *upstreamEdgeSelection) observe(edge engine.Edge) {
	selected := edge
	s.edge.Store(&selected)
}

func (s *upstreamEdgeSelection) get() (engine.Edge, bool) {
	if s == nil {
		return engine.Edge{}, false
	}
	selected := s.edge.Load()
	if selected == nil {
		return engine.Edge{}, false
	}
	return *selected, true
}

// activeSelectedEdge exposes the already-observed selection to the active
// assembly that takes ownership of this pending body. It performs no selection.
func (b *upstreamWatchdogBody) activeSelectedEdge() (engine.Edge, bool) {
	return b.selection.get()
}

// upstreamWatchdogTransport is deliberately the outermost transport wrapper.
// Byte telemetry stays inside it, so stalls are enforced even when telemetry is
// disabled and a stall is reported by exactly one body state transition.
type upstreamWatchdogTransport struct {
	base     http.RoundTripper
	config   config.UpstreamBodyConfig
	observer upstreamStallObserver
	reporter upstreamEdgeFailureReporter
}

func newUpstreamWatchdogTransport(base http.RoundTripper, cfg config.UpstreamBodyConfig, observer upstreamStallObserver, reporters ...upstreamEdgeFailureReporter) http.RoundTripper {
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
	var reporter upstreamEdgeFailureReporter
	if len(reporters) != 0 {
		reporter = reporters[0]
	}
	return &upstreamWatchdogTransport{base: base, config: cfg, observer: observer, reporter: reporter}
}

func (t *upstreamWatchdogTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	selection := &upstreamEdgeSelection{}
	ctx, cancel := context.WithCancel(req.Context())
	req = req.WithContext(engine.WithSelectionObserver(ctx, selection.observe))
	res, err := t.base.RoundTrip(req)
	if err != nil || res == nil || res.Body == nil {
		cancel()
		return res, err
	}
	res.Body = &upstreamWatchdogBody{
		body:      res.Body,
		ctx:       req.Context(),
		cancel:    cancel,
		config:    t.config,
		observer:  t.observer,
		reporter:  t.reporter,
		selection: selection,
		now:       time.Now,
	}
	return res, nil
}

// upstreamWatchdogBody serializes Read calls while allowing Close and the idle
// timer callback to run concurrently. Only actual pending Read time contributes
// to either liveness check; downstream time between Reads never does.
type upstreamWatchdogBody struct {
	body      io.ReadCloser
	ctx       context.Context
	cancel    context.CancelFunc
	config    config.UpstreamBodyConfig
	observer  upstreamStallObserver
	reporter  upstreamEdgeFailureReporter
	selection *upstreamEdgeSelection
	now       func() time.Time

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

	closeOnce  sync.Once
	closeErr   error
	cancelOnce sync.Once
	reportOnce sync.Once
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
		b.cancelContext()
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

	readStarted := b.timeNow()

	b.pending = true
	b.readSeq++
	seq := b.readSeq
	b.readTimer = time.AfterFunc(b.config.ReadIdleTimeout, func() { b.expireRead(seq) })
	b.mu.Unlock()

	n, err := b.body.Read(p)

	var observed *telemetry.StallReason
	b.mu.Lock()
	if b.pending && b.readSeq == seq {
		finished := b.timeNow()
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
		if err == nil {
			// The engine's observedBody saw a successful Read and therefore has
			// no failure to attribute. Only the watchdog's synchronous verdict
			// supplies the missing penalty/quarantine observation.
			b.reportEdgeFailure()
		}
		b.markStallRecorded()
		b.closeBody()
	}
	if stall != nil {
		if stallDone != nil {
			<-stallDone
		}
		if err == nil {
			// A timer may have set the stall while the underlying Read was still
			// pending. If that Read nevertheless returns success, the engine saw
			// no failure either; the Read return path supplies the same single
			// observation as the synchronous-verdict path above.
			b.reportEdgeFailure()
		}
		// The underlying Read returned before this cancellation. In particular,
		// the engine has already attributed the non-cancellation body failure.
		b.cancelContext()
		// Closing the underlying body can make a racing Read return bytes.
		// Those bytes arrived after the abort decision and are not deliverable.
		return 0, stall
	}
	if err != nil {
		// EOF and terminal transport errors release the per-request context after
		// the underlying engine Read has synchronously classified the result.
		b.cancelContext()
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
	if selected, ok := b.selection.get(); ok {
		log.Printf("upstream body stall: reason=%s pool_id=%d ip=%s", reason, selected.PoolID, selected.IP)
	} else {
		log.Printf("upstream body stall: reason=%s", reason)
	}
	if b.observer != nil {
		func() {
			defer func() { _ = recover() }()
			b.observer.RecordUpstreamStall(reason)
		}()
	}
}

func (b *upstreamWatchdogBody) timeNow() time.Time {
	if b.now != nil {
		return b.now()
	}
	return time.Now()
}

func (b *upstreamWatchdogBody) reportEdgeFailure() {
	b.reportOnce.Do(func() {
		if b.reporter == nil {
			return
		}
		selected, ok := b.selection.get()
		if !ok {
			return
		}
		defer func() { _ = recover() }()
		b.reporter.ReportBodyFailure(selected)
	})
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
// release a pending Read. A normal Close cancels the engine request first, so
// the close is not attributed as a body failure. After a stall, the Read return
// path performs cancellation only after the engine's failure observation.
func (b *upstreamWatchdogBody) Close() error {
	b.mu.Lock()
	b.closed = true
	b.readSeq++
	if b.readTimer != nil {
		b.readTimer.Stop()
		b.readTimer = nil
	}
	b.resetProgressLocked()
	cancelFirst := b.stall == nil
	b.mu.Unlock()
	if cancelFirst {
		b.cancelContext()
	}
	return b.closeBody()
}

func (b *upstreamWatchdogBody) cancelContext() {
	b.cancelOnce.Do(func() {
		if b.cancel != nil {
			b.cancel()
		}
	})
}

func (b *upstreamWatchdogBody) closeBody() error {
	b.closeOnce.Do(func() { b.closeErr = b.body.Close() })
	return b.closeErr
}
