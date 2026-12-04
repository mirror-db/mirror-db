package server

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/mirror-db/mirror-db/tools/relay/telemetry"
)

// TestHandleMetricsOwnsTheRoute checks the wiring only: a zero-value server
// answers the internal path locally, a configured provider enforces its bearer
// token, and neither path needs the production config directory or secret.key.
func TestHandleMetricsOwnsTheRoute(t *testing.T) {
	s := &Server{}

	rec := httptest.NewRecorder()
	s.handleMetrics(rec, httptest.NewRequest(http.MethodGet, telemetry.MetricsPath, nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("nil provider status = %d, want 404", rec.Code)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q", got)
	}

	p, err := telemetry.New(telemetry.Config{Token: "tok"})
	if err != nil {
		t.Fatalf("telemetry.New: %v", err)
	}
	t.Cleanup(func() { _ = p.Shutdown(t.Context()) })
	s.telemetry = p

	rec = httptest.NewRecorder()
	s.handleMetrics(rec, httptest.NewRequest(http.MethodGet, telemetry.MetricsPath, nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status = %d, want 401", rec.Code)
	}

	req := httptest.NewRequest(http.MethodGet, telemetry.MetricsPath, nil)
	req.Header.Set("Authorization", "Bearer tok")
	rec = httptest.NewRecorder()
	s.handleMetrics(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("authenticated status = %d, want 200", rec.Code)
	}
}

// TestCloseShutsTelemetryDownLast is a smoke test for the lifecycle order: with
// no cache components, Close must still settle the telemetry provider and must
// tolerate being called twice.
func TestCloseShutsTelemetryDownLast(t *testing.T) {
	p, err := telemetry.New(telemetry.Config{})
	if err != nil {
		t.Fatalf("telemetry.New: %v", err)
	}
	s := &Server{telemetry: p}
	s.Close()
	s.Close()
}
