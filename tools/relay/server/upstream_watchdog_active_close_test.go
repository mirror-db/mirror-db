package server

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/geektr-cloud/go-cloudflare-fastest-transport/engine"
	"github.com/geektr-cloud/go-cloudflare-fastest-transport/pool"
	"github.com/mirror-db/mirror-db/tools/relay/config"
	"github.com/mirror-db/mirror-db/tools/relay/telemetry"
)

func TestActiveInitialSeedCloseDoesNotPenalizeEngine(t *testing.T) {
	body := []byte("0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ01")
	digest := bodyDigestHex(string(body))
	for _, test := range []struct {
		name         string
		responseSeed bool
	}{
		{name: "policy seed"},
		{name: "response seed", responseSeed: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			started := make(chan struct{})
			gone := make(chan struct{})
			var goneOnce sync.Once
			var startOnce sync.Once
			var requests atomic.Int32
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/control" {
					w.Header().Set("Content-Length", "2")
					w.WriteHeader(http.StatusOK)
					_, _ = io.WriteString(w, "x")
					_ = http.NewResponseController(w).Flush()
					<-r.Context().Done()
					return
				}
				requests.Add(1)
				w.Header().Set("Content-Length", strconv.Itoa(len(body)))
				w.Header().Set("Content-Type", "application/octet-stream")
				w.Header().Set("ETag", `"close-seed"`)
				w.Header().Set("Accept-Ranges", "bytes")
				w.Header().Set("Cache-Control", "max-age=3600")
				if test.responseSeed {
					w.Header().Set(RelayDirectiveHeader, responseImmutableDirective(digest))
				}
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write(body[:16])
				_ = http.NewResponseController(w).Flush()
				startOnce.Do(func() { close(started) })
				<-r.Context().Done()
				goneOnce.Do(func() { close(gone) })
			}))
			defer upstream.Close()

			eng, err := engine.New(engine.Config{
				Latency: pool.Config{Capacity: 4, MinimumScore: 1}, TopN: 1, SnapshotPath: "",
				FailureWindow: 5 * time.Minute, FailureThreshold: 1, Quarantine: 15 * time.Minute,
			}, noopProber{}, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer eng.Close()
			selected := engine.Edge{PoolID: 12, IP: "127.0.0.1"}
			if !eng.LatencyPool().Push(pool.ScoredIP{PoolID: selected.PoolID, IP: selected.IP, Score: 1000}) {
				t.Fatal("seed edge")
			}
			edges := &edgeSelection{engine: eng, latency: eng.LatencyTransport(), speed: eng.SpeedTransport(), plain: plainTransport()}
			mirror := responseImmutableMirror()
			var policies []Policy
			target := "/files/blob"
			if !test.responseSeed {
				mirror = Mirror{Name: "docker", Path: "docker"}
				policies = activeOCIPolicies()
				target = "/docker/v2/app/blobs/sha256:" + digest
			}
			server, _ := newCacheServer(t, upstream.URL, cacheServerOptions{
				mirrors: []Mirror{mirror}, policies: policies,
			})
			server.edge = edges
			server.upstreamBody = config.UpstreamBodyConfig{
				ReadIdleTimeout: time.Hour, LowProgressWindow: time.Hour, LowProgressMinBytes: -1,
			}

			ctx, cancel := context.WithCancel(context.Background())
			req := httptest.NewRequest(http.MethodGet, "http://relay.example.com"+target, nil).WithContext(ctx)
			writer := &fallbackAbortWriter{limit: 8, cancel: cancel}
			done := make(chan struct{})
			go func() {
				server.handleRequest(writer, req)
				close(done)
			}()
			select {
			case <-started:
			case <-time.After(2 * time.Second):
				t.Fatal("initial seed did not send its prefix")
			}
			select {
			case <-done:
			case <-time.After(2 * time.Second):
				t.Fatal("client Close did not finish active delivery")
			}
			select {
			case <-gone:
			case <-time.After(2 * time.Second):
				t.Fatal("active Close did not cancel the initial engine request")
			}
			server.background().drain()
			cancel()
			entry, ok := eng.LatencyPool().Get(selected.PoolID, selected.IP)
			if !ok || entry.Score != 1000 || eng.IsQuarantined(selected) {
				t.Fatalf("active Close penalized initial body: entry=%+v present=%v quarantined=%v", entry, ok, eng.IsQuarantined(selected))
			}
			if requests.Load() != 1 {
				t.Fatalf("active Close issued retries: %d", requests.Load())
			}

			// Control: the same engine and watchdog still attribute a real stall.
			controlTransport := newUpstreamWatchdogTransport(edges.transport(), config.UpstreamBodyConfig{
				ReadIdleTimeout: 20 * time.Millisecond, LowProgressWindow: time.Second, LowProgressMinBytes: -1,
			}, nil)
			controlReq, err := http.NewRequest(http.MethodGet, upstream.URL+"/control", nil)
			if err != nil {
				t.Fatal(err)
			}
			controlResp, err := controlTransport.RoundTrip(controlReq)
			if err != nil {
				t.Fatal(err)
			}
			_, readErr := io.ReadAll(controlResp.Body)
			_ = controlResp.Body.Close()
			if !errors.Is(readErr, &UpstreamStallError{Reason: telemetry.StallReadIdle}) {
				t.Fatalf("control ReadAll = %v, want read_idle stall", readErr)
			}
			entry, ok = eng.LatencyPool().Get(selected.PoolID, selected.IP)
			if !ok || entry.Score >= 1000 || !eng.IsQuarantined(selected) {
				t.Fatalf("watchdog stall lost penalty/quarantine: entry=%+v present=%v quarantined=%v", entry, ok, eng.IsQuarantined(selected))
			}
		})
	}
}
