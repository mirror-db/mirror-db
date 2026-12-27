package server

import (
	"bufio"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/mirror-db/mirror-db/tools/relay/activecache"
	"github.com/mirror-db/mirror-db/tools/relay/hashstore"
	"github.com/mirror-db/mirror-db/tools/relay/telemetry"
)

// Telemetry contract (ADR 0020): one outcome sample per resolved client
// request, a fixed vocabulary, upstream bytes counted where they are actually
// read, and a storage verdict that may land after the response is gone.
//
// The observer below is the test seam: it records what the recorder and the
// counting transport report, so a test asserts settlements instead of scraping
// text.

type telemetrySample struct {
	mirror   string
	outcome  telemetry.Outcome
	bytes    int64
	duration time.Duration
}

type upstreamSample struct {
	source telemetry.Source
	mirror string
	n      int64
}

type countingTelemetry struct {
	mu        sync.Mutex
	requests  []telemetrySample
	fallbacks []telemetry.Reason
	upstream  []upstreamSample
	stalls    []telemetry.StallReason
}

var (
	_ telemetry.RequestObserver  = (*countingTelemetry)(nil)
	_ telemetry.UpstreamObserver = (*countingTelemetry)(nil)
)

func (c *countingTelemetry) RecordRequest(mirror string, outcome telemetry.Outcome, bodyBytes int64, duration time.Duration) {
	c.mu.Lock()
	c.requests = append(c.requests, telemetrySample{mirror: mirror, outcome: outcome, bytes: bodyBytes, duration: duration})
	c.mu.Unlock()
}

func (c *countingTelemetry) RecordFallback(mirror string, reason telemetry.Reason) {
	c.mu.Lock()
	c.fallbacks = append(c.fallbacks, reason)
	c.mu.Unlock()
}

func (c *countingTelemetry) RecordUpstreamBytes(source telemetry.Source, mirror string, n int64) {
	c.mu.Lock()
	c.upstream = append(c.upstream, upstreamSample{source: source, mirror: mirror, n: n})
	c.mu.Unlock()
}

func (c *countingTelemetry) RecordUpstreamStall(reason telemetry.StallReason) {
	c.mu.Lock()
	c.stalls = append(c.stalls, reason)
	c.mu.Unlock()
}

func (c *countingTelemetry) stallReasons() []telemetry.StallReason {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]telemetry.StallReason(nil), c.stalls...)
}

func (c *countingTelemetry) reset() {
	c.mu.Lock()
	c.requests, c.fallbacks, c.upstream = nil, nil, nil
	c.stalls = nil
	c.mu.Unlock()
}

func (c *countingTelemetry) all() []telemetrySample {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]telemetrySample(nil), c.requests...)
}

func (c *countingTelemetry) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.requests)
}

// only asserts exactly one settlement and returns it.
func (c *countingTelemetry) only(t *testing.T) telemetrySample {
	t.Helper()
	samples := c.all()
	if len(samples) != 1 {
		t.Fatalf("request samples = %d (%+v), want exactly 1", len(samples), samples)
	}
	return samples[0]
}

func (c *countingTelemetry) reasons() map[telemetry.Reason]int {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make(map[telemetry.Reason]int, len(c.fallbacks))
	for _, reason := range c.fallbacks {
		out[reason]++
	}
	return out
}

// upstreamBytes sums the counted body bytes for one source and mirror.
func (c *countingTelemetry) upstreamBytes(source telemetry.Source, mirror string) int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	var total int64
	for _, sample := range c.upstream {
		if sample.source == source && sample.mirror == mirror {
			total += sample.n
		}
	}
	return total
}

// newTelemetryServer wires the counting seams and rebuilds the reverse proxy,
// because newCacheServer builds it before a test can install them. This mirrors
// NewServer's order, where telemetry exists before the proxy.
func newTelemetryServer(t *testing.T, upstream string, opts cacheServerOptions) (*Server, *countingTelemetry, *hashstore.Store) {
	t.Helper()
	s, store := newCacheServer(t, upstream, opts)
	obs := &countingTelemetry{}
	s.requestObserverOverride = obs
	s.upstreamObserverOverride = obs
	s.proxy = s.newReverseProxy()
	return s, obs, store
}

func cacheOK(t *testing.T, rec *httptest.ResponseRecorder, status int, body string) {
	t.Helper()
	if rec.Code != status || rec.Body.String() != body {
		t.Fatalf("response = %d %q, want %d %q", rec.Code, rec.Body.String(), status, body)
	}
}

