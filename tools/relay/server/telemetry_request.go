package server

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/mirror-db/mirror-db/tools/relay/activecache"
	"github.com/mirror-db/mirror-db/tools/relay/hashstore"
	"github.com/mirror-db/mirror-db/tools/relay/telemetry"
)

// Per-request telemetry accounting (ADR 0020).
//
// Exactly one recorder wraps a client request that resolved to a manifest
// mirror; everything else (an unresolved path, a control-plane endpoint, the
// scrape endpoint itself) is outside the request families and never allocates
// one. The recorder keeps counting unconditional, so a relay with telemetry
// disabled on the same code path.
//
// The outcome vocabulary is closed by the ADR, so this file is the only place
// that decides which value a cache path carries. Two rules keep it honest:
//
//   - a cache path states its outcome when the delivery is decided, not when the
//     handler starts; and
//   - a MISS's storage half does not exist yet when the handler returns, so it
//     is announced as pending and settled by the detached publication task.
//     Bytes and duration are frozen at HandlerDone either way, and the client
//     never waits for the store.

// requestTelemetry is one resolved request's accounting state. The server needs
// more than the recorder itself: a detached task may conclude before or after
// the handler returns, and the record must be written exactly once either way.
type requestTelemetry struct {
	recorder *telemetry.Recorder
	mirror   string

	mu sync.Mutex
	// done is set by finish, which runs from the handler's defer.
	done bool
	// pending says a detached task owns the final outcome.
	pending bool
	// settled records that the storage task already concluded.
	settled bool
	stored  bool
}

// beginRequestTelemetry wraps w for a request that resolved to a manifest
// mirror. It returns the writers unchanged when telemetry is off or the request
// belongs to no mirror, and a nil *requestTelemetry then, which every method on
// it tolerates.
func (s *Server) beginRequestTelemetry(w http.ResponseWriter, r *http.Request) (http.ResponseWriter, *http.Request, *requestTelemetry) {
	observer := s.requestObserver()
	if observer == nil {
		return w, r, nil
	}
	mirror, path, ok := s.resolveMirror(s.manifest.Load(), r)
	if !ok || isRelaytestPath(path) {
		return w, r, nil
	}

	t := &requestTelemetry{mirror: mirror.Name}
	t.recorder = telemetry.NewRequestRecorder(observer, w, r.Method, mirror.Name)

	ctx := withRequestTelemetry(r.Context(), t)
	if s.upstreamObserver() != nil {
		// Anything this request sends through the reverse proxy belongs to the
		// proxy source. The cache chain overwrites this on its own outbound
		// requests, so one request is never counted under two sources.
		ctx = telemetry.WithUpstreamSource(ctx, telemetry.SourceProxy, mirror.Name)
	}
	return t.recorder, r.WithContext(ctx), t
}

// requestObserver is the observer new recorders use. The override exists so a
// test can count settlements without building a MeterProvider.
func (s *Server) requestObserver() telemetry.RequestObserver {
	if s.requestObserverOverride != nil {
		return s.requestObserverOverride
	}
	if s.telemetry == nil {
		return nil
	}
	return s.telemetry
}

// upstreamObserver is the byte observer the counting transport reports to.
func (s *Server) upstreamObserver() telemetry.UpstreamObserver {
	if s.upstreamObserverOverride != nil {
		return s.upstreamObserverOverride
	}
	if s.telemetry == nil {
		return nil
	}
	return s.telemetry
}

// setOutcome records the cache decision. Unknown values are ignored by the
// recorder, and a path that already settled keeps its record.
func (t *requestTelemetry) setOutcome(outcome telemetry.Outcome) {
	if t == nil {
		return
	}
	t.recorder.SetOutcome(outcome)
}

// mirrorName labels upstream bytes read on this request's behalf. It is empty
// for a request that was not counted.
func (t *requestTelemetry) mirrorName() string {
	if t == nil {
		return ""
	}
	return t.mirror
}

// fallback counts one real fall back from the local tiers to the ordinary
// upstream path. It is independent of the request record and may fire several
// times for one request.
func (t *requestTelemetry) fallback(reason telemetry.Reason) {
	if t == nil {
		return
	}
	t.recorder.Fallback(reason)
}

// expectStorage declares that a detached task will decide the request's storage
// half. It must be called before the handler returns.
func (t *requestTelemetry) expectStorage() {
	if t == nil {
		return
	}
	t.mu.Lock()
	if !t.done && !t.settled {
		t.pending = true
	}
	t.mu.Unlock()
}

