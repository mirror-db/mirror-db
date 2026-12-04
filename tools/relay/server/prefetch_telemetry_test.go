package server

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mirror-db/mirror-db/tools/relay/telemetry"
)

// prefetchTelemetryRun is one recorded run.
type prefetchTelemetryRun struct {
	kind     telemetry.PrefetchKind
	result   telemetry.PrefetchResult
	duration time.Duration
}

// prefetchTelemetryFake is a counting sink. It keeps the relay off the global
// OpenTelemetry provider: prefetch accounting is a pure callback.
type prefetchTelemetryFake struct {
	mu       sync.Mutex
	recorded []prefetchTelemetryRun
	refused  []telemetry.PrefetchKind
}

func (f *prefetchTelemetryFake) ObserveRun(kind telemetry.PrefetchKind, result telemetry.PrefetchResult, duration time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.recorded = append(f.recorded, prefetchTelemetryRun{kind: kind, result: result, duration: duration})
}

func (f *prefetchTelemetryFake) ObserveRefusal(kind telemetry.PrefetchKind) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.refused = append(f.refused, kind)
}

func (f *prefetchTelemetryFake) runs() []prefetchTelemetryRun {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]prefetchTelemetryRun(nil), f.recorded...)
}

func (f *prefetchTelemetryFake) onlyRun(t *testing.T) prefetchTelemetryRun {
	t.Helper()
	got := f.runs()
	if len(got) != 1 {
		t.Fatalf("recorded runs = %d, want exactly 1: %+v", len(got), got)
	}
	return got[0]
}

func (f *prefetchTelemetryFake) refusals() []telemetry.PrefetchKind {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]telemetry.PrefetchKind(nil), f.refused...)
}

// prefetchUpstreamFake counts the bytes an instrumented transport delivered.
type prefetchUpstreamFake struct {
	mu     sync.Mutex
	counts map[telemetry.Source]map[string]int64
}

func newPrefetchUpstreamFake() *prefetchUpstreamFake {
	return &prefetchUpstreamFake{counts: make(map[telemetry.Source]map[string]int64)}
}

func (f *prefetchUpstreamFake) RecordUpstreamBytes(source telemetry.Source, mirror string, n int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.counts[source] == nil {
		f.counts[source] = make(map[string]int64)
	}
	f.counts[source][mirror] += n
}

func (f *prefetchUpstreamFake) bytes(source telemetry.Source, mirror string) int64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.counts[source][mirror]
}

func addPrefetchTask(p *prefetchScheduler, key string, task *prefetchTask) {
	p.mu.Lock()
	defer p.mu.Unlock()
	task.key = key
	p.tasks[key] = task
}

// TestPrefetchOutcomeFallbackClassification pins the compatibility rule: an
// explicit result wins, and a runner that never set one is classified from the
// same facts the scheduler acts on.
func TestPrefetchOutcomeFallbackClassification(t *testing.T) {
	cases := []struct {
		name    string
		outcome prefetchOutcome
		want    telemetry.PrefetchResult
	}{
		{"explicit success", prefetchOutcome{result: telemetry.PrefetchResultSuccess}, telemetry.PrefetchResultSuccess},
		{"explicit not_found over noNext", prefetchOutcome{noNext: true, result: telemetry.PrefetchResultNotFound}, telemetry.PrefetchResultNotFound},
		{"unset with error", prefetchOutcome{err: errTestPrefetch}, telemetry.PrefetchResultError},
		{"unset with noNext", prefetchOutcome{noNext: true}, telemetry.PrefetchResultNoNext},
		{"unset with a schedule", prefetchOutcome{next: time.Now()}, telemetry.PrefetchResultSuccess},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.outcome.recordResult(); got != c.want {
				t.Fatalf("recordResult = %q, want %q", got, c.want)
			}
		})
	}
}

