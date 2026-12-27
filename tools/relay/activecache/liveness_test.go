package activecache

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	tiered "github.com/geektr-cloud/go-tiered-cache"
)

// abortSource precisely models the HTTP adapter ownership boundary: Close
// releases only a still-pending response. A reader returned by ReadSection owns
// its body and exits only when that reader is closed. PassiveCache.Close must
// therefore destroy the handed-off reader; source.Close alone cannot.
type abortSource struct {
	size      int64
	entered   chan struct{}
	enterOnce sync.Once

	sourceCloses atomic.Int32
	readerCloses atomic.Int32
	opens        atomic.Int32
}

func newAbortSource() *abortSource {
	return &abortSource{size: 4096, entered: make(chan struct{})}
}

func (s *abortSource) ReadSection(ctx context.Context, offset, size int64, extents chan<- tiered.Extent) (io.ReadCloser, error) {
	s.opens.Add(1)
	select {
	case extents <- tiered.Extent{End: s.size}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return &abortSourceReader{source: s, done: make(chan struct{})}, nil
}

func (s *abortSource) Close() error {
	// Deliberately do not close any returned reader, matching
	// httpadapter.Upstream.Close after takePending.
	s.sourceCloses.Add(1)
	return nil
}

type abortSourceReader struct {
	source *abortSource
	done   chan struct{}
	once   sync.Once
}

func (r *abortSourceReader) Read([]byte) (int, error) {
	select {
	case <-r.done:
		return 0, io.ErrClosedPipe
	default:
	}
	r.source.enterOnce.Do(func() { close(r.source.entered) })
	<-r.done
	return 0, io.ErrClosedPipe
}

func (r *abortSourceReader) Close() error {
	r.source.readerCloses.Add(1)
	r.once.Do(func() { close(r.done) })
	return nil
}

func activeScratchCount(t *testing.T, dir string) int {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(dir, ".tmp"))
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, item := range entries {
		if strings.HasPrefix(item.Name(), scratchPrefix) {
			count++
		}
	}
	return count
}

func TestManagerAbortStopsHandedOffReaderWithoutReclaimingScratch(t *testing.T) {
	for _, mode := range []string{"manual fail", "max age"} {
		t.Run(mode, func(t *testing.T) {
			store, dir := openTestStore(t, 16<<20)
			m := newTestManager(t, store, dir, func(cfg *Config) { cfg.MaxAge = time.Hour })
			source := newAbortSource()
			entry, created, err := m.Acquire(context.Background(), "abort-key")
			if err != nil || !created {
				t.Fatalf("Acquire: created=%v err=%v", created, err)
			}
			if err := entry.Init(source, nil, source.size); err != nil {
				t.Fatalf("Init: %v", err)
			}

			readResult := make(chan error, 1)
			go func() {
				reader, err := entry.Read(context.Background())
				if err == nil {
					_, err = io.ReadAll(reader)
					_ = reader.Close()
				}
				readResult <- err
			}()
			select {
			case <-source.entered:
			case <-time.After(waitTimeout):
				t.Fatal("handed-off upstream Read never became pending")
			}

			operatorErr := errors.New("operator abort")
			if mode == "manual fail" {
				if !m.Fail("abort-key", operatorErr) {
					t.Fatal("Manager.Fail did not find the entry")
				}
			} else {
				entry.mu.Lock()
				entry.created = time.Now().Add(-2 * time.Hour)
				entry.mu.Unlock()
				m.reap()
				operatorErr = ErrMaxAge
			}

			select {
			case err := <-readResult:
				if err == nil {
					t.Fatal("handed-off reader completed after abort")
				}
			case <-time.After(waitTimeout):
				t.Fatal("PassiveCache.Close did not release the handed-off Read")
			}
			if !errors.Is(entry.Err(), operatorErr) {
				t.Fatalf("entry error = %v, want %v", entry.Err(), operatorErr)
			}
			if source.readerCloses.Load() == 0 {
				t.Fatal("abort closed only the pending source, not the handed-off reader")
			}
			if got := source.sourceCloses.Load(); got != 1 {
				t.Fatalf("pending source Close calls = %d, want 1", got)
			}

			// A failed entry cannot schedule another hole fill. Direct reads
			// return its terminal error without invoking the provider again.
			opens := source.opens.Load()
			if _, err := entry.ReadSection(context.Background(), 0, 1); !errors.Is(err, operatorErr) {
				t.Fatalf("ReadSection after abort = %v, want terminal error", err)
			}
			if got := source.opens.Load(); got != opens {
				t.Fatalf("abort allowed another upstream hole fill: %d -> %d", opens, got)
			}

			replacement, created, err := m.Acquire(context.Background(), "abort-key")
			if err != nil || !created {
				t.Fatalf("replacement Acquire: created=%v err=%v", created, err)
			}
			if got := activeScratchCount(t, dir); got != 1 {
				t.Fatalf("scratch files while old refs remain = %d, want 1", got)
			}
			snapshot := m.Snapshot()
			if len(snapshot) != 1 || snapshot[0].State != "pending" {
				t.Fatalf("Snapshot retained the failed reader entry: %+v", snapshot)
			}

			entry.Release()
			waitFor(t, "referenced scratch retirement", func() bool {
				return activeScratchCount(t, dir) == 0
			})
			replacement.Fail(nil)
			replacement.Release()
		})
	}
}

