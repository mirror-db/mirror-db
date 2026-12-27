# ADR 0020 — Telemetry is a public metric contract with its own credential

- **Status:** accepted (2026-12-01); fixes the endpoint, the metric vocabulary and
  the accounting rules before implementation, and keeps OTLP, tracing and process
  collection out of scope. ADR 0022 extends the fixed list from 17 to 19
  instruments with upstream-stall and active-oldest-age measurements (2026-12-27).
- **Date:** 2026-12-01

## Context

An operator runs a relay they cannot see into. The Worker reports what happened at
the edge; the relay reports nothing but log lines, so there is no answer to the
questions its own cache raises: what fraction of requests it served locally, why a
local answer was abandoned for upstream, how much live storage is left before the
LRU starts deleting bodies, and whether prefetch is refreshing anything at all.

The internal endpoints that already exist (`/.mirror-relay/cert-pack`,
`/.mirror-relay/mirrors`, `/.mirror-relay/pool`) are not that surface. They are
control plane: JWT-guarded with the relay's shared secret, consumed by other
relays, and their answer changes a peer's behaviour. A metrics scraper is a
different client — one long-lived credential polled every few seconds, read-only,
indifferent to cluster membership. Sharing the control-plane credential would tie
scrape configuration to that secret and widen what a leaked scrape token can do.

Instrumenting this naively is easy to get wrong in ways that cannot be corrected
later. A label carrying a URL, digest, variant identity, host or client address
makes the series count a function of traffic. Counting background prefetch as
client traffic overstates the mirror and makes the cache look busier than it is.
Measuring what was written instead of what the client accepted overstates
delivery. And a miss's storage verdict does not exist when the response is sent,
because the relay deliberately finishes publication after the handler returns.

## Decision

### 1. One endpoint on the existing listener

`GET|HEAD /.mirror-relay/metrics`, served by a Prometheus exporter built over a
dedicated OpenTelemetry `MeterProvider`. The global provider is never read or
written, and telemetry needs no second listener: the relay already terminates TLS
for every base domain it serves and already has one ACME / cert-pack story, so a
separate listener would add a second TLS configuration, a second firewall rule and
a second way for monitoring to disappear in production.

The dedicated provider keeps enabling metrics from changing what the process
would otherwise export, and keeps a future tracing pipeline from arriving as a
side effect of a scrape endpoint existing. `GET` and `HEAD` are the only methods
Prometheus needs.

### 2. A credential of its own, and absence is a 404

`metrics.token` (`METRICS_TOKEN`) is a long-lived bearer token, separate from
`secret.key` and from the JWT guard. The whole `/.mirror-relay` root is reserved
by the relay on both its HTTPS and its keepHTTP router: the registered endpoints
(`cert-pack`, `mirrors`, `pool`, `active`, `active/fail`, `metrics`) keep their own authentication, and
every other path at that root or below it — a trailing slash, a doubled slash, a
deeper segment or a differently-cased root — is a local `404`. None is ever
forwarded upstream, so a stray internal URL cannot carry its `Authorization`
header into the proxy. With no token configured the exact scrape path also
answers `404` locally. With a token configured, a wrong or missing bearer on the
exact path is `401`, compared in constant time and answering without any metric
content; any other method is `405`.

The separation is about blast radius and rotation. A leaked scrape token reads
aggregates. A leaked control-plane secret forges access to peer relays' cert packs
and manifests. One credential cannot have both sensitivities, and operators
rotate them on different schedules: a scraper's token changes with monitoring
infrastructure, the relay secret changes with the fleet.

Disabled answering `404` rather than `401` states the truth: an unconfigured
deployment has no such endpoint. A `401` would advertise the path and be
indistinguishable from a broken credential during an incident.

### 3. The scrape name is the contract

Metrics are named in OpenTelemetry terms in code, with the unit each family
measures, and the Prometheus exporter converts them with an explicit, standard
suffix rule: a counter gains `_total`; a seconds-denominated duration histogram
or gauge gains `_seconds` (with `_bucket`/`_sum`/`_count` siblings for a
histogram); a family whose unit is bytes gains a `_bytes`
suffix unless its name already ends with `.bytes` (so `relay.storage.capacity`
is scraped as `relay_storage_capacity_bytes`, while `relay.storage.bytes` keeps
its name); every other gauge keeps its name unchanged. Scope information is
dropped (`WithoutScopeInfo`), so no per-scope series appears. `target_info` is
kept, with `service.name=mirror-relay` and `service.version` from
`debug.ReadBuildInfo` when the binary carries it.

Operators write `relay_requests_total` into dashboards and alerts, so the emitted
name, not the Go constant, is the external interface. Exporter defaults have
changed across library versions, and an upgrade that renames a family breaks every
query silently — the failure looks like a quiet relay, not a broken build. A
contract test therefore scrapes the endpoint and asserts the exact family names,
types and label sets, so a dependency bump that changes the wire names fails CI
instead of production.

