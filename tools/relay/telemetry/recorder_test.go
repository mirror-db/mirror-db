package telemetry

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type requestRecord struct {
	mirror   string
	outcome  Outcome
	bodySize int64
	duration time.Duration
}

type fallbackRecord struct {
	mirror string
	reason Reason
}

// fakeObserver is the recorder's seam: it proves exactly-once without building
// a MeterProvider.
type fakeObserver struct {
	mu            sync.Mutex
	requests      []requestRecord
	fallbacks     []fallbackRecord
	panicRequests bool
	panicFallback bool
}

func (o *fakeObserver) RecordRequest(mirror string, outcome Outcome, bodyBytes int64, duration time.Duration) {
	if o.panicRequests {
		panic("observer failure")
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	o.requests = append(o.requests, requestRecord{mirror, outcome, bodyBytes, duration})
}

func (o *fakeObserver) RecordFallback(mirror string, reason Reason) {
	if o.panicFallback {
		panic("observer failure")
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	o.fallbacks = append(o.fallbacks, fallbackRecord{mirror, reason})
}

func (o *fakeObserver) requestRecords() []requestRecord {
	o.mu.Lock()
	defer o.mu.Unlock()
	return append([]requestRecord(nil), o.requests...)
}

func (o *fakeObserver) fallbackRecords() []fallbackRecord {
	o.mu.Lock()
	defer o.mu.Unlock()
	return append([]fallbackRecord(nil), o.fallbacks...)
}

func TestRecorderCountsWritesAndSettlesOnce(t *testing.T) {
	obs := &fakeObserver{}
	w := httptest.NewRecorder()
	rec := NewRequestRecorder(obs, w, http.MethodGet, "dcr")

	rec.WriteHeader(http.StatusOK)
	if _, err := rec.Write([]byte("hello")); err != nil {
		t.Fatal(err)
	}
	rec.SetOutcome(OutcomeHit)
	rec.HandlerDone()
	rec.HandlerDone()

	records := obs.requestRecords()
	if len(records) != 1 {
		t.Fatalf("records = %d, want 1", len(records))
	}
	if records[0].mirror != "dcr" || records[0].outcome != OutcomeHit || records[0].bodySize != 5 {
		t.Fatalf("record = %+v", records[0])
	}
	if records[0].duration < 0 {
		t.Fatalf("negative duration %v", records[0].duration)
	}
	if w.Code != http.StatusOK || w.Body.String() != "hello" {
		t.Fatalf("wrapped writer lost the response: code=%d body=%q", w.Code, w.Body.String())
	}
}

// shortWriter accepts only a prefix of each write, like a connection that dies
// mid-body.
type shortWriter struct {
	header  http.Header
	limit   int
	body    bytes.Buffer
	written int
}

func (w *shortWriter) Header() http.Header {
	if w.header == nil {
		w.header = make(http.Header)
	}
	return w.header
}

func (w *shortWriter) WriteHeader(int) {}

func (w *shortWriter) Write(p []byte) (int, error) {
	n := len(p)
	if n > w.limit {
		n = w.limit
	}
	w.written += n
	w.body.Write(p[:n])
	return n, io.ErrShortWrite
}

func TestRecorderCountsPartialWrite(t *testing.T) {
	obs := &fakeObserver{}
	rec := NewRequestRecorder(obs, &shortWriter{limit: 2}, http.MethodGet, "dcr")
	if n, err := rec.Write([]byte("abcdef")); n != 2 || !errors.Is(err, io.ErrShortWrite) {
		t.Fatalf("Write = %d, %v", n, err)
	}
	if got := rec.Bytes(); got != 2 {
		t.Fatalf("Bytes = %d, want 2", got)
	}
	rec.HandlerDone()
	if records := obs.requestRecords(); len(records) != 1 || records[0].bodySize != 2 {
		t.Fatalf("records = %+v", records)
	}
}

// readFromRecorder records whether the fast path was used.
type readFromRecorder struct {
	*httptest.ResponseRecorder
	calls int
	bytes int64
}

func (w *readFromRecorder) ReadFrom(r io.Reader) (int64, error) {
	w.calls++
	n, err := io.Copy(io.Discard, r)
	w.bytes += n
	return n, err
}

func TestRecorderReadFromDelegates(t *testing.T) {
	obs := &fakeObserver{}
	w := &readFromRecorder{ResponseRecorder: httptest.NewRecorder()}
	rec := NewRequestRecorder(obs, w, http.MethodGet, "dcr")

	n, err := rec.ReadFrom(strings.NewReader("abcdef"))
	if err != nil || n != 6 {
		t.Fatalf("ReadFrom = %d, %v", n, err)
	}
	if w.calls != 1 || w.bytes != 6 {
		t.Fatalf("underlying ReadFrom calls=%d bytes=%d", w.calls, w.bytes)
	}
	rec.HandlerDone()
	if records := obs.requestRecords(); len(records) != 1 || records[0].bodySize != 6 {
		t.Fatalf("records = %+v", records)
	}
}

// TestRecorderReadFromFallsBackWithoutRecursion covers a plain writer with no
// ReaderFrom: io.Copy must route back through Write, not through ReadFrom.
func TestRecorderReadFromFallsBackWithoutRecursion(t *testing.T) {
	obs := &fakeObserver{}
	w := httptest.NewRecorder()
	rec := NewRequestRecorder(obs, w, http.MethodGet, "dcr")

	n, err := rec.ReadFrom(strings.NewReader("abcdef"))
	if err != nil || n != 6 {
		t.Fatalf("ReadFrom = %d, %v", n, err)
	}
	if w.Body.String() != "abcdef" {
		t.Fatalf("body = %q", w.Body.String())
	}
	if got := rec.Bytes(); got != 6 {
		t.Fatalf("Bytes = %d, want 6", got)
	}
}

// upgradeWriter supports both Flush and Hijack, neither of which httptest's
// ResponseRecorder can hijack.
type upgradeWriter struct {
	*httptest.ResponseRecorder
	flushed bool
	conn    net.Conn
	rw      *bufio.ReadWriter
}

func (w *upgradeWriter) Flush() { w.flushed = true }

func (w *upgradeWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	return w.conn, w.rw, nil
}

func TestRecorderFlushHijackUnwrap(t *testing.T) {
	obs := &fakeObserver{}
	server, client := net.Pipe()
	defer server.Close()
	defer client.Close()
	uw := &upgradeWriter{
		ResponseRecorder: httptest.NewRecorder(),
		conn:             server,
		rw:               bufio.NewReadWriter(bufio.NewReader(client), bufio.NewWriter(client)),
	}
	rec := NewRequestRecorder(obs, uw, http.MethodGet, "dcr")

	rec.Flush()
	if !uw.flushed {
		t.Fatal("Flush did not reach the underlying writer")
	}

	conn, _, err := rec.Hijack()
	if err != nil || conn != server {
		t.Fatalf("Hijack = %v, %v", conn, err)
	}
	if rec.Unwrap() != http.ResponseWriter(uw) {
		t.Fatal("Unwrap did not expose the underlying writer")
	}

	plain := NewRequestRecorder(obs, httptest.NewRecorder(), http.MethodGet, "dcr")
	plain.Flush() // no panic when unsupported
	if _, _, err := plain.Hijack(); !errors.Is(err, ErrHijackNotSupported) {
		t.Fatalf("Hijack on plain writer = %v, want ErrHijackNotSupported", err)
	}
}

func TestRecorderDefaultOutcomeIsBypass(t *testing.T) {
	obs := &fakeObserver{}
	rec := NewRequestRecorder(obs, httptest.NewRecorder(), http.MethodGet, "m")
	rec.Write([]byte("x"))
	rec.HandlerDone()

	records := obs.requestRecords()
	if len(records) != 1 || records[0].outcome != OutcomeBypass {
		t.Fatalf("records = %+v", records)
	}
}

func TestRecorderIgnoresUnknownOutcome(t *testing.T) {
	obs := &fakeObserver{}
	rec := NewRequestRecorder(obs, httptest.NewRecorder(), http.MethodGet, "m")
	rec.SetOutcome(Outcome("invented"))
	if got := rec.Outcome(); got != OutcomeBypass {
		t.Fatalf("outcome = %q", got)
	}
}

func TestRecorderPendingStorageSettlesFromBackground(t *testing.T) {
	obs := &fakeObserver{}
	rec := NewRequestRecorder(obs, httptest.NewRecorder(), http.MethodGet, "dcr")
	rec.PendingStorage()
	rec.SetOutcome(OutcomeMissStored)
	rec.Write([]byte("payload"))
	rec.HandlerDone()

	if records := obs.requestRecords(); len(records) != 0 {
		t.Fatalf("pending request was recorded at handler return: %+v", records)
	}

	rec.FinishStorage(true)
	rec.FinishStorage(false) // second settle is ignored

	records := obs.requestRecords()
	if len(records) != 1 {
		t.Fatalf("records = %d, want 1", len(records))
	}
	if records[0].outcome != OutcomeMissStored || records[0].bodySize != 7 {
		t.Fatalf("record = %+v", records[0])
	}
}

func TestRecorderPendingStorageNotStored(t *testing.T) {
	obs := &fakeObserver{}
	rec := NewRequestRecorder(obs, httptest.NewRecorder(), http.MethodGet, "dcr")
	rec.PendingStorage()
	rec.Write([]byte("payload"))
	rec.HandlerDone()
	rec.FinishStorage(false)

	records := obs.requestRecords()
	if len(records) != 1 || records[0].outcome != OutcomeMissUnstored {
		t.Fatalf("records = %+v", records)
	}
}

func TestRecorderFinishStorageBeforeHandlerDone(t *testing.T) {
	obs := &fakeObserver{}
	rec := NewRequestRecorder(obs, httptest.NewRecorder(), http.MethodGet, "dcr")
	rec.PendingStorage()
	rec.Write([]byte("abcd"))
	rec.FinishStorage(true)
	rec.HandlerDone()

	records := obs.requestRecords()
	if len(records) != 1 || records[0].outcome != OutcomeMissStored || records[0].bodySize != 4 {
		t.Fatalf("records = %+v", records)
	}
}

func TestRecorderFinishStorageWithoutPendingIsIgnoredAfterReturn(t *testing.T) {
	obs := &fakeObserver{}
	rec := NewRequestRecorder(obs, httptest.NewRecorder(), http.MethodGet, "dcr")
	rec.SetOutcome(OutcomeHit)
	rec.Write([]byte("x"))
	rec.HandlerDone()
	rec.FinishStorage(true)

	records := obs.requestRecords()
	if len(records) != 1 || records[0].outcome != OutcomeHit {
		t.Fatalf("records = %+v", records)
	}
}

// TestRecorderPendingConcurrentSettle exercises the race detector: many
// goroutines trying to finish the same request must produce one record.
func TestRecorderPendingConcurrentSettle(t *testing.T) {
	obs := &fakeObserver{}
	rec := NewRequestRecorder(obs, httptest.NewRecorder(), http.MethodGet, "dcr")
	rec.PendingStorage()
	rec.Write([]byte("12345678"))
	rec.HandlerDone()

	var wg sync.WaitGroup
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func(stored bool) {
			defer wg.Done()
			rec.FinishStorage(stored)
		}(i%2 == 0)
	}
	wg.Wait()

	if records := obs.requestRecords(); len(records) != 1 {
		t.Fatalf("records = %d, want 1", len(records))
	}
}

// TestRecorderHandlerDoneRacesFinishStorage covers the ordering the server
// cannot control: a detached finished task may settle before or after return.
func TestRecorderHandlerDoneRacesFinishStorage(t *testing.T) {
	for i := 0; i < 32; i++ {
		obs := &fakeObserver{}
		rec := NewRequestRecorder(obs, httptest.NewRecorder(), http.MethodGet, "dcr")
		rec.PendingStorage()
		rec.Write([]byte("12345678"))

		var wg sync.WaitGroup
		wg.Add(2)
		go func() { defer wg.Done(); rec.HandlerDone() }()
		go func() { defer wg.Done(); rec.FinishStorage(true) }()
		wg.Wait()

		records := obs.requestRecords()
		if len(records) != 1 {
			t.Fatalf("iteration %d: records = %d, want 1", i, len(records))
		}
		if records[0].outcome != OutcomeMissStored {
			t.Fatalf("iteration %d: outcome = %q", i, records[0].outcome)
		}
	}
}

func TestRecorderFallback(t *testing.T) {
	obs := &fakeObserver{}
	rec := NewRequestRecorder(obs, httptest.NewRecorder(), http.MethodGet, "deb")
	rec.Fallback(ReasonStorageError)
	rec.Fallback(ReasonBodyMissing)
	rec.Fallback(Reason("invented")) // dropped

	records := obs.fallbackRecords()
	if len(records) != 2 {
		t.Fatalf("fallbacks = %+v", records)
	}
	if records[0].reason != ReasonStorageError || records[1].reason != ReasonBodyMissing {
		t.Fatalf("fallbacks = %+v", records)
	}
}

// TestRecorderObserverPanicIsContained keeps a broken observer from turning a
// delivered response into a panic.
func TestRecorderObserverPanicIsContained(t *testing.T) {
	obs := &fakeObserver{panicRequests: true, panicFallback: true}
	rec := NewRequestRecorder(obs, httptest.NewRecorder(), http.MethodGet, "dcr")
	rec.Write([]byte("x"))

	rec.HandlerDone() // must not panic
	rec.Fallback(ReasonStorageError)

	pending := NewRequestRecorder(obs, httptest.NewRecorder(), http.MethodGet, "dcr")
	pending.PendingStorage()
	pending.HandlerDone()
	pending.FinishStorage(true) // must not panic
}

func TestRecorderNilObserverStillForwards(t *testing.T) {
	w := httptest.NewRecorder()
	rec := NewRequestRecorder(nil, w, http.MethodGet, "dcr")
	rec.Write([]byte("hello"))
	rec.Fallback(ReasonStorageError)
	rec.HandlerDone() // no observer, no panic
	if w.Body.String() != "hello" {
		t.Fatalf("body = %q", w.Body.String())
	}
}

// TestRecorderSetMirror covers two-phase resolution: the recorder exists before
// the request is mapped to a mount, and the name is frozen at handler return.
func TestRecorderSetMirror(t *testing.T) {
	obs := &fakeObserver{}
	rec := NewRequestRecorder(obs, httptest.NewRecorder(), http.MethodGet, "")
	rec.SetMirror("dcr")
	rec.SetOutcome(OutcomeBypass)
	rec.HandlerDone()
	rec.SetMirror("too-late")

	records := obs.requestRecords()
	if len(records) != 1 || records[0].mirror != "dcr" {
		t.Fatalf("records = %+v", records)
	}
	if got := rec.Mirror(); got != "dcr" {
		t.Fatalf("Mirror = %q, want frozen dcr", got)
	}
}

// TestRecorderHeadNeverCountsClientBytes pins the HEAD rule: the writer still
// accepts the body (the HTTP server discards it on the wire), but the client
// received nothing, so every settlement reports zero bytes.
func TestRecorderHeadNeverCountsClientBytes(t *testing.T) {
	obs := &fakeObserver{}

	direct := httptest.NewRecorder()
	rec := NewRequestRecorder(obs, direct, http.MethodHead, "m")
	if n, err := rec.Write([]byte("hello")); n != 5 || err != nil {
		t.Fatalf("Write = %d, %v", n, err)
	}
	if direct.Body.String() != "hello" {
		t.Fatalf("HEAD body was not delegated: %q", direct.Body.String())
	}
	rec.HandlerDone()

	copied := httptest.NewRecorder()
	rec = NewRequestRecorder(obs, copied, http.MethodHead, "m")
	if n, err := io.Copy(rec, strings.NewReader("abcdef")); n != 6 || err != nil {
		t.Fatalf("io.Copy = %d, %v", n, err)
	}
	if copied.Body.String() != "abcdef" {
		t.Fatalf("HEAD io.Copy body = %q", copied.Body.String())
	}
	rec.HandlerDone()

	delegated := &readFromRecorder{ResponseRecorder: httptest.NewRecorder()}
	rec = NewRequestRecorder(obs, delegated, http.MethodHead, "m")
	if n, err := rec.ReadFrom(strings.NewReader("abcd")); n != 4 || err != nil {
		t.Fatalf("HEAD ReadFrom = %d, %v", n, err)
	}
	if delegated.calls != 1 {
		t.Fatalf("HEAD ReadFrom did not delegate: calls=%d", delegated.calls)
	}
	rec.HandlerDone()

	records := obs.requestRecords()
	if len(records) != 3 {
		t.Fatalf("records = %d, want 3", len(records))
	}
	for i, record := range records {
		if record.bodySize != 0 {
			t.Fatalf("record %d bodySize = %d, want 0", i, record.bodySize)
		}
	}
}
