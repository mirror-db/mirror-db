package hashstore

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	bolt "go.etcd.io/bbolt"
)

// variantCounts is what the index actually holds, next to what Stats reports:
// the committed rows, the persisted counter and the in-memory gauge. An
// assertion against all three cannot pass by comparing two copies of the same
// in-memory number.
type variantCounts struct {
	gauge int
	rows  int
	total int
}

func countVariantRows(t *testing.T, s *Store) int {
	t.Helper()
	rows, _ := readVariantCounts(t, s)
	return rows
}

func gaugeAndRows(t *testing.T, s *Store) variantCounts {
	t.Helper()
	rows, total := readVariantCounts(t, s)
	return variantCounts{gauge: s.Stats().Variants, rows: rows, total: total}
}

func readVariantCounts(t *testing.T, s *Store) (rows, total int) {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	err := s.index.db.View(func(tx *bolt.Tx) error {
		var err error
		if rows, err = countVariants(tx); err != nil {
			return err
		}
		total, err = variantTotal(tx)
		return err
	})
	if err != nil {
		t.Fatalf("read variant counters: %v", err)
	}
	return rows, total
}

// A fresh store reports zeros and its LRU budget, and repeated scrapes agree.
func TestStatsEmptyStore(t *testing.T) {
	s := openLocal(t, Config{Dir: t.TempDir(), Capacity: 1000, MaxSize: 1000})

	want := Stats{Capacity: 1000}
	if got := s.Stats(); got != want {
		t.Fatalf("empty stats = %+v, want %+v", got, want)
	}
	if first, second := s.Stats(), s.Stats(); first != second {
		t.Fatalf("repeated scrapes disagree: %+v then %+v", first, second)
	}
}

// The variant gauge follows every committed variant transaction: a new
// identity adds one, an in-place rewrite and a same-URL replacement add none,
// and a delete removes one (twice is still one).
func TestStatsVariantGauge(t *testing.T) {
	s := openLocal(t, Config{Dir: t.TempDir(), Capacity: 1 << 20})
	ctx := context.Background()
	gzip := testVariant(t, testVariantURL, "gzip body", []string{"Accept-Encoding"}, map[string]string{"accept-encoding": "gzip"})
	br := testVariant(t, testVariantURL, "br body", []string{"Accept-Encoding"}, map[string]string{"accept-encoding": "br"})

	putVariant(t, s, gzip)
	putVariant(t, s, br)
	if got := s.Stats().Variants; got != 2 {
		t.Fatalf("after two identities: gauge = %d, want 2", got)
	}

	// The same identity rewritten replaces its row.
	putVariant(t, s, gzip)
	if got := s.Stats().Variants; got != 2 {
		t.Fatalf("after in-place rewrite: gauge = %d, want 2", got)
	}

	// A replacement swaps one identity for another: still one row for the URL.
	zstd := testVariant(t, testVariantURL, "zstd body", []string{"Accept-Encoding"}, map[string]string{"accept-encoding": "zstd"})
	if err := s.ReplaceVariant(ctx, gzip, zstd); err != nil {
		t.Fatalf("replace: %v", err)
	}
	if got := s.Stats().Variants; got != 2 {
		t.Fatalf("after replacement: gauge = %d, want 2", got)
	}

	if err := s.DeleteVariant(ctx, zstd); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if got := s.Stats().Variants; got != 1 {
		t.Fatalf("after delete: gauge = %d, want 1", got)
	}
	// Deleting an absent identity is a no-op, not a decrement.
	if err := s.DeleteVariant(ctx, zstd); err != nil {
		t.Fatalf("delete absent: %v", err)
	}
	if got := s.Stats().Variants; got != 1 {
		t.Fatalf("after redundant delete: gauge = %d, want 1", got)
	}
}

// A restart seeds the gauge from the rows already in the index, and the
// transactions after it keep counting from there.
func TestStatsVariantGaugeSurvivesRestart(t *testing.T) {
	dir := t.TempDir()
	cfg := Config{Dir: dir, Capacity: 1 << 20}
	s := openLocal(t, cfg)

	putVariant(t, s, testVariant(t, testVariantURL, "gzip body", []string{"Accept-Encoding"}, map[string]string{"accept-encoding": "gzip"}))
	putVariant(t, s, testVariant(t, testVariantURL, "br body", []string{"Accept-Encoding"}, map[string]string{"accept-encoding": "br"}))
	other := testVariant(t, "https://upstream.example/asset.js", "plain", nil, nil)
	putVariant(t, s, other)
	if err := s.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	reopened := openLocal(t, cfg)
	if got := reopened.Stats().Variants; got != 3 {
		t.Fatalf("gauge after restart = %d, want 3", got)
	}
	if err := reopened.DeleteVariant(context.Background(), other); err != nil {
		t.Fatalf("delete after restart: %v", err)
	}
	if got := reopened.Stats().Variants; got != 2 {
		t.Fatalf("gauge after delete = %d, want 2", got)
	}
}