Dropping scope info removes a dimension that answers nothing: one process has one
meter scope, so a scope label only multiplies series. `target_info` stays because
it is the standard join key from a series to the service that emitted it, and the
build version is the one per-binary dimension worth keeping. The exhaustive name
table, label vocabularies and bucket sets live in
[Relay 遥测](../design/relay-telemetry.md). The original 17-instrument list is
extended by ADR 0022 to 19: `relay.upstream.stalls` is scraped as
`relay_upstream_stalls_total` with only `reason=read_idle|low_progress`, and
`relay.active.oldest.age` is scraped as the unlabeled
`relay_active_oldest_age_seconds`. Invalid stall reasons are dropped. Neither
family carries a URL, key, digest, IP or error-text label.

### 4. Fixed label vocabularies, bounded by design

Labels are limited to `mirror`, `outcome`, `reason`, `source`, `kind` and
`result`. No URL, path, digest, variant identity, host, client address, `ETag` or
error text is ever a label, and this milestone adds no breakdown by content coding,
request range or object-storage alias.

Two vocabularies are closed and defined here, because a dashboard groups by them:

- **Request outcome** — `hit`, `predicted`, `revalidated_304`, `revalidated_200`,
  `miss_stored`, `miss_unstored`, `bypass`, `error`.
- **Cache fallback reason** — `storage_error`, `body_missing`,
  `coding_unacceptable`, `range_transcode`, `ambiguous_variant`,
  `prediction_failed`, `active_refused`, `active_failed`. A normal response-side
  storage prohibition (`no-store`, `private`, `Vary`, an undecodable coding, a
  `Content-Range`) is an ordinary miss, not a fall back, and is never counted.
  `active_refused` is the assembly's own admission decision (capacity, water mark,
  shutdown, an object too large or of unknown size, a range it cannot represent),
  and `active_failed` is an assembly that failed **before** delivery began: an
  adapter that could not start, or a read that produced no response at all. A
  body that started streaming and then broke is a damaged delivery, not a fall
  back. No end-to-end trigger for `active_failed` is known today — the response
  gates that admit an assembly already reject the responses the adapter rejects —
  so the counter is wired and single-owner but has no integration case claiming
  coverage.

`bypass` is the outcome for a resolved request that never consulted the cache: a
`passthrough` policy decision, a relay with no content store (`CACHE_DIR` empty),
and any method other than `GET`/`HEAD`. Those requests are still counted because
they resolved to a mirror and the operator asked what the relay did with them;
they just never produced a cache decision.

The fallback counter is event-scoped, not request-scoped. One request can fall
back more than once for different reasons (for example an unreadable local record,
then a prediction that fails), and each occurrence is one event. No de-duplication
per request is applied; the request's own settlement is counted separately by the
outcome family.

Scope is equally part of the contract: every client request that resolved to a
mirror is counted, whatever its method; a method the cache does not serve is
`bypass`, not an omission. Internal endpoints, the metrics endpoint itself,
`/speedtest`, `/hash-content`, `/relaytest` and any unresolved path are outside the
request and byte families. An upstream `404` or `5xx` is a response, not an
`error`; `error` means no usable response was produced, including a `502` the
relay raised itself.

A label value set is a schema: free-form values turn metrics into a log with an
indexing bill, and unbounded values exhaust the scraper. `revalidated_200`
deliberately does not distinguish a stored from an unstored replacement in this
milestone — the storage half is a separate, deferred fact (see §6), and doubling
the vocabulary before there is data to justify it would freeze a split nobody has
asked for.

### 5. Measure what actually moved

Client bytes are what the `ResponseWriter` accepted — the `n` returned by `Write`
and `ReadFrom` — never `Content-Length`, never an estimate, never headers.
Upstream bytes are what the response body actually delivered. Request duration
ends when the handler completes, so a slow client is included.

A hijacked connection hands the socket to another protocol and is not measured as
mirror traffic. Background prefetch is never client traffic, whatever it fetches.

The socket is the honest denominator. Inferring from `Content-Length` overstates
an aborted transfer and misses a chunked one; counting headers stops being a
measure of content; subtracting nothing for a failed write reports bytes the
client never got. Including slow-read time is deliberate too: a mirror is judged
on how long a client waits for its bytes, not on how much CPU the relay spent
producing them.

### 6. A storage verdict is recorded when it becomes true

`miss_stored` and `miss_unstored` are recorded only after the detached publication
task reaches its conclusion. For an immutable assembly the conclusion is the
shared one: the body published **and** the URL variant written by the request that
owns that commit. Every request that waits on the same assembly — including the
one that seeded it but did not own the commit — settles from that same result, so
`miss_stored` never describes a publication whose variant is missing. Client bytes
and duration are frozen when the handler completes; the client never waits for the
store. `hit`, `bypass` and `error` are recorded immediately.