// TestTelemetryOneOutcomePerRequest walks every value of the closed vocabulary
// through the real cache chain and asserts the settlement, the mirror label and
// the delivered byte count. Each request produces exactly one sample.
func TestTelemetryOneOutcomePerRequest(t *testing.T) {
	const body = "hello mirror"

	t.Run("hit", func(t *testing.T) {
		up, upSrv := startUpstream(t, func(w http.ResponseWriter, r *http.Request) {
			writeResponse(w, r, http.StatusOK, body, map[string]string{"Cache-Control": "max-age=3600"})
		})
		s, obs, _ := newTelemetryServer(t, upSrv.URL, cacheServerOptions{mirrors: []Mirror{testMirror()}})

		cacheOK(t, cacheRequest(s, http.MethodGet, "/test/hit", nil), http.StatusOK, body)
		if got := obs.only(t).outcome; got != telemetry.OutcomeMissStored {
			t.Fatalf("cold GET outcome = %q", got)
		}
		obs.reset()

		cacheOK(t, cacheRequest(s, http.MethodGet, "/test/hit", nil), http.StatusOK, body)
		sample := obs.only(t)
		if sample.outcome != telemetry.OutcomeHit {
			t.Fatalf("warm GET outcome = %q", sample.outcome)
		}
		if sample.bytes != int64(len(body)) || sample.mirror != "test" {
			t.Fatalf("warm GET sample = %+v", sample)
		}
		if up.count() != 1 {
			t.Fatalf("hit reached upstream: %d", up.count())
		}
	})

	t.Run("predicted", func(t *testing.T) {
		up, upSrv := startUpstream(t, func(w http.ResponseWriter, r *http.Request) {
			writeResponse(w, r, http.StatusOK, "upstream", nil)
		})
		clock := newTestClock()
		s, obs, store := newTelemetryServer(t, upSrv.URL, cacheServerOptions{clock: clock, mirrors: []Mirror{aptTestMirror()}})
		content, err := store.Put(t.Context(), strings.NewReader("deb-body"), 8)
		if err != nil {
			t.Fatalf("put body: %v", err)
		}
		installAPTFile(s, clock, content, "pool/main/x/x.deb")

		cacheOK(t, cacheRequest(s, http.MethodGet, "/debian/pool/main/x/x.deb", nil), http.StatusOK, "deb-body")
		sample := obs.only(t)
		if sample.outcome != telemetry.OutcomePredicted || sample.bytes != 8 {
			t.Fatalf("predicted sample = %+v", sample)
		}
		if up.count() != 0 {
			t.Fatalf("prediction reached upstream: %d", up.count())
		}
	})

	t.Run("revalidated_304", func(t *testing.T) {
		up, upSrv := startUpstream(t, func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("If-None-Match") == `"blob-v1"` {
				w.Header().Set("ETag", `"blob-v1"`)
				w.Header().Set("Cache-Control", "max-age=3600")
				w.WriteHeader(http.StatusNotModified)
				return
			}
			writeResponse(w, r, http.StatusOK, "upstream", map[string]string{"Cache-Control": "max-age=3600"})
		})
		clock := newTestClock()
		s, obs, store := newTelemetryServer(t, upSrv.URL, cacheServerOptions{clock: clock, mirrors: []Mirror{testMirror()}})
		putStaleVariant(t, store, "mirror://test/rv304", "stale body", clock.Now())

		cacheOK(t, cacheRequest(s, http.MethodGet, "/test/rv304", nil), http.StatusOK, "stale body")
		sample := obs.only(t)
		if sample.outcome != telemetry.OutcomeRevalidated304 || sample.bytes != int64(len("stale body")) {
			t.Fatalf("revalidated_304 sample = %+v", sample)
		}
		if up.count() != 1 {
			t.Fatalf("revalidation requests = %d", up.count())
		}
	})

	t.Run("revalidated_200", func(t *testing.T) {
		_, upSrv := startUpstream(t, func(w http.ResponseWriter, r *http.Request) {
			writeResponse(w, r, http.StatusOK, "fresh body", map[string]string{
				"ETag":          `"v2"`,
				"Cache-Control": "max-age=3600",
			})
		})
		clock := newTestClock()
		s, obs, store := newTelemetryServer(t, upSrv.URL, cacheServerOptions{clock: clock, mirrors: []Mirror{testMirror()}})
		putStaleVariant(t, store, "mirror://test/rv200", "stale body", clock.Now())

		cacheOK(t, cacheRequest(s, http.MethodGet, "/test/rv200", nil), http.StatusOK, "fresh body")
		sample := obs.only(t)
		if sample.outcome != telemetry.OutcomeRevalidated200 || sample.bytes != int64(len("fresh body")) {
			t.Fatalf("revalidated_200 sample = %+v", sample)
		}
	})

	t.Run("miss_stored", func(t *testing.T) {
		_, upSrv := startUpstream(t, func(w http.ResponseWriter, r *http.Request) {
			writeResponse(w, r, http.StatusOK, body, map[string]string{"Cache-Control": "max-age=3600"})
		})
		s, obs, _ := newTelemetryServer(t, upSrv.URL, cacheServerOptions{mirrors: []Mirror{testMirror()}})

		cacheOK(t, cacheRequest(s, http.MethodGet, "/test/stored", nil), http.StatusOK, body)
		sample := obs.only(t)
		if sample.outcome != telemetry.OutcomeMissStored {
			t.Fatalf("miss outcome = %q", sample.outcome)
		}
		if sample.duration <= 0 {
			t.Fatalf("duration was not measured: %v", sample.duration)
		}
	})

	t.Run("miss_unstored", func(t *testing.T) {
		up, upSrv := startUpstream(t, func(w http.ResponseWriter, r *http.Request) {
			writeResponse(w, r, http.StatusOK, body, map[string]string{"Cache-Control": "no-store"})
		})
		s, obs, _ := newTelemetryServer(t, upSrv.URL, cacheServerOptions{mirrors: []Mirror{testMirror()}})

		cacheOK(t, cacheRequest(s, http.MethodGet, "/test/unstored", nil), http.StatusOK, body)
		if got := obs.only(t).outcome; got != telemetry.OutcomeMissUnstored {
			t.Fatalf("no-store response outcome = %q", got)
		}
		if up.count() != 1 {
			t.Fatalf("upstream requests = %d", up.count())
		}
	})

	t.Run("bypass", func(t *testing.T) {
		_, upSrv := startUpstream(t, func(w http.ResponseWriter, r *http.Request) {
			writeResponse(w, r, http.StatusOK, body, map[string]string{"Cache-Control": "max-age=3600"})
		})
		s, obs, _ := newTelemetryServer(t, upSrv.URL, cacheServerOptions{mirrors: []Mirror{testMirror()}})
		// No content store: the cache chain is never entered, so the request is a
		// straight proxy delivery.
		s.hashStore = nil

		cacheOK(t, cacheRequest(s, http.MethodGet, "/test/nostore", nil), http.StatusOK, body)
		if got := obs.only(t).outcome; got != telemetry.OutcomeBypass {
			t.Fatalf("no-store relay outcome = %q", got)
		}
	})

	t.Run("error", func(t *testing.T) {
		_, upSrv := startUpstream(t, func(w http.ResponseWriter, r *http.Request) {
			writeResponse(w, r, http.StatusOK, body, nil)
		})
		s, obs, _ := newTelemetryServer(t, upSrv.URL, cacheServerOptions{mirrors: []Mirror{testMirror()}})
		upSrv.Close()

		rec := cacheRequest(s, http.MethodGet, "/test/error", nil)
		if rec.Code != http.StatusBadGateway {
			t.Fatalf("unreachable upstream status = %d", rec.Code)
		}
		if got := obs.only(t).outcome; got != telemetry.OutcomeError {
			t.Fatalf("relay 502 outcome = %q", got)
		}
	})
}

