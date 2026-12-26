package github

// Cases ported from mise's asset_matcher.rs.

import (
	"reflect"
	"testing"
)

func TestChecksumFiles(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		assetName string
		names     []string
		want      []string
	}{
		{
			name:      "asset sidecar then global list",
			assetName: "tool-1.0.0-linux-x86_64.tar.gz",
			names:     []string{"tool-1.0.0-linux-x86_64.tar.gz", "checksums.txt", "tool-1.0.0-linux-x86_64.tar.gz.sha256"},
			want:      []string{"tool-1.0.0-linux-x86_64.tar.gz.sha256", "checksums.txt"},
		},
		{
			name:      "every list and no signatures",
			assetName: "tool-linux.tar.gz",
			names: []string{
				"tool-linux.tar.gz", "checksums.txt.sig", "checksums-darwin.txt", "checksums-linux.txt",
				"SHASUMS.txt.asc", "SHASUMS.txt", "checksums.txt.pem", "SHASUMS256.txt.gpg", "checksums.txt.p7s",
			},
			want: []string{"SHASUMS.txt", "checksums-darwin.txt", "checksums-linux.txt"},
		},
		{
			name:      "archives named like checksum lists are excluded",
			assetName: "checksum-tool-linux.tar.gz",
			names: []string{
				"checksum-tool-linux.tar.gz", "checksum-tool-darwin.zip", "checksum-tool-windows.exe",
				"checksum-tool-linux.tar.gz.sha256", "checksum-tool_1.0_checksums",
			},
			want: []string{"checksum-tool-linux.tar.gz.sha256", "checksum-tool_1.0_checksums"},
		},
		{
			name:      "full name sidecars precede stem sidecars and other algorithms",
			assetName: "tool.tar.gz",
			names:     []string{"checksums.txt", "tool.sha512", "tool.tar.gz.sha512", "tool.sha256", "tool.tar.gz.sha256"},
			want: []string{
				"tool.tar.gz.sha256", "tool.sha256",
				"tool.tar.gz.sha512", "tool.sha512", "checksums.txt",
			},
		},
		{
			name:      "case insensitive common lists are deduplicated",
			assetName: "tool.zip",
			names:     []string{"SHA256SUMS", "sha256sums.txt", "SHASUMS256.txt", "checksums.txt"},
			want:      []string{"sha256sums.txt", "checksums.txt", "SHASUMS256.txt", "SHA256SUMS"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := checksumFiles(tt.assetName, tt.names); !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("checksumFiles() = %#v, want %#v", got, tt.want)
			}
		})
	}
}

func TestChecksumFilesForShorthandArchives(t *testing.T) {
	t.Parallel()
	for _, suffix := range []string{"tar.zst", "txz", "tzst", "tbz2", "tbz", "TXZ"} {
		t.Run(suffix, func(t *testing.T) {
			t.Parallel()
			assetName := "tool." + suffix
			got := checksumFiles(assetName, []string{assetName, "tool.sha256"})
			if !reflect.DeepEqual(got, []string{"tool.sha256"}) {
				t.Errorf("checksumFiles(%q) = %#v", assetName, got)
			}
		})
	}
}
