package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net"
	"net/http"
	"strings"
	"sync"
	"syscall"

	"github.com/geektr-cloud/go-cloudflare-fastest-transport/engine"
	tiered "github.com/geektr-cloud/go-tiered-cache"
	httpadapter "github.com/geektr-cloud/go-tiered-cache/adapters/http"
	"github.com/mirror-db/mirror-db/tools/relay/activecache"
	"github.com/mirror-db/mirror-db/tools/relay/telemetry"
)

const activeSectionMaxAttempts = 3

var errActiveFullGetBudget = errors.New("relay active: complete GET fallback budget exhausted")

// activeRangeFallbackEligible admits only proof that the origin ignored Range.
// Network errors and HTTP statuses follow retry/terminal handling instead.
func activeRangeFallbackEligible(err error) bool {
	return errors.Is(err, httpadapter.ErrRangeUnsupported)
}

func activeInitialEdge(body io.ReadCloser) (engine.Edge, bool) {
	selected, ok := body.(interface {
		activeSelectedEdge() (engine.Edge, bool)
	})
	if !ok {
		return engine.Edge{}, false
	}
	return selected.activeSelectedEdge()
}

// activeStrongETag accepts exactly one complete, quoted strong validator. Weak,
// repeated, malformed and list-valued fields cannot authorize continuation.
func activeStrongETag(header http.Header) string {
	values := header.Values("ETag")
	if len(values) != 1 {
		return ""
	}
	value := strings.TrimSpace(values[0])
	if len(value) < 2 || value[0] != '"' || value[len(value)-1] != '"' {
		return ""
	}
	for index := 1; index < len(value)-1; index++ {
		char := value[index]
		if char < 0x21 || char == '"' || char == 0x7f {
			return ""
		}
	}
	return value
}

// activeAttempt owns one upstream exchange, including a body handed to the
// section reader. Its context is independent from other attempts so retry
// exclusions and cancellation never leak into a later RoundTrip.
type activeAttempt struct {
	source    *activeSource
	ctx       context.Context
	cancel    context.CancelFunc
	selection upstreamEdgeSelection
	once      sync.Once
}

func (s *activeSource) beginAttempt(parent context.Context, excluded []engine.Edge) (*activeAttempt, error) {
	if err := parent.Err(); err != nil {
		return nil, err
	}
	ctx := engine.WithExcludedEdges(parent, excluded...)
	ctx, cancel := context.WithCancel(ctx)
	attempt := &activeAttempt{source: s, cancel: cancel}
	attempt.ctx = engine.WithSelectionObserver(ctx, attempt.selection.observe)

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		cancel()
		return nil, httpadapter.ErrClosed
	}
	if s.attempts == nil {
		s.attempts = make(map[*activeAttempt]struct{})
	}
	s.attempts[attempt] = struct{}{}
	s.mu.Unlock()
	return attempt, nil
}

func (a *activeAttempt) finish() {
	if a == nil {
		return
	}
	a.once.Do(func() {
		a.cancel()
		a.source.mu.Lock()
		delete(a.source.attempts, a)
		a.source.mu.Unlock()
	})
}

func (a *activeAttempt) edge() (engine.Edge, bool) {
	if a == nil {
		return engine.Edge{}, false
	}
	return a.selection.get()
}

// closeAttempts cancels every in-flight RoundTrip or pending body Read. The
// attempt owners still close their own response bodies; cancellation is what
// makes Manager.Close and PassiveCache.Close stop network I/O immediately.
func (s *activeSource) closeAttempts() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	attempts := make([]*activeAttempt, 0, len(s.attempts))
	for attempt := range s.attempts {
		attempts = append(attempts, attempt)
	}
	s.mu.Unlock()
	for _, attempt := range attempts {
		attempt.cancel()
	}
}

// reserveFullGet spends the source-wide fallback budget before any request is
// made. One source can never run two fallback GETs, concurrently or across
// holes, and a discarded prefix can never exceed the declared object size.
func (s *activeSource) reserveFullGet(ctx context.Context, offset, length int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.closed {
		return httpadapter.ErrClosed
	}
	if offset < 0 || length < 0 {
		return fmt.Errorf("relay active: complete GET section offset=%d size=%d: %w", offset, length, tiered.ErrInvalidRange)
	}
	if s.fullGetUsed {
		return errActiveFullGetBudget
	}
	if s.size >= 0 {
		if offset >= s.size {
			return fmt.Errorf("relay active: complete GET section [%d,%d) outside extent %d: %w", offset, offset+length, s.size, tiered.ErrOutOfRange)
		}
		if length > s.size-offset {
			return fmt.Errorf("relay active: complete GET section [%d,%d) past extent %d: %w", offset, offset+length, s.size, tiered.ErrInvalidRange)
		}
		if s.fullGetDiscarded+offset > s.size {
			return fmt.Errorf("relay active: complete GET prefix %d exceeds object size %d: %w", offset, s.size, tiered.ErrInvalidRange)
		}
	}
	s.fullGetUsed = true
	return nil
}

