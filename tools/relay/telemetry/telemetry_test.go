package telemetry

import (
	"context"
	"runtime/debug"
	"sync"
	"testing"
	"time"

	dto "github.com/prometheus/client_model/go"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/sdk/resource"
)

// newTestProvider builds a provider over a private registry and shuts it down
// with the test. Nothing here touches OTel's global provider.
func newTestProvider(t *testing.T, cfg Config) *Provider {
	t.Helper()
	p, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { _ = p.Shutdown(context.Background()) })
	return p
}

// family returns one gathered metric family, failing when the scrape does not
// contain it at all.
func family(t *testing.T, p *Provider, name string) *dto.MetricFamily {
	t.Helper()
	mfs, err := p.registry.Gather()
	if err != nil {
		t.Fatalf("gather: %v", err)
	}
	for _, mf := range mfs {
		if mf.GetName() == name {
			return mf
		}
	}
	names := make([]string, 0, len(mfs))
	for _, mf := range mfs {
		names = append(names, mf.GetName())
	}
	t.Fatalf("metric family %q not found; have %v", name, names)
	return nil
}

func metricLabels(m *dto.Metric) map[string]string {
	labels := make(map[string]string, len(m.GetLabel()))
	for _, l := range m.GetLabel() {
		labels[l.GetName()] = l.GetValue()
	}
	return labels
}

// metricFor finds the sample whose labels match exactly.
func metricFor(t *testing.T, p *Provider, name string, want map[string]string) *dto.Metric {
	t.Helper()
	mf := family(t, p, name)
	for _, m := range mf.GetMetric() {
		got := metricLabels(m)
		if len(got) != len(want) {
			continue
		}
		matches := true
		for k, v := range want {
			if got[k] != v {
				matches = false
				break
			}
		}
		if matches {
			return m
		}
	}
	t.Fatalf("metric %s has no sample with labels %v", name, want)
	return nil
}

func upperBounds(h *dto.Histogram) []float64 {
	bounds := make([]float64, 0, len(h.GetBucket()))
	for _, b := range h.GetBucket() {
		bounds = append(bounds, b.GetUpperBound())
	}
	return bounds
}