// Removing a body cascades to the variants that name it, in the same committed
// transaction, and the gauge follows.
func TestStatsVariantGaugeFollowsBodyRemoval(t *testing.T) {
	s := openLocal(t, Config{Dir: t.TempDir(), Capacity: 1 << 20})
	body := putBody(t, s, "variant body")
	v := testVariant(t, testVariantURL, "variant body", nil, nil)
	putVariant(t, s, v)
	if got := s.Stats().Variants; got != 1 {
		t.Fatalf("gauge = %d, want 1", got)
	}

	if err := s.Delete(context.Background(), SHA256, body.SHA256); err != nil {
		t.Fatalf("delete body: %v", err)
	}
	st := s.Stats()
	if st.Objects != 0 || st.Bytes != 0 || st.Variants != 0 {
		t.Fatalf("after body delete stats = %+v, want an empty store", st)
	}
	// A Delete is not a capacity eviction.
	if st.Evictions != 0 || st.EvictedBytes != 0 {
		t.Fatalf("delete counted as eviction: %+v", st)
	}
}

// Capacity evictions are counted with their logical weight, and the variant of
// an evicted body is removed while a surviving body keeps its own.
func TestStatsCapacityEvictions(t *testing.T) {
	s := openLocal(t, Config{Dir: t.TempDir(), Capacity: 100, MaxSize: 100})
	a := putBody(t, s, strings.Repeat("a", 40))
	putVariant(t, s, testVariant(t, testVariantURL, strings.Repeat("a", 40), nil, nil))
	putBody(t, s, strings.Repeat("b", 40))

	readContent(t, s, SHA256, a.SHA256) // A becomes MRU, so B is the tail
	putBody(t, s, strings.Repeat("c", 40))

	st := s.Stats()
	if st.Objects != 2 || st.Bytes != 80 || st.Variants != 1 {
		t.Fatalf("after evicting B: stats = %+v", st)
	}
	if st.Evictions != 1 || st.EvictedBytes != 40 {
		t.Fatalf("after evicting B: evictions = %d/%d, want 1/40", st.Evictions, st.EvictedBytes)
	}

	// Evicting A removes the variant naming it, and the counters keep counting.
	putBody(t, s, strings.Repeat("d", 40))
	st = s.Stats()
	if st.Objects != 2 || st.Variants != 0 {
		t.Fatalf("after evicting A: stats = %+v", st)
	}
	if st.Evictions != 2 || st.EvictedBytes != 80 {
		t.Fatalf("after evicting A: evictions = %d/%d, want 2/80", st.Evictions, st.EvictedBytes)
	}
}

// A successful transaction that removes variants moves the gauge; a rejected
// one leaves it alone. The gauge is checked against the rows bbolt actually
// holds, not against an earlier in-memory reading.
func TestStatsVariantFailureKeepsGauge(t *testing.T) {
	s := openLocal(t, Config{Dir: t.TempDir(), Capacity: 1 << 20})
	ctx := context.Background()
	first := testVariant(t, testVariantURL, "first body", nil, nil)
	putVariant(t, s, first)
	before := gaugeAndRows(t, s)

	// A variant whose declared size disagrees with the body record fails
	// validation inside the write transaction.
	body := putBody(t, s, "real body")
	bad := testVariant(t, "https://upstream.example/bad", "real body", nil, nil)
	bad.BodySize = body.Size + 1
	if err := s.PutVariant(ctx, bad); !errors.Is(err, ErrInvalidVariant) {
		t.Fatalf("size mismatch: got %v, want ErrInvalidVariant", err)
	}
	if got := gaugeAndRows(t, s); got != before {
		t.Fatalf("rejected write moved the gauge: %+v, want %+v", got, before)
	}

	// The same URL bound rejects a new identity inside the transaction after
	// its own checks; the committed rows stay as they were.
	for i := 0; i < maxVariantsPerURL-1; i++ {
		putVariant(t, s, syntheticVariant(testVariantURL, fmt.Sprintf("enc-%d", i)))
	}
	full := gaugeAndRows(t, s)
	if full.gauge != maxVariantsPerURL || full.rows != maxVariantsPerURL || full.total != maxVariantsPerURL {
		t.Fatalf("at the per-URL bound: %+v, want %d everywhere", full, maxVariantsPerURL)
	}
	if err := s.PutVariant(ctx, syntheticVariant(testVariantURL, "overflow")); !errors.Is(err, ErrVariantLimit) {
		t.Fatalf("over the per-URL bound: got %v, want ErrVariantLimit", err)
	}
	if got := gaugeAndRows(t, s); got != full {
		t.Fatalf("rejected write moved the gauge: %+v, want %+v", got, full)
	}
}