// activeSectionReader owns one missing section from its first open until EOF,
// terminal failure, or Close. Only bytes returned to the tiered core advance
// offset. Intermediate transport failures stay inside this reader.
type activeSectionReader struct {
	source  *activeSource
	ctx     context.Context
	extents chan<- tiered.Extent

	readMu sync.Mutex
	mu     sync.Mutex

	offset    int64
	remaining int64
	attempts  int
	excluded  []engine.Edge

	pendingInitial bool
	nextFullGet    bool
	opening        *activeAttempt
	current        io.ReadCloser
	attempt        *activeAttempt
	pendingErr     error
	noReader       bool
	closed         bool

	closeOnce sync.Once
	closeErr  error
}

func (s *activeSource) readSection(ctx context.Context, offset, size int64, extents chan<- tiered.Extent) (io.ReadCloser, error) {
	if offset < 0 || size < 0 || size > math.MaxInt64-offset {
		return nil, fmt.Errorf("relay active: invalid section offset=%d size=%d: %w", offset, size, tiered.ErrInvalidRange)
	}
	ctx = withPolicyDecision(ctx, s.policy)
	// Hole fills and range reads are real upstream transfers made by the cache
	// chain, so they carry the cache source even though the reader that needed
	// them is not the seeding request.
	ctx = telemetry.WithUpstreamSource(ctx, telemetry.SourceCache, s.mirror)

	reader := &activeSectionReader{
		source:    s,
		ctx:       ctx,
		extents:   extents,
		offset:    offset,
		remaining: size,
	}
	// The tiered full reader deliberately asks for an overlong section to
	// discover EOF. A declared active extent already answers that question;
	// clamp both the upstream Range and this reader's strict byte budget to it.
	if s.size >= 0 && offset < s.size && reader.remaining > s.size-offset {
		reader.remaining = s.size - offset
	}

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil, httpadapter.ErrClosed
	}
	if s.first200 && !s.tookBody {
		if s.size >= 0 && offset >= s.size {
			s.mu.Unlock()
			sendActiveExtent(ctx, extents, s.size)
			return nil, s.terminal(ctx, fmt.Errorf("relay active: section [%d,%d) outside extent %d: %w",
				offset, offset+size, s.size, tiered.ErrOutOfRange))
		}
		if offset != 0 {
			s.mu.Unlock()
			// A partial plan raced ahead of the full reader. Leave the pending
			// body untouched for the full plan.
			return nil, errActivePartialFirst
		}
		s.tookBody = true
		reader.pendingInitial = true
	}
	s.mu.Unlock()

	if err := reader.openNext(); err != nil {
		return nil, s.terminal(ctx, err)
	}
	if reader.noReader {
		return nil, nil
	}
	return &notifyingReader{ReadCloser: reader, source: s, ctx: ctx}, nil
}

// openNext opens the initial attempt and hides recoverable opening failures
// until either an attempt succeeds or the bounded state machine reaches a
// terminal state. No Entry.Fail call happens here.
func (r *activeSectionReader) openNext() error {
	for {
		if err := r.parentErr(); err != nil {
			return err
		}
		if r.attempts >= activeSectionMaxAttempts {
			return errors.New("relay active: section attempt budget exhausted")
		}
		attempt, err := r.source.beginAttempt(r.ctx, r.excluded)
		if err != nil {
			return err
		}
		if err := r.registerOpening(attempt); err != nil {
			return err
		}
		r.attempts++

		modeFullGet := r.nextFullGet
		r.nextFullGet = false
		var body io.ReadCloser
		switch {
		case r.pendingInitial:
			r.pendingInitial = false
			body, err = r.source.upstream.Open(attempt.ctx, r.extents)
		case modeFullGet:
			body, err = r.source.openSectionFromFullGet(attempt.ctx, r.offset, r.remaining, r.extents)
		default:
			body, err = r.source.upstream.ReadSection(attempt.ctx, r.offset, r.remaining, r.extents)
		}
		if err == nil {
			if parentErr := r.parentErr(); parentErr != nil {
				if body != nil {
					_ = body.Close()
				}
				r.clearOpening(attempt)
				attempt.finish()
				return parentErr
			}
			if body == nil {
				r.clearOpening(attempt)
				attempt.finish()
				r.noReader = true
				return nil
			}
			// Only an adapter reader that actually reused the initial response
			// inherits that response's edge. A reader from a new RoundTrip keeps
			// its own selection (or no selection on proxy/DNS routes).
			if pending, ok := body.(httpadapter.PendingResponseReader); ok && pending.UsedPendingResponse() && r.source.hasInitialEdge {
				attempt.selection.observe(r.source.initialEdge)
			}
			if err := r.install(body, attempt); err != nil {
				return err
			}
			return nil
		}
		if body != nil {
			_ = body.Close()
		}
		if parentErr := r.parentErr(); parentErr != nil {
			r.finishOpening(attempt)
			return parentErr
		}

		// A 200 answering Range proves that this origin cannot fill the hole by
		// a range. It is the sole protocol failure eligible for the one complete
		// GET fallback. Actual representation mismatches never take this branch.
		if !modeFullGet && errors.Is(err, httpadapter.ErrRangeUnsupported) && r.attempts < activeSectionMaxAttempts {
			if reserveErr := r.source.reserveFullGet(attempt.ctx, r.offset, r.remaining); reserveErr != nil {
				r.finishOpening(attempt)
				return reserveErr
			}
			r.finishOpening(attempt)
			r.nextFullGet = true
			continue
		}
		if !modeFullGet && r.prepareRetry(err, attempt) {
			r.finishOpening(attempt)
			continue
		}
		r.finishOpening(attempt)
		return err
	}
}

