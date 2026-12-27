package server

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/mirror-db/mirror-db/tools/relay/telemetry"
)

// TestInternalPrefixIsLocalOnly exercises the real HTTPS and HTTP routers. The
// whole reserved control-plane prefix is owned by the relay: only the exact
// registered endpoints are served, and every other path at the root or below it
// answers 404 locally instead of carrying an Authorization header upstream.
func TestInternalPrefixIsLocalOnly(t *testing.T) {
	// buildRouters asks config for the JWT secret; keep it out of /etc.
	t.Setenv("RELAY_CONFIG_DIR", t.TempDir())

	var (
		mu      sync.Mutex
		hits    int
		authLog []string
	)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits++
		authLog = append(authLog, r.Header.Get("Authorization"))
		mu.Unlock()
		w.Header().Set("Cache-Control", "max-age=3600")
		_, _ = w.Write([]byte("upstream"))
	}))
	t.Cleanup(up.Close)

	s, _ := newCacheServer(t, up.URL, cacheServerOptions{mirrors: []Mirror{
		{Name: "test", Path: "test", KeepHTTP: true},
		{Name: "keep", Host: "keep", KeepHTTP: true},
	}})
	s.buildRouters()

	httpsRequest := func(method, target, authorization string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "https://relay.example.com"+target, nil)
		req.Host = "relay.example.com"
		if authorization != "" {
			req.Header.Set("Authorization", authorization)
		}
		rec := httptest.NewRecorder()
		s.Router.ServeHTTP(rec, req)
		return rec
	}
	httpRequest := func(host, method, target, authorization string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "http://"+host+target, nil)
		req.Host = host
		if authorization != "" {
			req.Header.Set("Authorization", authorization)
		}
		rec := httptest.NewRecorder()
		s.HTTPRouter.ServeHTTP(rec, req)
		return rec
	}

	assertLocal404 := func(t *testing.T, rec *httptest.ResponseRecorder) {
		t.Helper()
		if rec.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404 (body %q)", rec.Code, rec.Body.String())
		}
		if got := rec.Header().Get("Cache-Control"); got != "no-store" {
			t.Fatalf("Cache-Control = %q", got)
		}
	}

	// Every reserved shape except the exact scrape path when it is configured.
	// Doubled slashes, trailing slashes on known endpoints, deeper segments and
	// case variants all belong to the same local prefix.
	reserved := []string{
		"/.mirror-relay",
		"/.mirror-relay/",
		"/.mirror-relay//cert-pack",
		"/.mirror-relay/cert-pack/",
		"/.mirror-relay/mirrors/",
		"/.mirror-relay/pool/",
		"/.mirror-relay/active/",
		"/.mirror-relay/active/fail/",
		"/.mirror-relay/active/fail/extra",
		"/.mirror-relay/metrics/",
		"/.mirror-relay/metrics/extra",
		"/.mirror-relay/unknown",
		"/.MIRROR-RELAY/metrics",
		"/.Mirror-Relay/unknown",
		"/.mirror-relay/../metrics",
	}
	methods := []string{http.MethodGet, http.MethodHead, http.MethodPost}

	t.Run("https disabled", func(t *testing.T) {
		for _, method := range methods {
			for _, target := range append(reserved, "/.mirror-relay/metrics") {
				assertLocal404(t, httpsRequest(method, target, "Bearer secret-that-must-not-travel"))
			}
		}
	})

	t.Run("https enabled", func(t *testing.T) {
		p, err := telemetry.New(telemetry.Config{Token: "tok"})
		if err != nil {
			t.Fatalf("telemetry.New: %v", err)
		}
		t.Cleanup(func() { _ = p.Shutdown(t.Context()) })
		s.telemetry = p

		// Known control-plane endpoints keep their own authentication.
		for _, target := range []string{"/.mirror-relay/cert-pack", "/.mirror-relay/mirrors", "/.mirror-relay/pool", "/.mirror-relay/active", "/.mirror-relay/active/fail"} {
			if rec := httpsRequest(http.MethodGet, target, ""); rec.Code != http.StatusUnauthorized {
				t.Fatalf("%s unauthenticated = %d, want 401", target, rec.Code)
			}
		}

		// The exact scrape path keeps its bearer behaviour.
		if rec := httpsRequest(http.MethodGet, "/.mirror-relay/metrics", ""); rec.Code != http.StatusUnauthorized {
			t.Fatalf("unauthenticated scrape = %d, want 401", rec.Code)
		}
		if rec := httpsRequest(http.MethodGet, "/.mirror-relay/metrics", "Bearer tok"); rec.Code != http.StatusOK {
			t.Fatalf("authenticated scrape = %d, want 200", rec.Code)
		}
		if rec := httpsRequest(http.MethodPost, "/.mirror-relay/metrics", "Bearer tok"); rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("scrape POST = %d, want 405", rec.Code)
		}

		for _, method := range methods {
			for _, target := range reserved {
				assertLocal404(t, httpsRequest(method, target, "Bearer tok"))
			}
		}
	})

	t.Run("http keepHTTP", func(t *testing.T) {
		for _, method := range methods {
			for _, target := range append(reserved, "/.mirror-relay/metrics") {
				assertLocal404(t, httpRequest("keep.relay.example.com", method, target, "Bearer control-plane-jwt"))
			}
		}
	})

	// A plain-HTTP non-keepHTTP mirror still redirects; it never proxies the
	// reserved path either.
	rec := httpRequest("relay.example.com", http.MethodGet, "/.mirror-relay/metrics", "Bearer control-plane-jwt")
	if rec.Code != http.StatusPermanentRedirect {
		t.Fatalf("plain HTTP reserved path = %d, want 308", rec.Code)
	}

	mu.Lock()
	reservedHits := hits
	mu.Unlock()
	if reservedHits != 0 {
		t.Fatalf("reserved internal paths reached upstream %d times", reservedHits)
	}

	// A legal mirror path that merely contains the segment deeper is untouched.
	mu.Lock()
	hits = 0
	authLog = nil
	mu.Unlock()

	if rec := httpsRequest(http.MethodGet, "/test/deep/.mirror-relay/x", ""); rec.Code != http.StatusOK {
		t.Fatalf("deep HTTPS path = %d, want 200", rec.Code)
	}
	if rec := httpRequest("relay.example.com", http.MethodGet, "/test/deeper/.mirror-relay/x", ""); rec.Code != http.StatusOK {
		t.Fatalf("deep keepHTTP path = %d, want 200", rec.Code)
	}
	s.background().drain()

	mu.Lock()
	defer mu.Unlock()
	if hits != 2 {
		t.Fatalf("deep mirror paths reached upstream %d times, want 2", hits)
	}
	for _, value := range authLog {
		if value != "" {
			t.Fatalf("upstream saw Authorization %q", value)
		}
	}
}
