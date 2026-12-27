package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mirror-db/mirror-db/tools/relay/activecache"
	"github.com/mirror-db/mirror-db/tools/relay/config"
	"github.com/mirror-db/mirror-db/tools/relay/guard"
)

func TestActiveOperationsEndpoint(t *testing.T) {
	t.Setenv("RELAY_CONFIG_DIR", t.TempDir())
	s, _ := newCacheServer(t, "http://127.0.0.1:1", cacheServerOptions{mirrors: []Mirror{testMirror()}})
	s.buildRouters()
	token, err := guard.SignToken(config.GetSecretKey())
	if err != nil {
		t.Fatalf("SignToken: %v", err)
	}

	request := func(method, target string, body io.Reader, authenticated bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "https://relay.example.com"+target, body)
		req.Host = "relay.example.com"
		if authenticated {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		s.Router.ServeHTTP(rec, req)
		if got := rec.Header().Get("Cache-Control"); got != "no-store" {
			t.Fatalf("%s %s Cache-Control = %q, want no-store", method, target, got)
		}
		return rec
	}

	if rec := request(http.MethodGet, "/.mirror-relay/active", nil, false); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated active = %d, want 401", rec.Code)
	}
	if rec := request(http.MethodGet, "/.mirror-relay/active", nil, true); rec.Code != http.StatusOK || rec.Body.String() != "{\"entries\":[]}\n" {
		t.Fatalf("empty active = %d %q", rec.Code, rec.Body.String())
	}

	entry, created, err := s.active.Acquire(context.Background(), "operator-key")
	if err != nil || !created {
		t.Fatalf("Acquire: created=%v err=%v", created, err)
	}
	defer entry.Release()

	rec := request(http.MethodGet, "/.mirror-relay/active", nil, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("active list = %d, want 200", rec.Code)
	}
	var list struct {
		Entries []activecache.EntrySnapshot `json:"entries"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Entries) != 1 || list.Entries[0].Key != "operator-key" ||
		list.Entries[0].State != "pending" || list.Entries[0].Refs != 1 || list.Entries[0].DeclaredSize != -1 {
		t.Fatalf("active list entries = %+v", list.Entries)
	}

	for _, tc := range []struct {
		name   string
		method string
		target string
		allow  string
	}{
		{name: "list POST", method: http.MethodPost, target: "/.mirror-relay/active", allow: http.MethodGet},
		{name: "list PUT", method: http.MethodPut, target: "/.mirror-relay/active", allow: http.MethodGet},
		{name: "fail GET", method: http.MethodGet, target: "/.mirror-relay/active/fail", allow: http.MethodPost},
		{name: "fail DELETE", method: http.MethodDelete, target: "/.mirror-relay/active/fail", allow: http.MethodPost},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := request(tc.method, tc.target, nil, true)
			if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != tc.allow {
				t.Fatalf("method response = %d Allow=%q", rec.Code, rec.Header().Get("Allow"))
			}
		})
	}

	for _, tc := range []struct {
		name string
		body io.Reader
		want int
	}{
		{name: "unknown field", body: strings.NewReader(`{"key":"operator-key","extra":true}`), want: http.StatusBadRequest},
		{name: "trailing object", body: strings.NewReader(`{"key":"operator-key"} {}`), want: http.StatusBadRequest},
		{name: "empty key", body: strings.NewReader(`{"key":" "}`), want: http.StatusBadRequest},
		{name: "wrong type", body: strings.NewReader(`{"key":42}`), want: http.StatusBadRequest},
		{name: "malformed", body: strings.NewReader(`{"key":`), want: http.StatusBadRequest},
		{name: "body limit", body: strings.NewReader(`{"key":"` + strings.Repeat("x", activeFailBodyLimit) + `"}`), want: http.StatusRequestEntityTooLarge},
		{name: "second decode body limit", body: strings.NewReader(`{"key":"operator-key"}` + strings.Repeat(" ", activeFailBodyLimit)), want: http.StatusRequestEntityTooLarge},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if rec := request(http.MethodPost, "/.mirror-relay/active/fail", tc.body, true); rec.Code != tc.want {
				t.Fatalf("strict JSON status = %d, want %d", rec.Code, tc.want)
			}
		})
	}

	if rec := request(http.MethodPost, "/.mirror-relay/active/fail", strings.NewReader(`{"key":"missing"}`), true); rec.Code != http.StatusNotFound {
		t.Fatalf("missing key = %d, want 404", rec.Code)
	}
	if rec := request(http.MethodPost, "/.mirror-relay/active/fail", strings.NewReader(`{"key":"operator-key"}`), true); rec.Code != http.StatusOK || rec.Body.String() != "{\"ok\":true}\n" {
		t.Fatalf("successful fail = %d %q", rec.Code, rec.Body.String())
	}
	if rec := request(http.MethodPost, "/.mirror-relay/active/fail", strings.NewReader(`{"key":"operator-key"}`), true); rec.Code != http.StatusNotFound {
		t.Fatalf("failed key remained acquireable = %d", rec.Code)
	}

	for _, target := range []string{
		"/.mirror-relay/active/",
		"/.mirror-relay/active/fail/",
		"/.mirror-relay/active/deep",
		"/.mirror-relay/Active",
		"/.mirror-relay/ACTIVE/FAIL",
	} {
		if rec := request(http.MethodGet, target, nil, true); rec.Code != http.StatusNotFound {
			t.Fatalf("reserved variant %s = %d, want local 404", target, rec.Code)
		}
	}

	s.active = nil
	if rec := request(http.MethodGet, "/.mirror-relay/active", nil, true); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("disabled list = %d, want 503", rec.Code)
	}
	if rec := request(http.MethodPost, "/.mirror-relay/active/fail", strings.NewReader(`{"key":"operator-key"}`), true); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("disabled fail = %d, want 503", rec.Code)
	}
}
