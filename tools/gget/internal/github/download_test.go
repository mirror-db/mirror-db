package github

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestDownloadBrowserURL(t *testing.T) {
	t.Parallel()
	var apiCalls int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/browser":
			w.Header().Set("Content-Type", "application/octet-stream")
			if r.Method == http.MethodGet {
				_, _ = io.WriteString(w, "binary")
			}
		case "/api/asset":
			apiCalls++
			_, _ = io.WriteString(w, "wrong")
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
	var body bytes.Buffer
	err = client.download(context.Background(), Asset{
		Name:               "tool",
		BrowserDownloadURL: server.URL + "/browser",
		URL:                server.URL + "/api/asset",
	}, &body)
	if err != nil {
		t.Fatal(err)
	}
	if body.String() != "binary" || apiCalls != 0 {
		t.Fatalf("body = %q, API calls = %d", body.String(), apiCalls)
	}
}

func TestDownloadFallsBackToAPIForHTML(t *testing.T) {
	t.Parallel()
	var authorization, accept string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/browser":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = io.WriteString(w, "login")
		case "/api/asset":
			authorization = r.Header.Get("Authorization")
			accept = r.Header.Get("Accept")
			_, _ = io.WriteString(w, "private binary")
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client, err := NewClient("secret", "")
	if err != nil {
		t.Fatal(err)
	}
	client.APIURL = server.URL
	var body bytes.Buffer
	err = client.download(context.Background(), Asset{
		Name:               "tool",
		BrowserDownloadURL: server.URL + "/browser",
		URL:                server.URL + "/api/asset",
	}, &body)
	if err != nil {
		t.Fatal(err)
	}
	if body.String() != "private binary" {
		t.Fatalf("body = %q", body.String())
	}
	if authorization != "Bearer secret" {
		t.Fatalf("Authorization = %q", authorization)
	}
	if accept != "application/octet-stream" {
		t.Fatalf("Accept = %q", accept)
	}
}

func TestDigestParsing(t *testing.T) {
	t.Parallel()
	const sum = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	digest, err := parseDigest("sha256:"+sum, "test")
	if err != nil {
		t.Fatal(err)
	}
	if digest.Algorithm != "sha256" || digest.Hex != sum {
		t.Fatalf("digest = %#v", digest)
	}
	if _, err := parseDigest("sha256:xyz", "test"); err == nil {
		t.Fatal("invalid digest accepted")
	}
}

func TestExpectedDigestPrefersStrongChecksum(t *testing.T) {
	t.Parallel()
	const md5sum = "0123456789abcdef0123456789abcdef"
	const sha256sum = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	files := map[string]string{
		"/tool.md5":      md5sum + "  tool\n",
		"/checksums.txt": sha256sum + "  tool\n",
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		contents, ok := files[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		if r.Method == http.MethodGet {
			_, _ = io.WriteString(w, contents)
		}
	}))
	defer server.Close()
	client, err := NewClient("", "")
	if err != nil {
		t.Fatal(err)
	}
	client.APIURL = server.URL
	selection := &Selection{
		Release: Release{Assets: []Asset{
			{Name: "tool", BrowserDownloadURL: server.URL + "/tool"},
			{Name: "tool.md5", BrowserDownloadURL: server.URL + "/tool.md5"},
			{Name: "checksums.txt", BrowserDownloadURL: server.URL + "/checksums.txt"},
		}},
		Asset: Asset{Name: "tool", BrowserDownloadURL: server.URL + "/tool"},
	}
	digest, err := client.expectedDigest(context.Background(), selection)
	if err != nil {
		t.Fatal(err)
	}
	if digest == nil || digest.Algorithm != "sha256" || digest.Hex != sha256sum {
		t.Fatalf("digest = %#v", digest)
	}
}

func TestExpectedDigestReadsBareSidecar(t *testing.T) {
	t.Parallel()
	const sum = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		if r.Method == http.MethodGet {
			_, _ = io.WriteString(w, sum+"\n")
		}
	}))
	defer server.Close()
	client, err := NewClient("", "")
	if err != nil {
		t.Fatal(err)
	}
	client.APIURL = server.URL
	selection := &Selection{
		Release: Release{Assets: []Asset{
			{Name: "tool", BrowserDownloadURL: server.URL + "/tool"},
			{Name: "tool.sha256", BrowserDownloadURL: server.URL + "/tool.sha256"},
		}},
		Asset: Asset{Name: "tool", BrowserDownloadURL: server.URL + "/tool"},
	}
	digest, err := client.expectedDigest(context.Background(), selection)
	if err != nil {
		t.Fatal(err)
	}
	if digest == nil || digest.Hex != sum {
		t.Fatalf("digest = %#v", digest)
	}
}

func TestDigestFromChecksumFile(t *testing.T) {
	t.Parallel()
	const sum = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	tests := []struct {
		name     string
		contents string
	}{
		{name: "GNU", contents: sum + "  dist/tool-linux-amd64.tar.gz\n"},
		{name: "binary marker", contents: sum + " *tool-linux-amd64.tar.gz\n"},
		{name: "BSD", contents: "SHA256 (tool-linux-amd64.tar.gz) = " + sum + "\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			digest, err := digestFromChecksumFile(tt.contents, "tool-linux-amd64.tar.gz", "checksums.txt")
			if err != nil {
				t.Fatal(err)
			}
			if digest == nil || digest.Hex != sum || digest.Algorithm != "sha256" {
				t.Fatalf("digest = %#v", digest)
			}
		})
	}
}