func TestManagerFailWakesWaitersAndSnapshotIsMemoryState(t *testing.T) {
	store, dir := openTestStore(t, 16<<20)
	m := newTestManager(t, store, dir, nil)
	entry, created, err := m.Acquire(context.Background(), "manual-key")
	if err != nil || !created {
		t.Fatalf("Acquire: created=%v err=%v", created, err)
	}

	waiter := make(chan error, 1)
	go func() {
		joined, created, err := m.Acquire(context.Background(), "manual-key")
		if err == nil {
			joined.Release()
			if created {
				waiter <- errors.New("waiter unexpectedly created an entry")
				return
			}
		}
		waiter <- err
	}()
	waitFor(t, "waiter reference", func() bool {
		entry.mu.Lock()
		defer entry.mu.Unlock()
		return entry.refs == 2
	})

	sentinel := errors.New("operator abort")
	if !m.Fail("manual-key", sentinel) {
		t.Fatal("Manager.Fail did not find the live key")
	}
	select {
	case err := <-waiter:
		if !errors.Is(err, sentinel) {
			t.Fatalf("waiter error = %v, want sentinel", err)
		}
	case <-time.After(waitTimeout):
		t.Fatal("Manager.Fail did not wake the waiter")
	}
	if m.Fail("missing-key", nil) {
		t.Fatal("Manager.Fail found a missing key")
	}

	replacement, created, err := m.Acquire(context.Background(), "manual-key")
	if err != nil || !created {
		t.Fatalf("replacement Acquire: created=%v err=%v", created, err)
	}
	snapshot := m.Snapshot()
	if len(snapshot) != 1 || snapshot[0].Key != "manual-key" || snapshot[0].State != "pending" {
		t.Fatalf("Snapshot = %+v, want only the replacement", snapshot)
	}
	if snapshot[0].Created.IsZero() || snapshot[0].Age < 0 || snapshot[0].AgeSeconds < 0 || snapshot[0].DeclaredSize != -1 {
		t.Fatalf("invalid snapshot entry: %+v", snapshot[0])
	}

	entry.Release()
	replacement.Fail(nil)
	replacement.Release()
}

func TestManagerSnapshotExcludesResidualReadersAndSortsKeys(t *testing.T) {
	store, dir := openTestStore(t, 16<<20)
	m := newTestManager(t, store, dir, nil)

	failed, _, err := m.Acquire(context.Background(), "failed-residual")
	if err != nil {
		t.Fatal(err)
	}
	failed.Fail(errors.New("failed but still referenced"))

	data := []byte("published residual")
	published, _, err := m.Acquire(context.Background(), "published-residual")
	if err != nil {
		t.Fatal(err)
	}
	if err := published.Init(&testSource{data: data}, nil, int64(len(data))); err != nil {
		t.Fatal(err)
	}
	readAll(t, mustRead(t, published))
	waitPublished(t, published)
	if !published.Published() {
		t.Fatal("test entry did not publish")
	}

	zEntry, _, err := m.Acquire(context.Background(), "z-acquireable")
	if err != nil {
		t.Fatal(err)
	}
	aEntry, _, err := m.Acquire(context.Background(), "a-acquireable")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	aEntry.created = now.Add(-time.Hour)
	zEntry.created = now.Add(-2 * time.Hour)

	snapshot := m.Snapshot()
	if len(snapshot) != 2 || snapshot[0].Key != "a-acquireable" || snapshot[1].Key != "z-acquireable" {
		t.Fatalf("Snapshot = %+v, want sorted acquireable entries only", snapshot)
	}
	if snapshot[0].Age < time.Hour || snapshot[1].Age < 2*time.Hour {
		t.Fatalf("Snapshot ages do not use created: %+v", snapshot)
	}

	failed.Release()
	published.Release()
	zEntry.Fail(nil)
	zEntry.Release()
	aEntry.Fail(nil)
	aEntry.Release()
}

func TestManagerAbortAndCloseAreConcurrentSafe(t *testing.T) {
	for i := 0; i < 12; i++ {
		store, dir := openTestStore(t, 16<<20)
		m := newTestManager(t, store, dir, func(cfg *Config) { cfg.MaxAge = time.Hour })
		source := newAbortSource()
		entry, _, err := m.Acquire(context.Background(), "close-race")
		if err != nil {
			t.Fatal(err)
		}
		if err := entry.Init(source, nil, source.size); err != nil {
			t.Fatal(err)
		}
		readResult := make(chan error, 1)
		go func() {
			reader, err := entry.Read(context.Background())
			if err == nil {
				_, err = io.ReadAll(reader)
				_ = reader.Close()
			}
			readResult <- err
		}()
		<-source.entered
		entry.created = time.Now().Add(-2 * time.Hour)

		var wg sync.WaitGroup
		wg.Add(3)
		go func() { defer wg.Done(); m.Fail("close-race", errors.New("race abort")) }()
		go func() { defer wg.Done(); m.reap() }()
		go func() { defer wg.Done(); _ = m.Close() }()
		done := make(chan struct{})
		go func() { wg.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(waitTimeout):
			t.Fatalf("iteration %d: Fail/reap/Close deadlocked", i)
		}
		select {
		case err := <-readResult:
			if err == nil {
				t.Fatalf("iteration %d: reader completed after close", i)
			}
		case <-time.After(waitTimeout):
			t.Fatalf("iteration %d: handed-off reader leaked", i)
		}
		if got := source.sourceCloses.Load(); got != 1 {
			t.Fatalf("iteration %d: source closed %d times, want once", i, got)
		}
		entry.Release()
	}
}
