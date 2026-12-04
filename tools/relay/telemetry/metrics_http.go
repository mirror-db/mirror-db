package telemetry

import (
	"net/http"
	"strings"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// metricsHandler is the scrape endpoint. It is registered on the existing HTTPS
// listener and never forwards: an unconfigured relay answers 404 itself, so the
// internal path cannot reach the upstream Worker as a proxy request.
type metricsHandler struct {
	provider *Provider
	scrape   http.Handler
}

func newMetricsHandler(p *Provider, registry prometheus.Gatherer) *metricsHandler {
	return &metricsHandler{
		provider: p,
		scrape: promhttp.HandlerFor(registry, promhttp.HandlerOpts{
			ErrorHandling: promhttp.HTTPErrorOnError,
		}),
	}
}

func (h *metricsHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// Metrics are per-process and local; no shared cache may reuse them.
	w.Header().Set("Cache-Control", "no-store")

	if !h.provider.configured {
		serveNotConfigured(w, r)
		return
	}

	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	presented, ok := bearerToken(r.Header.Get("Authorization"))
	if !ok || !tokenMatches(h.provider.token, presented) {
		// One generic response for "missing" and "wrong": the endpoint must not
		// tell an unauthenticated caller whether a token exists.
		w.Header().Set("WWW-Authenticate", "Bearer")
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	h.scrape.ServeHTTP(w, r)
}

// serveNotConfigured answers a local 404. It is used both when no token is set
// and when telemetry failed to start, so the route is always owned by the relay.
func serveNotConfigured(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	http.NotFound(w, r)
}

// bearerToken parses an Authorization header with the standard Bearer scheme.
// The scheme is case-insensitive and the token may not contain whitespace.
func bearerToken(header string) (string, bool) {
	scheme, rest, found := strings.Cut(strings.TrimSpace(header), " ")
	if !found || !strings.EqualFold(scheme, "Bearer") {
		return "", false
	}
	token := strings.TrimSpace(rest)
	if token == "" {
		return "", false
	}
	return token, true
}