// TestPrefetchSchedulerRecordsEveryRun: each executed run produces exactly one
// record carrying the runner's own classification, for both kinds.
func TestPrefetchSchedulerRecordsEveryRun(t *testing.T) {
	results := []telemetry.PrefetchResult{
		telemetry.PrefetchResultSuccess,
		telemetry.PrefetchResultNotModified,
		telemetry.PrefetchResultNotFound,
		telemetry.PrefetchResultNoNext,
		telemetry.PrefetchResultError,
	}
	for _, kind := range []prefetchKind{prefetchKindNormal, prefetchKindAPT} {
		for _, want := range results {
			t.Run(string(kind.telemetryKind())+"/"+string(want), func(t *testing.T) {
				clock := newTestClock()
				result := want
				p := newTestPrefetchScheduler(clock, 2, 8, func(context.Context, prefetchTask) prefetchOutcome {
					if result == telemetry.PrefetchResultError {
						return prefetchOutcome{err: errTestPrefetch, result: result}
					}
					return prefetchOutcome{next: clock.Now().Add(time.Minute), result: result}
				})
				fake := &prefetchTelemetryFake{}
				p.SetObserver(fake)

				addPrefetchTask(p, "task", &prefetchTask{
					kind:        kind,
					nextRun:     clock.Now(),
					hasNext:     true,
					retainUntil: clock.Now().Add(time.Hour),
				})
				p.dispatchDue()
				p.wg.Wait()

				got := fake.onlyRun(t)
				if got.kind != kind.telemetryKind() {
					t.Fatalf("kind = %q, want %q", got.kind, kind.telemetryKind())
				}
				if got.result != want {
					t.Fatalf("result = %q, want %q", got.result, want)
				}
			})
		}
	}
}

// TestPrefetchNormalResultFromUpstream drives the real background kernel, so the
// classification is pinned to observable upstream behaviour rather than to a
// hand-written outcome.
func TestPrefetchNormalResultFromUpstream(t *testing.T) {
	cases := []struct {
		name    string
		refresh func(w http.ResponseWriter, r *http.Request)
		want    telemetry.PrefetchResult
		hasNext bool
	}{
		{
			name: "200 replaces the variant",
			refresh: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("ETag", `"v2"`)
				w.Header().Set("Cache-Control", "max-age=60")
				writeResponse(w, r, http.StatusOK, "v2", nil)
			},
			want:    telemetry.PrefetchResultSuccess,
			hasNext: true,
		},
		{
			name: "304 confirms the variant",
			refresh: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("ETag", `"v1"`)
				w.Header().Set("Cache-Control", "max-age=120")
				w.WriteHeader(http.StatusNotModified)
			},
			want:    telemetry.PrefetchResultNotModified,
			hasNext: true,
		},
		{
			name: "404 is a definite absence",
			refresh: func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusNotFound)
			},
			want:    telemetry.PrefetchResultNotFound,
			hasNext: false,
		},
		{
			name: "410 is a definite absence",
			refresh: func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusGone)
			},
			want:    telemetry.PrefetchResultNotFound,
			hasNext: false,
		},
		{
			name: "200 with no freshness keeps no schedule",
			refresh: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("ETag", `"v2"`)
				w.Header().Set("Cache-Control", "no-cache")
				writeResponse(w, r, http.StatusOK, "v2", nil)
			},
			want:    telemetry.PrefetchResultNoNext,
			hasNext: false,
		},
		{
			name: "500 is an error",
			refresh: func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusInternalServerError)
			},
			want:    telemetry.PrefetchResultError,
			hasNext: true,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var refresh atomic.Bool
			_, up := startUpstream(t, func(w http.ResponseWriter, r *http.Request) {
				if refresh.Load() {
					c.refresh(w, r)
					return
				}
				w.Header().Set("ETag", `"v1"`)
				w.Header().Set("Cache-Control", "max-age=60")
				w.Header().Set(RelayDirectiveHeader, "prefetch")
				writeResponse(w, r, http.StatusOK, "v1", nil)
			})

			clock := newTestClock()
			s, _ := newCacheServer(t, up.URL, cacheServerOptions{clock: clock, mirrors: []Mirror{testMirror()}})
			disablePrefetchJitter(s)
			fake := &prefetchTelemetryFake{}
			s.prefetch.SetObserver(fake)

			if resp := cacheRequest(s, http.MethodGet, "/test/thing", nil); resp.Code != http.StatusOK {
				t.Fatalf("priming GET = %d", resp.Code)
			}
			if got := len(fake.runs()); got != 0 {
				t.Fatalf("a client request recorded %d prefetch runs", got)
			}

			refresh.Store(true)
			clock.Advance(60 * time.Second)
			dispatchAndWait(s)

			got := fake.onlyRun(t)
			if got.kind != telemetry.PrefetchKindNormal {
				t.Fatalf("kind = %q, want normal", got.kind)
			}
			if got.result != c.want {
				t.Fatalf("result = %q, want %q", got.result, c.want)
			}
			if got.duration <= 0 {
				t.Fatalf("recorded duration = %v, want a positive run measurement", got.duration)
			}
			if task := onlyPrefetchTask(t, s); task.hasNext != c.hasNext {
				t.Fatalf("hasNext = %v, want %v", task.hasNext, c.hasNext)
			}
		})
	}
}

