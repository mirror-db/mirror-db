package telemetry

import (
	"bufio"
	"errors"
	"io"
	"net"
	"net/http"
	"sync"
	"time"
)

// RequestObserver receives the settled accounting of one request. Provider
// implements it; tests inject a counting sink instead, so recorder behaviour is
// testable without building a MeterProvider.
type RequestObserver interface {
	// RecordRequest is called exactly once per request.
	RecordRequest(mirror string, outcome Outcome, bodyBytes int64, duration time.Duration)
	// RecordFallback is called once per fall back decision.
	RecordFallback(mirror string, reason Reason)
}

// Recorder wraps the response writer of one proxied request. It counts the
// bytes the client actually accepted and settles the request exactly once when
// the handler returns. A HEAD never counts body bytes, even when a handler
// writes them: the method admits no response body.
//
// The response writer methods are all forwarded: Write and ReadFrom count,
// Flush and Hijack reach the underlying writer when it supports them, and
// Unwrap exposes it to http.ResponseController.
type Recorder struct {
	observer RequestObserver
	mirror   string
	rw       http.ResponseWriter
	started  time.Time
	// head suppresses the client byte count. A HEAD response may still have a
	// body written to the ResponseWriter (the server discards it), but the
	// client received no bytes, which is what the metric states.
	head bool

	mu         sync.Mutex
	outcome    Outcome
	bodyBytes  int64
	handlerEnd bool
	pending    bool
	finished   bool
	// frozenBytes and frozenDuration are taken at HandlerDone so a deferred
	// storage decision reports the handler's work, not the storage task's.
	frozenBytes    int64
	frozenDuration time.Duration
}

// NewRequestRecorder starts accounting for one request. method is used only to
// suppress client body bytes for HEAD; Write and ReadFrom still delegate
// normally. A nil observer still wraps the writer (the counting and forwarding
// behaviour is unconditional), which keeps a telemetry-less relay on the same
// code path.
func NewRequestRecorder(observer RequestObserver, w http.ResponseWriter, method, mirror string) *Recorder {
	return &Recorder{
		observer: observer,
		mirror:   mirror,
		rw:       w,
		started:  time.Now(),
		head:     method == http.MethodHead,
		outcome:  OutcomeBypass,
	}
}

// ResponseWriter returns the wrapped writer.
func (r *Recorder) ResponseWriter() http.ResponseWriter { return r.rw }

// Mirror is the resolved mount name this request belongs to.
func (r *Recorder) Mirror() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.mirror
}

// SetMirror records the mount once the request has been resolved. It must be
// called before HandlerDone and with a name taken from the manifest: a path or
// an arbitrary string would become a high-cardinality label.
func (r *Recorder) SetMirror(mirror string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	if !r.handlerEnd && !r.finished {
		r.mirror = mirror
	}
	r.mu.Unlock()
}

// Bytes reports the body bytes accepted so far.
func (r *Recorder) Bytes() int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.bodyBytes
}

// SetOutcome records the typed cache decision. Unknown values are ignored so a
// free-form string can never become a metric label. Calling it after the
// handler returned has no effect: the record is frozen by then.
func (r *Recorder) SetOutcome(outcome Outcome) {
	if r == nil || !outcome.valid() {
		return
	}
	r.mu.Lock()
	if !r.handlerEnd && !r.finished {
		r.outcome = outcome
	}
	r.mu.Unlock()
}

// Outcome reports the current decision.
func (r *Recorder) Outcome() Outcome {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.outcome
}

// Fallback counts one cache decision that fell back to the ordinary path. It is
// independent of the request record and may be called more than once.
func (r *Recorder) Fallback(reason Reason) {
	if r == nil || r.observer == nil || !reason.valid() {
		return
	}
	r.mu.Lock()
	mirror := r.mirror
	r.mu.Unlock()
	defer func() { _ = recover() }()
	r.observer.RecordFallback(mirror, reason)
}

// PendingStorage declares that the body will be stored, or abandoned, after the
// handler returns. HandlerDone then records nothing and FinishStorage owns the
// final outcome.
func (r *Recorder) PendingStorage() {
	if r == nil {
		return
	}
	r.mu.Lock()
	if !r.finished {
		r.pending = true
	}
	r.mu.Unlock()
}

