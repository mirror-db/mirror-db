package server

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	httpadapter "github.com/geektr-cloud/go-tiered-cache/adapters/http"
	"github.com/mirror-db/mirror-db/tools/relay/config"
	"github.com/mirror-db/mirror-db/tools/relay/telemetry"
)

// stalledAfterPrefixUpstream returns headers and a small prefix (standing in
// for a much larger successful transfer), then never produces another byte.
// Closing the response body must cancel the upstream request.
func stalledAfterPrefixUpstream(t *testing.T, length int, started chan struct{}) (*recordingUpstream, *httptest.Server) {
	t.Helper()
	up, srv := startUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", strconv.Itoa(length))
		w.Header().Set("Cache-Control", "max-age=3600")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("partial"))
		_ = http.NewResponseController(w).Flush()
		close(started)
		<-r.Context().Done()
	})
	return up, srv
}

func useShortReadIdleWatchdog(s *Server) {
	s.upstreamBody = config.UpstreamBodyConfig{
		ReadIdleTimeout:     40 * time.Millisecond,
		LowProgressWindow:   100 * time.Millisecond,
		LowProgressMinBytes: -1,
	}
	s.proxy = s.newReverseProxy()
}

func TestOrdinaryCacheStallDeliversNoCompleteOutcomeOrVariant(t *testing.T) {
	started := make(chan struct{})
	_, upSrv := stalledAfterPrefixUpstream(t, 1<<20, started)
	s, obs, store := newTelemetryServer(t, upSrv.URL, cacheServerOptions{mirrors: []Mirror{testMirror()}})
	useShortReadIdleWatchdog(s)

	rec := cacheRequest(s, http.MethodGet, "/test/stalled", nil)
	<-started
	if rec.Code != http.StatusOK || rec.Body.String() != "partial" {
		t.Fatalf("partial delivery = %d %q", rec.Code, rec.Body.String())
	}
	if got := obs.only(t).outcome; got != telemetry.OutcomeMissUnstored {
		t.Fatalf("outcome = %q, want miss_unstored", got)
	}
	if reasons := obs.stallReasons(); len(reasons) != 1 || reasons[0] != telemetry.StallReadIdle {
		t.Fatalf("stall reasons = %v", reasons)
	}
	variants := activeVariants(t, store, "mirror://test/stalled")
	if len(variants) != 0 || store.Stats().Objects != 0 {
		t.Fatalf("stalled response was cached: variants=%d objects=%d", len(variants), store.Stats().Objects)
	}
}

func TestActiveStallFailsSharedEntryAndPublishesNothing(t *testing.T) {
	started := make(chan struct{})
	_, upSrv := stalledAfterPrefixUpstream(t, 4096, started)
	s, obs, store := newTelemetryServer(t, upSrv.URL, cacheServerOptions{
		mirrors: []Mirror{testMirror()},
		policies: []Policy{{
			Name:  "immutable-stall",
			Match: PolicyMatch{PathPrefix: "/stalled"},
			Rules: PolicyRules{Immutable: stringRule(`^/stalled`)},
		}},
	})
	useShortReadIdleWatchdog(s)

	rec := cacheRequest(s, http.MethodGet, "/test/stalled", nil)
	<-started
	if rec.Code != http.StatusOK || rec.Body.String() != "partial" {
		t.Fatalf("active partial delivery = %d %q", rec.Code, rec.Body.String())
	}
	if got := obs.only(t).outcome; got != telemetry.OutcomeMissUnstored {
		t.Fatalf("active outcome = %q, want miss_unstored", got)
	}
	if reasons := obs.stallReasons(); len(reasons) != 1 || reasons[0] != telemetry.StallReadIdle {
		t.Fatalf("active stall reasons = %v", reasons)
	}
	if variants := activeVariants(t, store, "mirror://test/stalled"); len(variants) != 0 || store.Stats().Objects != 0 {
		t.Fatalf("incomplete active body published: variants=%d objects=%d", len(variants), store.Stats().Objects)
	}

	// Entry.Fail removed the old key synchronously. The next Acquire cannot
	// join the stalled assembly even if its old readers have not fully retired.
	replacement, created, err := s.active.Acquire(context.Background(), "mirror://test/stalled")
	if err != nil || !created {
		t.Fatalf("Acquire after active stall: created=%v err=%v", created, err)
	}
	replacement.Fail(nil)
	replacement.Release()
}