// TestPrefetchAPTResultFromUpstream does the same for the aggregate index task.
func TestPrefetchAPTResultFromUpstream(t *testing.T) {
	const index = `{"schema":1,"mirror":"debian","generated_at":"2026-01-02T03:04:05Z","expires_at":"2026-01-02T04:04:05Z","suites":[],"files":[]}`

	t.Run("200 installs a generation", func(t *testing.T) {
		_, up := startUpstream(t, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("ETag", `"gen-1"`)
			writeResponse(w, r, http.StatusOK, index, nil)
		})
		clock := newTestClock()
		s, _ := newCacheServer(t, up.URL, cacheServerOptions{clock: clock, mirrors: []Mirror{aptTestMirror()}})
		disablePrefetchJitter(s)
		fake := &prefetchTelemetryFake{}
		s.prefetch.SetObserver(fake)

		s.prefetch.NoteAPTResponse(aptTestMirror(), clock.Now(), false, nil)
		dispatchAndWait(s)

		got := fake.onlyRun(t)
		if got.kind != telemetry.PrefetchKindAPT || got.result != telemetry.PrefetchResultSuccess {
			t.Fatalf("recorded = %+v, want apt/success", got)
		}
	})

	t.Run("304 extends the generation", func(t *testing.T) {
		var refresh atomic.Bool
		_, up := startUpstream(t, func(w http.ResponseWriter, r *http.Request) {
			if refresh.Load() {
				w.Header().Set("ETag", `"gen-1"`)
				w.Header().Set("Cache-Control", "max-age=120")
				w.WriteHeader(http.StatusNotModified)
				return
			}
			w.Header().Set("ETag", `"gen-1"`)
			writeResponse(w, r, http.StatusOK, index, nil)
		})
		clock := newTestClock()
		s, _ := newCacheServer(t, up.URL, cacheServerOptions{clock: clock, mirrors: []Mirror{aptTestMirror()}})
		disablePrefetchJitter(s)
		fake := &prefetchTelemetryFake{}
		s.prefetch.SetObserver(fake)

		s.prefetch.NoteAPTResponse(aptTestMirror(), clock.Now(), false, nil)
		dispatchAndWait(s)
		refresh.Store(true)
		clock.Advance(2 * time.Hour)
		s.prefetch.NoteAPTResponse(aptTestMirror(), clock.Now(), false, nil)
		dispatchAndWait(s)

		runs := fake.runs()
		if len(runs) != 2 {
			t.Fatalf("recorded runs = %d, want 2", len(runs))
		}
		if runs[0].result != telemetry.PrefetchResultSuccess {
			t.Fatalf("first result = %q, want success", runs[0].result)
		}
		if runs[1].kind != telemetry.PrefetchKindAPT || runs[1].result != telemetry.PrefetchResultNotModified {
			t.Fatalf("second recorded = %+v, want apt/not_modified", runs[1])
		}
	})

	t.Run("500 is an error", func(t *testing.T) {
		_, up := startUpstream(t, func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusBadGateway)
		})
		clock := newTestClock()
		s, _ := newCacheServer(t, up.URL, cacheServerOptions{clock: clock, mirrors: []Mirror{aptTestMirror()}})
		disablePrefetchJitter(s)
		fake := &prefetchTelemetryFake{}
		s.prefetch.SetObserver(fake)

		s.prefetch.NoteAPTResponse(aptTestMirror(), clock.Now(), false, nil)
		dispatchAndWait(s)

		got := fake.onlyRun(t)
		if got.kind != telemetry.PrefetchKindAPT || got.result != telemetry.PrefetchResultError {
			t.Fatalf("recorded = %+v, want apt/error", got)
		}
		task := snapshotTask(t, s.prefetch, aptTaskKey("debian"))
		if task.backoff != 1 || !task.nextRun.Equal(clock.Now().Add(prefetchBackoff[0])) {
			t.Fatalf("backoff = %d nextRun = %v, want the first retry step", task.backoff, task.nextRun)
		}
	})
}

