// Package telemetry owns the relay's OpenTelemetry metrics: the instruments,
// the Prometheus exporter and the authenticated scrape endpoint.
//
// It deliberately builds its own MeterProvider over a private Prometheus
// registry instead of the global one: the relay is a library of components that
// tests construct side by side, and a global provider would leak instruments
// between them and between test cases.
package telemetry

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"fmt"
	"net/http"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/otlptranslator"
	"go.opentelemetry.io/otel/attribute"
	otelprom "go.opentelemetry.io/otel/exporters/prometheus"
	"go.opentelemetry.io/otel/metric"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
)

// internalPrefix is the relay's control-plane prefix; the metrics route is the
// only one on it with a bearer token instead of the JWT guard.
const internalPrefix = "/.mirror-relay"

// MetricsPath is where the Prometheus scrape endpoint lives. It is a fixed
// route on the existing HTTPS listener: telemetry never opens one of its own.
const MetricsPath = internalPrefix + MetricsSubpath

// MetricsSubpath is MetricsPath relative to the /.mirror-relay subrouter.
const MetricsSubpath = "/metrics"

// serviceName is the fixed service.name every relay reports.
const serviceName = "mirror-relay"

// instrumentationName scopes the instruments. It never reaches a Prometheus
// label: the exporter is configured with WithoutScopeInfo.
const instrumentationName = "github.com/mirror-db/mirror-db/tools/relay/telemetry"

// Instrument names, in OpenTelemetry form. The Prometheus exporter translates
// them (dots to underscores, unit and counter suffixes); the tests pin the
// translated names.
const (
	metricRequests            = "relay.requests"
	metricResponseBytes       = "relay.response.bytes"
	metricRequestDuration     = "relay.request.duration"
	metricUpstreamBytes       = "relay.upstream.bytes"
	metricUpstreamStalls      = "relay.upstream.stalls"
	metricActiveOldestAge     = "relay.active.oldest.age"
	metricCacheFallback       = "relay.cache.fallback"
	metricStorageObjects      = "relay.storage.objects"
	metricStorageVariants     = "relay.storage.variants"
	metricStorageBytes        = "relay.storage.bytes"
	metricStorageCapacity     = "relay.storage.capacity"
	metricStorageEvictions    = "relay.storage.evictions"
	metricStorageEvictedBytes = "relay.storage.evicted.bytes"
	metricPrefetchLeases      = "relay.prefetch.leases"
	metricPrefetchRunning     = "relay.prefetch.running"
	metricPrefetchBackoff     = "relay.prefetch.backoff"
	metricPrefetchRuns        = "relay.prefetch.runs"
	metricPrefetchRefusals    = "relay.prefetch.refusals"
	metricPrefetchRunDuration = "relay.prefetch.run.duration"
)

// Bucket boundaries are part of the metric contract: a dashboard query written
// against them must not silently change meaning.
var (
	requestDurationBuckets = []float64{0.01, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60, 120}
	prefetchRunBuckets     = []float64{0.1, 0.5, 1, 2.5, 5, 10, 30, 60}
)

// StoreSnapshot is the content store's state at scrape time. It is a plain
// value: the provider that produces it does the reading, and the telemetry
// package never touches the disk or the bucket itself.
type StoreSnapshot struct {
	Objects      int64
	Variants     int64
	Bytes        int64
	Capacity     int64
	Evictions    int64
	EvictedBytes int64
}

// PrefetchSnapshot is the background scheduler's state at scrape time.
type PrefetchSnapshot struct {
	Leases  int64
	Running int64
	Backoff int64
}

// Config configures a Provider.
type Config struct {
	// Token protects the scrape endpoint. It is trimmed; an empty result means
	// the endpoint is not configured and answers a local 404.
	Token string
	// Registry is the Prometheus registry to register into. Nil creates a
	// private registry, which is what production uses.
	Registry *prometheus.Registry
}

// Provider holds the relay's instruments, exporter and scrape handler. A nil
// *Provider is usable: every observation is a no-op, so a server whose
// telemetry failed to start keeps proxying.
type Provider struct {
	registry      *prometheus.Registry
	meterProvider *sdkmetric.MeterProvider
	handler       *metricsHandler
	token         string
	configured    bool

	inst instruments

	mu         sync.RWMutex
	storeFn    func() StoreSnapshot
	prefetchFn func() PrefetchSnapshot
	activeFn   func() ActiveSnapshot

	// shutdownOnce makes Close idempotent: the SDK rejects a second reader
	// shutdown, and a repeated Server.Close must stay silent rather than print
	// a pseudo-error. The first result is saved and returned again.
	shutdownOnce sync.Once
	shutdownErr  error
}