// TestTelemetryUpstreamStatusIsAResponse pins the ADR's own example: an upstream
// 404 or 5xx is delivered, not reported as error.
func TestTelemetryUpstreamStatusIsAResponse(t *testing.T) {
	for _, status := range []int{http.StatusNotFound, http.StatusInternalServerError} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			_, upSrv := startUpstream(t, func(w http.ResponseWriter, r *http.Request) {
				writeResponse(w, r, status, "nope", map[string]string{"Cache-Control": "max-age=3600"})
			})
			s, obs, _ := newTelemetryServer(t, upSrv.URL, cacheServerOptions{mirrors: []Mirror{testMirror()}})

			rec := cacheRequest(s, http.MethodGet, "/test/status", nil)
			if rec.Code != status {
				t.Fatalf("status = %d, want %d", rec.Code, status)
			}
			if got := obs.only(t).outcome; got != telemetry.OutcomeMissUnstored {
				t.Fatalf("upstream %d outcome = %q, want miss_unstored", status, got)
			}
		})
	}
}

// TestTelemetryPassthroughIsBypass checks the policy decision: a passthrough
// request never consults the cache and is reported as bypass, not as a miss.
func TestTelemetryPassthroughIsBypass(t *testing.T) {
	body := strings.Repeat("pass-", 100)
	_, upSrv := startUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		writeResponse(w, r, http.StatusOK, body, map[string]string{"Cache-Control": "max-age=3600"})
	})
	s, obs, _ := newTelemetryServer(t, upSrv.URL, cacheServerOptions{
		mirrors: []Mirror{testMirror()},
		policies: []Policy{{
			Name:  "passthrough",
			Match: PolicyMatch{Mirror: "test", PathPrefix: "/pass/"},
			Rules: PolicyRules{Passthrough: boolRule(true)},
		}},
	})

	cacheOK(t, cacheRequest(s, http.MethodGet, "/test/pass/x", nil), http.StatusOK, body)
	sample := obs.only(t)
	if sample.outcome != telemetry.OutcomeBypass {
		t.Fatalf("passthrough outcome = %q", sample.outcome)
	}
	// Proxy-delivered bytes are still counted, under source=proxy.
	if got := obs.upstreamBytes(telemetry.SourceProxy, "test"); got != int64(len(body)) {
		t.Fatalf("proxy upstream bytes = %d, want %d", got, len(body))
	}
}