// TestPrefetchErrorBackoffUnchanged: recording must not perturb the retry
// cadence, and every retry is its own run.
func TestPrefetchErrorBackoffUnchanged(t *testing.T) {
	clock := newTestClock()
	p := newTestPrefetchScheduler(clock, 4, 8, func(context.Context, prefetchTask) prefetchOutcome {
		return prefetchOutcome{err: errTestPrefetch, result: telemetry.PrefetchResultError}
	})
	fake := &prefetchTelemetryFake{}
	p.SetObserver(fake)
	addPrefetchTask(p, "a", &prefetchTask{nextRun: clock.Now(), hasNext: true, retainUntil: clock.Now().Add(time.Hour)})

	want := []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute, 30 * time.Minute, 30 * time.Minute}
	for i, delay := range want {
		p.dispatchDue()
		p.wg.Wait()
		task := snapshotTask(t, p, "a")
		if at := clock.Now().Add(delay); !task.nextRun.Equal(at) {
			t.Fatalf("failure %d nextRun = %v, want %v", i+1, task.nextRun, at)
		}
		clock.Advance(delay)
	}

	runs := fake.runs()
	if len(runs) != len(want) {
		t.Fatalf("recorded runs = %d, want %d", len(runs), len(want))
	}
	for _, run := range runs {
		if run.result != telemetry.PrefetchResultError {
			t.Fatalf("recorded result = %q, want error", run.result)
		}
	}
}

// TestPrefetchRunRecordedWhenLeaseExpired: a run that outlives its lease is
// still one executed run, so it is recorded exactly once even though it must
// never reschedule the task.
func TestPrefetchRunRecordedWhenLeaseExpired(t *testing.T) {
	clock := newTestClock()
	release := make(chan struct{})
	blocked := make(chan struct{}, 1)
	p := newTestPrefetchScheduler(clock, 1, 8, func(context.Context, prefetchTask) prefetchOutcome {
		blocked <- struct{}{}
		<-release
		return prefetchOutcome{next: clock.Now().Add(time.Hour), result: telemetry.PrefetchResultSuccess}
	})
	fake := &prefetchTelemetryFake{}
	p.SetObserver(fake)
	addPrefetchTask(p, "a", &prefetchTask{nextRun: clock.Now(), hasNext: true, retainUntil: clock.Now().Add(time.Hour)})

	p.dispatchDue()
	<-blocked
	// The lease expires while its run is in flight; dispatch drops it.
	clock.Advance(2 * time.Hour)
	p.dispatchDue()
	close(release)
	p.wg.Wait()

	got := fake.onlyRun(t)
	if got.result != telemetry.PrefetchResultSuccess {
		t.Fatalf("result = %q, want the runner's own classification", got.result)
	}
	if len(p.tasks) != 0 {
		t.Fatalf("the expired lease was resurrected: %d tasks", len(p.tasks))
	}
}

