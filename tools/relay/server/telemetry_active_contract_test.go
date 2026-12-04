package server

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/mirror-db/mirror-db/tools/relay/activecache"
	"github.com/mirror-db/mirror-db/tools/relay/hashstore"
	"github.com/mirror-db/mirror-db/tools/relay/telemetry"
)

// Active-path telemetry contract (ADR 0020), second pass.
//
// These cases pin the parts of the wiring a whole-relay review found ambiguous:
// miss_stored needs both publication and the URL variant, a normal storage
// prohibition is not a cache fall back, and an assembly failure is counted once
// by the path that owns it.
//
// The observer and the server helper are local to this file so the broader
// telemetry contract test can evolve independently.

type contractSample struct {
	mirror   string
	outcome  telemetry.Outcome
	bytes    int64
	duration time.Duration
}

type contractUpstream struct {
	source telemetry.Source
	mirror string
	n      int64
}

type contractObserver struct {
	mu        sync.Mutex
	requests  []contractSample
	fallbacks []telemetry.Reason
	upstream  []contractUpstream
}

var (
	_ telemetry.RequestObserver  = (*contractObserver)(nil)
	_ telemetry.UpstreamObserver = (*contractObserver)(nil)
)

func (o *contractObserver) RecordUpstreamBytes(source telemetry.Source, mirror string, n int64) {
	o.mu.Lock()
	o.upstream = append(o.upstream, contractUpstream{source: source, mirror: mirror, n: n})
	o.mu.Unlock()
}

// upstreamBytesByMirror sums what the counting transport read for a mirror.
func (o *contractObserver) upstreamBytesByMirror(mirror string) int64 {
	o.mu.Lock()
	defer o.mu.Unlock()
	var total int64
	for _, sample := range o.upstream {
		if sample.mirror == mirror {
			total += sample.n
		}
	}
	return total
}

func (o *contractObserver) RecordRequest(mirror string, outcome telemetry.Outcome, bodyBytes int64, duration time.Duration) {
	o.mu.Lock()
	o.requests = append(o.requests, contractSample{mirror: mirror, outcome: outcome, bytes: bodyBytes, duration: duration})
	o.mu.Unlock()
}

func (o *contractObserver) RecordFallback(mirror string, reason telemetry.Reason) {
	o.mu.Lock()
	o.fallbacks = append(o.fallbacks, reason)
	o.mu.Unlock()
}

func (o *contractObserver) only(t *testing.T) contractSample {
	t.Helper()
	o.mu.Lock()
	defer o.mu.Unlock()
	if len(o.requests) != 1 {
		t.Fatalf("request samples = %d (%+v), want exactly 1", len(o.requests), o.requests)
	}
	return o.requests[0]
}

func (o *contractObserver) reasons() map[telemetry.Reason]int {
	o.mu.Lock()
	defer o.mu.Unlock()
	out := make(map[telemetry.Reason]int, len(o.fallbacks))
	for _, reason := range o.fallbacks {
		out[reason]++
	}
	return out
}

func (o *contractObserver) reset() {
	o.mu.Lock()
	o.requests, o.fallbacks, o.upstream = nil, nil, nil
	o.mu.Unlock()
}

// outcomes counts samples per outcome.
func (o *contractObserver) outcomes() map[telemetry.Outcome]int {
	o.mu.Lock()
	defer o.mu.Unlock()
	out := make(map[telemetry.Outcome]int, len(o.requests))
	for _, sample := range o.requests {
		out[sample.outcome]++
	}
	return out
}

// newContractServer attaches the observer and rebuilds the reverse proxy, which
// newCacheServer created before a test could install the seam.
func newContractServer(t *testing.T, upstream string, opts cacheServerOptions) (*Server, *contractObserver, *hashstore.Store) {
	t.Helper()
	s, store := newCacheServer(t, upstream, opts)
	obs := &contractObserver{}
	s.requestObserverOverride = obs
	s.proxy = s.newReverseProxy()
	return s, obs, store
}

