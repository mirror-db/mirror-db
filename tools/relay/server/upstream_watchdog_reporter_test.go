package server

import (
	"context"
	"errors"
	"io"
	"net/http"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/geektr-cloud/go-cloudflare-fastest-transport/engine"
	"github.com/geektr-cloud/go-cloudflare-fastest-transport/pool"
	"github.com/mirror-db/mirror-db/tools/relay/config"
	"github.com/mirror-db/mirror-db/tools/relay/telemetry"
)

type edgeFailureReporterFunc func(engine.Edge)

func (f edgeFailureReporterFunc) ReportBodyFailure(edge engine.Edge) { f(edge) }

type countingEdgeFailureReporter struct {
	calls atomic.Int32
	panic bool
}

func (r *countingEdgeFailureReporter) ReportBodyFailure(engine.Edge) {
	r.calls.Add(1)
	if r.panic {
		panic("reporter boom")
	}
}

type watchdogFakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func newWatchdogFakeClock() *watchdogFakeClock {
	return &watchdogFakeClock{now: time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)}
}

func (c *watchdogFakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *watchdogFakeClock) Advance(duration time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(duration)
	c.mu.Unlock()
}

type advancingWatchdogBody struct {
	clock   *watchdogFakeClock
	advance time.Duration
	err     error
	closes  atomic.Int32
}

func (b *advancingWatchdogBody) Read(p []byte) (int, error) {
	b.clock.Advance(b.advance)
	if b.err != nil {
		return 0, b.err
	}
	p[0] = 1
	return 1, nil
}

func (b *advancingWatchdogBody) Close() error {
	b.closes.Add(1)
	return nil
}