func (r *activeSectionReader) registerOpening(attempt *activeAttempt) error {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		attempt.cancel()
		attempt.finish()
		return httpadapter.ErrClosed
	}
	if err := r.ctx.Err(); err != nil {
		r.mu.Unlock()
		attempt.cancel()
		attempt.finish()
		return err
	}
	r.opening = attempt
	r.mu.Unlock()
	return nil
}

func (r *activeSectionReader) clearOpening(attempt *activeAttempt) {
	r.mu.Lock()
	if r.opening == attempt {
		r.opening = nil
	}
	r.mu.Unlock()
}

func (r *activeSectionReader) finishOpening(attempt *activeAttempt) {
	r.clearOpening(attempt)
	attempt.finish()
}

func (r *activeSectionReader) install(body io.ReadCloser, attempt *activeAttempt) error {
	r.mu.Lock()
	if r.opening == attempt {
		r.opening = nil
	}
	if r.closed {
		r.mu.Unlock()
		attempt.cancel()
		_ = body.Close()
		attempt.finish()
		return httpadapter.ErrClosed
	}
	if err := r.ctx.Err(); err != nil {
		r.mu.Unlock()
		attempt.cancel()
		_ = body.Close()
		attempt.finish()
		return err
	}
	r.current = body
	r.attempt = attempt
	r.mu.Unlock()
	return nil
}

// prepareRetry applies the frozen retry predicate and records only the edge
// that actually failed. The log contains no cache key, URL, query, or error
// string (adapter errors often embed the target URL).
func (r *activeSectionReader) prepareRetry(err error, attempt *activeAttempt) bool {
	if !r.source.resume || r.attempts >= activeSectionMaxAttempts || !activeRecoverableSectionError(err) || r.parentErr() != nil {
		return false
	}
	if edge, ok := attempt.edge(); ok {
		alreadyExcluded := false
		for _, excluded := range r.excluded {
			if excluded == edge {
				alreadyExcluded = true
				break
			}
		}
		if !alreadyExcluded {
			r.excluded = append(r.excluded, edge)
		}
		log.Printf("relay active: retry offset=%d attempt=%d pool_id=%d ip=%s", r.offset, r.attempts+1, edge.PoolID, edge.IP)
	} else {
		log.Printf("relay active: retry offset=%d attempt=%d", r.offset, r.attempts+1)
	}
	return true
}

func (r *activeSectionReader) parentErr() error {
	r.mu.Lock()
	closed := r.closed
	r.mu.Unlock()
	if closed {
		return httpadapter.ErrClosed
	}
	return r.ctx.Err()
}

