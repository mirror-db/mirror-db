package server

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/mirror-db/mirror-db/tools/relay/activecache"
	"github.com/mirror-db/mirror-db/tools/relay/hashstore"
	"github.com/mirror-db/mirror-db/tools/relay/telemetry"
)

// Lifecycle contract of the active commit registry.
//
// Ownership and the shared conclusion are one record, so there is no window in
// which an entry is registered without a result for its waiters. These tests pin
// the registry's phases directly and then the failure shapes that used to leave a
// registration behind: a publication that always fails, several batches of
// readers, and a shutdown with a verdict waiter still waiting.

// TestActiveCommitSetPhases covers the registry itself: one record per stage, an
// idempotent conclusion, a fresh record for a new stage, and a stale release that
// cannot drop the current owner's registration.
func TestActiveCommitSetPhases(t *testing.T) {
	entry := &activecache.Entry{}
	var set activeCommitSet

	first, owner := set.begin(entry)
	if !owner || first == nil {
		t.Fatalf("first begin = (%v, %v), want a new owner record", first, owner)
	}
	if got := set.size(); got != 1 {
		t.Fatalf("registered after begin = %d", got)
	}
	shared, owner := set.begin(entry)
	if owner || shared != first {
		t.Fatalf("second begin = (%p, %v), want the first record without ownership", shared, owner)
	}
	select {
	case <-first.done:
		t.Fatal("the conclusion was closed before the owner finished")
	default:
	}

	boom := errors.New("publication failed")
	first.finish(boom)
	<-first.done
	if got := first.concluded(); !errors.Is(got, boom) {
		t.Fatalf("concluded = %v, want the owner's error", got)
	}
	first.finish(nil) // exactly once: a later call must not overwrite the verdict
	if got := first.concluded(); !errors.Is(got, boom) {
		t.Fatalf("a second finish overwrote the conclusion: %v", got)
	}

	set.release(entry, first)
	if got := set.size(); got != 0 {
		t.Fatalf("registered after release = %d", got)
	}

	// A new stage gets a new record; it must never read the previous conclusion.
	next, owner := set.begin(entry)
	if !owner || next == first {
		t.Fatalf("new stage begin = (%p, %v), want a fresh owner record", next, owner)
	}
	select {
	case <-next.done:
		t.Fatal("a new stage inherited a finished conclusion")
	default:
	}
	// A stale release from the previous stage cannot remove the current record.
	set.release(entry, first)
	if got := set.size(); got != 1 {
		t.Fatalf("stale release dropped the current owner: size %d", got)
	}
	if again, owner := set.begin(entry); owner || again != next {
		t.Fatalf("third begin = (%p, %v), want the new stage's record", again, owner)
	}
	set.release(entry, next)
	if got := set.size(); got != 0 {
		t.Fatalf("registered at the end = %d", got)
	}
}

// bytesRepeat is a small helper so the body size reads as a size, not a rune
// count.
func bytesRepeat(n int) []byte { return bytes.Repeat([]byte("z"), n) }

// failingAdopter fails every publication, so the owner's conclusion is always an
// error and no variant can be written.
type failingAdopter struct{}

func (failingAdopter) Adopt(context.Context, string, int64, hashstore.Algorithm, string) (hashstore.Content, error) {
	return hashstore.Content{}, errors.New("adopt failed")
}