// TestTelemetryStorageVerdictIsDeferred holds the store inside its publish window
// and proves the two halves of the contract: the request is not recorded when the
// handler returns, and it is recorded exactly once, with the handler's bytes,
// once the detached task concludes.
func TestTelemetryStorageVerdictIsDeferred(t *testing.T) {
	body := strings.Repeat("deferred-body-", 1024)
	entered := make(chan struct{})
	release := make(chan struct{})
	var enterOnce, releaseOnce sync.Once
	t.Cleanup(func() { releaseOnce.Do(func() { close(release) }) })

	up, upSrv := startUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"deferred"`)
		w.Header().Set("Cache-Control", "max-age=3600")
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(body))
	})
	s, obs, _ := newTelemetryServer(t, upSrv.URL, cacheServerOptions{
		mirrors: []Mirror{testMirror()},
		storeMutate: func(c *hashstore.Config) {
			c.TestAfterPublish = func() {
				enterOnce.Do(func() { close(entered) })
				<-release
			}
		},
	})

	req := httptest.NewRequest(http.MethodGet, "http://relay.example.com/test/deferred", nil)
	rec := &flushRecorder{ResponseRecorder: httptest.NewRecorder()}
	done := make(chan struct{})
	go func() {
		s.handleRequest(rec, req)
		close(done)
	}()

	await(t, entered, "the store publish window")
	await(t, done, "the handler to return")
	if rec.Body.String() != body {
		t.Fatalf("delivered body = %d bytes", rec.Body.Len())
	}
	// The handler is gone but the store has not concluded: nothing is recorded.
	if got := obs.count(); got != 0 {
		t.Fatalf("request recorded before the storage verdict: %d samples", got)
	}

	releaseOnce.Do(func() { close(release) })
	s.background().drain()

	sample := obs.only(t)
	if sample.outcome != telemetry.OutcomeMissStored {
		t.Fatalf("settled outcome = %q", sample.outcome)
	}
	if sample.bytes != int64(len(body)) {
		t.Fatalf("settled bytes = %d, want %d", sample.bytes, len(body))
	}
	if up.count() != 1 {
		t.Fatalf("upstream requests = %d", up.count())
	}
}

// TestTelemetryUnstoredIsRecordedAtHandlerEnd is the other half of the same rule:
// a response that may not be stored is a miss_unstored, settled before the
// handler returns and never deferred to a store task.
func TestTelemetryUnstoredIsRecordedAtHandlerEnd(t *testing.T) {
	body := strings.Repeat("no-store-body-", 256)
	_, upSrv := startUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		writeResponse(w, r, http.StatusOK, body, map[string]string{"Cache-Control": "no-store"})
	})
	s, obs, _ := newTelemetryServer(t, upSrv.URL, cacheServerOptions{mirrors: []Mirror{testMirror()}})

	cacheOK(t, cacheRequest(s, http.MethodGet, "/test/unstored-now", nil), http.StatusOK, body)
	sample := obs.only(t)
	if sample.outcome != telemetry.OutcomeMissUnstored || sample.bytes != int64(len(body)) {
		t.Fatalf("sample = %+v", sample)
	}
}

// TestTelemetryClientAbort counts what the writer accepted. The handler still
// finishes, and the request is settled once with the partial byte count.
func TestTelemetryClientAbort(t *testing.T) {
	body := strings.Repeat("abort-body-", 8192)
	_, upSrv := startUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "max-age=3600")
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(body))
	})
	s, obs, _ := newTelemetryServer(t, upSrv.URL, cacheServerOptions{mirrors: []Mirror{testMirror()}})

	writer := &abortWriter{header: make(http.Header), limit: 10}
	req := httptest.NewRequest(http.MethodGet, "http://relay.example.com/test/abort", nil)
	s.handleRequest(writer, req)
	s.background().drain()

	sample := obs.only(t)
	if sample.bytes != int64(writer.wrote) {
		t.Fatalf("counted bytes = %d, writer accepted %d", sample.bytes, writer.wrote)
	}
	if sample.bytes >= int64(len(body)) {
		t.Fatalf("an aborted transfer counted the full body")
	}
	if sample.outcome != telemetry.OutcomeMissUnstored {
		t.Fatalf("aborted transfer outcome = %q", sample.outcome)
	}
	_ = body
}

// TestTelemetryLocalShapes pins the shapes the ADR calls a hit: a HEAD, a local
// conditional 304 and a local range, each answered without reaching upstream.
func TestTelemetryLocalShapes(t *testing.T) {
	body := "0123456789abcdef"
	up, upSrv := startUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		writeResponse(w, r, http.StatusOK, body, map[string]string{
			"ETag":          `"v1"`,
			"Cache-Control": "max-age=3600",
		})
	})
	s, obs, _ := newTelemetryServer(t, upSrv.URL, cacheServerOptions{mirrors: []Mirror{testMirror()}})
	cacheRequest(s, http.MethodGet, "/test/shapes", nil)
	obs.reset()

	head := cacheRequest(s, http.MethodHead, "/test/shapes", nil)
	if head.Code != http.StatusOK || head.Body.Len() != 0 {
		t.Fatalf("HEAD = %d %d bytes", head.Code, head.Body.Len())
	}
	if sample := obs.only(t); sample.outcome != telemetry.OutcomeHit || sample.bytes != 0 {
		t.Fatalf("HEAD sample = %+v", sample)
	}
	obs.reset()

	conditional := cacheRequest(s, http.MethodGet, "/test/shapes", map[string]string{"If-None-Match": `"v1"`})
	if conditional.Code != http.StatusNotModified {
		t.Fatalf("local 304 = %d", conditional.Code)
	}
	if sample := obs.only(t); sample.outcome != telemetry.OutcomeHit || sample.bytes != 0 {
		t.Fatalf("local 304 sample = %+v", sample)
	}
	obs.reset()

	ranged := cacheRequest(s, http.MethodGet, "/test/shapes", map[string]string{"Range": "bytes=0-3"})
	if ranged.Code != http.StatusPartialContent || ranged.Body.String() != "0123" {
		t.Fatalf("local range = %d %q", ranged.Code, ranged.Body.String())
	}
	if sample := obs.only(t); sample.outcome != telemetry.OutcomeHit || sample.bytes != 4 {
		t.Fatalf("range sample = %+v", sample)
	}
	if up.count() != 1 {
		t.Fatalf("local shapes reached upstream: %d", up.count())
	}
}

// TestTelemetryTranscoding covers both transcode decisions: a delivery that is
// re-encoded locally is a hit whose bytes are the delivered ones, while a range
// that would need transcoding falls back upstream for that reason.
func TestTelemetryTranscoding(t *testing.T) {
	payload := []byte(strings.Repeat("compressed-", 400))
	compressed := gzipBytes(t, payload)
	up, upSrv := startUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Encoding", "gzip")
		w.Header().Set("Content-Length", strconv.Itoa(len(compressed)))
		w.Header().Set("Cache-Control", "max-age=3600")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(compressed)
	})
	s, obs, _ := newTelemetryServer(t, upSrv.URL, cacheServerOptions{mirrors: []Mirror{testMirror()}})
	// Explicitly accept gzip: the relay's transport then keeps the coding instead
	// of transparently decoding it, so the stored representation is gzip-coded.
	cacheRequest(s, http.MethodGet, "/test/gz", map[string]string{"Accept-Encoding": "gzip"})
	obs.reset()

	decoded := cacheRequest(s, http.MethodGet, "/test/gz", map[string]string{"Accept-Encoding": "identity"})
	if decoded.Header().Get("Content-Encoding") != "" {
		t.Fatalf("transcoded delivery kept Content-Encoding")
	}
	if sample := obs.only(t); sample.outcome != telemetry.OutcomeHit || sample.bytes != int64(len(payload)) {
		t.Fatalf("transcoded hit sample = %+v (payload %d)", sample, len(payload))
	}
	obs.reset()

	ranged := cacheRequest(s, http.MethodGet, "/test/gz", map[string]string{
		"Accept-Encoding": "identity",
		"Range":           "bytes=0-3",
	})
	if ranged.Code != http.StatusOK {
		t.Fatalf("ranged transcode = %d", ranged.Code)
	}
	if got := obs.reasons()[telemetry.ReasonRangeTranscode]; got != 1 {
		t.Fatalf("range_transcode fallbacks = %d", got)
	}
	if got := obs.only(t).outcome; got != telemetry.OutcomeMissUnstored {
		t.Fatalf("ranged transcode outcome = %q", got)
	}
	if up.count() != 2 {
		t.Fatalf("upstream requests = %d", up.count())
	}
}

// TestTelemetryActiveFirstMissAndJoiner covers the shared assembly: the seeding
// request waits for publication before it is counted, while a concurrent reader
// of the same entry is a local hit and is settled immediately.
func TestTelemetryActiveFirstMissAndJoiner(t *testing.T) {
	body := activeBody()
	blocker := newBlockingAdopter()
	t.Cleanup(blocker.releaseAll)

	_, upSrv := startUpstream(t, activeUpstreamHandler(body, map[string]string{"Cache-Control": "max-age=3600"}))
	s, obs, store := newTelemetryServer(t, upSrv.URL, cacheServerOptions{
		mirrors:  []Mirror{{Name: "docker", Path: "docker"}},
		policies: activeOCIPolicies(),
		activeMutate: func(c *activecache.Config) {
			c.Adopt = blocker
		},
	})
	blocker.attach(store)

	digest := bodyDigestHex(string(body))
	target := "/docker/v2/app/blobs/sha256:" + digest

	req := httptest.NewRequest(http.MethodGet, "http://relay.example.com"+target, nil)
	rec := &flushRecorder{ResponseRecorder: httptest.NewRecorder()}
	done := make(chan struct{})
	go func() {
		s.handleRequest(rec, req)
		close(done)
	}()

	await(t, blocker.entered, "publication to start")
	await(t, done, "the seeding handler to return")
	if got := obs.count(); got != 0 {
		t.Fatalf("the seeding MISS was recorded before publication: %d", got)
	}

	// A joiner reads the same assembly while publication is still held. It is a
	// local hit, settled without waiting for the store.
	joiner := cacheRequestNoDrain(s, http.MethodGet, target)
	if joiner.Code != http.StatusOK || joiner.Body.String() != string(body) {
		t.Fatalf("joiner = %d, %d bytes", joiner.Code, joiner.Body.Len())
	}
	if sample := obs.only(t); sample.outcome != telemetry.OutcomeHit || sample.bytes != int64(len(body)) {
		t.Fatalf("joiner sample = %+v", sample)
	}
	obs.reset()

	blocker.releaseAll()
	s.background().drain()

	sample := obs.only(t)
	if sample.outcome != telemetry.OutcomeMissStored {
		t.Fatalf("seeding outcome = %q", sample.outcome)
	}
	if sample.bytes != int64(len(body)) {
		t.Fatalf("seeding bytes = %d, want %d", sample.bytes, len(body))
	}
}

// TestTelemetryFallbackReasons drives one real fall back per reason. The counter
// is independent of the outcome: a fall back is recorded in addition to the
// request's own settlement.
func TestTelemetryFallbackReasons(t *testing.T) {
	t.Run("ambiguous_variant", func(t *testing.T) {
		up, upSrv := startUpstream(t, func(w http.ResponseWriter, r *http.Request) {
			writeResponse(w, r, http.StatusOK, "upstream", map[string]string{
				"Cache-Control": "max-age=3600",
				"Vary":          "X-B, X-A",
			})
		})
		s, obs, store := newTelemetryServer(t, upSrv.URL, cacheServerOptions{mirrors: []Mirror{testMirror()}})
		now := s.currentTime()
		for _, head := range []string{"X-A", "X-B"} {
			content, err := store.Put(context.Background(), strings.NewReader("old"), 3)
			if err != nil {
				t.Fatal(err)
			}
			if err := store.PutVariant(context.Background(), hashstore.Variant{
				URL:             "mirror://test/ambiguous",
				Vary:            []string{strings.ToLower(head)},
				RequestHeaders:  http.Header{head: {"1"}},
				ResponseHeaders: http.Header{"Cache-Control": {"max-age=3600"}},
				BodySHA256:      content.SHA256,
				BodySize:        content.Size,
				StoredAt:        now,
				ExpiresAt:       now.Add(time.Hour),
			}); err != nil {
				t.Fatal(err)
			}
		}

		cacheOK(t, cacheRequest(s, http.MethodGet, "/test/ambiguous", map[string]string{"X-A": "1", "X-B": "1"}), http.StatusOK, "upstream")
		if got := obs.reasons()[telemetry.ReasonAmbiguousVariant]; got != 1 {
			t.Fatalf("ambiguous_variant fallbacks = %d", got)
		}
		if up.count() != 1 {
			t.Fatalf("ambiguous request did not refetch: %d", up.count())
		}
	})

	t.Run("body_missing", func(t *testing.T) {
		up, upSrv := startUpstream(t, func(w http.ResponseWriter, r *http.Request) {
			writeResponse(w, r, http.StatusOK, "refetched", map[string]string{"Cache-Control": "max-age=3600"})
		})
		s, obs, store := newTelemetryServer(t, upSrv.URL, cacheServerOptions{mirrors: []Mirror{testMirror()}})
		now := s.currentTime()
		if err := store.PutVariant(context.Background(), hashstore.Variant{
			URL:             "mirror://test/gone",
			NoVary:          true,
			ResponseHeaders: http.Header{"Cache-Control": {"max-age=3600"}, "Etag": {`"gone"`}},
			BodySHA256:      strings.Repeat("0", 64),
			BodySize:        3,
			StoredAt:        now,
			ExpiresAt:       now.Add(time.Hour),
		}); err != nil {
			t.Fatal(err)
		}

		cacheOK(t, cacheRequest(s, http.MethodGet, "/test/gone", nil), http.StatusOK, "refetched")
		if got := obs.reasons()[telemetry.ReasonBodyMissing]; got != 1 {
			t.Fatalf("body_missing fallbacks = %d", got)
		}
		if up.count() != 1 {
			t.Fatalf("missing body did not refetch: %d", up.count())
		}
	})

	t.Run("storage_error", func(t *testing.T) {
		_, upSrv := startUpstream(t, func(w http.ResponseWriter, r *http.Request) {
			writeResponse(w, r, http.StatusOK, "refetched", map[string]string{"Cache-Control": "max-age=3600"})
		})
		s, obs, store := newTelemetryServer(t, upSrv.URL, cacheServerOptions{mirrors: []Mirror{testMirror()}})
		now := s.currentTime()
		content, err := store.Put(context.Background(), strings.NewReader("body"), 4)
		if err != nil {
			t.Fatal(err)
		}
		if err := store.PutVariant(context.Background(), hashstore.Variant{
			URL:             "mirror://test/exotic",
			NoVary:          true,
			ResponseHeaders: http.Header{"Cache-Control": {"max-age=3600"}, "Content-Encoding": {"exotic"}},
			BodySHA256:      content.SHA256,
			BodySize:        content.Size,
			StoredAt:        now,
			ExpiresAt:       now.Add(time.Hour),
		}); err != nil {
			t.Fatal(err)
		}

		cacheOK(t, cacheRequest(s, http.MethodGet, "/test/exotic", nil), http.StatusOK, "refetched")
		if got := obs.reasons()[telemetry.ReasonStorageError]; got != 1 {
			t.Fatalf("storage_error fallbacks = %d", got)
		}
	})

	t.Run("coding_unacceptable", func(t *testing.T) {
		compressed := gzipBytes(t, []byte("payload"))
		up, upSrv := startUpstream(t, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Encoding", "gzip")
			w.Header().Set("Content-Length", strconv.Itoa(len(compressed)))
			w.Header().Set("Cache-Control", "max-age=3600")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(compressed)
		})
		s, obs, _ := newTelemetryServer(t, upSrv.URL, cacheServerOptions{mirrors: []Mirror{testMirror()}})
		cacheRequest(s, http.MethodGet, "/test/coding", nil)
		obs.reset()

		rec := cacheRequest(s, http.MethodGet, "/test/coding", map[string]string{"Accept-Encoding": "identity;q=0"})
		if rec.Code != http.StatusOK {
			t.Fatalf("unacceptable coding = %d", rec.Code)
		}
		if got := obs.reasons()[telemetry.ReasonCodingUnacceptable]; got != 1 {
			t.Fatalf("coding_unacceptable fallbacks = %d", got)
		}
		if up.count() != 2 {
			t.Fatalf("unacceptable coding did not refetch: %d", up.count())
		}
	})

	t.Run("prediction_failed", func(t *testing.T) {
		up, upSrv := startUpstream(t, func(w http.ResponseWriter, r *http.Request) {
			writeResponse(w, r, http.StatusOK, "refetched", map[string]string{"Cache-Control": "max-age=3600"})
		})
		clock := newTestClock()
		s, obs, _ := newTelemetryServer(t, upSrv.URL, cacheServerOptions{clock: clock, mirrors: []Mirror{aptTestMirror()}})
		// The index names a body the store does not hold.
		s.aptIndexes.set("debian", testAPTIndex(clock, time.Hour, aptFile{
			Path:   "pool/main/x/x.deb",
			Size:   5,
			SHA256: strings.Repeat("ab", 32),
			Kind:   "package",
		}))

		cacheOK(t, cacheRequest(s, http.MethodGet, "/debian/pool/main/x/x.deb", nil), http.StatusOK, "refetched")
		if got := obs.reasons()[telemetry.ReasonPredictionFailed]; got != 1 {
			t.Fatalf("prediction_failed fallbacks = %d", got)
		}
		if up.count() != 1 {
			t.Fatalf("failed prediction did not refetch: %d", up.count())
		}
	})

	t.Run("active_refused", func(t *testing.T) {
		body := activeBody()
		up, upSrv := startUpstream(t, activeUpstreamHandler(body, map[string]string{"Cache-Control": "max-age=3600"}))
		// The segment cannot hold the object, so admission refuses it and the
		// same response is delivered by the ordinary chain.
		s, obs, _ := newTelemetryServer(t, upSrv.URL, cacheServerOptions{
			mirrors:        []Mirror{{Name: "docker", Path: "docker"}},
			policies:       activeOCIPolicies(),
			activeCapacity: 1024,
		})

		target := "/docker/v2/app/blobs/sha256:" + bodyDigestHex(string(body))
		cacheOK(t, cacheRequest(s, http.MethodGet, target, nil), http.StatusOK, string(body))
		if got := obs.reasons()[telemetry.ReasonActiveRefused]; got != 1 {
			t.Fatalf("active_refused fallbacks = %d", got)
		}
		if up.count() != 1 {
			t.Fatalf("refused assembly refetched: %d", up.count())
		}
		if got := obs.only(t).outcome; got != telemetry.OutcomeMissStored {
			t.Fatalf("ordinary fallback outcome = %q", got)
		}
	})
}

// TestTelemetryUpstreamBytesBySource pins where the byte counter is attached:
// proxy deliveries, cache exchanges, and the manifest sync, which carries no
// mirror because it is not scoped to a mount.
func TestTelemetryUpstreamBytesBySource(t *testing.T) {
	const body = "byte-counted-body"

	t.Run("proxy", func(t *testing.T) {
		_, upSrv := startUpstream(t, func(w http.ResponseWriter, r *http.Request) {
			writeResponse(w, r, http.StatusOK, body, map[string]string{"Cache-Control": "max-age=3600"})
		})
		s, obs, _ := newTelemetryServer(t, upSrv.URL, cacheServerOptions{mirrors: []Mirror{testMirror()}})
		s.hashStore = nil

		cacheRequest(s, http.MethodGet, "/test/proxy", nil)
		if got := obs.upstreamBytes(telemetry.SourceProxy, "test"); got != int64(len(body)) {
			t.Fatalf("proxy bytes = %d, want %d", got, len(body))
		}
		if got := obs.upstreamBytes(telemetry.SourceCache, "test"); got != 0 {
			t.Fatalf("proxy request also counted cache bytes: %d", got)
		}
	})

	t.Run("cache", func(t *testing.T) {
		_, upSrv := startUpstream(t, func(w http.ResponseWriter, r *http.Request) {
			writeResponse(w, r, http.StatusOK, body, map[string]string{"Cache-Control": "max-age=3600"})
		})
		s, obs, _ := newTelemetryServer(t, upSrv.URL, cacheServerOptions{mirrors: []Mirror{testMirror()}})

		cacheRequest(s, http.MethodGet, "/test/cache-bytes", nil)
		if got := obs.upstreamBytes(telemetry.SourceCache, "test"); got != int64(len(body)) {
			t.Fatalf("cache bytes = %d, want %d", got, len(body))
		}
		if got := obs.upstreamBytes(telemetry.SourceProxy, "test"); got != 0 {
			t.Fatalf("cache exchange was counted as proxy bytes: %d", got)
		}
		// A local hit moves no upstream bytes.
		obs.reset()
		cacheRequest(s, http.MethodGet, "/test/cache-bytes", nil)
		if got := obs.upstreamBytes(telemetry.SourceCache, "test"); got != 0 {
			t.Fatalf("local hit counted upstream bytes: %d", got)
		}
	})

	t.Run("manifest", func(t *testing.T) {
		doc := `{"mirrors":[{"name":"test","path":"test"}],"policies":[]}`
		_, upSrv := startUpstream(t, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/api/mirrors" {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("ETag", `"m1"`)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(doc))
		})
		s, obs, _ := newTelemetryServer(t, upSrv.URL, cacheServerOptions{mirrors: []Mirror{testMirror()}})

		if err := s.syncManifest(); err != nil {
			t.Fatalf("sync manifest: %v", err)
		}
		// The manifest has no mount, so its bytes carry no mirror label.
		if got := obs.upstreamBytes(telemetry.SourceManifest, ""); got != int64(len(doc)) {
			t.Fatalf("manifest bytes = %d, want %d", got, len(doc))
		}
	})
}

// TestTelemetryEndpointScope checks what is never a request sample: an
// unresolved path and /relaytest. Both are forwarded or answered locally, but
// neither belongs to a mirror, so no recorder exists for them.
func TestTelemetryEndpointScope(t *testing.T) {
	_, upSrv := startUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		writeResponse(w, r, http.StatusOK, "ok", map[string]string{"Cache-Control": "max-age=3600"})
	})
	s, obs, _ := newTelemetryServer(t, upSrv.URL, cacheServerOptions{mirrors: []Mirror{testMirror()}})

	// A host outside every configured base domain resolves to no mirror.
	other := httptest.NewRequest(http.MethodGet, "http://elsewhere.example/test/x", nil)
	s.handleRequest(httptest.NewRecorder(), other)
	s.background().drain()

	// /relaytest is a bare-domain route with no mount, so it resolves to no
	// mirror and is outside the request families by the same rule.
	cacheRequest(s, http.MethodGet, "/relaytest/fresh", nil)

	if got := obs.count(); got != 0 {
		t.Fatalf("non-mirror requests were recorded: %d samples, %+v", got, obs.all())
	}
}

// storeSnapshotRecorder captures the provider registration without a scrape.
type storeSnapshotRecorder struct {
	mu sync.Mutex
	fn func() telemetry.StoreSnapshot
}

func (r *storeSnapshotRecorder) SetStoreSnapshotProvider(fn func() telemetry.StoreSnapshot) {
	r.mu.Lock()
	r.fn = fn
	r.mu.Unlock()
}

type activeSnapshotRecorder struct {
	fn func() telemetry.ActiveSnapshot
}

func (r *activeSnapshotRecorder) SetActiveSnapshotProvider(fn func() telemetry.ActiveSnapshot) {
	r.fn = fn
}

func TestTelemetryActiveSnapshotSelectsOldestAcquireableEntry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, _ := newCacheServer(t, "http://127.0.0.1:1", cacheServerOptions{mirrors: []Mirror{testMirror()}})
		publishedResidual, _, err := s.active.Acquire(context.Background(), "published-residual")
		if err != nil {
			t.Fatal(err)
		}
		data := []byte("published residual")
		if err := publishedResidual.Init(&activeStaticSource{data: data}, nil, int64(len(data))); err != nil {
			t.Fatal(err)
		}
		reader, err := publishedResidual.Read(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.Copy(io.Discard, reader); err != nil {
			t.Fatal(err)
		}
		_ = reader.Close()
		if _, err := publishedResidual.WaitPublished(context.Background()); err != nil {
			t.Fatal(err)
		}

		oldest, _, err := s.active.Acquire(context.Background(), "oldest")
		if err != nil {
			t.Fatal(err)
		}
		failedResidual, _, err := s.active.Acquire(context.Background(), "failed-residual")
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(2 * time.Minute)
		younger, _, err := s.active.Acquire(context.Background(), "younger")
		if err != nil {
			t.Fatal(err)
		}

		recorder := &activeSnapshotRecorder{}
		registerActiveSnapshot(recorder, s.active)
		if recorder.fn == nil {
			t.Fatal("active snapshot provider was not registered")
		}
		if got := recorder.fn().OldestAge; got < 2*time.Minute || got >= 2*time.Minute+time.Second {
			t.Fatalf("oldest age = %v, want the two-minute acquireable entry", got)
		}

		// All three old entries remain in m.live through their creator references,
		// but none remains acquireable. Only the new pending entry may feed active
		// operations or oldest-age telemetry.
		oldest.Fail(nil)
		failedResidual.Fail(nil)
		if got := recorder.fn().OldestAge; got >= time.Second {
			t.Fatalf("failed residual readers polluted oldest age: %v", got)
		}

		oldest.Release()
		failedResidual.Release()
		publishedResidual.Release()
		younger.Fail(nil)
		younger.Release()
		synctest.Wait()
	})
}

// capableWriter is a client writer that exposes the opt-in capabilities the
// relay depends on: flushing, hijacking and a fast ReaderFrom copy path.
type capableWriter struct {
	header   http.Header
	flushed  bool
	hijacked bool
	readFrom bool
}

func (w *capableWriter) Header() http.Header { return w.header }

func (w *capableWriter) Write(p []byte) (int, error) { return len(p), nil }

func (w *capableWriter) WriteHeader(int) {}

func (w *capableWriter) Flush() { w.flushed = true }

func (w *capableWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	w.hijacked = true
	return nil, nil, nil
}

func (w *capableWriter) ReadFrom(io.Reader) (int64, error) {
	w.readFrom = true
	return 0, nil
}

// TestTelemetryRecorderKeepsWriterCapabilities pins the wrapper contract: Flush,
// Hijack, ReadFrom and Unwrap all reach the client writer, so streaming, range,
// upgrades and client-driven special cases behave exactly as without telemetry.
func TestTelemetryRecorderKeepsWriterCapabilities(t *testing.T) {
	s, _, _ := newTelemetryServer(t, "http://127.0.0.1:1", cacheServerOptions{mirrors: []Mirror{testMirror()}})
	writer := &capableWriter{header: make(http.Header)}
	req := httptest.NewRequest(http.MethodGet, "http://relay.example.com/test/caps", nil)

	wrapped, _, rt := s.beginRequestTelemetry(writer, req)
	if rt == nil {
		t.Fatal("a resolved request was not wrapped")
	}
	flusher, ok := wrapped.(http.Flusher)
	if !ok {
		t.Fatal("wrapper lost Flush")
	}
	flusher.Flush()
	if !writer.flushed {
		t.Fatal("Flush did not reach the client writer")
	}
	hijacker, ok := wrapped.(http.Hijacker)
	if !ok {
		t.Fatal("wrapper lost Hijack")
	}
	if _, _, err := hijacker.Hijack(); err != nil {
		t.Fatalf("Hijack: %v", err)
	}
	if !writer.hijacked {
		t.Fatal("Hijack did not reach the client writer")
	}
	readerFrom, ok := wrapped.(io.ReaderFrom)
	if !ok {
		t.Fatal("wrapper lost ReadFrom")
	}
	if _, err := readerFrom.ReadFrom(strings.NewReader("bytes")); err != nil {
		t.Fatalf("ReadFrom: %v", err)
	}
	if !writer.readFrom {
		t.Fatal("ReadFrom did not reach the client writer")
	}
	unwrap, ok := wrapped.(interface{ Unwrap() http.ResponseWriter })
	if !ok || unwrap.Unwrap() != http.ResponseWriter(writer) {
		t.Fatal("Unwrap did not expose the client writer")
	}
	// An unresolved request is not wrapped at all.
	other := httptest.NewRequest(http.MethodGet, "http://elsewhere.example/test/caps", nil)
	plain, _, plainRT := s.beginRequestTelemetry(writer, other)
	if plainRT != nil || plain != http.ResponseWriter(writer) {
		t.Fatal("an unresolved request was wrapped")
	}
}

// panickingWriter fails the response mid-body. A panic inside the handler must
// still settle the request exactly once.
type panickingWriter struct{ header http.Header }

func (w *panickingWriter) Header() http.Header       { return w.header }
func (w *panickingWriter) WriteHeader(int)           {}
func (w *panickingWriter) Write([]byte) (int, error) { panic("client writer exploded") }

// TestTelemetryPanicStillSettles proves the defer is enough: the request is
// recorded once even though the handler never returned normally.
func TestTelemetryPanicStillSettles(t *testing.T) {
	body := strings.Repeat("panic-body-", 512)
	_, upSrv := startUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "max-age=3600")
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(body))
	})
	s, obs, _ := newTelemetryServer(t, upSrv.URL, cacheServerOptions{mirrors: []Mirror{testMirror()}})

	func() {
		defer func() {
			if recovered := recover(); recovered == nil {
				t.Fatal("the handler did not panic")
			}
		}()
		req := httptest.NewRequest(http.MethodGet, "http://relay.example.com/test/panic", nil)
		s.handleRequest(&panickingWriter{header: make(http.Header)}, req)
	}()
	s.background().drain()

	sample := obs.only(t)
	if sample.outcome != telemetry.OutcomeMissUnstored {
		t.Fatalf("panicking request outcome = %q", sample.outcome)
	}
}

// TestTelemetryStoreSnapshot reports the store's own numbers, with capacity as
// the LRU budget rather than a filesystem size.
func TestTelemetryStoreSnapshot(t *testing.T) {
	s, _ := newCacheServer(t, "http://127.0.0.1:1", cacheServerOptions{
		mirrors: []Mirror{testMirror()},
		maxSize: 1 << 20,
	})
	if _, err := s.hashStore.Put(t.Context(), strings.NewReader("seven!!"), 7); err != nil {
		t.Fatalf("put body: %v", err)
	}

	rec := &storeSnapshotRecorder{}
	registerStoreSnapshot(rec, s.hashStore)
	if rec.fn == nil {
		t.Fatal("store snapshot provider was not registered")
	}
	snap := rec.fn()
	stats := s.hashStore.Stats()
	if snap.Objects != int64(stats.Objects) || snap.Bytes != stats.Bytes || snap.Capacity != stats.Capacity {
		t.Fatalf("snapshot = %+v, stats = %+v", snap, stats)
	}
	if snap.Objects != 1 || snap.Bytes != 7 || snap.Capacity != 1<<20 {
		t.Fatalf("snapshot numbers = %+v", snap)
	}
}

// TestTelemetryWiringReachesTheScrape is the integration assertion for the
// NewServer wiring helpers: the store gauges report the live store, the prefetch
// gauges report the scheduler's lease table, and the scheduler's observer is the
// provider. A scrape is the only thing exercised, so nothing here depends on
// serving a request.
func TestTelemetryWiringReachesTheScrape(t *testing.T) {
	provider, err := telemetry.New(telemetry.Config{Token: "tok", Registry: prometheus.NewRegistry()})
	if err != nil {
		t.Fatalf("telemetry.New: %v", err)
	}
	t.Cleanup(func() { _ = provider.Shutdown(context.Background()) })

	s, _ := newCacheServer(t, "http://127.0.0.1:1", cacheServerOptions{
		mirrors: []Mirror{testMirror()},
		maxSize: 1 << 20,
	})
	// Exactly the wiring NewServer performs, in the same order: storage gauges
	// with the store, then the prefetch sink and gauges before Start.
	registerStoreSnapshot(provider, s.hashStore)
	registerActiveSnapshot(provider, s.active)
	wirePrefetchTelemetry(provider, s.prefetch)
	if s.prefetch.observer != provider {
		t.Fatalf("prefetch observer = %T, want the provider", s.prefetch.observer)
	}

	if _, err := s.hashStore.Put(t.Context(), strings.NewReader("body-bytes"), 10); err != nil {
		t.Fatalf("put body: %v", err)
	}
	// One lease, created the way a served response creates it: only a response
	// that carried the prefetch directive makes one.
	v := hashstore.Variant{URL: "mirror://test/lease", NoVary: true}
	if !s.prefetch.ObserveNormalVariant(testMirror(), "mirror://test/lease", "/lease", "/test/lease", "/test/lease", "", v, s.currentTime(), true, false) {
		t.Fatal("prefetch lease was refused")
	}

	req := httptest.NewRequest(http.MethodGet, telemetry.MetricsPath, nil)
	req.Header.Set("Authorization", "Bearer tok")
	rec := httptest.NewRecorder()
	provider.MetricsHandler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("scrape status = %d", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{
		"relay_storage_objects 1",
		"relay_storage_bytes 10",
		"relay_storage_capacity_bytes 1.048576e+06",
		"relay_prefetch_leases 1",
		"relay_active_oldest_age_seconds 0",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("scrape lacks %q:\n%s", want, body)
		}
	}
}

// slowWriter is a client that stops accepting bytes until the test releases it.
// The stall is an explicit gate, so the assertions never depend on a guessed
// timing window: only the duration floor comes from a deliberate delay.
type slowWriter struct {
	header  http.Header
	entered chan struct{}
	release chan struct{}
	once    sync.Once

	mu      sync.Mutex
	written int
}

func (w *slowWriter) Header() http.Header { return w.header }

func (w *slowWriter) WriteHeader(int) {}

func (w *slowWriter) Write(p []byte) (int, error) {
	w.once.Do(func() { close(w.entered) })
	<-w.release
	w.mu.Lock()
	w.written += len(p)
	w.mu.Unlock()
	return len(p), nil
}

// TestTelemetrySlowClientDuration pins the measurement window: the request ends
// when the handler does, so time the client spent reading is part of it, and the
// bytes are what the client actually accepted.
func TestTelemetrySlowClientDuration(t *testing.T) {
	body := strings.Repeat("slow-body-", 8192)
	_, upSrv := startUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "max-age=3600")
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(body))
	})
	s, obs, _ := newTelemetryServer(t, upSrv.URL, cacheServerOptions{mirrors: []Mirror{testMirror()}})

	writer := &slowWriter{header: make(http.Header), entered: make(chan struct{}), release: make(chan struct{})}
	done := make(chan struct{})
	go func() {
		req := httptest.NewRequest(http.MethodGet, "http://relay.example.com/test/slow", nil)
		s.handleRequest(writer, req)
		close(done)
	}()

	await(t, writer.entered, "the client to stall")
	select {
	case <-done:
		t.Fatal("the handler returned while the client was still reading")
	default:
	}
	if got := obs.count(); got != 0 {
		t.Fatalf("request recorded before the client got its bytes: %d", got)
	}

	// The client is deliberately slow for a measurable interval.
	const stall = 30 * time.Millisecond
	time.Sleep(stall)
	close(writer.release)
	await(t, done, "the handler after the client read the body")
	s.background().drain()

	sample := obs.only(t)
	if sample.duration < stall {
		t.Fatalf("duration %v does not include the slow client (%v)", sample.duration, stall)
	}
	writer.mu.Lock()
	accepted := writer.written
	writer.mu.Unlock()
	if sample.bytes != int64(accepted) || accepted != len(body) {
		t.Fatalf("counted bytes = %d, client accepted %d, body %d", sample.bytes, accepted, len(body))
	}
}