// A damaged persisted counter that underflows on delete publishes zero instead
// of a negative gauge, which is what the transaction itself wrote.
func TestStatsVariantGaugeClampsAtZero(t *testing.T) {
	s := openLocal(t, Config{Dir: t.TempDir(), Capacity: 1 << 20})
	ctx := context.Background()
	v := testVariant(t, testVariantURL, "only body", nil, nil)
	putVariant(t, s, v)

	// Simulate a counter damaged below the row count: the gauge follows the
	// forced value, matching what a limit check would see.
	forceVariantTotal(t, s, 0)
	if gauge, rows := s.Stats().Variants, countVariantRows(t, s); gauge != 0 || rows != 1 {
		t.Fatalf("after forcing the total: gauge = %d, rows = %d", gauge, rows)
	}

	if err := s.DeleteVariant(ctx, v); err != nil {
		t.Fatalf("delete: %v", err)
	}
	got := gaugeAndRows(t, s)
	if got.gauge != 0 {
		t.Fatalf("gauge = %d, want 0 (never negative)", got.gauge)
	}
	if got.rows != 0 || got.total != 0 || got.gauge != got.rows {
		t.Fatalf("after the underflowing delete: %+v, want row, counter and gauge all zero", got)
	}
}

// A reconcile repair that removes a vanished body is accounting, not eviction:
// the body and its variant go, the counters stay at zero.
func TestStatsReconcileIsNotEviction(t *testing.T) {
	dir := t.TempDir()
	s := openLocal(t, Config{Dir: dir, Capacity: 1 << 20})
	body := putBody(t, s, "vanishing body")
	putVariant(t, s, testVariant(t, testVariantURL, "vanishing body", nil, nil))

	be := newLocalBackend(filepath.Join(dir, dataDirName))
	path, err := be.path(body.SHA256)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := s.Reconcile(context.Background()); err != nil {
		t.Fatalf("reconcile: %v", err)
	}

	st := s.Stats()
	if st.Objects != 0 || st.Variants != 0 {
		t.Fatalf("reconcile left accounting behind: %+v", st)
	}
	if st.Evictions != 0 || st.EvictedBytes != 0 {
		t.Fatalf("reconcile counted as eviction: %+v", st)
	}
}

// A body that lost its record but not its bytes is an orphan; reconcile drops
// its variants through the removeVariantsForDigest path and the gauge follows
// the committed rows.
func TestStatsReconcileOrphanBodyDropsVariants(t *testing.T) {
	s := openLocal(t, Config{Dir: t.TempDir(), Capacity: 1 << 20})
	body := putBody(t, s, "orphan body")
	putVariant(t, s, testVariant(t, testVariantURL, "orphan body", nil, nil))
	if got := gaugeAndRows(t, s); got.gauge != 1 || got.rows != 1 || got.total != 1 {
		t.Fatalf("before damage: %+v, want one row everywhere", got)
	}

	// Historical damage: the record is gone, the body file and the variant row
	// are not.
	raw, err := rawKey(body.SHA256)
	if err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	err = s.index.db.Update(func(tx *bolt.Tx) error {
		return tx.Bucket(objectsBucket).Delete(raw)
	})
	s.mu.Unlock()
	if err != nil {
		t.Fatalf("drop object record: %v", err)
	}

	if err := s.Reconcile(context.Background()); err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	got := gaugeAndRows(t, s)
	if got.rows != 0 || got.total != 0 || got.gauge != 0 {
		t.Fatalf("after reconcile: %+v, want the orphan's variant gone everywhere", got)
	}
	if st := s.Stats(); st.Evictions != 0 || st.EvictedBytes != 0 {
		t.Fatalf("reconcile counted as eviction: %+v", st)
	}
}