func equalFloatSlices(a, b []float64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// TestMetricContract pins the exact Prometheus surface downstream dashboards
// depend on: translated names, label sets, unit suffixes and bucket boundaries.
func TestMetricContract(t *testing.T) {
	p := newTestProvider(t, Config{})

	p.RecordRequest("library/nginx", OutcomeHit, 123, 250*time.Millisecond)
	p.RecordUpstreamBytes(SourceProxy, "dcr", 10)
	p.RecordUpstreamBytes(SourceManifest, "", 7)
	p.RecordUpstreamStall(StallReadIdle)
	p.RecordFallback("debian", ReasonStorageError)
	p.ObserveRun(PrefetchKindAPT, PrefetchResultNotModified, 2*time.Second)
	p.ObserveRefusal(PrefetchKindNormal)
	p.SetStoreSnapshotProvider(func() StoreSnapshot {
		return StoreSnapshot{Objects: 1, Variants: 2, Bytes: 3, Capacity: 4, Evictions: 5, EvictedBytes: 6}
	})
	p.SetPrefetchSnapshotProvider(func() PrefetchSnapshot {
		return PrefetchSnapshot{Leases: 7, Running: 8, Backoff: 9}
	})
	p.SetActiveSnapshotProvider(func() ActiveSnapshot {
		return ActiveSnapshot{OldestAge: 12 * time.Second}
	})

	req := metricFor(t, p, "relay_requests_total", map[string]string{
		"mirror": "library/nginx", "outcome": "hit",
	})
	if got := req.GetCounter().GetValue(); got != 1 {
		t.Errorf("relay_requests_total = %v, want 1", got)
	}

	respBytes := metricFor(t, p, "relay_response_bytes_total", map[string]string{
		"mirror": "library/nginx", "outcome": "hit",
	})
	if got := respBytes.GetCounter().GetValue(); got != 123 {
		t.Errorf("relay_response_bytes_total = %v, want 123", got)
	}

	duration := metricFor(t, p, "relay_request_duration_seconds", map[string]string{
		"mirror": "library/nginx",
	})
	if got := upperBounds(duration.GetHistogram()); !equalFloatSlices(got, requestDurationBuckets) {
		t.Errorf("request duration buckets = %v, want %v", got, requestDurationBuckets)
	}
	if got := duration.GetHistogram().GetSampleCount(); got != 1 {
		t.Errorf("request duration count = %d, want 1", got)
	}
	if got := duration.GetHistogram().GetSampleSum(); got < 0.25 || got > 0.5 {
		t.Errorf("request duration sum = %v, want ~0.25", got)
	}

	// A proxy hop keeps its mirror; the manifest fetch has none.
	proxyUpstream := metricFor(t, p, "relay_upstream_bytes_total", map[string]string{
		"source": "proxy", "mirror": "dcr",
	})
	if got := proxyUpstream.GetCounter().GetValue(); got != 10 {
		t.Errorf("proxy upstream bytes = %v, want 10", got)
	}
	manifestUpstream := metricFor(t, p, "relay_upstream_bytes_total", map[string]string{
		"source": "manifest",
	})
	if got := manifestUpstream.GetCounter().GetValue(); got != 7 {
		t.Errorf("manifest upstream bytes = %v, want 7", got)
	}
	stall := metricFor(t, p, "relay_upstream_stalls_total", map[string]string{"reason": "read_idle"})
	if got := stall.GetCounter().GetValue(); got != 1 {
		t.Errorf("upstream stalls = %v, want 1", got)
	}

	fallback := metricFor(t, p, "relay_cache_fallback_total", map[string]string{
		"mirror": "debian", "reason": "storage_error",
	})
	if got := fallback.GetCounter().GetValue(); got != 1 {
		t.Errorf("cache fallback = %v, want 1", got)
	}

	// Storage gauges and counters, including the unit suffix on capacity.
	checks := []struct {
		name  string
		value float64
	}{
		{"relay_storage_objects", 1},
		{"relay_storage_variants", 2},
		{"relay_storage_bytes", 3},
		{"relay_storage_capacity_bytes", 4},
		{"relay_storage_evictions_total", 5},
		{"relay_storage_evicted_bytes_total", 6},
		{"relay_prefetch_leases", 7},
		{"relay_prefetch_running", 8},
		{"relay_prefetch_backoff", 9},
		{"relay_active_oldest_age_seconds", 12},
	}
	for _, c := range checks {
		m := metricFor(t, p, c.name, map[string]string{})
		var got float64
		if m.GetGauge() != nil {
			got = m.GetGauge().GetValue()
		} else {
			got = m.GetCounter().GetValue()
		}
		if got != c.value {
			t.Errorf("%s = %v, want %v", c.name, got, c.value)
		}
	}

	run := metricFor(t, p, "relay_prefetch_runs_total", map[string]string{
		"kind": "apt", "result": "not_modified",
	})
	if got := run.GetCounter().GetValue(); got != 1 {
		t.Errorf("prefetch runs = %v, want 1", got)
	}
	refusal := metricFor(t, p, "relay_prefetch_refusals_total", map[string]string{
		"kind": "normal",
	})
	if got := refusal.GetCounter().GetValue(); got != 1 {
		t.Errorf("prefetch refusals = %v, want 1", got)
	}
	runDuration := metricFor(t, p, "relay_prefetch_run_duration_seconds", map[string]string{
		"kind": "apt",
	})
	if got := upperBounds(runDuration.GetHistogram()); !equalFloatSlices(got, prefetchRunBuckets) {
		t.Errorf("prefetch duration buckets = %v, want %v", got, prefetchRunBuckets)
	}

	mfs, err := p.registry.Gather()
	if err != nil {
		t.Fatal(err)
	}
	families := 0
	for _, mf := range mfs {
		if mf.GetName() != "target_info" {
			families++
		}
	}
	if families != 19 {
		t.Fatalf("metric family count = %d, want exactly 19 (gathered %d including target_info)", families, len(mfs))
	}
}

// TestResourceIdentity pins service.name and the absence of instrumentation
// scope labels. target_info stays: it is how a scrape knows which relay it hit.
func TestResourceIdentity(t *testing.T) {
	p := newTestProvider(t, Config{})
	p.RecordRequest("dcr", OutcomeBypass, 0, time.Millisecond)

	target := family(t, p, "target_info")
	if len(target.GetMetric()) != 1 {
		t.Fatalf("target_info samples = %d", len(target.GetMetric()))
	}
	labels := metricLabels(target.GetMetric()[0])
	if labels["service_name"] != serviceName {
		t.Errorf("service_name = %q, want %q", labels["service_name"], serviceName)
	}

	mfs, err := p.registry.Gather()
	if err != nil {
		t.Fatal(err)
	}
	for _, mf := range mfs {
		for _, m := range mf.GetMetric() {
			for _, l := range m.GetLabel() {
				if l.GetName() == "otel_scope_name" || l.GetName() == "otel_scope_version" || l.GetName() == "otel_scope_schema_url" {
					t.Errorf("%s carries scope label %q", mf.GetName(), l.GetName())
				}
			}
		}
	}
}

// TestBuildVersion covers the no-ldflags rule: only real build info produces a
// service.version attribute.
func TestBuildVersion(t *testing.T) {
	cases := []struct {
		name string
		info *debug.BuildInfo
		want string
	}{
		{"nil", nil, ""},
		{"empty", &debug.BuildInfo{}, ""},
		{"devel", &debug.BuildInfo{Main: debug.Module{Version: "(devel)"}}, ""},
		{"spaces", &debug.BuildInfo{Main: debug.Module{Version: "   "}}, ""},
		{"release", &debug.BuildInfo{Main: debug.Module{Version: "v1.2.3"}}, "v1.2.3"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := buildVersion(c.info); got != c.want {
				t.Fatalf("buildVersion = %q, want %q", got, c.want)
			}
		})
	}
}