// TestActiveStorageVerdictNeedsTheVariantCommit is the first fix: a published
// body whose URL variant cannot be written is not a stored request. A 40 KiB
// response header encodes past the store's per-row limit, so publication
// succeeds and the metadata commit fails.
func TestActiveStorageVerdictNeedsTheVariantCommit(t *testing.T) {
	body := activeBody()

	t.Run("variant commit fails", func(t *testing.T) {
		up, upSrv := startUpstream(t, activeUpstreamHandler(body, map[string]string{
			"Cache-Control": "max-age=3600",
			"X-Padding":     strings.Repeat("x", 40<<10),
		}))
		s, obs, store := newContractServer(t, upSrv.URL, cacheServerOptions{
			mirrors:  []Mirror{{Name: "docker", Path: "docker"}},
			policies: activeOCIPolicies(),
		})
		target := "/docker/v2/app/blobs/sha256:" + bodyDigestHex(string(body))
		key := "mirror://docker/v2/app/blobs/sha256:" + bodyDigestHex(string(body))

		rec := cacheRequest(s, http.MethodGet, target, nil)
		if rec.Code != http.StatusOK || rec.Body.String() != string(body) {
			t.Fatalf("first GET = %d, %d bytes", rec.Code, rec.Body.Len())
		}
		sample := obs.only(t)
		if sample.outcome != telemetry.OutcomeMissUnstored {
			t.Fatalf("outcome with a failed variant commit = %q, want miss_unstored", sample.outcome)
		}
		if got := len(activeVariants(t, store, key)); got != 0 {
			t.Fatalf("variants after a failed commit = %d", got)
		}
		// The body itself was published, so the digest address answers locally:
		// this is exactly the case where the verdict must not claim storage.
		if rec := cacheRequest(s, http.MethodGet, target, nil); rec.Code != http.StatusOK || rec.Body.String() != string(body) {
			t.Fatalf("digest read after publication = %d", rec.Code)
		}
		if up.count() != 1 {
			t.Fatalf("upstream requests = %d, want 1", up.count())
		}
	})

	t.Run("variant commit succeeds", func(t *testing.T) {
		up, upSrv := startUpstream(t, activeUpstreamHandler(body, map[string]string{"Cache-Control": "max-age=3600"}))
		s, obs, store := newContractServer(t, upSrv.URL, cacheServerOptions{
			mirrors:  []Mirror{{Name: "docker", Path: "docker"}},
			policies: activeOCIPolicies(),
		})
		target := "/docker/v2/app/blobs/sha256:" + bodyDigestHex(string(body))
		key := "mirror://docker/v2/app/blobs/sha256:" + bodyDigestHex(string(body))

		cacheRequest(s, http.MethodGet, target, nil)
		if got := obs.only(t).outcome; got != telemetry.OutcomeMissStored {
			t.Fatalf("outcome with a committed variant = %q", got)
		}
		if got := len(activeVariants(t, store, key)); got != 1 {
			t.Fatalf("variants = %d, want 1", got)
		}
		obs.reset()
		cacheRequest(s, http.MethodGet, target, nil)
		if got := obs.only(t).outcome; got != telemetry.OutcomeHit {
			t.Fatalf("second outcome = %q, want hit", got)
		}
		if up.count() != 1 {
			t.Fatalf("upstream requests = %d, want 1", up.count())
		}
	})
}