// instruments is the complete set the relay reports. One struct keeps creation
// failure atomic: New either builds every instrument or returns no provider.
type instruments struct {
	requests            metric.Int64Counter
	responseBytes       metric.Int64Counter
	requestDuration     metric.Float64Histogram
	upstreamBytes       metric.Int64Counter
	upstreamStalls      metric.Int64Counter
	cacheFallback       metric.Int64Counter
	prefetchRuns        metric.Int64Counter
	prefetchRefusals    metric.Int64Counter
	prefetchRunDuration metric.Float64Histogram
}

// New builds the MeterProvider, registers the exporter on a private registry
// and creates every instrument. A failure here disables telemetry; the caller
// logs it and keeps serving.
func New(cfg Config) (*Provider, error) {
	registry := cfg.Registry
	if registry == nil {
		registry = prometheus.NewRegistry()
	}

	exporter, err := otelprom.New(
		otelprom.WithRegisterer(registry),
		// Explicit, not inherited from a global validation scheme: dots are
		// escaped to underscores and unit/counter suffixes are appended.
		otelprom.WithTranslationStrategy(otlptranslator.UnderscoreEscapingWithSuffixes),
		// No otel_scope_name / otel_scope_version labels on every series.
		otelprom.WithoutScopeInfo(),
	)
	if err != nil {
		return nil, fmt.Errorf("prometheus exporter: %w", err)
	}

	res, err := newResource()
	if err != nil {
		return nil, fmt.Errorf("telemetry resource: %w", err)
	}

	mp := sdkmetric.NewMeterProvider(
		sdkmetric.WithReader(exporter),
		sdkmetric.WithResource(res),
	)

	p := &Provider{
		registry:      registry,
		meterProvider: mp,
		token:         strings.TrimSpace(cfg.Token),
	}
	p.configured = p.token != ""
	p.handler = newMetricsHandler(p, registry)

	inst, err := newInstruments(mp.Meter(instrumentationName), p.storeValues, p.prefetchValues, p.activeValues)
	if err != nil {
		// Nothing has been registered yet that could outlive this provider;
		// shut the reader down so its goroutine does not linger.
		_ = mp.Shutdown(context.Background())
		return nil, fmt.Errorf("telemetry instruments: %w", err)
	}
	p.inst = inst

	return p, nil
}