// FinishStorage settles a deferred storage decision exactly once: stored maps
// to miss_stored, otherwise miss_unstored. It is safe to call from a detached
// task and safe to call after HandlerDone; the frozen byte count and handler
// duration are used.
func (r *Recorder) FinishStorage(stored bool) {
	if r == nil {
		return
	}
	r.mu.Lock()
	if r.finished {
		r.mu.Unlock()
		return
	}
	r.finished = true
	r.pending = false

	outcome := OutcomeMissUnstored
	if stored {
		outcome = OutcomeMissStored
	}
	bytes := r.bodyBytes
	duration := time.Since(r.started)
	if r.handlerEnd {
		bytes = r.frozenBytes
		duration = r.frozenDuration
	}
	mirror := r.mirror
	r.mu.Unlock()

	r.record(mirror, outcome, bytes, duration)
}

// HandlerDone freezes the request and records it once. Call it from a defer so
// a panicking handler still settles. When storage is pending the record waits
// for FinishStorage.
func (r *Recorder) HandlerDone() {
	if r == nil {
		return
	}
	r.mu.Lock()
	if r.handlerEnd || r.finished {
		r.mu.Unlock()
		return
	}
	r.handlerEnd = true
	r.frozenBytes = r.bodyBytes
	r.frozenDuration = time.Since(r.started)
	if r.pending {
		r.mu.Unlock()
		return
	}
	r.finished = true
	outcome := r.outcome
	bytes := r.frozenBytes
	duration := r.frozenDuration
	mirror := r.mirror
	r.mu.Unlock()

	r.record(mirror, outcome, bytes, duration)
}

// record delivers one settled measurement. A telemetry failure must not affect
// a response that has already been written, so a panicking observer is
// swallowed rather than propagated.
func (r *Recorder) record(mirror string, outcome Outcome, bodyBytes int64, duration time.Duration) {
	if r.observer == nil {
		return
	}
	defer func() { _ = recover() }()
	r.observer.RecordRequest(mirror, outcome, bodyBytes, duration)
}

// Header forwards to the wrapped writer.
func (r *Recorder) Header() http.Header { return r.rw.Header() }

// WriteHeader forwards to the wrapped writer.
func (r *Recorder) WriteHeader(status int) { r.rw.WriteHeader(status) }

// Write forwards and counts the bytes the writer accepted, including a partial
// write that returns an error.
func (r *Recorder) Write(p []byte) (int, error) {
	n, err := r.rw.Write(p)
	if n > 0 {
		r.addBytes(int64(n))
	}
	return n, err
}

// ReadFrom delegates to the wrapped writer's ReadFrom when it has one, so the
// fast file-send path is preserved. Otherwise it copies through a
// struct{io.Writer} view of this recorder, which hides ReadFrom from io.Copy
// and therefore cannot recurse into itself.
func (r *Recorder) ReadFrom(src io.Reader) (int64, error) {
	if rf, ok := r.rw.(io.ReaderFrom); ok {
		n, err := rf.ReadFrom(src)
		if n > 0 {
			r.addBytes(n)
		}
		return n, err
	}
	return io.Copy(struct{ io.Writer }{r}, src)
}

// Flush reaches the underlying writer when it can flush. net/http's
// ResponseController unwraps, but the direct type assertion is common enough
// that the method must exist on the recorder itself.
func (r *Recorder) Flush() {
	if f, ok := r.rw.(http.Flusher); ok {
		f.Flush()
	}
}

// Hijack reaches the underlying writer when it supports connection takeover.
// A handler that checks for http.Hijacker on this recorder would otherwise
// silently lose upgrades.
func (r *Recorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	if h, ok := r.rw.(http.Hijacker); ok {
		return h.Hijack()
	}
	return nil, nil, ErrHijackNotSupported
}

// Unwrap exposes the wrapped writer to http.ResponseController.
func (r *Recorder) Unwrap() http.ResponseWriter { return r.rw }

func (r *Recorder) addBytes(n int64) {
	if r.head || n <= 0 {
		return
	}
	r.mu.Lock()
	r.bodyBytes += n
	r.mu.Unlock()
}

// Compile-time interface checks: the recorder must be a drop-in response
// writer, including the opt-in capabilities handlers type-assert for.
var (
	_ http.ResponseWriter = (*Recorder)(nil)
	_ io.ReaderFrom       = (*Recorder)(nil)
	_ http.Flusher        = (*Recorder)(nil)
	_ http.Hijacker       = (*Recorder)(nil)
	_ interface {
		Unwrap() http.ResponseWriter
	} = (*Recorder)(nil)
)

// ErrHijackNotSupported is returned when the wrapped writer cannot hijack.
var ErrHijackNotSupported = errors.New("telemetry: underlying ResponseWriter does not support hijacking")