The handler detaches publication precisely so a client's EOF does not wait for
hashing, adoption or a metadata commit (ADR 0016 §7, ADR 0019). At the moment the
handler returns, the storage answer does not exist yet. Recording a provisional
one and correcting it later would either double-count the request or require a
subtractive series every reader must know to apply, and `sum` over the outcome
family would stop equalling the number of requests. One request, one sample,
written once, keeps that sum exact. The price is lateness: a scrape can trail a
burst by the publication latency, and a very short rate window can under-report
before it catches up. It never reports a request twice.

### 7. Gauges read memory; counters are process-scoped

Storage gauges (objects, variants, bytes, capacity) and prefetch gauges (leases,
running, backoff) are read from in-memory state at scrape time: no bbolt walk, no
object-store request, no scan, and no lock held beyond the owning component's
own — the prefetch scheduler's lock for its numbers. `capacity` is the store's LRU
budget (`cache.max_size`), not filesystem size. Eviction counters count
capacity-LRU removals only, excluding explicit `Delete`, `relay prune` and the
startup reconcile baseline.

ADR 0022's active-oldest-age gauge follows the same memory-only rule. It reads
the active manager's snapshot and computes the maximum age from each acquireable,
unfinished `Entry.created`, excluding published/failed residual readers and never
using `StalledTime`, response headers, scratch files or the store. An absent
manager and a panicking snapshot provider both leave a present zero gauge; the
panic never escapes into a scrape or proxy request. The upstream-stall counter
is process-scoped and is written once at a body watchdog's only stall
transition, not by each layer that observes the resulting error.

A scrape every fifteen seconds must not become the relay's most expensive client,
so monitoring load has to be independent of fleet size and store size. Counters are
process-scoped and reset to zero on restart, never persisted: a relay that shares a
bucket with peers would otherwise report a number describing everyone, and a
persisted counter needs a durability and reconcile story for an unclean stop while
still being wrong after one.

### 8. Out of scope, deliberately

No OTLP exporter, no tracing, no Go/process collector, no external metrics
storage, no alerting or dashboards in this repository, no additional listener, and
no sub-metrics for ranges, transcoding or object-storage aliases.

The first milestone answers "is the relay working, and where does it lose work",
not "profile this process". A process collector ships a second vocabulary with its
own cardinality, and tracing is a different pipeline with a different sampling
decision. Each can arrive later as its own decision, on its own endpoint or its own
provider, without revisiting this contract.

## Consequences

- Dashboards and alerts can be written against fixed series. Renaming a family, a
  label or an outcome value is a breaking change that the contract test catches
  first and that a release note must announce.
- A leaked scrape token reveals aggregate traffic only; control-plane access is
  unaffected. Turning telemetry off is one empty config value, with no listener,
  certificate or firewall change.
- Every request produces exactly one outcome sample, but that sample may appear
  after the response was sent. A short-window rate query can trail a burst; it can
  never double count.
- Series growth is bounded by the product of a fixed vocabulary and the number of
  mirrors. Adding a mirror grows the request families by a constant; adding an
  outcome value grows every family that carries it, which is why the vocabulary is
  closed here.
- Serving is unchanged whether telemetry is on or off: no response byte, status,
  header or timing decision depends on a measurement, and a failed collection is a
  failed scrape, not a failed request.
- `target_info` carries only service name and version, so a binary without build
  information omits the `service.version` attribute rather than failing the scrape.

## Alternatives considered

- *Reuse the JWT guard and `secret.key`.* Rejected: scrape configuration would
  need a cluster secret, rotation would break scraping, and a monitoring token
  would carry control-plane authority.
- *Serve metrics unauthenticated (or on loopback only).* Rejected: the relay is
  publicly reachable, so anonymous counters are free reconnaissance on cache
  contents and traffic volume, and an open endpoint is a cheap amplifier. Loopback
  only is not reachable by a scraper in another host or namespace, which is where
  it normally lives.
- *A separate metrics listener with its own TLS.* Rejected: a second certificate
  story, a second firewall rule and a second monitoring path to lose, for no
  property the existing listener lacks.
- *Push over OTLP instead of scrape.* Rejected: it needs a collector endpoint plus
  retry and buffering state inside the relay, and would pull the first milestone
  into pipeline design. Pull is what the operators' Prometheus and
  VictoriaMetrics already do.
- *Emit raw OpenTelemetry names and normalise in queries.* Rejected: it puts
  `relay.requests` and `relay_requests_total` in the same dashboard vocabulary and
  makes the exporter's naming an implicit contract with no test on it.
- *Record the outcome at handler return and correct the storage half later.*
  Rejected: two series per request, a `sum` that only works if the reader knows the
  rule, and a verdict that changes after the fact cannot be joined to the request it
  describes.
- *Persist counters across restarts.* Rejected: needs durability and reconcile
  after an unclean stop, and a count carried into a binary whose meaning changed is
  worse than a zero.
- *Label by URL, digest or variant for debugging.* Rejected: unbounded cardinality
  and a second, unindexed copy of request history inside the metrics system.
- *Count `Content-Length` as client bytes.* Rejected: wrong for an aborted or
  filtered transfer, absent for chunked responses, and it measures intent rather
  than delivery.
