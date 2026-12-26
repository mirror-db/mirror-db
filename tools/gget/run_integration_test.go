package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestRunInstallsRawAssetThroughGHProxy(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("gget supports Linux only")
	}
	t.Parallel()
	body := []byte("binary")
	digest := sha256.Sum256(body)
	server := releaseServer(t, body, hex.EncodeToString(digest[:]))
	defer server.Close()
	installDir := t.TempDir()
	var stdout, stderr bytes.Buffer
	err := run(context.Background(), []string{"--path", installDir, "owner/tool@latest"}, env(map[string]string{
		"GH_PROXY": server.URL,
	}), &stdout, &stderr)
	if err != nil {
		t.Fatalf("run() error = %v; stderr = %s", err, stderr.String())
	}
	installed := filepath.Join(installDir, "tool")
	contents, err := os.ReadFile(installed)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(contents, body) {
		t.Fatalf("installed body = %q, want %q", contents, body)
	}
	info, err := os.Stat(installed)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o755 {
		t.Fatalf("installed mode = %o, want 755", info.Mode().Perm())
	}
	if strings.TrimSpace(stdout.String()) != installed {
		t.Fatalf("stdout = %q, want %q", stdout.String(), installed)
	}
}

func TestRunChecksumMismatchPreservesExistingFile(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("gget supports Linux only")
	}
	t.Parallel()
	server := releaseServer(t, []byte("replacement"), strings.Repeat("0", 64))
	defer server.Close()
	installDir := t.TempDir()
	installed := filepath.Join(installDir, "tool")
	if err := os.WriteFile(installed, []byte("original"), 0o755); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	err := run(context.Background(), []string{"--path", installDir, "owner/tool@latest"}, env(map[string]string{
		"GH_PROXY": server.URL,
	}), &stdout, &stderr)
	if err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
		t.Fatalf("run() error = %v, want checksum mismatch", err)
	}
	contents, readErr := os.ReadFile(installed)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if string(contents) != "original" {
		t.Fatalf("existing file changed to %q", contents)
	}
}

func TestRunSizeMismatchPreservesExistingFile(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("gget supports Linux only")
	}
	t.Parallel()
	body := []byte("short")
	server := releaseServerWithSize(t, body, "", int64(len(body)+1))
	defer server.Close()
	installDir := t.TempDir()
	installed := filepath.Join(installDir, "tool")
	if err := os.WriteFile(installed, []byte("original"), 0o755); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	err := run(context.Background(), []string{"--path", installDir, "owner/tool@latest"}, env(map[string]string{
		"GH_PROXY": server.URL,
	}), &stdout, &stderr)
	if err == nil || !strings.Contains(err.Error(), "download size mismatch") {
		t.Fatalf("run() error = %v, want download size mismatch", err)
	}
	contents, readErr := os.ReadFile(installed)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if string(contents) != "original" {
		t.Fatalf("existing file changed to %q", contents)
	}
}

func releaseServer(t *testing.T, body []byte, digest string) *httptest.Server {
	t.Helper()
	return releaseServerWithSize(t, body, digest, int64(len(body)))
}

func releaseServerWithSize(t *testing.T, body []byte, digest string, declaredSize int64) *httptest.Server {
	t.Helper()
	apiPath := "/https://api.github.com/repos/owner/tool/releases/latest"
	browserPath := "/https://github.com/owner/tool/releases/download/v1/tool"
	digestField := ""
	if digest != "" {
		digestField = fmt.Sprintf(`,"digest":"sha256:%s"`, digest)
	}
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case apiPath:
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"tag_name":"v1","assets":[{"name":"tool","size":%d%s,"browser_download_url":"https://github.com/owner/tool/releases/download/v1/tool","url":"https://api.github.com/repos/owner/tool/releases/assets/1"}]}`, declaredSize, digestField)
		case browserPath:
			w.Header().Set("Content-Type", "application/octet-stream")
			if r.Method == http.MethodGet {
				_, _ = w.Write(body)
			}
		default:
			http.NotFound(w, r)
		}
	}))
}
