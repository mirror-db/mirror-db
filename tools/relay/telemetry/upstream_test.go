package telemetry

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// stubTransport is a comparable http.RoundTripper for identity assertions.
type stubTransport struct {
	fn func(*http.Request) (*http.Response, error)
}

func (s *stubTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if s.fn == nil {
		return nil, errors.New("no round trip configured")
	}
	return s.fn(r)
}

type upstreamCall struct {
	source Source
	mirror string
	n      int64
}

type fakeUpstreamObserver struct {
	calls []upstreamCall
}

func (o *fakeUpstreamObserver) RecordUpstreamBytes(source Source, mirror string, n int64) {
	o.calls = append(o.calls, upstreamCall{source, mirror, n})
}

func (o *fakeUpstreamObserver) total() int64 {
	var total int64
	for _, c := range o.calls {
		total += c.n
	}
	return total
}

// trackBody reports Close so the wrapper can be checked for passthrough.
type trackBody struct {
	r      io.Reader
	closed bool
}

func (b *trackBody) Read(p []byte) (int, error) { return b.r.Read(p) }
func (b *trackBody) Close() error               { b.closed = true; return nil }

// brokenBody returns bytes together with an error, the shape of a truncated
// upstream transfer.
type brokenBody struct {
	sent bool
}

func (b *brokenBody) Read(p []byte) (int, error) {
	if b.sent {
		return 0, io.EOF
	}
	b.sent = true
	return copy(p, "abc"), io.ErrUnexpectedEOF
}

func (b *brokenBody) Close() error { return nil }

func TestUpstreamCountsActualReads(t *testing.T) {
	obs := &fakeUpstreamObserver{}
	body := &trackBody{r: strings.NewReader("hello world")}
	base := &stubTransport{fn: func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Body: body}, nil
	}}
	transport := NewUpstreamTransport(base, obs)

	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, "https://upstream/x", nil)
	if err != nil {
		t.Fatal(err)
	}
	req = req.WithContext(WithUpstreamSource(req.Context(), SourceCache, "debian"))

	res, err := transport.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "hello world" {
		t.Fatalf("body = %q", got)
	}
	if err := res.Body.Close(); err != nil {
		t.Fatal(err)
	}
	if !body.closed {
		t.Fatal("Close did not reach the upstream body")
	}
	if obs.total() != int64(len("hello world")) {
		t.Fatalf("counted %d bytes, want %d", obs.total(), len("hello world"))
	}
	for _, call := range obs.calls {
		if call.source != SourceCache || call.mirror != "debian" {
			t.Fatalf("call = %+v", call)
		}
	}
}

func TestUpstreamCountsBytesEvenOnReadError(t *testing.T) {
	obs := &fakeUpstreamObserver{}
	base := &stubTransport{fn: func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Body: &brokenBody{}}, nil
	}}
	transport := NewUpstreamTransport(base, obs)

	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, "https://upstream/x", nil)
	req = req.WithContext(WithUpstreamSource(req.Context(), SourceProxy, "dcr"))

	res, err := transport.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadAll(res.Body); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("ReadAll err = %v", err)
	}
	if obs.total() != 3 {
		t.Fatalf("counted %d bytes, want 3", obs.total())
	}
}

func TestUpstreamWithoutSourceIsUntouched(t *testing.T) {
	obs := &fakeUpstreamObserver{}
	body := &trackBody{r: strings.NewReader("abc")}
	base := &stubTransport{fn: func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Body: body}, nil
	}}
	transport := NewUpstreamTransport(base, obs)

	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, "https://upstream/x", nil)
	res, err := transport.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	if res.Body != io.ReadCloser(body) {
		t.Fatal("body was wrapped without a source in context")
	}
	_, _ = io.Copy(io.Discard, res.Body)
	if len(obs.calls) != 0 {
		t.Fatalf("calls = %+v", obs.calls)
	}
}