// TestPrefetchRunDurationExcludesQueueWait: the measurement window opens when
// the runner starts, not when the task became due, so time spent waiting for a
// free concurrency slot is never reported as refresh duration.
func TestPrefetchRunDurationExcludesQueueWait(t *testing.T) {
	clock := newTestClock()
	const measured = 7 * time.Millisecond

	var (
		mu        sync.Mutex
		starts    []time.Time
		aFinished time.Time
	)
	releaseA := make(chan struct{})
	aRunning := make(chan struct{}, 1)

	p := newPrefetchScheduler(clock.Now, 1, 8, func(_ context.Context, task prefetchTask) prefetchOutcome {
		if task.key == "a" {
			aRunning <- struct{}{}
			<-releaseA
			mu.Lock()
			aFinished = time.Now()
			mu.Unlock()
			return prefetchOutcome{next: clock.Now().Add(time.Hour), result: telemetry.PrefetchResultSuccess}
		}
		return prefetchOutcome{next: clock.Now().Add(time.Hour), result: telemetry.PrefetchResultSuccess}
	})
	p.jitter = func(string, time.Duration) time.Duration { return 0 }
	p.since = func(start time.Time) time.Duration {
		mu.Lock()
		starts = append(starts, start)
		mu.Unlock()
		return measured
	}
	fake := &prefetchTelemetryFake{}
	p.SetObserver(fake)

	now := clock.Now()
	addPrefetchTask(p, "a", &prefetchTask{nextRun: now, hasNext: true, retainUntil: now.Add(time.Hour)})
	addPrefetchTask(p, "b", &prefetchTask{nextRun: now, hasNext: true, retainUntil: now.Add(time.Hour)})

	// Only "a" fits the single slot; "b" waits, which is queueing.
	p.dispatchDue()
	<-aRunning
	queuedAt := time.Now()
	p.dispatchDue()
	close(releaseA)
	p.wg.Wait()

	// "a" finished; the freed slot lets "b" start.
	p.dispatchDue()
	p.wg.Wait()

	mu.Lock()
	gotStarts := append([]time.Time(nil), starts...)
	finishedAt := aFinished
	mu.Unlock()
	if len(gotStarts) != 2 {
		t.Fatalf("measured runs = %d, want 2", len(gotStarts))
	}
	if gotStarts[1].Before(finishedAt) {
		t.Fatalf("the queued run's window opened at %v, before the slot was free at %v (queued at %v)",
			gotStarts[1], finishedAt, queuedAt)
	}

	for _, run := range fake.runs() {
		if run.duration != measured {
			t.Fatalf("recorded duration = %v, want the measured window %v", run.duration, measured)
		}
	}
}

