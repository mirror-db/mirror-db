# ADR 0023 — Resumable active assembly across edges

- **Status:** accepted and implemented in code/tests (2026-12-27); no deployment is claimed
- **Date:** 2026-12-27
- **Extends:** [ADR 0016](0016-tiered-active-cache-for-immutable-objects.md),
  [ADR 0019](0019-precomputed-adoption-digests.md), and
  [ADR 0022](0022-upstream-body-liveness-and-failure-isolation.md)

## Context

ADR 0016 assembles an immutable object from byte sections, but ADR 0022 makes a
body stall terminal. That prevents a broken upstream from holding an entry
forever, yet it also discards a valid partial assembly after one transient edge
failure. A retry is safe only if the relay can prove that the next response is
the same representation and if it resumes after exactly the bytes already
accepted by the tiered core.

Unbounded replay would create a different failure mode: repeated complete
downloads, retry loops after cancellation, splicing different representations,
and edge selection falling back to DNS after every measured candidate was
excluded. The retry budget, representation proof, edge exclusions, and
publication checks therefore form one contract.

## Decision

### 1. Three attempts per missing section

One section has at most three upstream attempts: its initial pending body or
request, plus two retries. A retry is limited to a recoverable transport
failure: `UpstreamStallError`, `io.ErrUnexpectedEOF` or another premature EOF,
and network reset, timeout, or equivalent `net.Error` failures.

Cancellation, an explicit `Close`, `httpadapter.ErrClosed`,
`engine.ErrNoAvailableEdge`, configuration errors, HTTP statuses, invalid
`Content-Range`, `ErrRepresentationChanged`, unsupported codings, and tiered
range or extent errors are terminal. `ErrNoAvailableEdge` never selects the
engine's DNS fallback. The loop checks its parent context before every attempt;
there is no unbounded retry or retry timer.

Only the final error reaches `notifyingReader`, the delivery terminal path, and
`Entry.Fail`. Intermediate open and read errors stay inside the section state
machine. Exhaustion or a terminal error removes the key and wakes waiters; a
later acquisition can create a fresh entry.

### 2. Cross-response continuation requires representation proof

Continuation after a transport failure requires at least one of:

- a final SHA-256 or SHA-1 expectation held by `activecache.Entry`, whether it
  came from a digest key or `SetExpectation`; or
- exactly one complete, syntactically valid strong `ETag` on the initial
  response.

A weak, missing, repeated, or malformed ETag is not proof. Without a digest
expectation or strong ETag, the first body failure remains terminal as in ADR
0022. A digest authorizes continuation without an ETag, but final adoption
still verifies the content digest. A strong ETag can authorize a URL-keyed entry
without a digest. OCI and APT client-side digest verification is unchanged.

The HTTP adapter receives
`WithExpectedRepresentation(declaredSize, strongETag)` for every active
assembly, including digest-only assemblies. It validates the initial and later
response size or `Content-Range` total, identity coding, `Vary` baseline, and,
when present, the exact strong ETag. `ErrRepresentationChanged` is terminal;
bytes from different representations are never concatenated.

### 3. Resume at the core-delivered offset

The section reader advances its offset only by bytes it actually returns to the
tiered core. After a failure it requests
`ReadSection(sectionStart + delivered, remaining)`.

If an underlying `Read` returns `n > 0` together with a recoverable error, the
reader returns `n, nil`, saves the error, and classifies it on the next `Read`.
The n bytes are neither dropped nor counted twice. If they complete the section,
the reader ends normally and spends no retry. Each new response is strictly
limited to the remaining section length: a short response is premature EOF, and
excess bytes never enter the core.

### 4. Independent attempts and cumulative edge exclusions