// newInstruments creates the complete instrument set. The snapshot functions
// are the observable-gauge callbacks' only data source.
func newInstruments(
	meter metric.Meter,
	store func() (StoreSnapshot, bool),
	prefetch func() (PrefetchSnapshot, bool),
	active func() (ActiveSnapshot, bool),
) (instruments, error) {
	var (
		ins instruments
		err error
	)

	if ins.requests, err = meter.Int64Counter(metricRequests,
		metric.WithDescription("Relay requests, by mirror and outcome.")); err != nil {
		return instruments{}, err
	}
	if ins.responseBytes, err = meter.Int64Counter(metricResponseBytes,
		metric.WithUnit("By"),
		metric.WithDescription("Response body bytes delivered, by mirror and outcome.")); err != nil {
		return instruments{}, err
	}
	if ins.requestDuration, err = meter.Float64Histogram(metricRequestDuration,
		metric.WithUnit("s"),
		metric.WithDescription("Handler duration from arrival to return, by mirror."),
		metric.WithExplicitBucketBoundaries(requestDurationBuckets...)); err != nil {
		return instruments{}, err
	}
	if ins.upstreamBytes, err = meter.Int64Counter(metricUpstreamBytes,
		metric.WithUnit("By"),
		metric.WithDescription("Body bytes actually read from upstream, by source.")); err != nil {
		return instruments{}, err
	}
	if ins.upstreamStalls, err = meter.Int64Counter(metricUpstreamStalls,
		metric.WithDescription("Upstream response bodies aborted by the liveness watchdog, by reason.")); err != nil {
		return instruments{}, err
	}
	if _, err = meter.Int64ObservableGauge(metricActiveOldestAge,
		metric.WithUnit("s"),
		metric.WithDescription("Age of the oldest acquireable unfinished active assembly."),
		metric.WithInt64Callback(func(_ context.Context, o metric.Int64Observer) error {
			if snap, ok := active(); ok {
				age := max(snap.OldestAge, time.Duration(0))
				o.Observe(int64(age / time.Second))
			}
			return nil
		})); err != nil {
		return instruments{}, err
	}
	if ins.cacheFallback, err = meter.Int64Counter(metricCacheFallback,
		metric.WithDescription("Cache decisions that fell back to the upstream path.")); err != nil {
		return instruments{}, err
	}

	if _, err = meter.Int64ObservableGauge(metricStorageObjects,
		metric.WithDescription("Bodies currently retained in the content store."),
		metric.WithInt64Callback(func(_ context.Context, o metric.Int64Observer) error {
			if snap, ok := store(); ok {
				o.Observe(snap.Objects)
			}
			return nil
		})); err != nil {
		return instruments{}, err
	}
	if _, err = meter.Int64ObservableGauge(metricStorageVariants,
		metric.WithDescription("URL variants currently retained in the content store."),
		metric.WithInt64Callback(func(_ context.Context, o metric.Int64Observer) error {
			if snap, ok := store(); ok {
				o.Observe(snap.Variants)
			}
			return nil
		})); err != nil {
		return instruments{}, err
	}
	if _, err = meter.Int64ObservableGauge(metricStorageBytes,
		metric.WithUnit("By"),
		metric.WithDescription("Body bytes currently retained in the content store."),
		metric.WithInt64Callback(func(_ context.Context, o metric.Int64Observer) error {
			if snap, ok := store(); ok {
				o.Observe(snap.Bytes)
			}
			return nil
		})); err != nil {
		return instruments{}, err
	}
	if _, err = meter.Int64ObservableGauge(metricStorageCapacity,
		metric.WithUnit("By"),
		metric.WithDescription("Configured per-body LRU budget (cache.max_size)."),
		metric.WithInt64Callback(func(_ context.Context, o metric.Int64Observer) error {
			if snap, ok := store(); ok {
				o.Observe(snap.Capacity)
			}
			return nil
		})); err != nil {
		return instruments{}, err
	}
	if _, err = meter.Int64ObservableCounter(metricStorageEvictions,
		metric.WithDescription("Bodies evicted from the content store since start."),
		metric.WithInt64Callback(func(_ context.Context, o metric.Int64Observer) error {
			if snap, ok := store(); ok {
				o.Observe(snap.Evictions)
			}
			return nil
		})); err != nil {
		return instruments{}, err
	}
	if _, err = meter.Int64ObservableCounter(metricStorageEvictedBytes,
		metric.WithUnit("By"),
		metric.WithDescription("Body bytes evicted from the content store since start."),
		metric.WithInt64Callback(func(_ context.Context, o metric.Int64Observer) error {
			if snap, ok := store(); ok {
				o.Observe(snap.EvictedBytes)
			}
			return nil
		})); err != nil {
		return instruments{}, err
	}

	if _, err = meter.Int64ObservableGauge(metricPrefetchLeases,
		metric.WithDescription("Prefetch leases currently held."),
		metric.WithInt64Callback(func(_ context.Context, o metric.Int64Observer) error {
			if snap, ok := prefetch(); ok {
				o.Observe(snap.Leases)
			}
			return nil
		})); err != nil {
		return instruments{}, err
	}
	if _, err = meter.Int64ObservableGauge(metricPrefetchRunning,
		metric.WithDescription("Prefetch refreshes currently running."),
		metric.WithInt64Callback(func(_ context.Context, o metric.Int64Observer) error {
			if snap, ok := prefetch(); ok {
				o.Observe(snap.Running)
			}
			return nil
		})); err != nil {
		return instruments{}, err
	}
	if _, err = meter.Int64ObservableGauge(metricPrefetchBackoff,
		metric.WithDescription("Prefetch leases currently backing off after a failure."),
		metric.WithInt64Callback(func(_ context.Context, o metric.Int64Observer) error {
			if snap, ok := prefetch(); ok {
				o.Observe(snap.Backoff)
			}
			return nil
		})); err != nil {
		return instruments{}, err
	}

	if ins.prefetchRuns, err = meter.Int64Counter(metricPrefetchRuns,
		metric.WithDescription("Completed background refreshes, by kind and result.")); err != nil {
		return instruments{}, err
	}
	if ins.prefetchRefusals, err = meter.Int64Counter(metricPrefetchRefusals,
		metric.WithDescription("Prefetch leases refused, by kind.")); err != nil {
		return instruments{}, err
	}
	if ins.prefetchRunDuration, err = meter.Float64Histogram(metricPrefetchRunDuration,
		metric.WithUnit("s"),
		metric.WithDescription("Background refresh duration, by kind."),
		metric.WithExplicitBucketBoundaries(prefetchRunBuckets...)); err != nil {
		return instruments{}, err
	}

	return ins, nil
}