func newReporterEngine(t *testing.T, threshold int) (*engine.Engine, engine.Edge) {
	t.Helper()
	eng, err := engine.New(engine.Config{
		Latency: pool.Config{Capacity: 4, MinimumScore: 1}, TopN: 1, SnapshotPath: "",
		Penalty: 0.5, FailureWindow: time.Hour, FailureThreshold: threshold, Quarantine: time.Hour,
	}, noopProber{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { eng.Close() })
	selected := engine.Edge{PoolID: 21, IP: "192.0.2.21"}
	if !eng.LatencyPool().Push(pool.ScoredIP{PoolID: selected.PoolID, IP: selected.IP, Score: 1000}) {
		t.Fatal("seed edge")
	}
	return eng, selected
}

func directWatchdogBody(body io.ReadCloser, cfg config.UpstreamBodyConfig, clock *watchdogFakeClock, reporter upstreamEdgeFailureReporter, observer upstreamStallObserver, selected engine.Edge) *upstreamWatchdogBody {
	selection := &upstreamEdgeSelection{}
	selection.observe(selected)
	return &upstreamWatchdogBody{
		body: body, ctx: context.Background(), cancel: func() {}, config: cfg,
		reporter: reporter, observer: observer, selection: selection, now: clock.Now,
	}
}

func requireEdgeScore(t *testing.T, eng *engine.Engine, selected engine.Edge, want float64) {
	t.Helper()
	entry, ok := eng.LatencyPool().Get(selected.PoolID, selected.IP)
	if !ok || entry.Score != want {
		t.Fatalf("edge score = %+v, present=%v; want %v", entry, ok, want)
	}
}

func TestWatchdogSynchronousLowProgressReportsRealEngine(t *testing.T) {
	eng, selected := newReporterEngine(t, 2)
	clock := newWatchdogFakeClock()
	counts := &stallCounts{}
	for attempt := 1; attempt <= 2; attempt++ {
		body := &advancingWatchdogBody{clock: clock, advance: 3 * time.Millisecond}
		wrapped := directWatchdogBody(body, config.UpstreamBodyConfig{
			ReadIdleTimeout: time.Hour, LowProgressWindow: 10 * time.Millisecond, LowProgressMinBytes: 32,
		}, clock, eng, counts, selected)
		for reads := 1; ; reads++ {
			n, err := wrapped.Read(make([]byte, 8))
			if err == nil {
				if n != 1 || reads > 4 {
					t.Fatalf("attempt %d read %d = (%d,%v)", attempt, reads, n, err)
				}
				continue
			}
			if reads != 4 || !errors.Is(err, &UpstreamStallError{Reason: telemetry.StallLowProgress}) {
				t.Fatalf("attempt %d read %d = (%d,%v), want low_progress on fourth read", attempt, reads, n, err)
			}
			break
		}
		_ = wrapped.Close()
		if attempt == 1 {
			requireEdgeScore(t, eng, selected, 500)
			if eng.IsQuarantined(selected) {
				t.Fatal("one low-progress report quarantined the edge")
			}
		}
	}
	requireEdgeScore(t, eng, selected, 250)
	if !eng.IsQuarantined(selected) {
		t.Fatal("two low-progress reports did not quarantine the edge")
	}
	reasons := counts.all()
	if len(reasons) != 2 || reasons[0] != telemetry.StallLowProgress || reasons[1] != telemetry.StallLowProgress {
		t.Fatalf("stall observations = %v", reasons)
	}
}

func TestWatchdogSuccessfulReadIdleReportsRealEngine(t *testing.T) {
	eng, selected := newReporterEngine(t, 2)
	clock := newWatchdogFakeClock()
	for attempt := 1; attempt <= 2; attempt++ {
		body := &advancingWatchdogBody{clock: clock, advance: 20 * time.Millisecond}
		wrapped := directWatchdogBody(body, config.UpstreamBodyConfig{
			ReadIdleTimeout: 10 * time.Millisecond, LowProgressWindow: time.Hour, LowProgressMinBytes: -1,
		}, clock, eng, nil, selected)
		n, err := wrapped.Read(make([]byte, 8))
		if n != 0 || !errors.Is(err, &UpstreamStallError{Reason: telemetry.StallReadIdle}) {
			t.Fatalf("attempt %d = (%d,%v), want synchronous read_idle", attempt, n, err)
		}
		_ = wrapped.Close()
	}
	requireEdgeScore(t, eng, selected, 250)
	if !eng.IsQuarantined(selected) {
		t.Fatal("successful-Read read_idle reports did not quarantine the edge")
	}
}

func TestWatchdogTimerSuccessfulReadReportsExactlyOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		eng, selected := newReporterEngine(t, 1)
		var reports atomic.Int32
		reporter := edgeFailureReporterFunc(func(edge engine.Edge) {
			reports.Add(1)
			eng.ReportBodyFailure(edge)
		})
		// expireRead closes this body while its Read is pending. The fake then
		// returns a successful n>0, nil read, which the engine could not have
		// classified as a failure on its own.
		body := newBlockingWatchdogBody([]byte("late"))
		wrapped := directWatchdogBody(body, config.UpstreamBodyConfig{
			ReadIdleTimeout: 10 * time.Second, LowProgressWindow: time.Hour, LowProgressMinBytes: -1,
		}, newWatchdogFakeClock(), reporter, nil, selected)
		result := make(chan readResult, 1)
		go func() {
			n, err := wrapped.Read(make([]byte, 8))
			result <- readResult{n: n, err: err}
		}()
		<-body.entered
		time.Sleep(10 * time.Second)
		got := <-result
		if got.n != 0 || !errors.Is(got.err, &UpstreamStallError{Reason: telemetry.StallReadIdle}) {
			t.Fatalf("timer/successful Read = (%d,%v)", got.n, got.err)
		}
		if reports.Load() != 1 {
			t.Fatalf("timer/successful Read reporter calls = %d, want 1", reports.Load())
		}
		requireEdgeScore(t, eng, selected, 500)
		if !eng.IsQuarantined(selected) {
			t.Fatal("timer/successful Read report did not reach the real engine")
		}
		for range 4 {
			n, err := wrapped.Read(make([]byte, 8))
			if n != 0 || !errors.Is(err, &UpstreamStallError{Reason: telemetry.StallReadIdle}) {
				t.Fatalf("subsequent stalled Read = (%d,%v)", n, err)
			}
		}
		if reports.Load() != 1 {
			t.Fatalf("subsequent Reads raised reporter calls to %d", reports.Load())
		}
	})
}