Every attempt has its own cancelable context. The section registers an opening
attempt under its mutex before calling the adapter, and installation atomically
turns that opening attempt into the current body. Cancelling the parent, closing
the section reader, or closing the active source cancels both opening and
installed attempts, immediately interrupting an in-flight `RoundTrip` or pending
body `Read` without consuming a retry. A Close racing a saved body error returns
`ErrClosed`, not the old error, so it cannot fail the shared entry. Such
cancellation creates no engine score penalty or quarantine observation.

The watchdog creates a child context for every outbound request. A normal body
Close cancels that child before closing the underlying engine body. The stall
path deliberately uses the opposite order: it closes the underlying body first,
lets the pending engine `Read` return and record its non-cancellation failure,
and only then cancels the child on the watchdog `Read` return path. Low-progress
detection and a read-idle verdict after a successful underlying Read first call
`recordStall`, then `Engine.ReportBodyFailure` for the selected edge, then close
and cancel; this fills the engine's successful-Read attribution gap exactly once.
If timer expiry set the stall before a pending Read returned `(n, nil)`, that
Read return path performs the same single report before cancellation. Non-nil
underlying errors never invoke the reporter, including on the timer path, and
later stalled Reads do not report again. EOF and
terminal read errors cancel after the underlying read has classified them. RoundTrip
errors and nil bodies cancel immediately; all cancellation functions are
idempotent.

The active source registers `engine.WithSelectionObserver`; the shared watchdog
adds its observer at the same transport seam, and the engine composes both. The
source records the edge that produced each response. Only a successful adapter
reader implementing `PendingResponseReader` with `UsedPendingResponse() == true`
inherits the pending initial response's edge; a reader produced by a new
RoundTrip keeps only its own selection. A failed attempt's actual edge is
accumulated with `engine.WithExcludedEdges` for later attempts. Proxy, disguise,
or DNS routes have no selected edge to exclude, but retain the same bounded
retry count.

Each retry emits at most one log line with the next offset, attempt number, and
selected pool/IP when available. It never logs the active key, URL, query, or
adapter error string. No metric label is added.

### 5. Range first; one complete-GET fallback per source

A continuation asks for a Range first. A `200` answering that request is never
treated as a `206`. That one protocol outcome establishes that the origin
ignored Range and may spend the source-wide complete-GET fallback budget. Other
HTTP statuses and representation mismatches do not spend it.

The fallback issues one complete `GET`, streams and discards the prefix, and
returns exactly the requested section. For a legal overlong section, both the
Range and fallback length are the remaining declared extent, not the caller's
original overlong size. Budget reservation checks the attempt context again
while holding the source lock; a cancelled or closed attempt cannot consume the
budget. An active source has at most one such extra complete GET across all its
holes, with no concurrent second fallback.
The pending initial `200` does not consume this budget. Discarded prefix bytes
are bounded by the declared object size. Once a section has delivered bytes and
no Range or fallback budget remains, the entry fails rather than downloading
the whole object repeatedly. The no-proof path retains ADR 0022's exclusion of
stall-triggered complete GETs.

### 6. Publication checks the core extent before opening or adopting

Before `os.Open` and before `Adopt` or `AdoptTrusted`, `entryStore.publish`
compares the core's completed end offset with `Entry.DeclaredSize`. A known
mismatch is a store failure and publishes no hash object or URL variant; the
source never reaches the hash store. `DeclaredSize == -1` retains the existing
unknown-size behavior.

All existing digest checks remain in force. Already-delivered client bytes
cannot be rolled back, but a final read error ends the stream promptly and an
incomplete body or variant is never published.

## Integration and consequences

The active segment can survive transient edge failures without giving up the
ADR 0022 liveness bound, while a sick origin cannot cause unlimited replay.
Edge exclusions are process-local selection state; cached bytes, variant
metadata, telemetry families, and active operations retain their existing
contracts.

The relay consumes the selection/exclusion and representation-validation APIs
from the published `go-cloudflare-fastest-transport v0.4.0` and
`go-tiered-cache v0.0.3` modules. No local `replace` or external `go.work` is
required. Deployment is outside this ADR.
