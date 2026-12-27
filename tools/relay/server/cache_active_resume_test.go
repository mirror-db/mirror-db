package server

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/geektr-cloud/go-cloudflare-fastest-transport/engine"
	"github.com/geektr-cloud/go-cloudflare-fastest-transport/pool"
	httpadapter "github.com/geektr-cloud/go-tiered-cache/adapters/http"
	"github.com/mirror-db/mirror-db/tools/relay/activecache"
	"github.com/mirror-db/mirror-db/tools/relay/config"
	"github.com/mirror-db/mirror-db/tools/relay/hashstore"
	"github.com/mirror-db/mirror-db/tools/relay/telemetry"
)

type resumeRoundTripFunc func(*http.Request) (*http.Response, error)

func (f resumeRoundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

// resumeFaultBody returns a prefix and its error in the same Read when both
// fit the caller's buffer. That shape pins the n>0+err continuation contract.
type resumeFaultBody struct {
	data   []byte
	prefix int
	err    error
	once   sync.Once
}

func (b *resumeFaultBody) Read(p []byte) (int, error) {
	if b.prefix > 0 {
		n := min(len(p), b.prefix, len(b.data))
		copy(p, b.data[:n])
		b.data = b.data[n:]
		b.prefix -= n
		if b.prefix == 0 {
			return n, b.err
		}
		return n, nil
	}
	if b.err != nil {
		return 0, b.err
	}
	return 0, io.EOF
}

func (b *resumeFaultBody) Close() error {
	b.once.Do(func() {})
	return nil
}

type resumeEntryFixture struct {
	entry   *activecache.Entry
	source  *activeSource
	store   *hashstore.Store
	manager *activecache.Manager
	key     string
}

func newResumeEntryFixture(t *testing.T, key string, body []byte, initialBody io.ReadCloser, etag string, transport http.RoundTripper) *resumeEntryFixture {
	t.Helper()
	store, dir := openTestStore(t)
	manager, err := activecache.New(activecache.Config{
		Dir:         dir,
		Capacity:    1 << 20,
		MaxEntries:  4,
		IdleTimeout: time.Minute,
		Store:       store,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = manager.Close() })
	entry, created, err := manager.Acquire(context.Background(), key)
	if err != nil || !created {
		t.Fatalf("Acquire = created %v, err %v", created, err)
	}
	t.Cleanup(entry.Release)

	initial := &http.Response{
		StatusCode:    http.StatusOK,
		Status:        "200 OK",
		Header:        make(http.Header),
		Body:          initialBody,
		ContentLength: int64(len(body)),
		Request:       httptest.NewRequest(http.MethodGet, "http://upstream.test/object?private=not-logged", nil),
	}
	initial.Header.Set("Content-Length", strconv.Itoa(len(body)))
	initial.Header.Set("Accept-Ranges", "bytes")
	if etag != "" {
		initial.Header.Set("ETag", etag)
	}
	strongETag := activeStrongETag(initial.Header)
	adapter, err := httpadapter.NewUpstreamFromResponse(initial,
		httpadapter.WithTransport(transport),
		httpadapter.WithExpectedRepresentation(int64(len(body)), strongETag),
	)
	if err != nil {
		t.Fatal(err)
	}
	source := &activeSource{
		upstream: adapter,
		entry:    entry,
		first200: true,
		size:     int64(len(body)),
		resume:   entry.HasExpectation() || strongETag != "",
		attempts: make(map[*activeAttempt]struct{}),
	}
	if err := entry.Init(source, nil, int64(len(body))); err != nil {
		t.Fatal(err)
	}
	return &resumeEntryFixture{entry: entry, source: source, store: store, manager: manager, key: key}
}

func resumeRangeResponse(req *http.Request, body []byte, start, total int64, etag string) *http.Response {
	end := total - 1
	fragment := body[start : end+1]
	header := make(http.Header)
	header.Set("Content-Length", strconv.Itoa(len(fragment)))
	header.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, total))
	header.Set("Accept-Ranges", "bytes")
	if etag != "" {
		header.Set("ETag", etag)
	}
	return &http.Response{
		StatusCode:    http.StatusPartialContent,
		Status:        "206 Partial Content",
		Header:        header,
		Body:          io.NopCloser(bytes.NewReader(fragment)),
		ContentLength: int64(len(fragment)),
		Request:       req,
	}
}