// TestUnconfiguredGaugesExist proves the gauge names are exposed before any
// component registers a provider, so a scrape never has to guess.
func TestUnconfiguredGaugesExist(t *testing.T) {
	p := newTestProvider(t, Config{})
	for _, name := range []string{
		"relay_storage_objects", "relay_storage_variants", "relay_storage_bytes",
		"relay_storage_capacity_bytes", "relay_storage_evictions_total",
		"relay_storage_evicted_bytes_total", "relay_prefetch_leases",
		"relay_prefetch_running", "relay_prefetch_backoff",
		"relay_active_oldest_age_seconds",
	} {
		m := metricFor(t, p, name, map[string]string{})
		var got float64
		if m.GetGauge() != nil {
			got = m.GetGauge().GetValue()
		} else {
			got = m.GetCounter().GetValue()
		}
		if got != 0 {
			t.Errorf("%s = %v, want 0", name, got)
		}
	}
}

// TestGaugeReadsProviderOnScrape proves the observable instruments poll the
// registered reader instead of caching a value.
func TestGaugeReadsProviderOnScrape(t *testing.T) {
	p := newTestProvider(t, Config{})

	var mu sync.Mutex
	calls := 0
	objects := int64(1)
	p.SetStoreSnapshotProvider(func() StoreSnapshot {
		mu.Lock()
		calls++
		mu.Unlock()
		return StoreSnapshot{Objects: objects}
	})

	if got := metricFor(t, p, "relay_storage_objects", map[string]string{}).GetGauge().GetValue(); got != 1 {
		t.Fatalf("first scrape objects = %v", got)
	}

	mu.Lock()
	objects = 42
	mu.Unlock()
	if got := metricFor(t, p, "relay_storage_objects", map[string]string{}).GetGauge().GetValue(); got != 42 {
		t.Fatalf("second scrape objects = %v", got)
	}

	mu.Lock()
	defer mu.Unlock()
	if calls == 0 {
		t.Fatal("gauge provider was never called")
	}
}

// TestPanickingProviderDoesNotFailScrape keeps one broken component from
// turning a healthy relay into an unscrapable one, and keeps every family it
// feeds present with a consistent zero snapshot instead of dropping the series.
func TestPanickingProviderDoesNotFailScrape(t *testing.T) {
	p := newTestProvider(t, Config{})
	p.SetStoreSnapshotProvider(func() StoreSnapshot { panic("boom") })
	p.SetPrefetchSnapshotProvider(func() PrefetchSnapshot { panic("boom") })
	p.SetActiveSnapshotProvider(func() ActiveSnapshot { panic("boom") })

	if _, err := p.registry.Gather(); err != nil {
		t.Fatalf("gather after provider panic: %v", err)
	}
	for _, name := range []string{
		"relay_storage_objects", "relay_storage_variants", "relay_storage_bytes",
		"relay_storage_capacity_bytes", "relay_storage_evictions_total",
		"relay_storage_evicted_bytes_total", "relay_prefetch_leases",
		"relay_prefetch_running", "relay_prefetch_backoff",
		"relay_active_oldest_age_seconds",
	} {
		m := metricFor(t, p, name, map[string]string{})
		var got float64
		if m.GetGauge() != nil {
			got = m.GetGauge().GetValue()
		} else {
			got = m.GetCounter().GetValue()
		}
		if got != 0 {
			t.Errorf("%s after provider panic = %v, want 0", name, got)
		}
	}
}