// newResource reports the fixed service identity. A build version is attached
// only when the Go build info actually carries one; there is no ldflags path.
func newResource() (*resource.Resource, error) {
	info, _ := debug.ReadBuildInfo()
	return resourceWithVersion(buildVersion(info))
}

// resourceWithVersion builds the resource for an explicit version. It is the
// testable half of newResource: version is attached only when non-empty, so a
// binary without build information omits service.version instead of emitting
// an empty attribute.
func resourceWithVersion(version string) (*resource.Resource, error) {
	attrs := []attribute.KeyValue{semconv.ServiceName(serviceName)}
	if version != "" {
		attrs = append(attrs, semconv.ServiceVersion(version))
	}
	return resource.Merge(
		resource.Default(),
		resource.NewWithAttributes(semconv.SchemaURL, attrs...),
	)
}

// buildVersion extracts a usable version from build info. Test binaries and
// `go run` report "(devel)", which is not a version, so the attribute is
// omitted instead of publishing noise.
func buildVersion(info *debug.BuildInfo) string {
	if info == nil {
		return ""
	}
	v := strings.TrimSpace(info.Main.Version)
	if v == "" || v == "(devel)" {
		return ""
	}
	return v
}

// MetricsHandler returns the authenticated scrape handler. The receiver may be
// nil: an unconfigured relay still answers the route locally with 404.
func (p *Provider) MetricsHandler() http.Handler {
	if p == nil {
		return http.HandlerFunc(serveNotConfigured)
	}
	return p.handler
}

// Shutdown flushes and stops the MeterProvider. A failure is the caller's to
// log; it must never affect the proxy. Calling it more than once returns the
// same result instead of the SDK's reader-is-shutdown pseudo-error.
func (p *Provider) Shutdown(ctx context.Context) error {
	if p == nil {
		return nil
	}
	p.shutdownOnce.Do(func() {
		p.shutdownErr = p.meterProvider.Shutdown(ctx)
	})
	return p.shutdownErr
}

// SetStoreSnapshotProvider registers the reader the storage gauges poll during
// a scrape. It is called once at startup and may be replaced in tests. Nil
// clears it, which reports zeros.
func (p *Provider) SetStoreSnapshotProvider(fn func() StoreSnapshot) {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.storeFn = fn
	p.mu.Unlock()
}

// SetPrefetchSnapshotProvider registers the reader the prefetch gauges poll.
func (p *Provider) SetPrefetchSnapshotProvider(fn func() PrefetchSnapshot) {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.prefetchFn = fn
	p.mu.Unlock()
}

// SetActiveSnapshotProvider registers the reader the active-age gauge polls.
func (p *Provider) SetActiveSnapshotProvider(fn func() ActiveSnapshot) {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.activeFn = fn
	p.mu.Unlock()
}

// storeValues calls the registered provider. No provider reports zeros so the
// gauge names exist before the cache is opened. A panicking provider also
// reports zeros: one broken component must not drop a whole family from the
// scrape, and every gauge reading it must see the same consistent snapshot.
func (p *Provider) storeValues() (snap StoreSnapshot, ok bool) {
	p.mu.RLock()
	fn := p.storeFn
	p.mu.RUnlock()
	if fn == nil {
		return StoreSnapshot{}, true
	}
	defer func() {
		if recover() != nil {
			snap, ok = StoreSnapshot{}, true
		}
	}()
	return fn(), true
}

// prefetchValues mirrors storeValues for the scheduler.
func (p *Provider) prefetchValues() (snap PrefetchSnapshot, ok bool) {
	p.mu.RLock()
	fn := p.prefetchFn
	p.mu.RUnlock()
	if fn == nil {
		return PrefetchSnapshot{}, true
	}
	defer func() {
		if recover() != nil {
			snap, ok = PrefetchSnapshot{}, true
		}
	}()
	return fn(), true
}