func resumeDigestKey(body []byte) string {
	return "sha256:" + bodyDigestHex(string(body))
}

func TestActiveResumeInitial200ContinuesAtDeliveredOffset(t *testing.T) {
	body := []byte("0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ")
	stall := &UpstreamStallError{Reason: telemetry.StallReadIdle}
	var ranges []string
	transport := resumeRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		ranges = append(ranges, req.Header.Get("Range"))
		return resumeRangeResponse(req, body, 16, int64(len(body)), `"resume"`), nil
	})
	fixture := newResumeEntryFixture(t, resumeDigestKey(body), body,
		&resumeFaultBody{data: body, prefix: 16, err: stall}, `"resume"`, transport)

	reader, err := fixture.entry.Read(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got, readErr := io.ReadAll(reader)
	_ = reader.Close()
	if readErr != nil || !bytes.Equal(got, body) {
		t.Fatalf("resumed body = %q, err %v", got, readErr)
	}
	if len(ranges) != 1 || ranges[0] != "bytes=16-61" {
		t.Fatalf("continuation ranges = %v, want bytes=16-61", ranges)
	}
	if _, err := fixture.entry.WaitPublished(t.Context()); err != nil {
		t.Fatalf("publication: %v", err)
	}
}

func TestActiveResumeInitial206ContinuesAtDeliveredOffset(t *testing.T) {
	body := []byte("0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ")
	stall := &UpstreamStallError{Reason: telemetry.StallReadIdle}
	var ranges []string
	transport := resumeRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		ranges = append(ranges, req.Header.Get("Range"))
		return resumeRangeResponse(req, body, 16, int64(len(body)), `"partial"`), nil
	})
	fixture := newResumeEntryFixture(t, resumeDigestKey(body), body, http.NoBody, `"partial"`, transport)
	initial := &http.Response{
		StatusCode: http.StatusPartialContent,
		Status:     "206 Partial Content",
		Header: http.Header{
			"Content-Length": {strconv.Itoa(len(body) - 8)},
			"Content-Range":  {fmt.Sprintf("bytes 8-%d/%d", len(body)-1, len(body))},
			"ETag":           {`"partial"`},
		},
		Body:          &resumeFaultBody{data: body[8:], prefix: 8, err: stall},
		ContentLength: int64(len(body) - 8),
		Request:       httptest.NewRequest(http.MethodGet, "http://upstream.test/object", nil),
	}
	adapter, err := httpadapter.NewUpstreamFromResponse(initial, httpadapter.WithTransport(transport), httpadapter.WithExpectedRepresentation(int64(len(body)), `"partial"`))
	if err != nil {
		t.Fatal(err)
	}
	fixture.source.upstream.Close()
	fixture.source.upstream = adapter
	fixture.source.first200 = false

	reader, err := fixture.entry.ReadSection(context.Background(), 8, int64(len(body)-8))
	if err != nil {
		t.Fatal(err)
	}
	got, readErr := io.ReadAll(reader)
	_ = reader.Close()
	if readErr != nil || !bytes.Equal(got, body[8:]) {
		t.Fatalf("resumed 206 section = %d bytes, err %v", len(got), readErr)
	}
	if len(ranges) != 1 || ranges[0] != "bytes=16-61" {
		t.Fatalf("206 continuation ranges = %v, want bytes=16-61", ranges)
	}
}

func TestActiveResumeTwoFailuresThirdAttemptSucceeds(t *testing.T) {
	body := []byte("0123456789abcdefghijklmnopqrstuvwxyz")
	stall := &UpstreamStallError{Reason: telemetry.StallReadIdle}
	var ranges []string
	transport := resumeRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		ranges = append(ranges, req.Header.Get("Range"))
		switch len(ranges) {
		case 1:
			resp := resumeRangeResponse(req, body, 8, int64(len(body)), `"resume"`)
			resp.Body = &resumeFaultBody{data: body[8:], prefix: 8, err: stall}
			return resp, nil
		case 2:
			return resumeRangeResponse(req, body, 16, int64(len(body)), `"resume"`), nil
		default:
			t.Fatalf("unexpected extra attempt %d", len(ranges))
			return nil, nil
		}
	})
	fixture := newResumeEntryFixture(t, resumeDigestKey(body), body,
		&resumeFaultBody{data: body, prefix: 8, err: stall}, `"resume"`, transport)
	reader, err := fixture.entry.Read(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got, readErr := io.ReadAll(reader)
	_ = reader.Close()
	if readErr != nil || !bytes.Equal(got, body) {
		t.Fatalf("third-attempt body = %q, err %v", got, readErr)
	}
	want := []string{"bytes=8-35", "bytes=16-35"}
	if !equalStrings(ranges, want) {
		t.Fatalf("ranges = %v, want %v", ranges, want)
	}
}