// An offline prune seeds its gauge from the index, keeps the semantics, and
// follows a stale record it drops (including the variant the body carried).
func TestStatsOfflinePrune(t *testing.T) {
	dir := t.TempDir()
	seed := openLocal(t, Config{Dir: dir, Capacity: 1 << 20})
	a := putBody(t, seed, "kept body")
	b := putBody(t, seed, "stale body")
	putVariant(t, seed, testVariant(t, testVariantURL, "kept body", nil, nil))
	putVariant(t, seed, testVariant(t, "https://upstream.example/stale", "stale body", nil, nil))
	if err := seed.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	offline := pruneLocal(t, dir)
	if got := offline.Stats().Variants; got != 2 {
		t.Fatalf("offline gauge = %d, want 2", got)
	}

	// A prune of an intact index is neither an eviction nor a variant change.
	if _, err := offline.Prune(context.Background()); err != nil {
		t.Fatalf("prune: %v", err)
	}
	st := offline.Stats()
	if st.Objects != 2 || st.Variants != 2 || st.Evictions != 0 || st.EvictedBytes != 0 {
		t.Fatalf("prune of an intact index: %+v", st)
	}

	// Drop B's body file: prune removes the record and the variant that named
	// it, and the gauge follows without touching the eviction counters.
	be := newLocalBackend(filepath.Join(dir, dataDirName))
	path, err := be.path(b.SHA256)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := offline.Prune(context.Background()); err != nil {
		t.Fatalf("prune stale: %v", err)
	}
	st = offline.Stats()
	if st.Objects != 1 || st.Bytes != int64(a.Size) || st.Variants != 1 {
		t.Fatalf("after pruning the stale body: %+v", st)
	}
	if st.Evictions != 0 || st.EvictedBytes != 0 {
		t.Fatalf("prune counted as eviction: %+v", st)
	}
}

// Variant rows that the repair pass finds dangling (a body record removed
// behind the store's back) are dropped with the gauge following them.
func TestStatsPruneRepairsVariantGauge(t *testing.T) {
	s := openLocal(t, Config{Dir: t.TempDir(), Capacity: 1 << 20})
	body := putBody(t, s, "dangling body")
	putVariant(t, s, testVariant(t, testVariantURL, "dangling body", nil, nil))

	// Simulate historical damage: the body record is gone but its variant row
	// and reverse reference are not.
	raw, err := rawKey(body.SHA256)
	if err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	err = s.index.db.Update(func(tx *bolt.Tx) error {
		return tx.Bucket(objectsBucket).Delete(raw)
	})
	s.mu.Unlock()
	if err != nil {
		t.Fatalf("drop object record: %v", err)
	}

	if _, err := s.Prune(context.Background()); err != nil {
		t.Fatalf("prune: %v", err)
	}
	if got := s.Stats().Variants; got != 0 {
		t.Fatalf("gauge after repair = %d, want 0", got)
	}
}

// Startup replay into a lowered budget evicts; that is the baseline, so a fresh
// process reports no evictions until it does some work of its own.
func TestStatsStartupReplayIsBaseline(t *testing.T) {
	dir := t.TempDir()
	seed := openLocal(t, Config{Dir: dir, Capacity: 100, MaxSize: 100})
	putBody(t, seed, strings.Repeat("a", 40))
	putBody(t, seed, strings.Repeat("b", 40))
	if err := seed.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	reopened := openLocal(t, Config{Dir: dir, Capacity: 100, MaxSize: 40})
	st := reopened.Stats()
	if st.Objects != 1 || st.Bytes != 40 || st.Capacity != 40 {
		t.Fatalf("after replay: stats = %+v", st)
	}
	if st.Evictions != 0 || st.EvictedBytes != 0 {
		t.Fatalf("replay counted as runtime eviction: %+v", st)
	}

	putBody(t, reopened, strings.Repeat("c", 40))
	st = reopened.Stats()
	if st.Evictions != 1 || st.EvictedBytes != 40 {
		t.Fatalf("runtime evictions = %d/%d, want 1/40", st.Evictions, st.EvictedBytes)
	}
}

// Stats reads memory only: it allocates nothing and still answers after the
// index is closed.
func TestStatsReadsMemoryOnly(t *testing.T) {
	s := openLocal(t, Config{Dir: t.TempDir(), Capacity: 1 << 20})
	body := putBody(t, s, "measured body")
	putVariant(t, s, testVariant(t, testVariantURL, "measured body", nil, nil))

	if allocs := testing.AllocsPerRun(50, func() { _ = s.Stats() }); allocs != 0 {
		t.Fatalf("Stats allocated %.1f objects per call, want 0", allocs)
	}

	if err := s.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	st := s.Stats()
	if st.Objects != 1 || st.Bytes != body.Size || st.Variants != 1 {
		t.Fatalf("stats after close = %+v", st)
	}
}