func TestActiveContinuousOneByteDripIsLowProgress(t *testing.T) {
	up, upSrv := startUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "4096")
		w.Header().Set("Cache-Control", "max-age=3600")
		w.WriteHeader(http.StatusOK)
		_ = http.NewResponseController(w).Flush()
		ticker := time.NewTicker(15 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-r.Context().Done():
				return
			case <-ticker.C:
				if _, err := w.Write([]byte{'x'}); err != nil {
					return
				}
				_ = http.NewResponseController(w).Flush()
			}
		}
	})
	s, obs, store := newTelemetryServer(t, upSrv.URL, cacheServerOptions{
		mirrors: []Mirror{testMirror()},
		policies: []Policy{{
			Name:  "immutable-drip",
			Match: PolicyMatch{PathPrefix: "/drip"},
			Rules: PolicyRules{Immutable: stringRule(`^/drip`)},
		}},
	})
	s.upstreamBody = config.UpstreamBodyConfig{
		ReadIdleTimeout:     50 * time.Millisecond,
		LowProgressWindow:   80 * time.Millisecond,
		LowProgressMinBytes: 512,
	}
	s.proxy = s.newReverseProxy()

	rec := cacheRequest(s, http.MethodGet, "/test/drip", nil)
	if rec.Code != http.StatusOK || rec.Body.Len() == 0 || rec.Body.Len() >= 512 {
		t.Fatalf("drip delivery = %d bytes=%d", rec.Code, rec.Body.Len())
	}
	if reasons := obs.stallReasons(); len(reasons) != 1 || reasons[0] != telemetry.StallLowProgress {
		t.Fatalf("active drip stall reasons = %v", reasons)
	}
	if got := up.count(); got != 1 {
		t.Fatalf("active drip caused %d upstream requests, want 1", got)
	}
	if variants := activeVariants(t, store, "mirror://test/drip"); len(variants) != 0 || store.Stats().Objects != 0 {
		t.Fatalf("drip body published: variants=%d objects=%d", len(variants), store.Stats().Objects)
	}
	replacement, created, err := s.active.Acquire(context.Background(), "mirror://test/drip")
	if err != nil || !created {
		t.Fatalf("Acquire after drip: created=%v err=%v", created, err)
	}
	replacement.Fail(nil)
	replacement.Release()
}

func TestSlowResponseWriterBackpressureDoesNotStallUpstream(t *testing.T) {
	_, upSrv := startUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		writeResponse(w, r, http.StatusOK, "ok", map[string]string{"Cache-Control": "max-age=3600"})
	})
	s, obs, _ := newTelemetryServer(t, upSrv.URL, cacheServerOptions{mirrors: []Mirror{testMirror()}})
	s.upstreamBody = config.UpstreamBodyConfig{
		ReadIdleTimeout:     20 * time.Millisecond,
		LowProgressWindow:   30 * time.Millisecond,
		LowProgressMinBytes: 1 << 20,
	}
	s.proxy = s.newReverseProxy()

	writer := &slowWriter{header: make(http.Header), entered: make(chan struct{}), release: make(chan struct{})}
	done := make(chan struct{})
	go func() {
		req := httptest.NewRequest(http.MethodGet, "http://relay.example.com/test/backpressure", nil)
		s.handleRequest(writer, req)
		close(done)
	}()
	await(t, writer.entered, "the blocked client Write")
	// The upstream body has bytes available, but the proxy is not calling Read
	// while ResponseWriter.Write applies backpressure.
	time.Sleep(80 * time.Millisecond)
	select {
	case <-done:
		t.Fatal("handler returned while the client writer was blocked")
	default:
	}
	if reasons := obs.stallReasons(); len(reasons) != 0 {
		t.Fatalf("client backpressure recorded as upstream stalls: %v", reasons)
	}
	close(writer.release)
	await(t, done, "handler completion after backpressure")
	s.background().drain()
	if reasons := obs.stallReasons(); len(reasons) != 0 {
		t.Fatalf("completed response recorded stalls: %v", reasons)
	}
}

func TestActiveRangeFallbackRequiresRangeUnsupported(t *testing.T) {
	stall := &UpstreamStallError{Reason: telemetry.StallReadIdle}
	if activeRangeFallbackEligible(stall) {
		t.Fatal("a stall triggered a complete-GET range fallback")
	}
	if activeRangeFallbackEligible(errors.New("ordinary network read failed")) {
		t.Fatal("an ordinary network failure triggered a complete-GET fallback")
	}
	if !activeRangeFallbackEligible(httpadapter.ErrRangeUnsupported) {
		t.Fatal("an origin that ignored Range did not establish fallback eligibility")
	}
}