func TestActiveResumeExhaustionFailsEntryWithoutPublication(t *testing.T) {
	body := []byte("0123456789abcdefghijklmnopqrstuvwxyz")
	stall := &UpstreamStallError{Reason: telemetry.StallReadIdle}
	var attempts int
	transport := resumeRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		attempts++
		start := int64(8)
		if attempts == 2 {
			start = 12
		}
		resp := resumeRangeResponse(req, body, start, int64(len(body)), `"resume"`)
		resp.Body = &resumeFaultBody{data: body[start:], prefix: 4, err: stall}
		return resp, nil
	})
	fixture := newResumeEntryFixture(t, resumeDigestKey(body), body,
		&resumeFaultBody{data: body, prefix: 8, err: stall}, `"resume"`, transport)
	reader, err := fixture.entry.Read(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got, readErr := io.ReadAll(reader)
	_ = reader.Close()
	if !errors.Is(readErr, stall) || len(got) != 16 {
		t.Fatalf("exhausted read = %d bytes, err %v; want 16 and stall", len(got), readErr)
	}
	if attempts != 2 {
		t.Fatalf("retry requests = %d, want 2 (three attempts including pending body)", attempts)
	}
	if fixture.entry.Err() == nil {
		t.Fatal("exhausted entry was not failed")
	}
	if got := activeVariants(t, fixture.store, fixture.key); len(got) != 0 {
		t.Fatalf("failed assembly published variants: %v", got)
	}
	if _, ok, err := fixture.store.Stat(context.Background(), hashstore.SHA256, bodyDigestHex(string(body))); err != nil || ok {
		t.Fatalf("failed assembly published a body: ok=%v err=%v", ok, err)
	}
	next, created, err := fixture.manager.Acquire(context.Background(), fixture.key)
	if err != nil || !created {
		t.Fatalf("same-key Acquire after terminal failure = created %v, err %v", created, err)
	}
	next.Fail(nil)
	next.Release()
}

func TestActiveResumeRequiresDigestOrStrongETag(t *testing.T) {
	body := []byte("0123456789abcdefghijklmnopqrstuvwxyz")
	stall := &UpstreamStallError{Reason: telemetry.StallReadIdle}
	for _, test := range []struct {
		name string
		etag string
	}{
		{name: "no ETag"},
		{name: "weak ETag", etag: `W/"weak"`},
	} {
		t.Run(test.name, func(t *testing.T) {
			var requests atomic.Int32
			transport := resumeRoundTripFunc(func(req *http.Request) (*http.Response, error) {
				requests.Add(1)
				return resumeRangeResponse(req, body, 8, int64(len(body)), test.etag), nil
			})
			fixture := newResumeEntryFixture(t, "mirror://files/no-proof", body,
				&resumeFaultBody{data: body, prefix: 8, err: stall}, test.etag, transport)
			reader, err := fixture.entry.Read(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			_, readErr := io.ReadAll(reader)
			_ = reader.Close()
			if !errors.Is(readErr, stall) || requests.Load() != 0 {
				t.Fatalf("unproved continuation: err=%v requests=%d", readErr, requests.Load())
			}
			if fixture.entry.Err() == nil {
				t.Fatal("first failure without proof did not fail the entry")
			}
		})
	}
}

func TestActiveResumeStrongETagAllowsURLKeyWithoutDigest(t *testing.T) {
	body := []byte("strong-validator-url-key")
	stall := &UpstreamStallError{Reason: telemetry.StallReadIdle}
	transport := resumeRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		return resumeRangeResponse(req, body, 8, int64(len(body)), `"strong"`), nil
	})
	fixture := newResumeEntryFixture(t, "mirror://files/strong-only", body,
		&resumeFaultBody{data: body, prefix: 8, err: stall}, `"strong"`, transport)
	if fixture.entry.HasExpectation() {
		t.Fatal("URL-key fixture unexpectedly has a digest expectation")
	}
	reader, err := fixture.entry.Read(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got, readErr := io.ReadAll(reader)
	_ = reader.Close()
	if readErr != nil || !bytes.Equal(got, body) {
		t.Fatalf("strong-ETag continuation = %q, %v", got, readErr)
	}
	if _, err := fixture.entry.WaitPublished(t.Context()); err != nil {
		t.Fatalf("strong-ETag publication: %v", err)
	}
}

