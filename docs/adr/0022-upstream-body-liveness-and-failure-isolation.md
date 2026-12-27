# ADR 0022 — Upstream body liveness and active-assembly failure isolation

- **Status:** accepted and implemented in code/tests (2026-12-27); no deployment is claimed
- **Date:** 2026-12-27

## Context

The relay deliberately has no `http.Client.Timeout`: a total timeout cuts a
large, healthy download in half. The existing connect, TLS and response-header
timeouts stop protecting the exchange once headers arrive. A peer can then send
a valid `200`, trickle bytes indefinitely, or stop in the middle of a body while
holding a client response, an active assembly, its scratch space and other
readers waiting on that assembly.

A single whole-body deadline is not a replacement. Backpressure from a slow
client is normal, a large object may legitimately take hours, and the active
cache can detach the upstream lifetime from the client that seeded it. Liveness
must therefore measure upstream reads and assembly age separately, and failure
must not turn into an extra full-GET retry that amplifies a sick upstream.

## Decision

### 1. One body watchdog at the shared upstream seam

`Server.upstreamTransport()` wraps the selected fixed or policy transport with
byte telemetry first and the body watchdog second. The watchdog is consequently
the outermost response-body wrapper and works with telemetry disabled. Ordinary
cache and raw `ReverseProxy` exchanges, active seeds, adapter-issued Range
requests and prefetch exchanges all pass through this seam. The manifest
watcher's independent HTTP client remains unchanged. `fixedTransport` and
`policyTransport` keep their existing route-selection identity.

The watchdog never imposes a whole-request or whole-body duration. Its settings
are:

| key | environment | default | non-positive rule |
|---|---|---|---|
| `upstream.read_idle_timeout` | `UPSTREAM_READ_IDLE_TIMEOUT` | `10s` | `<= 0` selects the default |
| `upstream.low_progress_window` | `UPSTREAM_LOW_PROGRESS_WINDOW` | `60s` | `<= 0` selects the default |
| `upstream.low_progress_min_bytes` | `UPSTREAM_LOW_PROGRESS_MIN_BYTES` | `524288` (512 KiB) | `< 0` disables low-progress detection; `0` selects the default |

These settings are read at startup. They bound response-body progress only;
dial, TLS and response-header timeouts retain their existing meanings.

### 2. Pending reads, not wall-clock response age

The read-idle timer is armed only around an actual pending `Body.Read`. If that
call does not return for the read-idle timeout, the watchdog atomically records
`UpstreamStallError{Reason: "read_idle"}`, closes the underlying body and wakes
the reader. The error supports `errors.Is`/`errors.As` and does not wrap
`context.Canceled` or `context.DeadlineExceeded`.

Low progress accumulates only time spent inside actual pending `Body.Read`
calls. Every inter-Read interval pauses the accounting, whatever its length, so
client backpressure never contributes. When accumulated demand time reaches a
full window below the byte threshold, the next Read return produces
`Reason: "low_progress"`; reaching the threshold resets both counters. There is
no independent wall-clock progress timer and no verdict without a pending Read.
A continuous reader therefore detects a one-byte drip, while immediately
answered upstream reads separated by slow client consumption never stall.

`Read` and `Close` are concurrency-safe. `Close` is idempotent, disarms timers,
closes the underlying body to release a pending read and records no stall. A
client cancellation likewise creates no stall. A racing read that returns bytes
after a watchdog abort has those bytes discarded rather than delivered as
normal data. One body has one stall transition, one metric observation and one
log line; layered cache/active readers do not multiply them.

### 3. A stall is terminal for an assembly, not a retry reason

A watchdog stall is excluded from `activeRangeFallbackEligible`: it cannot
trigger the hole-fill complete GET. Ordinary network read errors retain that
existing fallback. `activeSource.terminal` and `failActiveDelivery` classify a
stall before cancellation filters, so it reaches `Entry.Fail`, removes the key
and wakes initialization waiters immediately.

The ordinary `streamAndStore` contract is unchanged after headers have been
sent: already-written client bytes are not rolled back, the delivery is
incomplete, its storage outcome is false, and neither a body publication nor a
URL variant is committed. An incomplete active body likewise publishes nothing.

### 4. Active assemblies have an absolute deadline and controlled abort

`cache.active_max_age` / `CACHE_ACTIVE_MAX_AGE` defaults to six hours and must be
positive when explicitly configured. `activecache.Manager.Config.MaxAge` is
independent of idle timeout. The reaper aborts an over-age unfinished entry even
when `refs > 0`: it fails the entry, removes it from `byKey`, wakes waiters,
closes the `PassiveCache` to stop scheduler and already-handed-off upstream
readers, then closes the adapter's still-pending source. Both closes run outside
the entry lock and are shared with retirement through a once, so Fail/reap/Close
races do not duplicate them. `PassiveCache.Close` does not close Cache or Store.

This is controlled abort, not early retirement. Existing readers keep their
scratch file and descriptors until references drain; the scratch is not
reclaimed early, capacity accounting remains reference-safe, and
`Manager.Close` still stops the active manager before draining detached work and
closing the hash store. Existing `Entry.Fail` call sites keep their semantics.

`Manager.Snapshot` returns only sorted `byKey` entries that remain acquireable
and unfinished, with in-memory key, creation time/age, declared size, state and
reference count, never response headers. Published or failed residual readers
are excluded. `Manager.Fail(key, err) bool` provides the same controlled abort
for operations and returns false when the key is absent. Oldest-age telemetry
uses the same snapshot and derives age from `Entry.created`, not `StalledTime`.

### 5. JWT operations without exposing credentials or keys in URLs

Two exact paths join the reserved control-plane root and reuse `guard.Wrap`:

- `GET /.mirror-relay/active` returns `{ "entries": [...] }`;
- `POST /.mirror-relay/active/fail` accepts only strict JSON `{"key":"..."}`.

The fail body is limited to 64 KiB, rejects unknown fields, trailing values and
an empty key, and returns `{ "ok": true }` on success. An absent key is `404`, a
disabled manager is `503`, and a wrong method is `405` with `Allow`. Responses
are `no-store`. Keys stay in the JSON body and response snapshot, never in the
request URL or logs. Trailing-slash, deeper and case variants remain local
`404`s under the reserved root, and no `Authorization` header is forwarded. No
edge-pool write endpoint is added.

### 6. Telemetry grows from 17 to 19 instruments

The fixed contract adds:

- `relay.upstream.stalls` → `relay_upstream_stalls_total`, a counter whose only
  label is `reason=read_idle|low_progress`; other reason values are dropped;
- `relay.active.oldest.age` → `relay_active_oldest_age_seconds`, an unlabeled
  gauge read from the active manager's memory-only snapshot.

Provider methods remain nil-safe. A snapshot-provider panic yields a present
zero gauge and does not affect scraping or proxying. No URL, digest, key, IP or
client label is introduced.

## P2 boundary

A later P2 may add upstream quarantine. The proposed rule is two failures in
five minutes causing a fifteen-minute quarantine, but **P1 implements no failure
window, quarantine state or routing change**. P1 only detects body stalls,
isolates their existing delivery/assembly failures, bounds active assembly age
and exposes the local operations/telemetry surface.

## Consequences

Healthy long downloads and slow clients continue without a total deadline. A
body that stops making progress now releases its request and shared assembly
instead of waiting forever. Operators can inspect and abort a live assembly
without placing keys in URLs or metrics. The changes are process-local; nothing
is persisted to the hash store or shared bucket as liveness state, and no
production deployment or operational rollout is asserted by this ADR.