// TestPrefetchRefusalRecorded: a lease the task limit refuses is counted with
// its own kind and never becomes a run.
func TestPrefetchRefusalRecorded(t *testing.T) {
	t.Run("normal", func(t *testing.T) {
		clock := newTestClock()
		p := newTestPrefetchScheduler(clock, 4, 1, nil)
		fake := &prefetchTelemetryFake{}
		p.SetObserver(fake)
		m := Mirror{Name: "test", Path: "test"}

		noteNormal(t, p, m, "mirror://test/a", "/a", "/test/a", http.Header{}, "prefetch", "max-age=60", clock.Now())
		noteNormal(t, p, m, "mirror://test/b", "/b", "/test/b", http.Header{}, "prefetch", "max-age=60", clock.Now())

		if got := fake.refusals(); len(got) != 1 || got[0] != telemetry.PrefetchKindNormal {
			t.Fatalf("refusals = %v, want one normal refusal", got)
		}
		if got := len(fake.runs()); got != 0 {
			t.Fatalf("a refused lease recorded %d runs", got)
		}
		if got := len(p.tasks); got != 1 {
			t.Fatalf("tasks = %d, want the limit of 1", got)
		}
	})

	t.Run("apt", func(t *testing.T) {
		clock := newTestClock()
		p := newTestPrefetchScheduler(clock, 4, 1, nil)
		fake := &prefetchTelemetryFake{}
		p.SetObserver(fake)
		m := Mirror{Name: "test", Path: "test"}

		noteNormal(t, p, m, "mirror://test/a", "/a", "/test/a", http.Header{}, "prefetch", "max-age=60", clock.Now())
		p.NoteAPTResponse(aptTestMirror(), clock.Now(), false, nil)

		if got := fake.refusals(); len(got) != 1 || got[0] != telemetry.PrefetchKindAPT {
			t.Fatalf("refusals = %v, want one apt refusal", got)
		}
		if _, ok := p.tasks[aptTaskKey("debian")]; ok {
			t.Fatal("the refused apt lease was registered")
		}
	})

	t.Run("renewal is not a refusal", func(t *testing.T) {
		clock := newTestClock()
		p := newTestPrefetchScheduler(clock, 4, 1, nil)
		fake := &prefetchTelemetryFake{}
		p.SetObserver(fake)
		m := Mirror{Name: "test", Path: "test"}

		for i := 0; i < 3; i++ {
			noteNormal(t, p, m, "mirror://test/a", "/a", "/test/a", http.Header{}, "prefetch", "max-age=60", clock.Now())
		}
		if got := fake.refusals(); len(got) != 0 {
			t.Fatalf("renewals recorded %d refusals", len(got))
		}
	})
}

// TestPrefetchSnapshotBackoffWindow pins the backoff gauge to "waiting now": a
// failed run counts while its retry is still ahead, and stops counting the
// moment the retry is due — queued or running is not backing off. A success
// clears the counter. The injected clock and the duration seam drive every
// step, so no test sleeps and the gauge is read against the same clock the
// scheduler schedules with.
func TestPrefetchSnapshotBackoffWindow(t *testing.T) {
	clock := newTestClock()
	gate := make(chan struct{}, 1)
	entered := make(chan struct{}, 1)
	var failing atomic.Bool
	failing.Store(true)
	const measured = 5 * time.Millisecond

	p := newTestPrefetchScheduler(clock, 1, 8, func(context.Context, prefetchTask) prefetchOutcome {
		entered <- struct{}{}
		<-gate
		if failing.Load() {
			return prefetchOutcome{err: errTestPrefetch, result: telemetry.PrefetchResultError}
		}
		return prefetchOutcome{next: clock.Now().Add(time.Hour), result: telemetry.PrefetchResultSuccess}
	})
	p.since = func(time.Time) time.Duration { return measured }
	fake := &prefetchTelemetryFake{}
	p.SetObserver(fake)
	addPrefetchTask(p, "a", &prefetchTask{
		nextRun: clock.Now(), hasNext: true, retainUntil: clock.Now().Add(prefetchRetention),
	})

	// First attempt: running, no retry delay yet.
	p.dispatchDue()
	<-entered
	if got := p.Snapshot(); got.Running != 1 || got.Backoff != 0 {
		t.Fatalf("snapshot during the first run = %+v, want running 1 and no backoff", got)
	}
	gate <- struct{}{}
	p.wg.Wait()

	// The retry is a minute away, so the task is backing off.
	if got := p.Snapshot(); got != (telemetry.PrefetchSnapshot{Leases: 1, Running: 0, Backoff: 1}) {
		t.Fatalf("snapshot after a failure = %+v, want 1 lease and 1 backoff", got)
	}
	task := snapshotTask(t, p, "a")
	if task.backoff != 1 || !task.nextRun.Equal(clock.Now().Add(prefetchBackoff[0])) {
		t.Fatalf("task after a failure = backoff %d, nextRun %v", task.backoff, task.nextRun)
	}

	// The retry moment arrives: the task is due, not backing off, and stays
	// that way while it waits for a slot.
	clock.Advance(prefetchBackoff[0])
	if got := p.Snapshot(); got != (telemetry.PrefetchSnapshot{Leases: 1, Running: 0, Backoff: 0}) {
		t.Fatalf("snapshot once the retry is due = %+v, want no backoff", got)
	}

	// The retry runs and still carries backoff=1; the delay is over, so the
	// historical counter must not be reported as a current backoff.
	failing.Store(false)
	p.dispatchDue()
	<-entered
	if got := p.Snapshot(); got.Running != 1 || got.Backoff != 0 {
		t.Fatalf("snapshot during the retry = %+v, want running 1 and no backoff", got)
	}
	gate <- struct{}{}
	p.wg.Wait()

	task = snapshotTask(t, p, "a")
	if task.backoff != 0 {
		t.Fatalf("a successful retry left backoff = %d", task.backoff)
	}
	if got := p.Snapshot(); got != (telemetry.PrefetchSnapshot{Leases: 1, Running: 0, Backoff: 0}) {
		t.Fatalf("snapshot after a successful retry = %+v, want no backoff", got)
	}

	runs := fake.runs()
	if len(runs) != 2 {
		t.Fatalf("recorded runs = %d, want 2", len(runs))
	}
	results := []telemetry.PrefetchResult{telemetry.PrefetchResultError, telemetry.PrefetchResultSuccess}
	for i, run := range runs {
		if run.result != results[i] || run.duration != measured {
			t.Fatalf("run %d = %+v, want %q with the seamed duration", i, run, results[i])
		}
	}
}