func TestActiveResumeDigestWithoutETagStillChecksFinalDigest(t *testing.T) {
	body := []byte("digest-authorizes-resume")
	stall := &UpstreamStallError{Reason: telemetry.StallReadIdle}
	for _, test := range []struct {
		name      string
		key       string
		wantError error
	}{
		{name: "matching digest", key: resumeDigestKey(body)},
		{name: "mismatch publishes nothing", key: resumeDigestKey([]byte("different")), wantError: hashstore.ErrDigestMismatch},
	} {
		t.Run(test.name, func(t *testing.T) {
			transport := resumeRoundTripFunc(func(req *http.Request) (*http.Response, error) {
				return resumeRangeResponse(req, body, 8, int64(len(body)), ""), nil
			})
			fixture := newResumeEntryFixture(t, test.key, body,
				&resumeFaultBody{data: body, prefix: 8, err: stall}, "", transport)
			reader, err := fixture.entry.Read(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			got, readErr := io.ReadAll(reader)
			_ = reader.Close()
			if readErr != nil || !bytes.Equal(got, body) {
				t.Fatalf("digest continuation = %q, %v", got, readErr)
			}
			_, publishErr := fixture.entry.WaitPublished(t.Context())
			if !errors.Is(publishErr, test.wantError) {
				t.Fatalf("publication error = %v, want %v", publishErr, test.wantError)
			}
			if test.wantError != nil {
				if _, ok, err := fixture.store.Stat(context.Background(), hashstore.SHA256, bodyDigestHex(string(body))); err != nil || ok {
					t.Fatalf("digest mismatch reached store: ok=%v err=%v", ok, err)
				}
				if got := activeVariants(t, fixture.store, fixture.key); len(got) != 0 {
					t.Fatalf("digest mismatch published variants: %v", got)
				}
			}
		})
	}
}

func TestActiveResumeRepresentationErrorsAreTerminal(t *testing.T) {
	body := []byte("0123456789abcdefghijklmnopqrstuvwxyz")
	stall := &UpstreamStallError{Reason: telemetry.StallReadIdle}
	for _, test := range []struct {
		name   string
		mutate func(*http.Response)
		status int
	}{
		{name: "wrong total", mutate: func(resp *http.Response) { resp.Header.Set("Content-Range", "bytes 8-35/37") }},
		{name: "wrong start", mutate: func(resp *http.Response) { resp.Header.Set("Content-Range", "bytes 9-35/36") }},
		{name: "encoded", mutate: func(resp *http.Response) { resp.Header.Set("Content-Encoding", "gzip") }},
		{name: "vary changed", mutate: func(resp *http.Response) { resp.Header.Set("Vary", "Accept") }},
		{name: "strong ETag missing", mutate: func(resp *http.Response) { resp.Header.Del("ETag") }},
		{name: "strong ETag mismatch", mutate: func(resp *http.Response) { resp.Header.Set("ETag", `"other"`) }},
		{name: "HTTP status", status: http.StatusInternalServerError},
	} {
		t.Run(test.name, func(t *testing.T) {
			var requests int
			transport := resumeRoundTripFunc(func(req *http.Request) (*http.Response, error) {
				requests++
				if test.status != 0 {
					return &http.Response{StatusCode: test.status, Status: "500 Internal Server Error", Header: make(http.Header), Body: http.NoBody, Request: req}, nil
				}
				resp := resumeRangeResponse(req, body, 8, int64(len(body)), `"resume"`)
				test.mutate(resp)
				return resp, nil
			})
			fixture := newResumeEntryFixture(t, resumeDigestKey(body), body,
				&resumeFaultBody{data: body, prefix: 8, err: stall}, `"resume"`, transport)
			reader, err := fixture.entry.Read(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			_, readErr := io.ReadAll(reader)
			_ = reader.Close()
			if readErr == nil || requests != 1 {
				t.Fatalf("terminal response: err=%v retry requests=%d, want one rejected response", readErr, requests)
			}
			if fixture.entry.Err() == nil {
				t.Fatal("terminal representation response left entry alive")
			}
		})
	}
}

func TestActiveResumeFullGetBudgetIsSourceWide(t *testing.T) {
	body := []byte("0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ")
	var mu sync.Mutex
	var ranges, full int
	transport := resumeRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		mu.Lock()
		defer mu.Unlock()
		if req.Header.Get("Range") == "" {
			full++
			return &http.Response{
				StatusCode: http.StatusOK, Status: "200 OK", Header: http.Header{
					"Content-Length": {strconv.Itoa(len(body))},
					"ETag":           {`"full"`},
				}, Body: io.NopCloser(bytes.NewReader(body)), ContentLength: int64(len(body)), Request: req,
			}, nil
		}
		ranges++
		return &http.Response{
			StatusCode: http.StatusOK, Status: "200 OK", Header: http.Header{
				"Content-Length": {strconv.Itoa(len(body))},
				"ETag":           {`"full"`},
			}, Body: io.NopCloser(bytes.NewReader(body)), ContentLength: int64(len(body)), Request: req,
		}, nil
	})
	fixture := newResumeEntryFixture(t, resumeDigestKey(body), body, http.NoBody, `"full"`, transport)
	// Replace the 200 seed with a valid pending 206 before any core read.
	adapter, err := httpadapter.NewUpstreamFromResponse(&http.Response{
		StatusCode: http.StatusPartialContent,
		Status:     "206 Partial Content",
		Header: http.Header{
			"Content-Length": {"10"},
			"Content-Range":  {"bytes 10-19/62"},
			"ETag":           {`"full"`},
		},
		Body:          io.NopCloser(bytes.NewReader(body[10:20])),
		ContentLength: 10,
		Request:       httptest.NewRequest(http.MethodGet, "http://upstream.test/object", nil),
	}, httpadapter.WithTransport(transport), httpadapter.WithExpectedRepresentation(int64(len(body)), `"full"`))
	if err != nil {
		t.Fatal(err)
	}
	_ = fixture.source.Close()
	fixture.source.upstream = adapter
	fixture.source.first200 = false
	fixture.source.closed = false

	seed, err := fixture.entry.ReadSection(context.Background(), 10, 10)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := io.ReadAll(seed); err != nil || !bytes.Equal(got, body[10:20]) {
		t.Fatalf("seed = %q, %v", got, err)
	}
	_ = seed.Close()
	tail, err := fixture.entry.ReadSection(context.Background(), 20, int64(len(body)-20))
	if err != nil {
		t.Fatal(err)
	}
	if got, err := io.ReadAll(tail); err != nil || !bytes.Equal(got, body[20:]) {
		t.Fatalf("tail = %d bytes, %v", len(got), err)
	}
	_ = tail.Close()
	prefix, err := fixture.entry.ReadSection(context.Background(), 0, 10)
	if err == nil {
		_, err = io.ReadAll(prefix)
		_ = prefix.Close()
	}
	if !errors.Is(err, errActiveFullGetBudget) {
		t.Fatalf("second hole error = %v, want full GET budget refusal", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if full != 1 || ranges != 2 {
		t.Fatalf("fallback requests: full=%d ranges=%d, want one and two", full, ranges)
	}
	if discarded := fixture.source.fullGetDiscarded; discarded != 20 || discarded > int64(len(body)) {
		t.Fatalf("discarded prefix = %d, want 20 and at most object size", discarded)
	}
}

func TestActiveResumeCloseAndCancellationDoNotRetry(t *testing.T) {
	body := []byte("0123456789abcdefghijklmnopqrstuvwxyz")
	for _, test := range []struct {
		name   string
		cancel bool
	}{
		{name: "reader Close"},
		{name: "parent cancellation", cancel: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			started := make(chan struct{})
			closed := make(chan struct{})
			blocking := &resumeBlockingBody{started: started, closed: closed}
			var requests atomic.Int32
			transport := resumeRoundTripFunc(func(req *http.Request) (*http.Response, error) {
				requests.Add(1)
				return nil, errors.New("must not retry")
			})
			fixture := newResumeEntryFixture(t, resumeDigestKey(body), body, blocking, `"block"`, transport)
			ctx, cancel := context.WithCancel(context.Background())
			reader, err := fixture.entry.Read(ctx)
			if err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() {
				_, readErr := io.ReadAll(reader)
				done <- readErr
			}()
			<-started
			if test.cancel {
				cancel()
			} else {
				_ = reader.Close()
			}
			select {
			case readErr := <-done:
				if readErr == nil {
					t.Fatal("closed read returned nil error")
				}
			case <-time.After(2 * time.Second):
				t.Fatal("Close did not unblock pending Read")
			}
			cancel()
			_ = reader.Close()
			if requests.Load() != 0 {
				t.Fatalf("Close/cancel consumed %d retries", requests.Load())
			}
		})
	}
}

type resumeBlockingBody struct {
	started   chan struct{}
	closed    chan struct{}
	startOnce sync.Once
	closeOnce sync.Once
}

func (b *resumeBlockingBody) Read([]byte) (int, error) {
	b.startOnce.Do(func() { close(b.started) })
	<-b.closed
	return 0, context.Canceled
}

func (b *resumeBlockingBody) Close() error {
	b.closeOnce.Do(func() { close(b.closed) })
	return nil
}

func TestActivePending206ExcludesInitialSelectedEdge(t *testing.T) {
	body := []byte("0123456789abcdefghijklmnopqrstuvwxyz")
	var requests atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestNumber := requests.Add(1)
		start := int64(8)
		if requestNumber > 1 {
			start = 12
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(body)-int(start)))
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, len(body)-1, len(body)))
		w.Header().Set("ETag", `"pending-206"`)
		w.WriteHeader(http.StatusPartialContent)
		if requestNumber > 1 {
			_, _ = w.Write(body[start:])
			return
		}
		_, _ = w.Write(body[8:12])
		_ = http.NewResponseController(w).Flush()
		<-r.Context().Done()
	}))
	defer upstream.Close()

	eng, err := engine.New(engine.Config{
		Latency: pool.Config{Capacity: 4, MinimumScore: 1}, TopN: 1, SnapshotPath: "",
	}, noopProber{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()
	selected := engine.Edge{PoolID: 11, IP: "127.0.0.1"}
	if !eng.LatencyPool().Push(pool.ScoredIP{PoolID: selected.PoolID, IP: selected.IP, Score: 1000}) {
		t.Fatal("seed edge")
	}
	edges := &edgeSelection{engine: eng, latency: eng.LatencyTransport(), speed: eng.SpeedTransport(), plain: plainTransport()}
	transport := newUpstreamWatchdogTransport(edges.transport(), config.UpstreamBodyConfig{
		ReadIdleTimeout: 20 * time.Millisecond, LowProgressWindow: time.Second, LowProgressMinBytes: -1,
	}, nil)
	req, err := http.NewRequest(http.MethodGet, upstream.URL+"/object", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Range", "bytes=8-35")
	resp, err := transport.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	initialEdge, hasInitialEdge := activeInitialEdge(resp.Body)
	adapter, err := httpadapter.NewUpstreamFromResponse(resp, httpadapter.WithTransport(transport), httpadapter.WithExpectedRepresentation(int64(len(body)), `"pending-206"`))
	if err != nil {
		t.Fatal(err)
	}
	fixture := newResumeEntryFixture(t, resumeDigestKey(body), body, http.NoBody, `"pending-206"`, transport)
	fixture.source.upstream.Close()
	fixture.source.upstream = adapter
	fixture.source.first200 = false
	fixture.source.initialEdge = initialEdge
	fixture.source.hasInitialEdge = hasInitialEdge

	reader, err := fixture.source.ReadSection(context.Background(), 8, int64(len(body)-8), nil)
	if err != nil {
		t.Fatal(err)
	}
	_, readErr := io.ReadAll(reader)
	_ = reader.Close()
	if !errors.Is(readErr, engine.ErrNoAvailableEdge) {
		t.Fatalf("pending 206 failure = %v, want excluded initial edge / ErrNoAvailableEdge", readErr)
	}
	if requests.Load() != 1 {
		t.Fatalf("pending 206 initial edge was reselected: %d upstream requests", requests.Load())
	}
}

func TestActiveNewResponseDoesNotInheritInitialEdge(t *testing.T) {
	transport := resumeRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusPartialContent, Status: "206 Partial Content",
			Header: http.Header{"Content-Length": {"4"}, "Content-Range": {"bytes 0-3/4"}},
			Body:   io.NopCloser(bytes.NewReader([]byte("body"))), ContentLength: 4, Request: req,
		}, nil
	})
	adapter, err := httpadapter.NewUpstreamFromURL("http://upstream.test/object", httpadapter.WithTransport(transport))
	if err != nil {
		t.Fatal(err)
	}
	source := &activeSource{
		upstream: adapter, size: 4, initialEdge: engine.Edge{PoolID: 99, IP: "192.0.2.1"}, hasInitialEdge: true,
	}
	reader, err := source.ReadSection(context.Background(), 0, 4, nil)
	if err != nil {
		t.Fatal(err)
	}
	section := reader.(*notifyingReader).ReadCloser.(*activeSectionReader)
	if edge, ok := section.attempt.edge(); ok {
		t.Fatalf("new RoundTrip inherited pending edge %+v", edge)
	}
	_ = reader.Close()
}

