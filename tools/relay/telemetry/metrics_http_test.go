package telemetry

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestMetricsEndpointUnconfiguredIsLocal404 proves the internal path is owned by
// the relay even with no token: it must never fall through to the upstream
// proxy, where it would turn into a request against the Worker.
func TestMetricsEndpointUnconfiguredIsLocal404(t *testing.T) {
	p := newTestProvider(t, Config{})

	nextCalled := false
	router := http.NewServeMux()
	router.Handle(MetricsPath, p.MetricsHandler())
	router.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		nextCalled = true
		w.WriteHeader(http.StatusTeapot)
	})

	req := httptest.NewRequest(http.MethodGet, MetricsPath, nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
	if nextCalled {
		t.Fatal("unconfigured metrics path was forwarded to the next handler")
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q", got)
	}
}

func TestMetricsEndpointRejectsUnauthenticated(t *testing.T) {
	p := newTestProvider(t, Config{Token: "  top-secret  "})
	p.RecordRequest("dcr", OutcomeHit, 1, 1) // make the scrape non-empty

	cases := []struct {
		name   string
		header string
	}{
		{"missing", ""},
		{"wrong token", "Bearer not-the-token"},
		{"wrong scheme", "Basic top-secret"},
		{"empty bearer", "Bearer   "},
		{"basic credentials", "Basic dXNlcjpwYXNz"},
	}

	var bodies []string
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, MetricsPath, nil)
			if c.header != "" {
				req.Header.Set("Authorization", c.header)
			}
			rec := httptest.NewRecorder()
			p.MetricsHandler().ServeHTTP(rec, req)

			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("status = %d, want 401", rec.Code)
			}
			if got := rec.Header().Get("WWW-Authenticate"); got != "Bearer" {
				t.Fatalf("WWW-Authenticate = %q", got)
			}
			if got := rec.Header().Get("Cache-Control"); got != "no-store" {
				t.Fatalf("Cache-Control = %q", got)
			}
			body := rec.Body.String()
			if strings.Contains(body, "top-secret") {
				t.Fatal("response leaked the token")
			}
			bodies = append(bodies, body)
		})
	}

	// Missing and wrong credentials must be indistinguishable.
	for _, body := range bodies[1:] {
		if body != bodies[0] {
			t.Fatalf("unauthorized bodies differ: %q vs %q", bodies[0], body)
		}
	}
}

func TestMetricsEndpointAcceptsBearer(t *testing.T) {
	p := newTestProvider(t, Config{Token: "  top-secret  "})
	p.RecordRequest("dcr", OutcomeHit, 1, 1)

	for _, header := range []string{
		"Bearer top-secret",
		"bearer top-secret", // scheme is case-insensitive
		"Bearer    top-secret",
	} {
		req := httptest.NewRequest(http.MethodGet, MetricsPath, nil)
		req.Header.Set("Authorization", header)
		rec := httptest.NewRecorder()
		p.MetricsHandler().ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("%q: status = %d, want 200", header, rec.Code)
		}
		if got := rec.Header().Get("Cache-Control"); got != "no-store" {
			t.Fatalf("%q: Cache-Control = %q", header, got)
		}
		body := rec.Body.String()
		if !strings.Contains(body, "relay_requests_total") {
			t.Fatalf("%q: scrape body missing metrics:\n%s", header, body)
		}
		if strings.Contains(body, "otel_scope") {
			t.Fatalf("%q: scrape carries scope labels", header)
		}
		if !strings.Contains(body, `service_name="mirror-relay"`) {
			t.Fatalf("%q: target_info missing service_name", header)
		}
	}
}

func TestMetricsEndpointMethodMatrix(t *testing.T) {
	p := newTestProvider(t, Config{Token: "tok"})
	server := httptest.NewServer(p.MetricsHandler())
	defer server.Close()

	do := func(method, auth string) *http.Response {
		req, err := http.NewRequest(method, server.URL+MetricsPath, nil)
		if err != nil {
			t.Fatal(err)
		}
		if auth != "" {
			req.Header.Set("Authorization", auth)
		}
		res, err := server.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}

	get := do(http.MethodGet, "Bearer tok")
	defer get.Body.Close()
	if get.StatusCode != http.StatusOK {
		t.Fatalf("GET status = %d", get.StatusCode)
	}
	if got := get.Header.Get("Cache-Control"); got != "no-store" {
		t.Fatalf("GET Cache-Control = %q", got)
	}

	head := do(http.MethodHead, "Bearer tok")
	defer head.Body.Close()
	if head.StatusCode != http.StatusOK {
		t.Fatalf("HEAD status = %d", head.StatusCode)
	}
	if body, _ := io.ReadAll(head.Body); len(body) != 0 {
		t.Fatalf("HEAD body = %q, want empty", body)
	}
	if got := head.Header.Get("Cache-Control"); got != "no-store" {
		t.Fatalf("HEAD Cache-Control = %q", got)
	}

	for _, auth := range []string{"Bearer tok", ""} {
		post := do(http.MethodPost, auth)
		body, _ := io.ReadAll(post.Body)
		post.Body.Close()
		if post.StatusCode != http.StatusMethodNotAllowed {
			t.Fatalf("POST(%q) status = %d, want 405", auth, post.StatusCode)
		}
		if got := post.Header.Get("Allow"); got != "GET, HEAD" {
			t.Fatalf("POST Allow = %q", got)
		}
		if got := post.Header.Get("Cache-Control"); got != "no-store" {
			t.Fatalf("POST Cache-Control = %q", got)
		}
		if strings.Contains(string(body), "tok") && auth == "" {
			t.Fatal("405 leaked the token")
		}
	}
}

// TestMetricsEndpointHandlerIsReusable makes sure a provider built once serves
// repeated scrapes, as Prometheus would.
func TestMetricsEndpointHandlerIsReusable(t *testing.T) {
	p := newTestProvider(t, Config{Token: "tok"})
	for i := 0; i < 3; i++ {
		req := httptest.NewRequest(http.MethodGet, MetricsPath, nil)
		req.Header.Set("Authorization", "Bearer tok")
		rec := httptest.NewRecorder()
		p.MetricsHandler().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("scrape %d status = %d", i, rec.Code)
		}
	}
}