// TestPrefetchSnapshotReadsMemoryOnly: gauges describe the live lease table and
// a scrape never expires, dispatches or reschedules anything.
func TestPrefetchSnapshotReadsMemoryOnly(t *testing.T) {
	clock := newTestClock()
	p := newTestPrefetchScheduler(clock, 4, 8, nil)
	now := clock.Now()

	addPrefetchTask(p, "live", &prefetchTask{
		nextRun: now.Add(time.Hour), hasNext: true, retainUntil: now.Add(time.Hour), backoff: 2,
	})
	addPrefetchTask(p, "expired", &prefetchTask{
		nextRun: now.Add(-time.Minute), hasNext: true, retainUntil: now.Add(-time.Minute), backoff: 3,
	})

	want := telemetry.PrefetchSnapshot{Leases: 1, Running: 0, Backoff: 1}
	for i := 0; i < 3; i++ {
		if got := p.Snapshot(); got != want {
			t.Fatalf("snapshot %d = %+v, want %+v", i, got, want)
		}
		if len(p.tasks) != 2 {
			t.Fatalf("a scrape removed a lease: %d tasks", len(p.tasks))
		}
		if task := snapshotTask(t, p, "expired"); !task.nextRun.Equal(now.Add(-time.Minute)) || task.backoff != 3 {
			t.Fatalf("a scrape changed the expired lease: %+v", task)
		}
	}

	// Running is the live execution count.
	release := make(chan struct{})
	entered := make(chan struct{}, 1)
	blocking := newTestPrefetchScheduler(clock, 2, 8, func(context.Context, prefetchTask) prefetchOutcome {
		entered <- struct{}{}
		<-release
		return prefetchOutcome{noNext: true, result: telemetry.PrefetchResultNoNext}
	})
	addPrefetchTask(blocking, "run", &prefetchTask{nextRun: now, hasNext: true, retainUntil: now.Add(time.Hour)})
	blocking.dispatchDue()
	<-entered
	if got := blocking.Snapshot(); got.Running != 1 || got.Leases != 1 {
		t.Fatalf("snapshot while running = %+v, want 1 lease and 1 run", got)
	}
	close(release)
	blocking.wg.Wait()
	if got := blocking.Snapshot(); got.Running != 0 {
		t.Fatalf("snapshot after the run = %+v, want no running task", got)
	}

	// A nil scheduler reports zeros rather than panicking.
	var nilScheduler *prefetchScheduler
	if got := nilScheduler.Snapshot(); got != (telemetry.PrefetchSnapshot{}) {
		t.Fatalf("nil snapshot = %+v", got)
	}
}

