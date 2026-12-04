package telemetry

import (
	"context"
	"io"
	"net/http"
)

// UpstreamObserver receives bytes actually read from an upstream response body.
// Provider implements it.
type UpstreamObserver interface {
	RecordUpstreamBytes(source Source, mirror string, n int64)
}

// upstreamContextKey is unexported so only this package can attach a source.
type upstreamContextKey struct{}

type upstreamSource struct {
	source Source
	mirror string
}

// WithUpstreamSource marks a request's context with the exchange it belongs to.
// The counting transport reads it from the request, so the caller selects the
// label without the transport learning anything about the cache or the manifest
// watcher. An invalid source is ignored: the body is then not counted.
func WithUpstreamSource(ctx context.Context, source Source, mirror string) context.Context {
	if ctx == nil || !source.valid() {
		return ctx
	}
	return context.WithValue(ctx, upstreamContextKey{}, upstreamSource{source: source, mirror: mirror})
}

func upstreamSourceFrom(ctx context.Context) (upstreamSource, bool) {
	if ctx == nil {
		return upstreamSource{}, false
	}
	src, ok := ctx.Value(upstreamContextKey{}).(upstreamSource)
	return src, ok
}

// countingTransport wraps response bodies of an upstream RoundTripper.
type countingTransport struct {
	base     http.RoundTripper
	observer UpstreamObserver
}

// NewUpstreamTransport instruments base. A nil base means http.DefaultTransport;
// a nil observer returns base unchanged, so an uninstrumented relay pays no
// wrapper at all.
func NewUpstreamTransport(base http.RoundTripper, observer UpstreamObserver) http.RoundTripper {
	if observer == nil {
		if base == nil {
			return http.DefaultTransport
		}
		return base
	}
	if base == nil {
		base = http.DefaultTransport
	}
	return &countingTransport{base: base, observer: observer}
}

// RoundTrip instruments the response body without touching status, headers or
// redirects. Counting happens on Read, not on Content-Length: a compressed or
// interrupted transfer transfers what it transfers.
func (t *countingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	res, err := t.base.RoundTrip(req)
	if err != nil || res == nil || res.Body == nil {
		return res, err
	}
	src, ok := upstreamSourceFrom(req.Context())
	if !ok {
		return res, err
	}
	res.Body = &countingBody{
		ReadCloser: res.Body,
		observer:   t.observer,
		source:     src.source,
		mirror:     src.mirror,
	}
	return res, err
}

// WrapResponseBody wraps a response body that was obtained outside the
// RoundTripper (a redirect hop or a manually built request). It is the same
// accounting primitive, exposed for wiring.
func WrapResponseBody(body io.ReadCloser, observer UpstreamObserver, source Source, mirror string) io.ReadCloser {
	if body == nil || observer == nil || !source.valid() {
		return body
	}
	return &countingBody{ReadCloser: body, observer: observer, source: source, mirror: mirror}
}

// countingBody counts successful reads. A read that returns bytes together with
// an error still counts those bytes: the upstream did send them.
type countingBody struct {
	io.ReadCloser
	observer UpstreamObserver
	source   Source
	mirror   string
}

func (b *countingBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if n > 0 && b.observer != nil {
		// A metric observer is not part of the streaming contract: a panicking
		// counter must not turn a delivered body into a broken proxy response.
		func() {
			defer func() { _ = recover() }()
			b.observer.RecordUpstreamBytes(b.source, b.mirror, int64(n))
		}()
	}
	return n, err
}

// Close is the upstream body's Close, unchanged.
func (b *countingBody) Close() error { return b.ReadCloser.Close() }
