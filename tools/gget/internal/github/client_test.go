package github

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	assetpkg "github.com/mirror-db/mirror-db/tools/gget/internal/asset"
)

func TestNormalizeProxyPrefix(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		value   string
		want    string
		wantErr bool
	}{
		{name: "empty", value: " ", want: ""},
		{name: "path and slash", value: "https://foo.bar/example/", want: "https://foo.bar/example"},
		{name: "http", value: "http://localhost:8080", want: "http://localhost:8080"},
		{name: "missing host", value: "https:///proxy", wantErr: true},
		{name: "unsupported scheme", value: "socks5://localhost:1080", wantErr: true},
		{name: "query", value: "https://foo.bar/proxy?x=1", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := normalizeProxyPrefix(tt.value)
			if (err != nil) != tt.wantErr {
				t.Fatalf("normalizeProxyPrefix() error = %v, wantErr %v", err, tt.wantErr)
			}
			if got != tt.want {
				t.Fatalf("normalizeProxyPrefix() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestRequestURLAndCredentialScope(t *testing.T) {
	t.Parallel()
	client, err := NewClient("secret", "https://proxy.example/prefix/")
	if err != nil {
		t.Fatal(err)
	}
	req, err := client.newRequest(context.Background(), http.MethodGet, "https://api.github.com/repos/o/r/releases/latest")
	if err != nil {
		t.Fatal(err)
	}
	wantURL := "https://proxy.example/prefix/https://api.github.com/repos/o/r/releases/latest"
	if req.URL.String() != wantURL {
		t.Fatalf("request URL = %q, want %q", req.URL, wantURL)
	}
	if got := req.Header.Get("Authorization"); got != "" {
		t.Fatalf("token sent to GH_PROXY: %q", got)
	}

	browser, err := client.requestURL("https://github.com/o/r/releases/download/v1/tool")
	if err != nil {
		t.Fatal(err)
	}
	if browser != "https://proxy.example/prefix/https://github.com/o/r/releases/download/v1/tool" {
		t.Fatalf("browser URL = %q", browser)
	}
	cdn, err := client.requestURL("https://release-assets.githubusercontent.com/asset")
	if err != nil {
		t.Fatal(err)
	}
	if cdn != "https://release-assets.githubusercontent.com/asset" {
		t.Fatalf("CDN URL was unexpectedly prefixed: %q", cdn)
	}
}

func TestDirectAPIToken(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer server.Close()
	client, err := NewClient("secret", "")
	if err != nil {
		t.Fatal(err)
	}
	client.APIURL = server.URL
	req, err := client.newRequest(context.Background(), http.MethodGet, server.URL+"/repos/o/r/releases/latest")
	if err != nil {
		t.Fatal(err)
	}
	if got := req.Header.Get("Authorization"); got != "Bearer secret" {
		t.Fatalf("Authorization = %q", got)
	}
	if got := req.Header.Get("X-GitHub-Api-Version"); got != "2022-11-28" {
		t.Fatalf("API version = %q", got)
	}
}

func TestRedirectDropsAPIToken(t *testing.T) {
	t.Parallel()
	var authorization string
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authorization = r.Header.Get("Authorization")
		_, _ = io.WriteString(w, `{"tag_name":"v1","assets":[]}`)
	}))
	defer target.Close()
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusFound)
	}))
	defer source.Close()
	client, err := NewClient("secret", "")
	if err != nil {
		t.Fatal(err)
	}
	client.APIURL = source.URL
	if _, err := client.releaseByTag(context.Background(), "o/r", "latest"); err != nil {
		t.Fatal(err)
	}
	if authorization != "" {
		t.Fatalf("redirect leaked Authorization: %q", authorization)
	}
}

func TestReleaseTagEscaping(t *testing.T) {
	t.Parallel()
	const tag = "kustomize/v5.8.1#candidate"
	var requestURI atomic.Value
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestURI.Store(r.RequestURI)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"tag_name":"kustomize/v5.8.1#candidate","assets":[]}`)
	}))
	defer server.Close()
	client, err := NewClient("", "")
	if err != nil {
		t.Fatal(err)
	}
	client.APIURL = server.URL
	release, err := client.releaseByTag(context.Background(), "o/r", tag)
	if err != nil {
		t.Fatal(err)
	}
	if release.TagName != tag {
		t.Fatalf("tag = %q", release.TagName)
	}
	uri, _ := requestURI.Load().(string)
	if !strings.Contains(uri, "kustomize%2Fv5.8.1%23candidate") {
		t.Fatalf("request URI did not encode the whole tag as one segment: %q", uri)
	}
}

func TestResolveExactTagCandidates(t *testing.T) {
	t.Parallel()
	var tags []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.EscapedPath() {
		case "/repos/owner/tool/releases/tags/v1.2.3":
			tags = append(tags, "v1.2.3")
			http.NotFound(w, r)
		case "/repos/owner/tool/releases/tags/1.2.3":
			tags = append(tags, "1.2.3")
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"tag_name":"1.2.3","assets":[{"name":"tool","browser_download_url":"`+"http://example.invalid/tool"+`"}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client, err := NewClient("", "")
	if err != nil {
		t.Fatal(err)
	}
	client.APIURL = server.URL
	selection, err := client.Resolve(context.Background(), "owner/tool", "1.2.3", assetpkg.Target{Arch: "amd64"}, assetpkg.Options{PreferredName: "tool"})
	if err != nil {
		t.Fatal(err)
	}
	if selection.Asset.Name != "tool" {
		t.Fatalf("selected asset = %q", selection.Asset.Name)
	}
	if strings.Join(tags, ",") != "v1.2.3,1.2.3" {
		t.Fatalf("lookups = %v", tags)
	}
}

func TestLatestFallsBackThroughPrereleases(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/repos/owner/tool/releases/latest":
			_, _ = io.WriteString(w, `{"tag_name":"v3","assets":[]}`)
		case "/repos/owner/tool/releases":
			if r.URL.Query().Get("page") == "2" {
				_, _ = io.WriteString(w, `[{"tag_name":"v2","assets":[{"name":"tool"}]}]`)
				return
			}
			w.Header().Set("Link", `<`+"http://"+r.Host+r.URL.Path+`?page=2>; rel="next"`)
			_, _ = io.WriteString(w, `[{"tag_name":"v3-rc1","prerelease":true,"assets":[{"name":"tool"}]}]`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client, err := NewClient("", "")
	if err != nil {
		t.Fatal(err)
	}
	client.APIURL = server.URL
	selection, err := client.Resolve(context.Background(), "owner/tool", "latest", assetpkg.Target{Arch: "amd64"}, assetpkg.Options{PreferredName: "tool"})
	if err != nil {
		t.Fatal(err)
	}
	if selection.Release.TagName != "v2" {
		t.Fatalf("selected release = %q", selection.Release.TagName)
	}
}