// TestActiveCommitFailedPublicationLeavesNoResidue is the regression for the
// removed slot-before-begin window: a burst of concurrent readers on an object
// whose publication always fails must settle every request and leave the registry
// empty. With the old two-map ordering a waiter could be left on a conclusion
// nobody owned and only wake on its 60 s timeout.
func TestActiveCommitFailedPublicationLeavesNoResidue(t *testing.T) {
	body := activeBody()
	up, upSrv := startUpstream(t, activeUpstreamHandler(body, map[string]string{"Cache-Control": "max-age=3600"}))
	s, obs, store := newContractServer(t, upSrv.URL, cacheServerOptions{
		mirrors:  []Mirror{{Name: "docker", Path: "docker"}},
		policies: activeOCIPolicies(),
		activeMutate: func(c *activecache.Config) {
			c.Adopt = failingAdopter{}
		},
	})
	digest := bodyDigestHex(string(body))
	target := "/docker/v2/app/blobs/sha256:" + digest
	key := "mirror://docker/v2/app/blobs/sha256:" + digest

	const readers = 6
	recs := make([]*httptest.ResponseRecorder, readers)
	var wg sync.WaitGroup
	start := make(chan struct{})
	wg.Add(readers)
	for i := 0; i < readers; i++ {
		go func(i int) {
			defer wg.Done()
			<-start
			recs[i] = cacheRequestNoDrain(s, http.MethodGet, target)
		}(i)
	}
	close(start)
	wg.Wait()
	s.background().drain()

	for i, rec := range recs {
		if rec.Code != http.StatusOK || rec.Body.String() != string(body) {
			t.Fatalf("reader %d = %d, %d bytes", i, rec.Code, rec.Body.Len())
		}
	}
	counts := obs.outcomes()
	if total := counts[telemetry.OutcomeHit] + counts[telemetry.OutcomeMissUnstored]; total != readers {
		t.Fatalf("outcomes = %v, want %d settled", counts, readers)
	}
	if counts[telemetry.OutcomeMissStored] != 0 {
		t.Fatalf("a failed publication reported storage: %v", counts)
	}
	if got := len(activeVariants(t, store, key)); got != 0 {
		t.Fatalf("variants after a failed publication = %d", got)
	}
	if got := s.activeCommits.size(); got != 0 {
		t.Fatalf("commit registrations left after drain: %d", got)
	}
	_ = up
}

// TestActiveCommitMultiBatchLeavesNoResidue runs two waves against one entry:
// the first populates the store, the second is served locally. A new stage must
// not inherit the previous conclusion, and neither wave may leave a registration.
func TestActiveCommitMultiBatchLeavesNoResidue(t *testing.T) {
	body := activeBody()
	_, upSrv := startUpstream(t, activeUpstreamHandler(body, map[string]string{"Cache-Control": "max-age=3600"}))
	s, obs, _ := newContractServer(t, upSrv.URL, cacheServerOptions{
		mirrors:  []Mirror{{Name: "docker", Path: "docker"}},
		policies: activeOCIPolicies(),
	})
	target := "/docker/v2/app/blobs/sha256:" + bodyDigestHex(string(body))

	wave := func(readers int) []int {
		codes := make([]int, readers)
		var wg sync.WaitGroup
		start := make(chan struct{})
		wg.Add(readers)
		for i := 0; i < readers; i++ {
			go func(i int) {
				defer wg.Done()
				<-start
				codes[i] = cacheRequestNoDrain(s, http.MethodGet, target).Code
			}(i)
		}
		close(start)
		wg.Wait()
		s.background().drain()
		for i, code := range codes {
			if code != http.StatusOK {
				t.Fatalf("reader %d status = %d", i, code)
			}
		}
		if got := s.activeCommits.size(); got != 0 {
			t.Fatalf("registrations left after a wave: %d", got)
		}
		counts := obs.outcomes()
		obs.reset()
		return []int{counts[telemetry.OutcomeHit], counts[telemetry.OutcomeMissStored], counts[telemetry.OutcomeMissUnstored]}
	}

	first := wave(4)
	if first[1] == 0 {
		t.Fatalf("first wave stored nothing: hit=%d stored=%d unstored=%d", first[0], first[1], first[2])
	}
	if first[0]+first[1]+first[2] != 4 {
		t.Fatalf("first wave outcomes = %v", first)
	}
	second := wave(4)
	if second[0] != 4 || second[1] != 0 || second[2] != 0 {
		t.Fatalf("second wave outcomes = %v, want four hits", second)
	}
	if got := len(obs.reasons()); got != 0 {
		t.Fatalf("unexpected fall back reasons: %v", obs.reasons())
	}
}