// TestShutdownIsIdempotent covers the second Server.Close: the SDK reports
// ErrReaderShutdown for a repeated call, which is not an error to log.
func TestShutdownIsIdempotent(t *testing.T) {
	p, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Shutdown(context.Background()); err != nil {
		t.Fatalf("first Shutdown: %v", err)
	}
	if err := p.Shutdown(context.Background()); err != nil {
		t.Fatalf("second Shutdown: %v", err)
	}
}

// TestResourceVersionContract covers the injectable half of the build-info
// read: a version is attached only when one exists.
func TestResourceVersionContract(t *testing.T) {
	with, err := resourceWithVersion("v1.2.3")
	if err != nil {
		t.Fatal(err)
	}
	if got := attributeValue(t, with, "service.name"); got != serviceName {
		t.Fatalf("service.name = %q", got)
	}
	if got := attributeValue(t, with, "service.version"); got != "v1.2.3" {
		t.Fatalf("service.version = %q", got)
	}

	without, err := resourceWithVersion("")
	if err != nil {
		t.Fatal(err)
	}
	if got := attributeValue(t, without, "service.name"); got != serviceName {
		t.Fatalf("service.name = %q", got)
	}
	set := without.Set()
	if _, ok := set.Value(attribute.Key("service.version")); ok {
		t.Fatal("empty version produced a service.version attribute")
	}
}

func attributeValue(t *testing.T, res *resource.Resource, key string) string {
	t.Helper()
	value, ok := res.Set().Value(attribute.Key(key))
	if !ok {
		t.Fatalf("resource attribute %q missing", key)
	}
	return value.AsString()
}

// TestInvalidEnumsAreDropped is the cardinality guard: an arbitrary string must
// never become a label.
func TestInvalidEnumsAreDropped(t *testing.T) {
	p := newTestProvider(t, Config{})
	p.RecordRequest("x", Outcome("evil"), 1, time.Millisecond)
	p.RecordFallback("x", Reason("evil"))
	p.RecordUpstreamBytes(Source("evil"), "x", 1)
	p.RecordUpstreamStall(StallReason("evil"))
	p.ObserveRun(PrefetchKind("evil"), PrefetchResult("evil"), time.Millisecond)
	p.ObserveRefusal(PrefetchKind("evil"))

	mfs, err := p.registry.Gather()
	if err != nil {
		t.Fatal(err)
	}
	for _, mf := range mfs {
		switch mf.GetName() {
		case "relay_requests_total", "relay_cache_fallback_total",
			"relay_upstream_bytes_total", "relay_upstream_stalls_total", "relay_prefetch_runs_total",
			"relay_prefetch_refusals_total":
			if len(mf.GetMetric()) != 0 {
				t.Errorf("%s recorded an invalid enum: %v", mf.GetName(), mf.GetMetric())
			}
		}
	}
}

// TestProviderNilSafety keeps a failed telemetry setup off the proxy path.
func TestProviderNilSafety(t *testing.T) {
	var p *Provider
	p.RecordRequest("x", OutcomeHit, 1, time.Millisecond)
	p.RecordFallback("x", ReasonStorageError)
	p.RecordUpstreamBytes(SourceProxy, "x", 1)
	p.RecordUpstreamStall(StallLowProgress)
	p.ObserveRun(PrefetchKindNormal, PrefetchResultSuccess, time.Millisecond)
	p.ObserveRefusal(PrefetchKindNormal)
	p.SetStoreSnapshotProvider(func() StoreSnapshot { return StoreSnapshot{} })
	p.SetPrefetchSnapshotProvider(func() PrefetchSnapshot { return PrefetchSnapshot{} })
	p.SetActiveSnapshotProvider(func() ActiveSnapshot { return ActiveSnapshot{} })
	if err := p.Shutdown(context.Background()); err != nil {
		t.Fatalf("nil Shutdown: %v", err)
	}

	if h := p.MetricsHandler(); h == nil {
		t.Fatal("nil MetricsHandler returned nil")
	}
}