func (r *activeSectionReader) Read(p []byte) (int, error) {
	r.readMu.Lock()
	defer r.readMu.Unlock()
	if len(p) == 0 {
		return 0, nil
	}
	for {
		if err := r.parentErr(); err != nil {
			return 0, err
		}
		if r.remaining <= 0 {
			return 0, io.EOF
		}
		if r.noReader {
			return 0, io.EOF
		}
		if r.pendingErr != nil {
			err := r.pendingErr
			r.pendingErr = nil
			attempt := r.currentAttempt()
			_ = r.closeCurrent(false)
			if parentErr := r.parentErr(); parentErr != nil {
				return 0, parentErr
			}
			if r.prepareRetry(err, attempt) {
				if openErr := r.openNext(); openErr != nil {
					return 0, openErr
				}
				continue
			}
			return 0, err
		}

		r.mu.Lock()
		body := r.current
		attempt := r.attempt
		r.mu.Unlock()
		if body == nil {
			if err := r.openNext(); err != nil {
				return 0, err
			}
			continue
		}
		limit := int64(len(p))
		if limit > r.remaining {
			limit = r.remaining
		}
		n, err := body.Read(p[:limit])
		if n > 0 {
			// These bytes are being returned to the core in this call. Advance
			// exactly once; the failed attempt's own byte count is never used.
			r.offset += int64(n)
			r.remaining -= int64(n)
		}
		if err == nil {
			return n, nil
		}
		if r.remaining <= 0 {
			// A failure concurrent with the final byte cannot make a complete
			// section fail and must not trigger another upstream request.
			r.pendingErr = nil
			return n, nil
		}
		if errors.Is(err, io.EOF) {
			err = fmt.Errorf("relay active: section ended at offset %d with %d bytes unread: %w", r.offset, r.remaining, io.ErrUnexpectedEOF)
		}
		if n > 0 {
			// Deliver n first. The saved error is classified on the next Read,
			// after the core has accepted exactly these n bytes.
			r.pendingErr = err
			return n, nil
		}

		_ = r.closeCurrent(false)
		if parentErr := r.parentErr(); parentErr != nil {
			return 0, parentErr
		}
		if r.prepareRetry(err, attempt) {
			if openErr := r.openNext(); openErr != nil {
				return 0, openErr
			}
			continue
		}
		return 0, err
	}
}

func (r *activeSectionReader) currentAttempt() *activeAttempt {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.attempt
}

// closeCurrent releases one failed or completed attempt. Cancellation follows
// body Close on an observed failure so the engine can attribute that failure;
// an explicit reader Close cancels first and therefore creates no penalty.
func (r *activeSectionReader) closeCurrent(cancelFirst bool) error {
	r.mu.Lock()
	body := r.current
	attempt := r.attempt
	r.current = nil
	r.attempt = nil
	r.mu.Unlock()
	if attempt != nil && cancelFirst {
		attempt.cancel()
	}
	var err error
	if body != nil {
		err = body.Close()
	}
	if attempt != nil {
		attempt.finish()
	}
	return err
}

func (r *activeSectionReader) Close() error {
	r.closeOnce.Do(func() {
		r.mu.Lock()
		r.closed = true
		opening := r.opening
		r.opening = nil
		r.mu.Unlock()
		if opening != nil {
			opening.cancel()
			opening.finish()
		}
		r.closeErr = r.closeCurrent(true)
	})
	return r.closeErr
}

// activeRecoverableSectionError is deliberately narrower than "not a known
// terminal error". Unknown, configuration, HTTP protocol and representation
// failures do not retry. Only body-liveness, premature EOF and network
// transport failures can spend another attempt.
func activeRecoverableSectionError(err error) bool {
	if err == nil ||
		errors.Is(err, context.Canceled) ||
		errors.Is(err, context.DeadlineExceeded) ||
		errors.Is(err, httpadapter.ErrClosed) ||
		errors.Is(err, activecache.ErrClosed) ||
		errors.Is(err, engine.ErrNoAvailableEdge) ||
		errors.Is(err, httpadapter.ErrRepresentationChanged) ||
		errors.Is(err, httpadapter.ErrInvalidContentRange) ||
		errors.Is(err, httpadapter.ErrUnsupportedContentEncoding) ||
		errors.Is(err, httpadapter.ErrRangeUnsupported) ||
		errors.Is(err, tiered.ErrClosed) ||
		errors.Is(err, tiered.ErrInvalidRange) ||
		errors.Is(err, tiered.ErrOutOfRange) ||
		errors.Is(err, tiered.ErrExtentConflict) ||
		errors.Is(err, tiered.ErrTooManyUpstreams) ||
		errors.Is(err, tiered.ErrTooManyDownstreams) ||
		errors.Is(err, errActivePartialFirst) ||
		errors.Is(err, errActiveFullGetBudget) ||
		errors.Is(err, net.ErrClosed) {
		return false
	}
	var statusErr *httpadapter.HTTPStatusError
	if errors.As(err, &statusErr) {
		return false
	}
	if isUpstreamStall(err) || errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.ECONNABORTED) ||
		errors.Is(err, syscall.ETIMEDOUT) || errors.Is(err, syscall.EPIPE) {
		return true
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return dnsErr.Timeout() || dnsErr.Temporary()
	}
	var networkErr net.Error
	return errors.As(err, &networkErr)
}