// TestServerCloseReleasesVerdictWaiter shuts the relay down with a verdict waiter
// still waiting for an owner's conclusion. Close must settle it (broadcast from
// the cancelled publication) and return promptly instead of waiting out the
// publication timeout.
func TestServerCloseReleasesVerdictWaiter(t *testing.T) {
	body := activeBody()
	blocker := newBlockingAdopter()
	// No release: only Close's manager shutdown can end the publication, which is
	// exactly the path under test.
	t.Cleanup(blocker.releaseAll)

	_, upSrv := startUpstream(t, activeUpstreamHandler(body, map[string]string{"Cache-Control": "max-age=3600"}))
	s, obs, store := newContractServer(t, upSrv.URL, cacheServerOptions{
		mirrors:  []Mirror{{Name: "docker", Path: "docker"}},
		policies: activeOCIPolicies(),
		activeMutate: func(c *activecache.Config) {
			c.Adopt = blocker
		},
	})
	blocker.attach(store)
	digest := bodyDigestHex(string(body))
	target := "/docker/v2/app/blobs/sha256:" + digest

	// The creator stalls its client after the full body, so a joiner owns the
	// commit and the creator becomes the verdict waiter.
	writer := &stallingWriter{
		header:  make(http.Header),
		stallAt: len(body),
		gate:    make(chan struct{}),
		entered: make(chan struct{}),
	}
	creatorDone := make(chan struct{})
	go func() {
		req := httptest.NewRequest(http.MethodGet, "http://relay.example.com"+target, nil)
		s.handleRequest(writer, req)
		close(creatorDone)
	}()
	await(t, writer.entered, "the creator's client to stall")
	if joiner := cacheRequestNoDrain(s, http.MethodGet, target); joiner.Code != http.StatusOK {
		t.Fatalf("joiner status = %d", joiner.Code)
	}
	if got := s.activeCommits.size(); got != 1 {
		t.Fatalf("commit registrations = %d, want the joiner's", got)
	}
	close(writer.gate)
	await(t, creatorDone, "the creator's handler to return")

	closed := make(chan struct{})
	go func() {
		s.Close()
		close(closed)
	}()
	await(t, closed, "Server.Close with a verdict waiter")

	if got := s.activeCommits.size(); got != 0 {
		t.Fatalf("commit registrations after Close: %d", got)
	}
	counts := obs.outcomes()
	if counts[telemetry.OutcomeMissStored] != 0 {
		t.Fatalf("a cancelled publication reported storage: %v", counts)
	}
	if counts[telemetry.OutcomeMissUnstored]+counts[telemetry.OutcomeHit] != 2 {
		t.Fatalf("outcomes after Close = %v, want the creator and the joiner settled once each", counts)
	}
}

// TestOrdinaryDiscardedClientSettlesOnce is the discard regression for the
// ordinary tee: a client that stops early stored nothing, the request is settled
// exactly once, and no variant names bytes the client never received.
func TestOrdinaryDiscardedClientSettlesOnce(t *testing.T) {
	body := strings.Repeat("discarded-body-", 8192)
	_, upSrv := startUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "max-age=3600")
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(body))
	})
	s, obs, store := newContractServer(t, upSrv.URL, cacheServerOptions{mirrors: []Mirror{testMirror()}})

	writer := &abortWriter{header: make(http.Header), limit: 10}
	req := httptest.NewRequest(http.MethodGet, "http://relay.example.com/test/discarded", nil)
	s.handleRequest(writer, req)
	s.background().drain()

	sample := obs.only(t)
	if sample.outcome != telemetry.OutcomeMissUnstored {
		t.Fatalf("discarded delivery outcome = %q", sample.outcome)
	}
	if sample.bytes != int64(writer.wrote) {
		t.Fatalf("counted bytes = %d, client accepted %d", sample.bytes, writer.wrote)
	}
	if got := len(activeVariants(t, store, "mirror://test/discarded")); got != 0 {
		t.Fatalf("a discarded body wrote %d variants", got)
	}
}

// TestServerCloseSettlesPendingStorage closes the relay while a store tee is
// already dead and its client is still stalled. The pending verdict must settle
// as miss_unstored exactly once, without a timer and without waiting for the
// client.
func TestServerCloseSettlesPendingStorage(t *testing.T) {
	body := bytesRepeat(64 << 10)
	_, upSrv := startUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "max-age=3600")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(body)
	})
	// A budget below the first write makes Put fail immediately, so only the
	// stalled client keeps the handler alive.
	s, obs, _ := newContractServer(t, upSrv.URL, cacheServerOptions{
		mirrors: []Mirror{testMirror()},
		maxSize: 1024,
	})

	writer := &stallingWriter{
		header:  make(http.Header),
		stallAt: 40 << 10,
		gate:    make(chan struct{}),
		entered: make(chan struct{}),
	}
	handlerDone := make(chan struct{})
	go func() {
		req := httptest.NewRequest(http.MethodGet, "http://relay.example.com/test/close-pending", nil)
		s.handleRequest(writer, req)
		close(handlerDone)
	}()
	await(t, writer.entered, "the client to stall")

	closed := make(chan struct{})
	go func() {
		s.Close()
		close(closed)
	}()
	await(t, closed, "Server.Close with a stalled client and a failed tee")

	close(writer.gate)
	await(t, handlerDone, "the handler after the client is released")

	sample := obs.only(t)
	if sample.outcome != telemetry.OutcomeMissUnstored {
		t.Fatalf("outcome after Close = %q, want miss_unstored", sample.outcome)
	}
	if got := s.activeCommits.size(); got != 0 {
		t.Fatalf("commit registrations after Close: %d", got)
	}
}