// TestPrefetchSnapshotConcurrentWithRuns is the race check: a scrape may run
// while runs finish and dispatch keeps starting them.
func TestPrefetchSnapshotConcurrentWithRuns(t *testing.T) {
	clock := newTestClock()
	p := newTestPrefetchScheduler(clock, 4, 4096, func(context.Context, prefetchTask) prefetchOutcome {
		return prefetchOutcome{next: clock.Now().Add(time.Hour), result: telemetry.PrefetchResultSuccess}
	})
	p.SetObserver(&prefetchTelemetryFake{})

	now := clock.Now()
	for i := 0; i < 32; i++ {
		addPrefetchTask(p, fmt.Sprintf("task-%02d", i), &prefetchTask{nextRun: now, hasNext: true, retainUntil: now.Add(time.Hour)})
	}

	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
				_ = p.Snapshot()
			}
		}
	}()

	for i := 0; i < 8; i++ {
		p.dispatchDue()
		p.wg.Wait()
		clock.Advance(time.Hour)
	}
	close(stop)
	wg.Wait()
}

// TestPrefetchUpstreamSourceTagged: a background fetch is attributed to the
// prefetch source with the mirror's manifest name, and only the bytes the body
// actually delivered are counted.
func TestPrefetchUpstreamSourceTagged(t *testing.T) {
	t.Run("normal", func(t *testing.T) {
		var refresh atomic.Bool
		_, up := startUpstream(t, func(w http.ResponseWriter, r *http.Request) {
			if refresh.Load() {
				w.Header().Set("ETag", `"v2"`)
				w.Header().Set("Cache-Control", "max-age=60")
				writeResponse(w, r, http.StatusOK, "second body", nil)
				return
			}
			w.Header().Set("ETag", `"v1"`)
			w.Header().Set("Cache-Control", "max-age=60")
			w.Header().Set(RelayDirectiveHeader, "prefetch")
			writeResponse(w, r, http.StatusOK, "v1", nil)
		})

		clock := newTestClock()
		s, _ := newCacheServer(t, up.URL, cacheServerOptions{clock: clock, mirrors: []Mirror{testMirror()}})
		disablePrefetchJitter(s)
		fake := newPrefetchUpstreamFake()
		s.client.Transport = telemetry.NewUpstreamTransport(nil, fake)
		s.prefetch.SetObserver(&prefetchTelemetryFake{})

		cacheRequest(s, http.MethodGet, "/test/thing", nil)
		if got := fake.bytes(telemetry.SourcePrefetch, "test"); got != 0 {
			t.Fatalf("the client request counted as prefetch: %d bytes", got)
		}

		refresh.Store(true)
		clock.Advance(60 * time.Second)
		dispatchAndWait(s)

		if got, want := fake.bytes(telemetry.SourcePrefetch, "test"), int64(len("second body")); got != want {
			t.Fatalf("prefetch upstream bytes = %d, want %d", got, want)
		}
	})

	t.Run("apt", func(t *testing.T) {
		const index = `{"schema":1,"mirror":"debian","generated_at":"2026-01-02T03:04:05Z","expires_at":"2026-01-02T04:04:05Z","suites":[],"files":[]}`
		_, up := startUpstream(t, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("ETag", `"gen-1"`)
			writeResponse(w, r, http.StatusOK, index, nil)
		})

		clock := newTestClock()
		s, _ := newCacheServer(t, up.URL, cacheServerOptions{clock: clock, mirrors: []Mirror{aptTestMirror()}})
		disablePrefetchJitter(s)
		fake := newPrefetchUpstreamFake()
		s.client.Transport = telemetry.NewUpstreamTransport(nil, fake)
		s.prefetch.SetObserver(&prefetchTelemetryFake{})

		s.prefetch.NoteAPTResponse(aptTestMirror(), clock.Now(), false, nil)
		dispatchAndWait(s)

		if got, want := fake.bytes(telemetry.SourcePrefetch, "debian"), int64(len(index)); got != want {
			t.Fatalf("apt prefetch upstream bytes = %d, want %d", got, want)
		}
	})
}