// activeValues mirrors storeValues for the active manager. A panic reports a
// present zero gauge and never escapes into a scrape or a proxy request.
func (p *Provider) activeValues() (snap ActiveSnapshot, ok bool) {
	p.mu.RLock()
	fn := p.activeFn
	p.mu.RUnlock()
	if fn == nil {
		return ActiveSnapshot{}, true
	}
	defer func() {
		if recover() != nil {
			snap, ok = ActiveSnapshot{}, true
		}
	}()
	return fn(), true
}

// RecordRequest accounts for exactly one settled request. The recorder calls
// it once per request, so the three request-scoped instruments stay consistent
// with each other.
func (p *Provider) RecordRequest(mirror string, outcome Outcome, bodyBytes int64, duration time.Duration) {
	if p == nil || !outcome.valid() {
		return
	}
	if bodyBytes < 0 {
		bodyBytes = 0
	}
	if duration < 0 {
		duration = 0
	}

	reqAttrs := metric.WithAttributes(
		attribute.String("mirror", mirror),
		attribute.String("outcome", string(outcome)),
	)
	ctx := context.Background()
	p.inst.requests.Add(ctx, 1, reqAttrs)
	p.inst.responseBytes.Add(ctx, bodyBytes, reqAttrs)
	p.inst.requestDuration.Record(ctx, duration.Seconds(),
		metric.WithAttributes(attribute.String("mirror", mirror)))
}

// RecordFallback counts one fall back to the ordinary upstream path.
func (p *Provider) RecordFallback(mirror string, reason Reason) {
	if p == nil || !reason.valid() {
		return
	}
	p.inst.cacheFallback.Add(context.Background(), 1, metric.WithAttributes(
		attribute.String("mirror", mirror),
		attribute.String("reason", string(reason)),
	))
}

// RecordUpstreamBytes counts bytes actually read from an upstream response
// body. A manifest fetch has no mirror: it is not scoped to one mount.
func (p *Provider) RecordUpstreamBytes(source Source, mirror string, n int64) {
	if p == nil || !source.valid() || n <= 0 {
		return
	}
	attrs := []attribute.KeyValue{attribute.String("source", string(source))}
	if source != SourceManifest {
		attrs = append(attrs, attribute.String("mirror", mirror))
	}
	p.inst.upstreamBytes.Add(context.Background(), n, metric.WithAttributeSet(attribute.NewSet(attrs...)))
}

// RecordUpstreamStall counts one body aborted by the watchdog. The body owns
// this call at its single state transition, so layered readers cannot multiply
// the event.
func (p *Provider) RecordUpstreamStall(reason StallReason) {
	if p == nil || !reason.valid() {
		return
	}
	p.inst.upstreamStalls.Add(context.Background(), 1, metric.WithAttributes(
		attribute.String("reason", string(reason)),
	))
}

// ObserveRun records one completed background refresh.
func (p *Provider) ObserveRun(kind PrefetchKind, result PrefetchResult, duration time.Duration) {
	if p == nil || !kind.valid() || !result.valid() {
		return
	}
	if duration < 0 {
		duration = 0
	}
	ctx := context.Background()
	kindAttr := attribute.String("kind", string(kind))
	p.inst.prefetchRuns.Add(ctx, 1, metric.WithAttributes(
		kindAttr,
		attribute.String("result", string(result)),
	))
	p.inst.prefetchRunDuration.Record(ctx, duration.Seconds(),
		metric.WithAttributes(kindAttr))
}

// ObserveRefusal records one lease the scheduler refused.
func (p *Provider) ObserveRefusal(kind PrefetchKind) {
	if p == nil || !kind.valid() {
		return
	}
	p.inst.prefetchRefusals.Add(context.Background(), 1, metric.WithAttributes(
		attribute.String("kind", string(kind)),
	))
}

// WrapTransport instruments the upstream exchanges made through base.
func (p *Provider) WrapTransport(base http.RoundTripper) http.RoundTripper {
	if p == nil {
		if base == nil {
			return http.DefaultTransport
		}
		return base
	}
	return NewUpstreamTransport(base, p)
}

// tokenMatches compares a presented bearer token against the configured one
// without leaking length: both sides are hashed first, then compared in
// constant time.
func tokenMatches(expected, presented string) bool {
	want := sha256.Sum256([]byte(expected))
	got := sha256.Sum256([]byte(presented))
	return subtle.ConstantTimeCompare(want[:], got[:]) == 1
}