func TestActiveResumeObserversExcludeEdgeAndNeverDNSFallback(t *testing.T) {
	body := []byte("0123456789abcdefghijklmnopqrstuvwxyz")
	requestSeen := make(chan struct{}, 2)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestSeen <- struct{}{}
		w.Header().Set("Content-Length", strconv.Itoa(len(body)-8))
		w.Header().Set("Content-Range", fmt.Sprintf("bytes 8-%d/%d", len(body)-1, len(body)))
		w.Header().Set("ETag", `"edges"`)
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write(body[8:12])
		_ = http.NewResponseController(w).Flush()
		<-r.Context().Done()
	}))
	defer upstream.Close()

	eng, err := engine.New(engine.Config{
		Latency:      pool.Config{Capacity: 4, MinimumScore: 1},
		TopN:         1,
		SnapshotPath: "",
	}, noopProber{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()
	selected := engine.Edge{PoolID: 9, IP: "127.0.0.1"}
	if !eng.LatencyPool().Push(pool.ScoredIP{PoolID: selected.PoolID, IP: selected.IP, Score: 1000}) {
		t.Fatal("seed edge")
	}
	edges := &edgeSelection{engine: eng, latency: eng.LatencyTransport(), speed: eng.SpeedTransport(), plain: plainTransport()}
	transport := newUpstreamWatchdogTransport(edges.transport(), config.UpstreamBodyConfig{
		ReadIdleTimeout:     20 * time.Millisecond,
		LowProgressWindow:   time.Second,
		LowProgressMinBytes: -1,
	}, nil)
	stall := &UpstreamStallError{Reason: telemetry.StallReadIdle}
	fixture := newResumeEntryFixture(t, resumeDigestKey(body), body,
		&resumeFaultBody{data: body, prefix: 8, err: stall}, `"edges"`, transport)
	// The fixture target must use the local listener; its query remains useful
	// for checking that retry logs never expose it.
	fixture.source.upstream.Close()
	initial := &http.Response{
		StatusCode: http.StatusOK, Status: "200 OK",
		Header: http.Header{
			"Content-Length": {strconv.Itoa(len(body))},
			"Accept-Ranges":  {"bytes"},
			"ETag":           {`"edges"`},
		},
		Body: &resumeFaultBody{data: body, prefix: 8, err: stall}, ContentLength: int64(len(body)),
		Request: httptest.NewRequest(http.MethodGet, upstream.URL+"/object?private=not-logged", nil),
	}
	adapter, err := httpadapter.NewUpstreamFromResponse(initial, httpadapter.WithTransport(transport), httpadapter.WithExpectedRepresentation(int64(len(body)), `"edges"`))
	if err != nil {
		t.Fatal(err)
	}
	fixture.source.upstream = adapter

	var observed atomic.Int32
	var logOutput bytes.Buffer
	previousLogOutput := log.Writer()
	log.SetOutput(&logOutput)
	t.Cleanup(func() { log.SetOutput(previousLogOutput) })
	ctx := engine.WithSelectionObserver(context.Background(), func(edge engine.Edge) {
		if edge == selected {
			observed.Add(1)
		}
	})
	reader, err := fixture.source.ReadSection(ctx, 0, int64(len(body)), nil)
	if err != nil {
		t.Fatal(err)
	}
	_, readErr := io.ReadAll(reader)
	_ = reader.Close()
	if !errors.Is(readErr, engine.ErrNoAvailableEdge) {
		t.Fatalf("terminal retry error = %v, want ErrNoAvailableEdge", readErr)
	}
	if observed.Load() != 1 {
		t.Fatalf("external selection observer calls = %d, want 1", observed.Load())
	}
	logs := logOutput.String()
	if !strings.Contains(logs, "retry offset=12 attempt=3 pool_id=9 ip=127.0.0.1") {
		t.Fatalf("active selection observer did not record the failed edge: %q", logs)
	}
	if strings.Contains(logs, "private=not-logged") || strings.Contains(logs, "/object") {
		t.Fatalf("retry log exposed a URL or query: %q", logs)
	}
	select {
	case <-requestSeen:
	default:
		t.Fatal("selected edge never reached upstream")
	}
	select {
	case <-requestSeen:
		t.Fatal("excluded edge retried or request fell back to DNS")
	case <-time.After(50 * time.Millisecond):
	}
}

func TestActiveResumeCancellationDoesNotPenalizeSelectedEdge(t *testing.T) {
	body := []byte("0123456789abcdefghijklmnopqrstuvwxyz")
	started := make(chan struct{})
	var requests atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Header().Set("Content-Length", strconv.Itoa(len(body)-8))
		w.Header().Set("Content-Range", fmt.Sprintf("bytes 8-%d/%d", len(body)-1, len(body)))
		w.Header().Set("ETag", `"cancel"`)
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write(body[8:12])
		_ = http.NewResponseController(w).Flush()
		close(started)
		<-r.Context().Done()
	}))
	defer upstream.Close()

	eng, err := engine.New(engine.Config{
		Latency: pool.Config{Capacity: 4, MinimumScore: 1}, TopN: 1, SnapshotPath: "",
	}, noopProber{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()
	selected := engine.Edge{PoolID: 10, IP: "127.0.0.1"}
	if !eng.LatencyPool().Push(pool.ScoredIP{PoolID: selected.PoolID, IP: selected.IP, Score: 1000}) {
		t.Fatal("seed edge")
	}
	edges := &edgeSelection{engine: eng, latency: eng.LatencyTransport(), speed: eng.SpeedTransport(), plain: plainTransport()}
	transport := newUpstreamWatchdogTransport(edges.transport(), config.UpstreamBodyConfig{
		ReadIdleTimeout: time.Second, LowProgressWindow: time.Second, LowProgressMinBytes: -1,
	}, nil)
	stall := &UpstreamStallError{Reason: telemetry.StallReadIdle}
	initial := &http.Response{
		StatusCode: http.StatusOK, Status: "200 OK",
		Header: http.Header{
			"Content-Length": {strconv.Itoa(len(body))}, "Accept-Ranges": {"bytes"}, "ETag": {`"cancel"`},
		},
		Body: &resumeFaultBody{data: body, prefix: 8, err: stall}, ContentLength: int64(len(body)),
		Request: httptest.NewRequest(http.MethodGet, upstream.URL+"/object", nil),
	}
	adapter, err := httpadapter.NewUpstreamFromResponse(initial, httpadapter.WithTransport(transport), httpadapter.WithExpectedRepresentation(int64(len(body)), `"cancel"`))
	if err != nil {
		t.Fatal(err)
	}
	fixture := newResumeEntryFixture(t, resumeDigestKey(body), body, http.NoBody, `"cancel"`, transport)
	fixture.source.upstream.Close()
	fixture.source.upstream = adapter

	ctx, cancel := context.WithCancel(context.Background())
	reader, err := fixture.source.ReadSection(ctx, 0, int64(len(body)), nil)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, readErr := io.ReadAll(reader)
		done <- readErr
	}()
	<-started
	cancel()
	select {
	case readErr := <-done:
		if readErr == nil {
			t.Fatal("cancelled continuation returned nil")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("cancellation did not stop the in-flight attempt")
	}
	_ = reader.Close()
	if requests.Load() != 1 {
		t.Fatalf("cancellation consumed retries: %d requests", requests.Load())
	}
	entry, ok := eng.LatencyPool().Get(selected.PoolID, selected.IP)
	if !ok || entry.Score != 1000 || eng.IsQuarantined(selected) {
		t.Fatalf("cancellation penalized edge: entry=%+v present=%v quarantined=%v", entry, ok, eng.IsQuarantined(selected))
	}
}

func equalStrings(got, want []string) bool {
	return strings.Join(got, "\x00") == strings.Join(want, "\x00")
}
