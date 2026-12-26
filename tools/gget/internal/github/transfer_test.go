package github

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTransferDownload(t *testing.T) {
	t.Parallel()
	body := []byte("binary")
	goodSum := sha256.Sum256(body)
	goodDigest := "sha256:" + hex.EncodeToString(goodSum[:])
	badSum := sha256.Sum256([]byte("other"))
	badDigest := "sha256:" + hex.EncodeToString(badSum[:])
	tests := []struct {
		name          string
		declaredSize  int64
		digest        string
		wantPublished bool
		wantError     string
	}{
		{name: "verified", declaredSize: int64(len(body)), digest: goodDigest, wantPublished: true},
		{name: "no checksum published", declaredSize: int64(len(body)), wantPublished: false},
		{name: "size mismatch", declaredSize: int64(len(body) + 1), digest: goodDigest, wantPublished: true, wantError: "download size mismatch"},
		{name: "digest mismatch", declaredSize: int64(len(body)), digest: badDigest, wantPublished: true, wantError: "checksum mismatch"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/octet-stream")
				if r.Method == http.MethodGet {
					_, _ = w.Write(body)
				}
			}))
			defer server.Close()
			client, err := NewClient("", "")
			if err != nil {
				t.Fatal(err)
			}
			client.APIURL = server.URL
			selection := &Selection{
				Release: Release{Assets: []Asset{{Name: "tool", Size: tt.declaredSize, Digest: tt.digest, BrowserDownloadURL: server.URL + "/browser"}}},
				Asset:   Asset{Name: "tool", Size: tt.declaredSize, Digest: tt.digest, BrowserDownloadURL: server.URL + "/browser"},
			}
			transfer, err := client.PrepareTransfer(context.Background(), selection)
			if err != nil {
				t.Fatal(err)
			}
			if transfer.ChecksumPublished() != tt.wantPublished {
				t.Fatalf("ChecksumPublished() = %v, want %v", transfer.ChecksumPublished(), tt.wantPublished)
			}
			var dst bytes.Buffer
			err = transfer.Download(context.Background(), &dst)
			if tt.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantError) {
					t.Fatalf("Download() error = %v, want substring %q", err, tt.wantError)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(dst.Bytes(), body) {
				t.Fatalf("downloaded body = %q, want %q", dst.Bytes(), body)
			}
		})
	}
}

func TestPrepareTransferRejectsInvalidDigestBeforeDownload(t *testing.T) {
	t.Parallel()
	browserCalls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		browserCalls++
		_, _ = io.WriteString(w, "binary")
	}))
	defer server.Close()
	client, err := NewClient("", "")
	if err != nil {
		t.Fatal(err)
	}
	client.APIURL = server.URL
	selection := &Selection{Asset: Asset{Name: "tool", Digest: "sha256:invalid", BrowserDownloadURL: server.URL + "/browser"}}
	if _, err := client.PrepareTransfer(context.Background(), selection); err == nil {
		t.Fatal("expected an invalid digest error")
	}
	if browserCalls != 0 {
		t.Fatalf("browser was called %d times before digest validation", browserCalls)
	}
}