// TestActiveReadFailureIsClassifiedOnce is the assembly-failure contract at the
// seam that owns it: a read failure before any response exists reports exactly
// one active_failed and fails the entry so later requests do not reuse it. (An
// HTTP path cannot reach it deterministically: the tiered core hands back a lazy
// reader, so a broken source surfaces mid-body and is deliberately not a fall
// back — see TestActiveMidBodyFailureIsNotAFallback.)
func TestActiveReadFailureIsClassifiedOnce(t *testing.T) {
	body := activeBody()
	s, obs, _ := newContractServer(t, "http://127.0.0.1:1", cacheServerOptions{
		mirrors:  []Mirror{{Name: "docker", Path: "docker"}},
		policies: activeOCIPolicies(),
	})
	digest := bodyDigestHex(string(body))
	key := "mirror://docker/v2/app/blobs/sha256:" + digest

	entry, created, err := s.active.Acquire(t.Context(), "sha256:"+digest)
	if err != nil || !created {
		t.Fatalf("acquire: created=%v err=%v", created, err)
	}
	req := httptest.NewRequest(http.MethodGet, "http://relay.example.com/docker/v2/app/blobs/sha256:"+digest, nil)
	_, r, rt := s.beginRequestTelemetry(httptest.NewRecorder(), req)
	if rt == nil {
		t.Fatal("the request was not counted")
	}
	s.activeReadFailed(r, key, entry, errors.New("assembly cannot produce its bytes"))
	rt.finish()

	if got := obs.reasons(); len(got) != 1 || got[telemetry.ReasonActiveFailed] != 1 {
		t.Fatalf("fall back reasons = %v, want exactly one active_failed", got)
	}
	// A later request gets a fresh assembly attempt, never the failed one.
	if next, created, err := s.active.Acquire(t.Context(), "sha256:"+digest); err == nil {
		if !created || next == entry {
			t.Fatal("a failed assembly was still served to a later request")
		}
		next.Release()
	}
	entry.Release()
}

// TestActiveAcquireCancellationIsNotAFailure pins the guard around the acquire
// error: a client that left while waiting for someone else's assembly is not an
// active failure and must not be counted as one.
func TestActiveAcquireCancellationIsNotAFailure(t *testing.T) {
	body := activeBody()
	s, obs, _ := newContractServer(t, "http://127.0.0.1:1", cacheServerOptions{
		mirrors:  []Mirror{{Name: "docker", Path: "docker"}},
		policies: activeOCIPolicies(),
	})
	digest := bodyDigestHex(string(body))
	digestInfo := contentDigest{Algorithm: "sha256", Hex: digest}

	// Hold the key so a second acquire would wait, then cancel the request.
	entry, created, err := s.active.Acquire(t.Context(), "sha256:"+digest)
	if err != nil || !created {
		t.Fatalf("acquire: created=%v err=%v", created, err)
	}
	defer entry.Release()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	req := httptest.NewRequest(http.MethodGet, "http://relay.example.com/docker/v2/app/blobs/sha256:"+digest, nil)
	_, r, rt := s.beginRequestTelemetry(httptest.NewRecorder(), req)
	if rt == nil {
		t.Fatal("the request was not counted")
	}
	r = r.WithContext(ctx)
	if s.serveImmutableActive(httptest.NewRecorder(), r, "mirror://docker/v2/app/blobs/sha256:"+digest, "/v2/app/blobs/sha256:"+digest, digestInfo) {
		t.Fatal("a cancelled request was served by the assembly")
	}
	rt.finish()

	if got := obs.reasons(); len(got) != 0 {
		t.Fatalf("a cancelled acquire was reported as a fall back: %v", got)
	}
}