func TestWatchdogUnderlyingErrorDoesNotReportTwice(t *testing.T) {
	eng, selected := newReporterEngine(t, 1)
	clock := newWatchdogFakeClock()
	body := &advancingWatchdogBody{clock: clock, advance: 20 * time.Millisecond, err: syscall.ECONNRESET}
	wrapped := directWatchdogBody(body, config.UpstreamBodyConfig{
		ReadIdleTimeout: 10 * time.Millisecond, LowProgressWindow: time.Hour, LowProgressMinBytes: -1,
	}, clock, eng, nil, selected)
	_, err := wrapped.Read(make([]byte, 8))
	if !errors.Is(err, &UpstreamStallError{Reason: telemetry.StallReadIdle}) {
		t.Fatalf("underlying error/read_idle = %v", err)
	}
	// The engine's inner observedBody owns ECONNRESET. The outer watchdog may
	// still return its stall, but must not add a second failure observation.
	requireEdgeScore(t, eng, selected, 1000)
	if eng.IsQuarantined(selected) {
		t.Fatal("underlying error was reported a second time")
	}
}

func TestWatchdogReporterPanicDoesNotSuppressStall(t *testing.T) {
	clock := newWatchdogFakeClock()
	reporter := &countingEdgeFailureReporter{panic: true}
	counts := &stallCounts{}
	body := &advancingWatchdogBody{clock: clock, advance: 20 * time.Millisecond}
	wrapped := directWatchdogBody(body, config.UpstreamBodyConfig{
		ReadIdleTimeout: 10 * time.Millisecond, LowProgressWindow: time.Hour, LowProgressMinBytes: -1,
	}, clock, reporter, counts, engine.Edge{PoolID: 1, IP: "192.0.2.1"})
	_, err := wrapped.Read(make([]byte, 8))
	if !errors.Is(err, &UpstreamStallError{Reason: telemetry.StallReadIdle}) {
		t.Fatalf("panic reporter swallowed stall: %v", err)
	}
	if reporter.calls.Load() != 1 || body.closes.Load() != 1 {
		t.Fatalf("reporter calls=%d body closes=%d", reporter.calls.Load(), body.closes.Load())
	}
	if reasons := counts.all(); len(reasons) != 1 || reasons[0] != telemetry.StallReadIdle {
		t.Fatalf("panic reporter changed observations: %v", reasons)
	}
}

func TestWatchdogNormalCloseDoesNotReportOrPenalize(t *testing.T) {
	eng, selected := newReporterEngine(t, 1)
	body := newBlockingWatchdogBody(nil)
	wrapped := directWatchdogBody(body, config.UpstreamBodyConfig{
		ReadIdleTimeout: time.Hour, LowProgressWindow: time.Hour, LowProgressMinBytes: 32,
	}, newWatchdogFakeClock(), eng, nil, selected)
	result := make(chan readResult, 1)
	go func() {
		n, err := wrapped.Read(make([]byte, 1))
		result <- readResult{n: n, err: err}
	}()
	<-body.entered
	_ = wrapped.Close()
	if got := <-result; !errors.Is(got.err, io.ErrClosedPipe) {
		t.Fatalf("normal Close Read = %v", got.err)
	}
	requireEdgeScore(t, eng, selected, 1000)
	if eng.IsQuarantined(selected) {
		t.Fatal("normal Close quarantined the edge")
	}
}

func TestServerUpstreamTransportWiresEdgeReporter(t *testing.T) {
	eng, _ := newReporterEngine(t, 1)
	server := &Server{client: &http.Client{}, edge: &edgeSelection{engine: eng}}
	withEdge := server.upstreamTransport().(*upstreamWatchdogTransport)
	if withEdge.reporter != eng {
		t.Fatal("edge engine was not installed as watchdog failure reporter")
	}
	server.edge = nil
	withoutEdge := server.upstreamTransport().(*upstreamWatchdogTransport)
	if withoutEdge.reporter != nil {
		t.Fatal("explicit proxy/disguise transport received an edge reporter")
	}
}
