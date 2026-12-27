package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/geektr-cloud/go-cloudflare-fastest-transport/engine"
	"github.com/geektr-cloud/go-cloudflare-fastest-transport/pool"
	"github.com/mirror-db/mirror-db/tools/relay/config"
)

func TestEngineConfigBodyFailureSettings(t *testing.T) {
	t.Run("zero values use engine defaults", func(t *testing.T) {
		t.Setenv("CF_FAILURE_WINDOW", "0s")
		t.Setenv("CF_FAILURE_THRESHOLD", "0")
		t.Setenv("CF_QUARANTINE", "0s")
		t.Setenv("CF_CANDIDATES_FILE", t.TempDir()+"/candidates.csv")

		cfg := engineConfig()
		if cfg.FailureWindow != 0 || cfg.FailureThreshold != 0 || cfg.Quarantine != 0 {
			t.Fatalf("zero mapping = %v, %d, %v", cfg.FailureWindow, cfg.FailureThreshold, cfg.Quarantine)
		}
		if cfg.Now != nil {
			t.Fatal("relay injected a production clock")
		}
		eng, err := engine.New(cfg, noopProber{}, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer eng.Close()
		effective := eng.Config()
		if effective.FailureWindow != 5*time.Minute || effective.FailureThreshold != 2 || effective.Quarantine != 15*time.Minute {
			t.Fatalf("effective defaults = %v, %d, %v", effective.FailureWindow, effective.FailureThreshold, effective.Quarantine)
		}
	})

	t.Run("environment overrides reach the engine", func(t *testing.T) {
		t.Setenv("CF_FAILURE_WINDOW", "2m")
		t.Setenv("CF_FAILURE_THRESHOLD", "3")
		t.Setenv("CF_QUARANTINE", "20m")

		cfg := engineConfig()
		if cfg.FailureWindow != 2*time.Minute || cfg.FailureThreshold != 3 || cfg.Quarantine != 20*time.Minute {
			t.Fatalf("environment mapping = %v, %d, %v", cfg.FailureWindow, cfg.FailureThreshold, cfg.Quarantine)
		}
		if cfg.Now != nil {
			t.Fatal("relay injected a production clock")
		}
	})

	t.Run("negative durations disable quarantine without disabling penalties", func(t *testing.T) {
		t.Setenv("CF_FAILURE_WINDOW", "-1s")
		t.Setenv("CF_FAILURE_THRESHOLD", "2")
		t.Setenv("CF_QUARANTINE", "-1m")
		t.Setenv("CF_CANDIDATES_FILE", t.TempDir()+"/candidates.csv")

		cfg := engineConfig()
		if cfg.FailureWindow != -time.Second || cfg.Quarantine != -time.Minute {
			t.Fatalf("negative duration mapping = %v, %v", cfg.FailureWindow, cfg.Quarantine)
		}
		eng, err := engine.New(cfg, noopProber{}, nil)
		if err != nil {
			t.Fatalf("negative quarantine durations must remain valid: %v", err)
		}
		defer eng.Close()
		if eng.Config().Penalty == 0 {
			t.Fatal("quarantine settings disabled the ordinary score penalty")
		}
	})

	t.Run("negative threshold is a configuration error", func(t *testing.T) {
		t.Setenv("CF_FAILURE_WINDOW", "5m")
		t.Setenv("CF_FAILURE_THRESHOLD", "-1")
		t.Setenv("CF_QUARANTINE", "15m")

		if _, err := engine.New(engineConfig(), noopProber{}, nil); err == nil {
			t.Fatal("negative failure threshold was accepted")
		}
	})
}

func TestPoolEndpointHasEmptyQuarantinedArray(t *testing.T) {
	s := &Server{edge: newTestEdge(t)}
	rec := httptest.NewRecorder()
	s.handlePool(rec, httptest.NewRequest(http.MethodGet, "/.mirror-relay/pool", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if got := string(payload["quarantined"]); got != "[]" {
		t.Fatalf("quarantined = %s, want []", got)
	}
}

func TestDescribeQuarantinedPreservesEngineOrderAndExpiry(t *testing.T) {
	expired := time.Now().Add(-time.Minute).UTC()
	states := []engine.EdgeState{
		{Edge: engine.Edge{PoolID: 1, IP: "192.0.2.1"}, QuarantineUntil: expired},
		{Edge: engine.Edge{PoolID: 2, IP: "192.0.2.2"}, QuarantineUntil: expired.Add(time.Hour)},
	}
	got := describeQuarantined(states)
	if len(got) != 2 || got[0].IP != states[0].IP || got[1].IP != states[1].IP {
		t.Fatalf("order changed: %+v", got)
	}
	if !got[0].QuarantineUntil.Equal(expired) {
		t.Fatalf("expired quarantine was changed or dropped: %+v", got[0])
	}
}

func TestWatchdogBodyFailuresQuarantineSelectedEdge(t *testing.T) {
	ready := make(chan string, 3)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/fallback" {
			_, _ = io.WriteString(w, "ok")
			return
		}
		w.Header().Set("Content-Length", "2")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "x")
		w.(http.Flusher).Flush()
		ready <- r.URL.Path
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
	selected := engine.Edge{PoolID: 7, IP: "127.0.0.1"}
	if !eng.LatencyPool().Push(pool.ScoredIP{PoolID: selected.PoolID, IP: selected.IP, Score: 1000}) {
		t.Fatal("could not seed latency pool")
	}
	edges := &edgeSelection{
		engine:  eng,
		latency: eng.LatencyTransport(),
		speed:   eng.SpeedTransport(),
		plain:   plainTransport(),
	}
	reports := &countingEdgeFailureReporter{}
	rt := newUpstreamWatchdogTransport(edges.transport(), config.UpstreamBodyConfig{
		ReadIdleTimeout:     25 * time.Millisecond,
		LowProgressWindow:   time.Second,
		LowProgressMinBytes: -1,
	}, nil, reports)

	var logOutput bytes.Buffer
	previousLogOutput := log.Writer()
	log.SetOutput(&logOutput)
	t.Cleanup(func() { log.SetOutput(previousLogOutput) })

	// A request cancellation while its body is pending is neither a watchdog
	// stall nor an engine body failure.
	cancelCtx, cancel := context.WithCancel(context.Background())
	req, err := http.NewRequestWithContext(cancelCtx, http.MethodGet, upstream.URL+"/cancel", nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := rt.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 1)
	if n, err := res.Body.Read(buf); n != 1 || err != nil {
		t.Fatalf("cancellation prefix Read = (%d,%v)", n, err)
	}
	if path := <-ready; path != "/cancel" {
		t.Fatalf("cancellation request path = %q", path)
	}
	cancelRead := make(chan error, 1)
	go func() {
		_, readErr := res.Body.Read(buf)
		cancelRead <- readErr
	}()
	cancel()
	if err := <-cancelRead; err == nil || isUpstreamStall(err) {
		t.Fatalf("cancelled Read = %v, want a non-stall error", err)
	}
	_ = res.Body.Close()
	entry, ok := eng.LatencyPool().Get(selected.PoolID, selected.IP)
	if !ok || entry.Score != 1000 {
		t.Fatalf("cancellation changed the edge score: %+v, present=%v", entry, ok)
	}
	if eng.IsQuarantined(selected) {
		t.Fatal("cancellation quarantined the edge")
	}

	for i, path := range []string{"/stall-one?private=not-logged", "/stall-two"} {
		req, err := http.NewRequest(http.MethodGet, upstream.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		res, err := rt.RoundTrip(req)
		if err != nil {
			t.Fatal(err)
		}
		_, readErr := io.ReadAll(res.Body)
		_ = res.Body.Close()
		if !errors.Is(readErr, &UpstreamStallError{Reason: "read_idle"}) {
			t.Fatalf("%s ReadAll = %v, want read_idle stall", path, readErr)
		}
		<-ready
		wantScore := []float64{500, 250}[i]
		entry, ok = eng.LatencyPool().Get(selected.PoolID, selected.IP)
		if !ok || entry.Score != wantScore {
			t.Fatalf("%s engine body failure count/score = %+v, present=%v; want exactly one penalty (%v)", path, entry, ok, wantScore)
		}
		if reports.calls.Load() != 0 {
			t.Fatalf("timer-expiry path called synchronous reporter %d times", reports.calls.Load())
		}
		if i == 0 && eng.IsQuarantined(selected) {
			t.Fatal("one watchdog-aborted body quarantined the edge")
		}
	}
	if !eng.IsQuarantined(selected) {
		t.Fatal("two watchdog-aborted bodies did not quarantine the selected edge")
	}
	states := eng.QuarantinedEdges()
	if len(states) != 1 || states[0].Edge != selected {
		t.Fatalf("quarantine states = %+v", states)
	}

	// With no retry exclusions, the engine retains its existing DNS fallback
	// when quarantine removes the only ordinary candidate.
	req, err = http.NewRequest(http.MethodGet, upstream.URL+"/fallback", nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err = rt.RoundTrip(req)
	if err != nil {
		t.Fatalf("fallback RoundTrip: %v", err)
	}
	body, err := io.ReadAll(res.Body)
	_ = res.Body.Close()
	if err != nil || string(body) != "ok" {
		t.Fatalf("fallback body = %q, error = %v", body, err)
	}

	poolServer := &Server{edge: edges}
	rec := httptest.NewRecorder()
	poolServer.handlePool(rec, httptest.NewRequest(http.MethodGet, "/.mirror-relay/pool", nil))
	var payload struct {
		Quarantined []struct {
			IP              string    `json:"ip"`
			PoolID          uint32    `json:"pool_id"`
			QuarantineUntil time.Time `json:"quarantine_until"`
		} `json:"quarantined"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("pool JSON: %v; body = %s", err, rec.Body.String())
	}
	if len(payload.Quarantined) != 1 {
		t.Fatalf("pool quarantine JSON = %+v", payload.Quarantined)
	}
	got := payload.Quarantined[0]
	if got.IP != selected.IP || got.PoolID != uint32(selected.PoolID) || !got.QuarantineUntil.Equal(states[0].QuarantineUntil) {
		t.Fatalf("pool quarantine entry = %+v, state = %+v", got, states[0])
	}

	logs := logOutput.String()
	if count := strings.Count(logs, "upstream body stall:"); count != 2 {
		t.Fatalf("stall log count = %d, logs = %q", count, logs)
	}
	if !strings.Contains(logs, "reason=read_idle pool_id=7 ip=127.0.0.1") {
		t.Fatalf("selected edge missing from stall log: %q", logs)
	}
	if strings.Contains(logs, "private=not-logged") || strings.Contains(logs, "/stall-one") {
		t.Fatalf("stall log exposed a URL or query: %q", logs)
	}
}
