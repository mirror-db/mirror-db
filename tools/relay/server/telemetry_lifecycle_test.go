package server

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/mirror-db/mirror-db/tools/relay/telemetry"
)

// newPendingTelemetry builds the accounting state a handler would produce
// without starting a detached task.
func newPendingTelemetry(obs *countingTelemetry) *requestTelemetry {
	return &requestTelemetry{
		mirror:   "test",
		recorder: telemetry.NewRequestRecorder(obs, httptest.NewRecorder(), http.MethodGet, "test"),
	}
}

// TestTelemetryFinishStates pins the deferred state machine: every ordering
// writes exactly one sample, and the stored flag is preserved when the verdict
// lands before the handler returns.
func TestTelemetryFinishStates(t *testing.T) {
	cases := []struct {
		name string
		run  func(rt *requestTelemetry)
		want telemetry.Outcome
	}{
		{
			name: "verdict before handler return",
			run: func(rt *requestTelemetry) {
				rt.expectStorage()
				rt.finishStorage(true)
				rt.finish()
			},
			want: telemetry.OutcomeMissStored,
		},
		{
			name: "verdict after handler return",
			run: func(rt *requestTelemetry) {
				rt.expectStorage()
				rt.finish()
				rt.finishStorage(false)
			},
			want: telemetry.OutcomeMissUnstored,
		},
		{
			name: "repeated verdicts",
			run: func(rt *requestTelemetry) {
				rt.expectStorage()
				rt.finish()
				rt.finishStorage(true)
				rt.finishStorage(false)
				rt.finish()
			},
			want: telemetry.OutcomeMissStored,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			obs := &countingTelemetry{}
			rt := newPendingTelemetry(obs)
			c.run(rt)
			if sample := obs.only(t); sample.outcome != c.want {
				t.Fatalf("outcome = %q, want %q", sample.outcome, c.want)
			}
		})
	}
}

// TestTelemetryFinishStatesConcurrent runs handler completion against the
// detached verdict under the race detector; the pending state machine must
// still write one sample.
func TestTelemetryFinishStatesConcurrent(t *testing.T) {
	for i := 0; i < 64; i++ {
		obs := &countingTelemetry{}
		rt := newPendingTelemetry(obs)
		rt.expectStorage()

		var wg sync.WaitGroup
		wg.Add(2)
		go func() { defer wg.Done(); rt.finish() }()
		go func() { defer wg.Done(); rt.finishStorage(true) }()
		wg.Wait()

		if sample := obs.only(t); sample.outcome != telemetry.OutcomeMissStored {
			t.Fatalf("iteration %d: outcome = %q", i, sample.outcome)
		}
	}
}

// fixedRoundTripper is a configured transport. Wrapping it must not replace it
// with http.DefaultTransport.
type fixedRoundTripper struct {
	calls atomic.Int32
	body  string
}

func (f *fixedRoundTripper) RoundTrip(*http.Request) (*http.Response, error) {
	f.calls.Add(1)
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     make(http.Header),
		Body:       io.NopCloser(strings.NewReader(f.body)),
	}, nil
}

// TestUpstreamTransportPreservesFixedTransport covers the explicit proxy or SSH
// disguise case: telemetry wraps the operator's transport instead of bypassing
// it, and a nil base keeps the standard http.DefaultTransport behaviour.
func TestUpstreamTransportPreservesFixedTransport(t *testing.T) {
	const body = "fixed"
	fixed := &fixedRoundTripper{body: body}
	obs := &countingTelemetry{}
	s := &Server{
		client:                   &http.Client{Transport: fixed},
		upstreamObserverOverride: obs,
	}

	base := s.fixedTransport()
	if base != http.RoundTripper(fixed) {
		t.Fatal("fixedTransport replaced the configured transport")
	}
	wrapped := s.upstreamTransport()
	if wrapped == http.RoundTripper(fixed) {
		t.Fatal("upstreamTransport returned the base unwrapped")
	}

	req := httptest.NewRequest(http.MethodGet, "http://relay.example.com/test/x", nil)
	req = req.WithContext(telemetry.WithUpstreamSource(req.Context(), telemetry.SourceProxy, "test"))
	res, err := wrapped.RoundTrip(req)
	if err != nil {
		t.Fatalf("RoundTrip: %v", err)
	}
	got, err := io.ReadAll(res.Body)
	if err != nil || string(got) != body {
		t.Fatalf("body = %q, %v", got, err)
	}
	_ = res.Body.Close()
	if fixed.calls.Load() != 1 {
		t.Fatalf("configured transport calls = %d, want 1", fixed.calls.Load())
	}
	if got := obs.upstreamBytes(telemetry.SourceProxy, "test"); got != int64(len(body)) {
		t.Fatalf("counted upstream bytes = %d", got)
	}

	// No configured transport: the wrapper must keep the standard behaviour.
	plain := &Server{client: &http.Client{}, upstreamObserverOverride: obs}
	if got := plain.upstreamTransport(); got == nil {
		t.Fatal("nil fixed transport produced a nil upstream transport")
	}
}

// TestTelemetryNonGetHeadIsBypass keeps method coverage: a resolved POST is
// counted (the request did resolve to a mirror) but never enters the cache, so
// its outcome is bypass.
func TestTelemetryNonGetHeadIsBypass(t *testing.T) {
	_, upSrv := startUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		writeResponse(w, r, http.StatusOK, "ok", map[string]string{"Cache-Control": "max-age=3600"})
	})
	s, obs, _ := newTelemetryServer(t, upSrv.URL, cacheServerOptions{mirrors: []Mirror{testMirror()}})

	rec := cacheRequest(s, http.MethodPost, "/test/method", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST status = %d", rec.Code)
	}
	if got := obs.only(t).outcome; got != telemetry.OutcomeBypass {
		t.Fatalf("POST outcome = %q, want bypass", got)
	}
}