// finishStorage settles the deferred storage verdict exactly once. It is safe
// from a detached task, before or after the handler returned: the record is
// written here only when the handler already finished, so the frozen bytes and
// the handler duration are what gets reported.
func (t *requestTelemetry) finishStorage(stored bool) {
	if t == nil {
		return
	}
	t.mu.Lock()
	if t.settled {
		t.mu.Unlock()
		return
	}
	t.settled, t.stored = true, stored
	done := t.done
	t.mu.Unlock()
	if done {
		t.recorder.FinishStorage(stored)
	}
}

// finish is the handler's deferred settlement. It runs on every exit path,
// including a panic, so no request is left unrecorded.
//
// The recorder calls happen under the same lock that guards the state: a
// detached task concluding in that window must see the handler already frozen,
// not race it into recording the request twice or with live counters.
func (t *requestTelemetry) finish() {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.done {
		return
	}
	t.done = true

	switch {
	case t.settled:
		// The publication task already concluded; the handler only has to freeze
		// the request side.
		if t.stored {
			t.recorder.SetOutcome(telemetry.OutcomeMissStored)
		} else {
			t.recorder.SetOutcome(telemetry.OutcomeMissUnstored)
		}
		t.recorder.HandlerDone()
	case t.pending:
		t.recorder.PendingStorage()
		t.recorder.HandlerDone()
	default:
		t.recorder.HandlerDone()
	}
}

// requestTelemetryKey carries the accounting state to the cache chain, the
// disposition module and the detached tasks that outlive the handler.
type requestTelemetryKey struct{}

func withRequestTelemetry(ctx context.Context, t *requestTelemetry) context.Context {
	return context.WithValue(ctx, requestTelemetryKey{}, t)
}

// requestTelemetryFrom returns the state of a resolved request, or nil. Every
// method on the result tolerates nil, so a path can call it unconditionally.
func requestTelemetryFrom(ctx context.Context) *requestTelemetry {
	if ctx == nil {
		return nil
	}
	t, _ := ctx.Value(requestTelemetryKey{}).(*requestTelemetry)
	return t
}

// storeSnapshotRegistrar is the provider method the storage gauges need. It is
// an interface so a test can assert the wiring without a MeterProvider.
type storeSnapshotRegistrar interface {
	SetStoreSnapshotProvider(func() telemetry.StoreSnapshot)
}

// registerStoreSnapshot wires the storage gauges to the in-memory store stats.
// The provider polls it at scrape time; nothing here reads the index, the
// bucket or the directory.
func registerStoreSnapshot(provider storeSnapshotRegistrar, store *hashstore.Store) {
	if provider == nil || store == nil {
		return
	}
	provider.SetStoreSnapshotProvider(func() telemetry.StoreSnapshot {
		st := store.Stats()
		return telemetry.StoreSnapshot{
			Objects:      int64(st.Objects),
			Variants:     int64(st.Variants),
			Bytes:        st.Bytes,
			Capacity:     st.Capacity,
			Evictions:    int64(st.Evictions),
			EvictedBytes: int64(st.EvictedBytes),
		}
	})
}

// activeSnapshotRegistrar is the provider method the active-age gauge needs.
type activeSnapshotRegistrar interface {
	SetActiveSnapshotProvider(func() telemetry.ActiveSnapshot)
}

// registerActiveSnapshot wires the gauge to the manager's memory-only view of
// acquireable unfinished entries. Entry.created, not StalledTime, supplies age.
func registerActiveSnapshot(provider activeSnapshotRegistrar, active *activecache.Manager) {
	if provider == nil || active == nil {
		return
	}
	provider.SetActiveSnapshotProvider(func() telemetry.ActiveSnapshot {
		var oldest time.Duration
		for _, entry := range active.Snapshot() {
			if entry.Age > oldest {
				oldest = entry.Age
			}
		}
		return telemetry.ActiveSnapshot{OldestAge: oldest}
	})
}

// wirePrefetchTelemetry installs the background scheduler's metric sink and its
// scrape-time gauges. It runs before Start so no completed refresh can happen
// without accounting; a nil provider leaves the scheduler untouched, and
// background traffic is never counted as client traffic either way.
func wirePrefetchTelemetry(provider *telemetry.Provider, sched *prefetchScheduler) {
	if provider == nil || sched == nil {
		return
	}
	sched.SetObserver(provider)
	provider.SetPrefetchSnapshotProvider(sched.Snapshot)
}