func TestUpstreamRoundTripErrorIsNotCounted(t *testing.T) {
	obs := &fakeUpstreamObserver{}
	boom := errors.New("dial failed")
	base := &stubTransport{fn: func(*http.Request) (*http.Response, error) {
		return nil, boom
	}}
	transport := NewUpstreamTransport(base, obs)
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, "https://upstream/x", nil)
	req = req.WithContext(WithUpstreamSource(req.Context(), SourceProxy, "dcr"))

	if _, err := transport.RoundTrip(req); !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
	if len(obs.calls) != 0 {
		t.Fatalf("calls = %+v", obs.calls)
	}
}

func TestWithUpstreamSourceRejectsUnknown(t *testing.T) {
	ctx := context.Background()
	if got := WithUpstreamSource(ctx, Source("invented"), "x"); got != ctx {
		t.Fatal("invalid source was attached to the context")
	}
	if _, ok := upstreamSourceFrom(ctx); ok {
		t.Fatal("context unexpectedly carries a source")
	}
	if got := WithUpstreamSource(nil, SourceProxy, "x"); got != nil {
		t.Fatal("nil context was replaced")
	}
}

func TestNewUpstreamTransportPassthrough(t *testing.T) {
	base := &stubTransport{}
	if got := NewUpstreamTransport(base, nil); got != http.RoundTripper(base) {
		t.Fatal("nil observer should return the base transport unchanged")
	}
	if got := NewUpstreamTransport(nil, nil); got != http.DefaultTransport {
		t.Fatal("nil base should return http.DefaultTransport")
	}
}

func TestWrapResponseBody(t *testing.T) {
	obs := &fakeUpstreamObserver{}
	body := &trackBody{r: strings.NewReader("abc")}

	if got := WrapResponseBody(nil, obs, SourceProxy, "dcr"); got != nil {
		t.Fatal("nil body was wrapped")
	}
	if got := WrapResponseBody(body, nil, SourceProxy, "dcr"); got != io.ReadCloser(body) {
		t.Fatal("nil observer changed the body")
	}
	if got := WrapResponseBody(body, obs, Source("invented"), "dcr"); got != io.ReadCloser(body) {
		t.Fatal("invalid source changed the body")
	}

	wrapped := WrapResponseBody(body, obs, SourceManifest, "")
	_, _ = io.Copy(io.Discard, wrapped)
	if obs.total() != 3 {
		t.Fatalf("counted %d bytes, want 3", obs.total())
	}
	if obs.calls[0].source != SourceManifest || obs.calls[0].mirror != "" {
		t.Fatalf("call = %+v", obs.calls[0])
	}
}

// panicObserver fails on every report, like a broken instrument.
type panicObserver struct{}

func (panicObserver) RecordUpstreamBytes(Source, string, int64) { panic("observer failure") }

// TestUpstreamObserverPanicIsContained keeps a metric failure out of the body
// copy: the Read still returns the upstream bytes and the error, if any.
func TestUpstreamObserverPanicIsContained(t *testing.T) {
	obs := panicObserver{}
	body := &trackBody{r: strings.NewReader("hello")}
	base := &stubTransport{fn: func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Body: body}, nil
	}}
	transport := NewUpstreamTransport(base, obs)

	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, "https://upstream/x", nil)
	req = req.WithContext(WithUpstreamSource(req.Context(), SourceProxy, "dcr"))
	res, err := transport.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(res.Body) // must not panic
	if err != nil || string(got) != "hello" {
		t.Fatalf("ReadAll = %q, %v", got, err)
	}
	if err := res.Body.Close(); err != nil {
		t.Fatal(err)
	}
	if !body.closed {
		t.Fatal("Close was lost")
	}
}

// TestNewUpstreamTransportNilBase covers the standard nil-Transport behaviour:
// wrapping a nil base still reaches the network the way http.DefaultTransport
// does.
func TestNewUpstreamTransportNilBase(t *testing.T) {
	obs := &fakeUpstreamObserver{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "ok")
	}))
	defer server.Close()

	client := &http.Client{Transport: NewUpstreamTransport(nil, obs)}
	res, err := client.Get(server.URL)
	if err != nil {
		t.Fatalf("wrapped nil transport: %v", err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err != nil || string(body) != "ok" {
		t.Fatalf("body = %q, %v", body, err)
	}
}
