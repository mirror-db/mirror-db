package server

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	httpadapter "github.com/geektr-cloud/go-tiered-cache/adapters/http"
	"github.com/mirror-db/mirror-db/tools/relay/telemetry"
)

func TestActiveOpeningAttemptCloseCancelsRoundTrip(t *testing.T) {
	entered := make(chan struct{})
	var requests atomic.Int32
	transport := resumeRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		requests.Add(1)
		close(entered)
		<-req.Context().Done()
		return nil, req.Context().Err()
	})
	adapter, err := httpadapter.NewUpstreamFromURL("http://upstream.test/object", httpadapter.WithTransport(transport))
	if err != nil {
		t.Fatal(err)
	}
	source := &activeSource{upstream: adapter, size: 64, resume: true, attempts: make(map[*activeAttempt]struct{})}
	reader := &activeSectionReader{source: source, ctx: context.Background(), remaining: 64}
	done := make(chan error, 1)
	go func() { done <- reader.openNext() }()
	<-entered

	// Exercise both owners concurrently: attempt.cancel and attempt.finish are
	// idempotent, and source/reader locks must not nest in opposite order.
	var closeWG sync.WaitGroup
	closeWG.Add(2)
	go func() { defer closeWG.Done(); _ = reader.Close() }()
	go func() { defer closeWG.Done(); _ = source.Close() }()
	closeWG.Wait()
	select {
	case err := <-done:
		if !errors.Is(err, httpadapter.ErrClosed) && !errors.Is(err, context.Canceled) {
			t.Fatalf("opening Close error = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Close did not interrupt opening RoundTrip")
	}
	if requests.Load() != 1 {
		t.Fatalf("opening Close consumed retries: %d requests", requests.Load())
	}
	source.mu.Lock()
	remainingAttempts := len(source.attempts)
	source.mu.Unlock()
	if remainingAttempts != 0 {
		t.Fatalf("opening Close leaked %d attempts", remainingAttempts)
	}
}

func TestActiveOpeningRegisterAfterCloseDoesNotFetch(t *testing.T) {
	var requests atomic.Int32
	transport := resumeRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		requests.Add(1)
		return nil, errors.New("unexpected request")
	})
	adapter, err := httpadapter.NewUpstreamFromURL("http://upstream.test/object", httpadapter.WithTransport(transport))
	if err != nil {
		t.Fatal(err)
	}
	source := &activeSource{upstream: adapter, size: 64, resume: true, attempts: make(map[*activeAttempt]struct{})}
	reader := &activeSectionReader{source: source, ctx: context.Background(), remaining: 64}
	if err := reader.Close(); err != nil {
		t.Fatal(err)
	}
	if err := reader.openNext(); !errors.Is(err, httpadapter.ErrClosed) {
		t.Fatalf("openNext after Close = %v", err)
	}
	if requests.Load() != 0 {
		t.Fatalf("closed reader issued %d requests", requests.Load())
	}
}

func TestActiveOpeningInstallCloseRaceReleasesBodyAndAttempt(t *testing.T) {
	for iteration := range 40 {
		entered := make(chan struct{})
		release := make(chan struct{})
		var bodyClosed atomic.Int32
		transport := resumeRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			close(entered)
			<-release
			return &http.Response{
				StatusCode: http.StatusPartialContent,
				Status:     "206 Partial Content",
				Header: http.Header{
					"Content-Length": {"64"},
					"Content-Range":  {"bytes 0-63/64"},
				},
				Body:          &closeCallbackBody{onClose: func() { bodyClosed.Add(1) }},
				ContentLength: 64,
				Request:       req,
			}, nil
		})
		adapter, err := httpadapter.NewUpstreamFromURL("http://upstream.test/object", httpadapter.WithTransport(transport))
		if err != nil {
			t.Fatal(err)
		}
		source := &activeSource{upstream: adapter, size: 64, resume: true, attempts: make(map[*activeAttempt]struct{})}
		reader := &activeSectionReader{source: source, ctx: context.Background(), remaining: 64}
		done := make(chan error, 1)
		go func() { done <- reader.openNext() }()
		<-entered
		close(release)
		_ = reader.Close()
		select {
		case err := <-done:
			if err != nil && !errors.Is(err, httpadapter.ErrClosed) {
				t.Fatalf("iteration %d: install/Close error = %v", iteration, err)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("iteration %d: install/Close deadlocked", iteration)
		}
		_ = source.Close()
		if bodyClosed.Load() != 1 {
			t.Fatalf("iteration %d: response body closed %d times", iteration, bodyClosed.Load())
		}
		source.mu.Lock()
		remainingAttempts := len(source.attempts)
		source.mu.Unlock()
		if remainingAttempts != 0 {
			t.Fatalf("iteration %d: leaked %d attempts", iteration, remainingAttempts)
		}
	}
}

func TestActivePendingErrCloseReturnsClosed(t *testing.T) {
	stall := &UpstreamStallError{Reason: telemetry.StallReadIdle}
	source := &activeSource{resume: true, attempts: make(map[*activeAttempt]struct{})}
	reader := &activeSectionReader{
		source: source, ctx: context.Background(), remaining: 10, attempts: 1, pendingErr: stall,
	}
	reader.current = &closeCallbackBody{onClose: func() { _ = reader.Close() }}
	n, err := reader.Read(make([]byte, 10))
	if n != 0 || !errors.Is(err, httpadapter.ErrClosed) {
		t.Fatalf("pending error/Close = (%d,%v), want (0,ErrClosed)", n, err)
	}
	if isUpstreamStall(err) {
		t.Fatal("Close exposed the saved stall and could fail the entry")
	}
}

func TestActiveOpeningInstallSuccessDeliversExpectedBytes(t *testing.T) {
	// A control for the race test: the same response shape reads normally when
	// Close does not win, so the synchronization never hides an adapter error.
	transport := resumeRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusPartialContent, Status: "206 Partial Content",
			Header: http.Header{"Content-Length": {"4"}, "Content-Range": {"bytes 0-3/4"}},
			Body:   io.NopCloser(bytes.NewReader([]byte("body"))), ContentLength: 4, Request: req,
		}, nil
	})
	adapter, err := httpadapter.NewUpstreamFromURL("http://upstream.test/object", httpadapter.WithTransport(transport))
	if err != nil {
		t.Fatal(err)
	}
	source := &activeSource{upstream: adapter, size: 4}
	reader, err := source.ReadSection(context.Background(), 0, 4, nil)
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(reader)
	_ = reader.Close()
	if err != nil || string(got) != "body" {
		t.Fatalf("control body = %q, %v", got, err)
	}
}
