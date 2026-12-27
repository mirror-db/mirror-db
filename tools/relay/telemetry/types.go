package telemetry

import "time"

// Outcome classifies how one relay request was answered. It is a closed set:
// these are the only values the request counter and byte counter can carry, so
// no cache path can invent a high-cardinality label from a free-form string.
type Outcome string

const (
	// OutcomeHit is a fresh local cache hit.
	OutcomeHit Outcome = "hit"
	// OutcomePredicted is a body served through APT index hash prediction.
	OutcomePredicted Outcome = "predicted"
	// OutcomeRevalidated304 is a stale variant confirmed by a 304.
	OutcomeRevalidated304 Outcome = "revalidated_304"
	// OutcomeRevalidated200 is a stale variant replaced by a 200.
	OutcomeRevalidated200 Outcome = "revalidated_200"
	// OutcomeMissStored is an upstream miss whose body became a cache entry.
	OutcomeMissStored Outcome = "miss_stored"
	// OutcomeMissUnstored is an upstream miss whose body was not stored.
	OutcomeMissUnstored Outcome = "miss_unstored"
	// OutcomeBypass is a request that never consulted the cache.
	OutcomeBypass Outcome = "bypass"
	// OutcomeError is a request that failed before a cache decision settled.
	OutcomeError Outcome = "error"
)

func (o Outcome) valid() bool {
	switch o {
	case OutcomeHit, OutcomePredicted, OutcomeRevalidated304, OutcomeRevalidated200,
		OutcomeMissStored, OutcomeMissUnstored, OutcomeBypass, OutcomeError:
		return true
	}
	return false
}

// Reason names why a cache decision fell back to the ordinary upstream path.
type Reason string

const (
	ReasonStorageError       Reason = "storage_error"
	ReasonBodyMissing        Reason = "body_missing"
	ReasonCodingUnacceptable Reason = "coding_unacceptable"
	ReasonRangeTranscode     Reason = "range_transcode"
	ReasonAmbiguousVariant   Reason = "ambiguous_variant"
	ReasonPredictionFailed   Reason = "prediction_failed"
	ReasonActiveRefused      Reason = "active_refused"
	ReasonActiveFailed       Reason = "active_failed"
)

func (r Reason) valid() bool {
	switch r {
	case ReasonStorageError, ReasonBodyMissing, ReasonCodingUnacceptable,
		ReasonRangeTranscode, ReasonAmbiguousVariant, ReasonPredictionFailed,
		ReasonActiveRefused, ReasonActiveFailed:
		return true
	}
	return false
}

// Source names the upstream exchange a byte count belongs to.
type Source string

const (
	// SourceProxy is the ordinary reverse-proxy path.
	SourceProxy Source = "proxy"
	// SourceCache is an upstream fetch made by the cache chain.
	SourceCache Source = "cache"
	// SourcePrefetch is a background refresh.
	SourcePrefetch Source = "prefetch"
	// SourceManifest is the mirror manifest fetch. It has no mirror label
	// because it is not scoped to one mount.
	SourceManifest Source = "manifest"
)

func (s Source) valid() bool {
	switch s {
	case SourceProxy, SourceCache, SourcePrefetch, SourceManifest:
		return true
	}
	return false
}

// StallReason is the closed vocabulary for an upstream body watchdog abort.
type StallReason string

const (
	StallReadIdle    StallReason = "read_idle"
	StallLowProgress StallReason = "low_progress"
)

func (r StallReason) valid() bool {
	return r == StallReadIdle || r == StallLowProgress
}

// ActiveSnapshot is the active assembly state sampled by a scrape.
type ActiveSnapshot struct {
	OldestAge time.Duration
}

// PrefetchKind distinguishes the ordinary refresh task from the aggregate APT
// metadata index task.
type PrefetchKind string

const (
	PrefetchKindNormal PrefetchKind = "normal"
	PrefetchKindAPT    PrefetchKind = "apt"
)

func (k PrefetchKind) valid() bool {
	switch k {
	case PrefetchKindNormal, PrefetchKindAPT:
		return true
	}
	return false
}

// PrefetchResult is the settled outcome of one background refresh.
type PrefetchResult string

const (
	PrefetchResultSuccess     PrefetchResult = "success"
	PrefetchResultNotModified PrefetchResult = "not_modified"
	PrefetchResultNotFound    PrefetchResult = "not_found"
	PrefetchResultNoNext      PrefetchResult = "no_next"
	PrefetchResultError       PrefetchResult = "error"
)

func (r PrefetchResult) valid() bool {
	switch r {
	case PrefetchResultSuccess, PrefetchResultNotModified, PrefetchResultNotFound,
		PrefetchResultNoNext, PrefetchResultError:
		return true
	}
	return false
}