// TestResponseDeclaredSeedThenHit covers the other way into the assembly: a
// response that declares X-MDB-Relay: immutable on a path no policy covers. The
// first MISS is miss_stored only after publication, and the request after it is a
// local hit on the committed variant.
func TestResponseDeclaredSeedThenHit(t *testing.T) {
	body := strings.Repeat("declared-body-", 256)
	up, upSrv := startUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"declared"`)
		w.Header().Set("Cache-Control", "max-age=3600")
		w.Header().Set(RelayDirectiveHeader, "immutable")
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(body))
	})
	s, obs, store := newContractServer(t, upSrv.URL, cacheServerOptions{mirrors: []Mirror{testMirror()}})

	first := cacheRequest(s, http.MethodGet, "/test/declared", nil)
	if first.Code != http.StatusOK || first.Body.String() != body {
		t.Fatalf("first GET = %d, %d bytes", first.Code, first.Body.Len())
	}
	if got := obs.only(t).outcome; got != telemetry.OutcomeMissStored {
		t.Fatalf("declared seed outcome = %q, want miss_stored", got)
	}
	if got := len(activeVariants(t, store, "mirror://test/declared")); got != 1 {
		t.Fatalf("variants after the declared seed = %d, want 1", got)
	}

	obs.reset()
	second := cacheRequest(s, http.MethodGet, "/test/declared", nil)
	if second.Code != http.StatusOK || second.Body.String() != body {
		t.Fatalf("second GET = %d, %d bytes", second.Code, second.Body.Len())
	}
	if got := obs.only(t).outcome; got != telemetry.OutcomeHit {
		t.Fatalf("second outcome = %q, want hit", got)
	}
	if up.count() != 1 {
		t.Fatalf("upstream requests = %d, want 1", up.count())
	}
}

// TestActiveRangeSeedVerdict pins both range shapes of a creator seed: a range
// that covers the whole object publishes (miss_stored), a partial one stores
// nothing (miss_unstored) and writes no variant.
func TestActiveRangeSeedVerdict(t *testing.T) {
	body := activeBody()
	full := strconv.Itoa(len(body) - 1)

	t.Run("whole extent", func(t *testing.T) {
		up, upSrv := startUpstream(t, activeUpstreamHandler(body, map[string]string{"Cache-Control": "max-age=3600"}))
		s, obs, store := newContractServer(t, upSrv.URL, cacheServerOptions{
			mirrors:  []Mirror{{Name: "docker", Path: "docker"}},
			policies: activeOCIPolicies(),
		})
		target := "/docker/v2/app/blobs/sha256:" + bodyDigestHex(string(body))

		rec := cacheRequest(s, http.MethodGet, target, map[string]string{"Range": "bytes=0-" + full})
		if rec.Code != http.StatusPartialContent || rec.Body.String() != string(body) {
			t.Fatalf("whole-extent range = %d, %d bytes", rec.Code, rec.Body.Len())
		}
		sample := obs.only(t)
		if sample.outcome != telemetry.OutcomeMissStored || sample.bytes != int64(len(body)) {
			t.Fatalf("whole-extent range sample = %+v", sample)
		}
		if got := len(activeVariants(t, store, "mirror://docker/v2/app/blobs/sha256:"+bodyDigestHex(string(body)))); got != 1 {
			t.Fatalf("variants = %d, want 1", got)
		}
		if up.count() != 1 {
			t.Fatalf("upstream requests = %d, want 1", up.count())
		}
	})

	t.Run("partial extent", func(t *testing.T) {
		up, upSrv := startUpstream(t, activeUpstreamHandler(body, map[string]string{"Cache-Control": "max-age=3600"}))
		s, obs, store := newContractServer(t, upSrv.URL, cacheServerOptions{
			mirrors:  []Mirror{{Name: "docker", Path: "docker"}},
			policies: activeOCIPolicies(),
		})
		target := "/docker/v2/app/blobs/sha256:" + bodyDigestHex(string(body))

		rec := cacheRequest(s, http.MethodGet, target, map[string]string{"Range": "bytes=0-1023"})
		if rec.Code != http.StatusPartialContent || rec.Body.Len() != 1024 {
			t.Fatalf("partial range = %d, %d bytes", rec.Code, rec.Body.Len())
		}
		sample := obs.only(t)
		if sample.outcome != telemetry.OutcomeMissUnstored {
			t.Fatalf("partial range outcome = %q, want miss_unstored", sample.outcome)
		}
		if got := len(activeVariants(t, store, "mirror://docker/v2/app/blobs/sha256:"+bodyDigestHex(string(body)))); got != 0 {
			t.Fatalf("partial range wrote %d variants", got)
		}
		if up.count() != 1 {
			t.Fatalf("upstream requests = %d, want 1", up.count())
		}
	})
}

// TestActiveCreatorClientAbortIsUnstored: a creator whose client stops early
// stored nothing from this response, and the request is still settled exactly
// once.
func TestActiveCreatorClientAbortIsUnstored(t *testing.T) {
	body := activeFallbackBody()
	_, upSrv := startUpstream(t, activeUpstreamHandler(body, map[string]string{"Cache-Control": "max-age=3600"}))
	s, obs, _ := newContractServer(t, upSrv.URL, cacheServerOptions{
		mirrors:  []Mirror{{Name: "docker", Path: "docker"}},
		policies: activeOCIPolicies(),
	})
	target := "/docker/v2/app/blobs/sha256:" + bodyDigestHex(string(body))

	writer := &abortWriter{header: make(http.Header), limit: 10}
	req := httptest.NewRequest(http.MethodGet, "http://relay.example.com"+target, nil)
	s.handleRequest(writer, req)
	s.background().drain()

	sample := obs.only(t)
	if sample.outcome != telemetry.OutcomeMissUnstored {
		t.Fatalf("aborted creator outcome = %q, want miss_unstored", sample.outcome)
	}
	if sample.bytes != int64(writer.wrote) || sample.bytes >= int64(len(body)) {
		t.Fatalf("counted bytes = %d, client accepted %d, body %d", sample.bytes, writer.wrote, len(body))
	}
}

// TestActiveAcquireClosedIsARefusal covers a real pre-response assembly failure
// end to end: the segment is closed, so admission refuses the request before any
// upstream exchange for the assembly. It is a refusal, counted exactly once, and
// the same response is delivered by the ordinary chain.
func TestActiveAcquireClosedIsARefusal(t *testing.T) {
	body := activeBody()
	_, upSrv := startUpstream(t, activeUpstreamHandler(body, map[string]string{"Cache-Control": "max-age=3600"}))
	s, obs, _ := newContractServer(t, upSrv.URL, cacheServerOptions{
		mirrors:  []Mirror{{Name: "docker", Path: "docker"}},
		policies: activeOCIPolicies(),
	})
	if err := s.active.Close(); err != nil {
		t.Fatalf("close active cache: %v", err)
	}
	target := "/docker/v2/app/blobs/sha256:" + bodyDigestHex(string(body))

	rec := cacheRequest(s, http.MethodGet, target, nil)
	if rec.Code != http.StatusOK || rec.Body.String() != string(body) {
		t.Fatalf("ordinary fallback = %d, %d bytes", rec.Code, rec.Body.Len())
	}
	sample := obs.only(t)
	if sample.outcome != telemetry.OutcomeMissStored {
		t.Fatalf("outcome after the refusal = %q, want miss_stored", sample.outcome)
	}
	reasons := obs.reasons()
	if reasons[telemetry.ReasonActiveRefused] != 1 || len(reasons) != 1 {
		t.Fatalf("fall back reasons = %v, want exactly one active_refused", reasons)
	}
}

// TestActiveMidBodyFailureIsNotAFallback covers the other half of the rule: once
// bytes were delivered, an assembly that cannot finish is a broken delivery, not
// a fall back to the upstream path. Nothing is counted as a reason, and the
// request is still settled once.
func TestActiveMidBodyFailureIsNotAFallback(t *testing.T) {
	e := setupAbortedActiveEntry(t, http.StatusInternalServerError)
	e.origin.failAll.Store(true)

	obs := &contractObserver{}
	e.server.requestObserverOverride = obs
	e.server.proxy = e.server.newReverseProxy()

	rec := cacheRequest(e.server, http.MethodGet, e.target, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("mid-body failure status = %d, want the headers already sent", rec.Code)
	}
	if got := len(obs.reasons()); got != 0 {
		t.Fatalf("a mid-body assembly failure was reported as a fall back: %v", obs.reasons())
	}
	sample := obs.only(t)
	if sample.bytes >= int64(len(e.body)) {
		t.Fatalf("mid-body failure delivered the whole body: %d bytes", sample.bytes)
	}
}

// TestActiveFallbackIgnoresNormalProhibitions is the second fix: a response that
// simply may not be stored is a normal miss, not a cache fall back. Only the
// segment's own admission refusal (here a 200 that carries Content-Range) is
// counted.
func TestActiveFallbackIgnoresNormalProhibitions(t *testing.T) {
	body := activeBody()
	target := "/docker/v2/app/blobs/sha256:" + bodyDigestHex(string(body))

	cases := []struct {
		name    string
		headers map[string]string
		// acceptEncoding is sent so the relay's transport keeps a coded body
		// instead of transparently decoding it.
		acceptEncoding string
		wantRefused    int
		wantOutcome    telemetry.Outcome
	}{
		{
			name:        "cache-control no-store",
			headers:     map[string]string{"Cache-Control": "no-store"},
			wantOutcome: telemetry.OutcomeMissUnstored,
		},
		{
			name:        "cache-control private",
			headers:     map[string]string{"Cache-Control": "private, max-age=3600"},
			wantOutcome: telemetry.OutcomeMissUnstored,
		},
		{
			name:        "vary star",
			headers:     map[string]string{"Cache-Control": "max-age=3600", "Vary": "*"},
			wantOutcome: telemetry.OutcomeMissUnstored,
		},
		{
			name:           "non-identity coding",
			headers:        map[string]string{"Cache-Control": "max-age=3600", "Content-Encoding": "br"},
			acceptEncoding: "br",
			// The policy digest refuses to store a negotiated representation, so
			// this is an ordinary miss, never an active refusal.
			wantOutcome: telemetry.OutcomeMissUnstored,
		},
		{
			// The ordinary chain refuses any Content-Range too, so this is an
			// ordinary prohibition, not an active admission decision.
			name:        "content-range on a 200",
			headers:     map[string]string{"Cache-Control": "max-age=3600", "Content-Range": "bytes 0-4095/4096"},
			wantOutcome: telemetry.OutcomeMissUnstored,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, upSrv := startUpstream(t, activeUpstreamHandler(body, tc.headers))
			s, obs, _ := newContractServer(t, upSrv.URL, cacheServerOptions{
				mirrors:  []Mirror{{Name: "docker", Path: "docker"}},
				policies: activeOCIPolicies(),
			})

			headers := map[string]string{}
			if tc.acceptEncoding != "" {
				headers["Accept-Encoding"] = tc.acceptEncoding
			}
			rec := cacheRequest(s, http.MethodGet, target, headers)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d", rec.Code)
			}
			// A response the assembly cannot store is still delivered whole.
			if rec.Body.String() != string(body) {
				t.Fatalf("delivered body = %d bytes, want %d", rec.Body.Len(), len(body))
			}
			if got := obs.only(t).outcome; got != tc.wantOutcome {
				t.Fatalf("outcome = %q, want %q", got, tc.wantOutcome)
			}
			reasons := obs.reasons()
			if reasons[telemetry.ReasonActiveRefused] != tc.wantRefused {
				t.Fatalf("active_refused = %d, want %d (%v)", reasons[telemetry.ReasonActiveRefused], tc.wantRefused, reasons)
			}
			if len(reasons) != tc.wantRefused {
				t.Fatalf("unexpected fall back reasons: %v", reasons)
			}
		})
	}
}

// TestNonGetResolvedRequestIsBypass pins the clarified scope: the request
// families cover every resolved client request, and one that cannot use the
// cache is bypass rather than uncounted.
func TestNonGetResolvedRequestIsBypass(t *testing.T) {
	up, upSrv := startUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "max-age=3600")
		w.WriteHeader(http.StatusOK)
	})
	s, obs, _ := newContractServer(t, upSrv.URL, cacheServerOptions{mirrors: []Mirror{testMirror()}})

	req := httptest.NewRequest(http.MethodPost, "http://relay.example.com/test/post", strings.NewReader("payload"))
	rec := httptest.NewRecorder()
	s.handleRequest(rec, req)
	s.background().drain()

	sample := obs.only(t)
	if sample.outcome != telemetry.OutcomeBypass || sample.mirror != "test" {
		t.Fatalf("POST sample = %+v, want bypass on mirror test", sample)
	}
	if up.count() != 1 {
		t.Fatalf("POST upstream requests = %d", up.count())
	}
}

// TestCacheRelabelsToTheServingSnapshot: the recorder is created from the
// manifest the handler read before its policy decision, so a refresh in between
// could leave a sample under a mount that no longer routes the request. The cache
// chain resolves again on its own snapshot and must relabel the recorder to the
// mirror that actually serves the request.
func TestCacheRelabelsToTheServingSnapshot(t *testing.T) {
	up, upSrv := startUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		writeResponse(w, r, http.StatusOK, "body", map[string]string{"Cache-Control": "max-age=3600"})
	})
	s, obs, _ := newContractServer(t, upSrv.URL, cacheServerOptions{
		mirrors: []Mirror{{Name: "alpha", Path: "test"}},
	})

	// The upstream byte label follows the same field, so it is observed here too.
	s.upstreamObserverOverride = obs
	s.proxy = s.newReverseProxy()

	req := httptest.NewRequest(http.MethodGet, "http://relay.example.com/test/relabel", nil)
	recorder, r, rt := s.beginRequestTelemetry(httptest.NewRecorder(), req)
	if rt == nil {
		t.Fatal("the request was not counted")
	}
	// A refresh lands between the handler's snapshot and the cache chain's: the
	// same path is now served by a different mount.
	next, err := newManifestState(mirrorsResponse{
		Mirrors: []Mirror{{Name: "beta", Path: "test"}},
	}, `"refreshed"`)
	if err != nil {
		t.Fatalf("manifest state: %v", err)
	}
	s.manifest.Store(next)

	if !s.serveCache(recorder, r) {
		t.Fatal("the cache chain did not serve the request")
	}
	// The miss verdict is the detached tees's, so let it conclude before the
	// handler settle is simulated.
	s.background().drain()
	rt.finish()

	sample := obs.only(t)
	if sample.mirror != "beta" {
		t.Fatalf("mirror label = %q, want the mirror that served the request", sample.mirror)
	}
	// The cache exchange that served the request is filed under the same mirror.
	if got := obs.upstreamBytesByMirror("beta"); got == 0 {
		t.Fatalf("cache upstream bytes were not filed under the serving mirror: %+v", obs.upstream)
	}
	if got := obs.upstreamBytesByMirror("alpha"); got != 0 {
		t.Fatalf("cache upstream bytes stayed under the stale mirror: %d", got)
	}
	if up.count() != 1 {
		t.Fatalf("upstream requests = %d", up.count())
	}
}

// TestActiveNonOwnerCreatorUsesTheSharedCommitResult is the non-owner contract:
// a request that seeded an assembly but did not own its variant commit must
// settle from the owner's conclusion. Publication succeeding while the owner's
// commit fails is miss_unstored for both, never miss_stored.
//
// The ordering is gated, never timed: the creator's client stalls after the whole
// body is read, which lets a joiner reach the commit step first and become the
// owner. The creator then arrives as a waiter.
func TestActiveNonOwnerCreatorUsesTheSharedCommitResult(t *testing.T) {
	body := activeBody()
	blocker := newBlockingAdopter()
	t.Cleanup(blocker.releaseAll)

	// The padding pushes the URL variant past the store's per-row limit, so
	// publication succeeds and the owner's variant commit fails.
	_, upSrv := startUpstream(t, activeUpstreamHandler(body, map[string]string{
		"Cache-Control": "max-age=3600",
		"X-Padding":     strings.Repeat("x", 40<<10),
	}))
	s, obs, store := newContractServer(t, upSrv.URL, cacheServerOptions{
		mirrors:  []Mirror{{Name: "docker", Path: "docker"}},
		policies: activeOCIPolicies(),
		activeMutate: func(c *activecache.Config) {
			c.Adopt = blocker
		},
	})
	blocker.attach(store)
	digest := bodyDigestHex(string(body))
	target := "/docker/v2/app/blobs/sha256:" + digest
	key := "mirror://docker/v2/app/blobs/sha256:" + digest

	// The creator reads the whole object into one client write and then blocks:
	// the assembly holds the complete extent, but the creator has not reached its
	// commit step.
	writer := &stallingWriter{
		header:  make(http.Header),
		stallAt: len(body),
		gate:    make(chan struct{}),
		entered: make(chan struct{}),
	}
	creatorDone := make(chan struct{})
	go func() {
		req := httptest.NewRequest(http.MethodGet, "http://relay.example.com"+target, nil)
		s.handleRequest(writer, req)
		close(creatorDone)
	}()
	await(t, writer.entered, "the creator's client to stall")

	// The joiner finishes first and therefore owns the entry's variant commit.
	joiner := cacheRequestNoDrain(s, http.MethodGet, target)
	if joiner.Code != http.StatusOK || joiner.Body.String() != string(body) {
		t.Fatalf("joiner = %d, %d bytes", joiner.Code, joiner.Body.Len())
	}
	if got := s.activeCommits.size(); got != 1 {
		t.Fatalf("commit owners = %d, want the joiner to own the commit", got)
	}

	// Release the creator: it completes its delivery and becomes a waiter on the
	// joiner's conclusion.
	close(writer.gate)
	await(t, creatorDone, "the creator's handler to return")
	if got := s.activeCommits.size(); got != 1 {
		t.Fatalf("commit owners = %d, want still one", got)
	}

	// Publication completes; the owner's variant commit fails.
	blocker.releaseAll()
	s.background().drain()

	if got := len(activeVariants(t, store, key)); got != 0 {
		t.Fatalf("variants after a failed commit = %d", got)
	}
	counts := obs.outcomes()
	if counts[telemetry.OutcomeMissStored] != 0 {
		t.Fatalf("a request reported miss_stored without a variant: %v", counts)
	}
	if counts[telemetry.OutcomeMissUnstored] != 1 || counts[telemetry.OutcomeHit] != 1 {
		t.Fatalf("outcomes = %v, want one hit (joiner) and one miss_unstored (creator)", counts)
	}
	if got := len(obs.reasons()); got != 0 {
		t.Fatalf("unexpected fall back reasons: %v", obs.reasons())
	}
}

// TestActiveConcurrentReadersSettleExactlyOnce is the pressure case: every reader
// of one assembly is recorded exactly once, no request claims a storage success
// without a variant, and no commit waiter survives the drain.
func TestActiveConcurrentReadersSettleExactlyOnce(t *testing.T) {
	body := activeBody()
	up, upSrv := startUpstream(t, activeUpstreamHandler(body, map[string]string{"Cache-Control": "max-age=3600"}))
	s, obs, store := newContractServer(t, upSrv.URL, cacheServerOptions{
		mirrors:  []Mirror{{Name: "docker", Path: "docker"}},
		policies: activeOCIPolicies(),
	})
	digest := bodyDigestHex(string(body))
	target := "/docker/v2/app/blobs/sha256:" + digest
	key := "mirror://docker/v2/app/blobs/sha256:" + digest

	const readers = 8
	recs := make([]*httptest.ResponseRecorder, readers)
	var wg sync.WaitGroup
	start := make(chan struct{})
	wg.Add(readers)
	for i := 0; i < readers; i++ {
		go func(i int) {
			defer wg.Done()
			<-start
			recs[i] = cacheRequestNoDrain(s, http.MethodGet, target)
		}(i)
	}
	close(start)
	wg.Wait()
	s.background().drain()

	for i, rec := range recs {
		if rec.Code != http.StatusOK || rec.Body.String() != string(body) {
			t.Fatalf("reader %d = %d, %d bytes", i, rec.Code, rec.Body.Len())
		}
	}
	counts := obs.outcomes()
	if total := counts[telemetry.OutcomeHit] + counts[telemetry.OutcomeMissStored]; total != readers {
		t.Fatalf("outcomes = %v, want %d settled as hit/miss_stored", counts, readers)
	}
	if counts[telemetry.OutcomeMissStored] == 0 {
		t.Fatalf("no reader stored the object: %v", counts)
	}
	if got := len(obs.reasons()); got != 0 {
		t.Fatalf("unexpected fall back reasons: %v", obs.reasons())
	}
	if got := len(activeVariants(t, store, key)); got != 1 {
		t.Fatalf("variants = %d, want exactly one", got)
	}
	if got := s.activeCommits.size(); got != 0 {
		t.Fatalf("commit owners left after drain: %d", got)
	}
	_ = up
}

// TestPlainHTTPMetricsPathNeverReachesTheUpstream pins the keepHTTP guard: the
// scrape route is a local route on the TLS listener, and a plain-HTTP request
// that would otherwise be proxied for a keepHTTP mirror must not carry its
// Authorization header upstream.
func TestPlainHTTPMetricsPathNeverReachesTheUpstream(t *testing.T) {
	t.Setenv("RELAY_CONFIG_DIR", t.TempDir())
	up, upSrv := startUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		writeResponse(w, r, http.StatusOK, "upstream", nil)
	})
	s, _ := newCacheServer(t, upSrv.URL, cacheServerOptions{
		mirrors: []Mirror{{Name: "dcr", Host: "dcr", Path: "dcr", KeepHTTP: true}},
	})
	// A subdomain mount rewrites the upstream host to dcr.<upstream>, which does
	// not resolve here. Dial the test server regardless, so a leaked request is
	// visible as an upstream hit instead of a dial error.
	upAddr := strings.TrimPrefix(upSrv.URL, "http://")
	s.client.Transport = &http.Transport{
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, upAddr)
		},
	}
	s.proxy = s.newReverseProxy()
	s.buildRouters()

	send := func(method, target, authorization string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "http://dcr.relay.example.com"+target, nil)
		req.Host = "dcr.relay.example.com"
		if authorization != "" {
			req.Header.Set("Authorization", authorization)
		}
		rec := httptest.NewRecorder()
		s.HTTPRouter.ServeHTTP(rec, req)
		return rec
	}
	assertLocal := func(t *testing.T, rec *httptest.ResponseRecorder) {
		t.Helper()
		if rec.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404 (upstream hits %d)", rec.Code, up.count())
		}
		if got := rec.Header().Get("Cache-Control"); got != "no-store" {
			t.Fatalf("Cache-Control = %q", got)
		}
	}

	paths := []string{
		telemetry.MetricsPath,
		telemetry.MetricsPath + "/",
		telemetry.MetricsPath + "/extra",
	}
	for _, enabled := range []bool{false, true} {
		if enabled {
			provider, err := telemetry.New(telemetry.Config{Token: "tok", Registry: prometheus.NewRegistry()})
			if err != nil {
				t.Fatalf("telemetry.New: %v", err)
			}
			t.Cleanup(func() { _ = provider.Shutdown(context.Background()) })
			s.telemetry = provider
		} else {
			s.telemetry = nil
		}
		for _, method := range []string{http.MethodGet, http.MethodPost} {
			for _, target := range paths {
				assertLocal(t, send(method, target, "Bearer scrape-token"))
			}
		}
	}
	if got := up.count(); got != 0 {
		t.Fatalf("the plain-HTTP metrics path reached the upstream %d times", got)
	}

	// The guard is root-only: a mirror path that happens to contain the same
	// segments deeper is still a normal request.
	up2, up2Srv := startUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		writeResponse(w, r, http.StatusOK, "mirror-content", nil)
	})
	s2, obs2, _ := newContractServer(t, up2Srv.URL, cacheServerOptions{mirrors: []Mirror{testMirror()}})
	req := httptest.NewRequest(http.MethodGet, "http://relay.example.com/test/.mirror-relay/metrics", nil)
	rec := httptest.NewRecorder()
	s2.handleRequest(rec, req)
	s2.background().drain()
	if rec.Code != http.StatusOK || rec.Body.String() != "mirror-content" {
		t.Fatalf("deep mirror path = %d %q", rec.Code, rec.Body.String())
	}
	if up2.count() != 1 {
		t.Fatalf("deep mirror path upstream requests = %d", up2.count())
	}
	if got := obs2.only(t).outcome; got != telemetry.OutcomeMissStored {
		t.Fatalf("deep mirror path outcome = %q", got)
	}
}
