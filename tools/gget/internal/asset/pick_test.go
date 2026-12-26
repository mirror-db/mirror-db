package asset

// Linux-only cases ported and adapted from mise's asset_matcher.rs tests and
// github.rs pick_by_pattern tests. Every selection is hermetic.

import (
	"strings"
	"testing"
)

func reversed(names []string) []string {
	result := append([]string(nil), names...)
	for left, right := 0, len(result)-1; left < right; left, right = left+1, right-1 {
		result[left], result[right] = result[right], result[left]
	}
	return result
}

func TestPickLinux(t *testing.T) {
	tests := []struct {
		name   string
		names  []string
		target Target
		opts   Options
		want   string
	}{
		{
			name: "shuffled platform selection",
			names: []string{
				"tool-1.0.0-darwin-x86_64.tar.gz",
				"tool-1.0.0-linux-x86_64.tar.gz.sha256",
				"tool-1.0.0-windows-x86_64.zip",
				"checksums.txt",
				"tool-1.0.0-linux-x86_64.tar.gz",
				"tool-1.0.0-linux-aarch64.tar.gz",
			},
			target: Target{Arch: "amd64"},
			want:   "tool-1.0.0-linux-x86_64.tar.gz",
		},
		{
			name: "rust triplets reject android",
			names: []string{
				"tool-1.0.0-aarch64-linux-android.zip",
				"tool-1.0.0-aarch64-pc-windows-msvc.zip",
				"tool-1.0.0-aarch64-unknown-linux-musl.zip",
				"tool-1.0.0-aarch64-unknown-linux-gnu.zip",
				"tool-1.0.0-aarch64-apple-darwin.zip",
			},
			target: Target{Arch: "aarch64"},
			want:   "tool-1.0.0-aarch64-unknown-linux-gnu.zip",
		},
		{
			name: "riscv64gc is not shadowed by unknown architectures",
			names: []string{
				"uv-s390x-unknown-linux-gnu.tar.gz",
				"uv-riscv64gc-unknown-linux-musl.tar.gz",
				"uv-powerpc64le-unknown-linux-gnu.tar.gz",
				"uv-riscv64gc-unknown-linux-gnu.tar.gz",
				"uv-x86_64-unknown-linux-gnu.tar.gz",
			},
			target: Target{Arch: "riscv64"},
			want:   "uv-riscv64gc-unknown-linux-gnu.tar.gz",
		},
		{
			name: "loongarch64 Go spelling",
			names: []string{
				"tool-linux-x86_64.tar.gz",
				"tool-linux-loongarch64.tar.gz",
			},
			target: Target{Arch: "loong64"},
			want:   "tool-linux-loongarch64.tar.gz",
		},
		{
			name: "manylinux is gnu and beats musllinux by default",
			names: []string{
				"opengrep_musllinux_aarch64",
				"opengrep-core_linux_aarch64.tar.gz",
				"opengrep_manylinux_aarch64",
			},
			target: Target{Arch: "arm64"},
			opts:   Options{PreferredName: "opengrep"},
			want:   "opengrep_manylinux_aarch64",
		},
		{
			name: "musllinux follows target libc",
			names: []string{
				"opengrep-core_linux_aarch64.tar.gz",
				"opengrep_manylinux_aarch64",
				"opengrep_musllinux_aarch64",
			},
			target: Target{Arch: "arm64", Libc: "musl-baseline"},
			opts:   Options{PreferredName: "opengrep"},
			want:   "opengrep_musllinux_aarch64",
		},
		{
			name: "x86 is an x64 fallback",
			names: []string{
				"opengrep_musllinux_x86",
				"opengrep-core_linux_x86.tar.gz",
				"opengrep_manylinux_x86.sig",
				"opengrep_manylinux_x86",
			},
			target: Target{Arch: "x64"},
			opts:   Options{PreferredName: "opengrep"},
			want:   "opengrep_manylinux_x86",
		},
		{
			name: "real x64 beats x86 fallback",
			names: []string{
				"opengrep_manylinux_x86_64",
				"opengrep_manylinux_x86",
			},
			target: Target{Arch: "x86_64"},
			opts:   Options{PreferredName: "opengrep"},
			want:   "opengrep_manylinux_x86_64",
		},
		{
			name: "Go 386 target accepts i686",
			names: []string{
				"tool-linux-amd64.tar.gz",
				"tool-linux-i686.tar.gz",
			},
			target: Target{Arch: "386"},
			want:   "tool-linux-i686.tar.gz",
		},
		{
			name: "bare ARM is an arm64 fallback",
			names: []string{
				"elm-0.19.2-windows.exe",
				"elm-0.19.2-mac-arm.gz",
				"elm-0.19.2-linux-arm.gz",
			},
			target: Target{Arch: "arm64"},
			want:   "elm-0.19.2-linux-arm.gz",
		},
		{
			name: "real arm64 beats bare ARM fallback",
			names: []string{
				"tool-linux-arm.gz",
				"tool-linux-arm64.gz",
			},
			target: Target{Arch: "aarch64"},
			want:   "tool-linux-arm64.gz",
		},
		{
			name: "tarball beats a bare compressed binary",
			names: []string{
				"tool-1.0.0-linux-x86_64.xz",
				"tool-1.0.0-darwin-x86_64.xz",
				"tool-1.0.0-linux-x86_64.tar.gz",
				"tool-1.0.0-mingw-w64-x86_64.zip",
			},
			target: Target{Arch: "x86_64"},
			want:   "tool-1.0.0-linux-x86_64.tar.gz",
		},
		{
			name: "tar zst then xz then other archives",
			names: []string{
				"tool-1.0.0-linux-x86_64.tar.gz",
				"tool-1.0.0-linux-x86_64.zip",
				"tool-1.0.0-linux-x86_64.tar.xz",
				"tool-1.0.0-linux-x86_64.tar.zst",
			},
			target: Target{Arch: "amd64"},
			want:   "tool-1.0.0-linux-x86_64.tar.zst",
		},
		{
			name: "shorthand xz beats tgz and zip",
			names: []string{
				"elide.linux-amd64.zip",
				"elide.linux-amd64.tgz",
				"elide.linux-amd64.txz",
			},
			target: Target{Arch: "x64"},
			opts:   Options{PreferredName: "elide"},
			want:   "elide.linux-amd64.txz",
		},
		{
			name: "repository preferred name bonus",
			names: []string{
				"other.linux-amd64.tar.zst",
				"elide.linux-amd64.tbz2",
			},
			target: Target{Arch: "amd64"},
			opts:   Options{PreferredName: "owner/elide"},
			want:   "elide.linux-amd64.tbz2",
		},
		{
			name: "preferred name respects token boundary",
			names: []string{
				"toolkit-linux-x64.tar.zst",
				"tool-linux-x64.tar.gz",
			},
			target: Target{Arch: "x64"},
			opts:   Options{PreferredName: "tool"},
			want:   "tool-linux-x64.tar.gz",
		},
		{
			name: "tool name distro token is stripped before OS detection",
			names: []string{
				"go-arch-lint_1.15.0_darwin_amd64.tar.gz",
				"go-arch-lint_1.15.0_windows_amd64.zip",
				"go-arch-lint_1.15.0_linux_amd64.tar.gz",
			},
			target: Target{Arch: "x64"},
			opts:   Options{PreferredName: "owner/go-arch-lint"},
			want:   "go-arch-lint_1.15.0_linux_amd64.tar.gz",
		},
		{
			name: "shortest name picks canonical binary",
			names: []string{
				"agnix-lsp-x86_64-unknown-linux-gnu.tar.gz",
				"agnix-x86_64-unknown-linux-gnu.tar.gz",
				"agnix-mcp-x86_64-unknown-linux-gnu.tar.gz",
			},
			target: Target{Arch: "amd64"},
			want:   "agnix-x86_64-unknown-linux-gnu.tar.gz",
		},
		{
			name: "debug and test builds lose penalty comparison",
			names: []string{
				"tool-linux-x64-debug.tar.gz",
				"tool-linux-x64-test.tar.gz",
				"tool-linux-x64.tar.gz",
			},
			target: Target{Arch: "x64"},
			want:   "tool-linux-x64.tar.gz",
		},
		{
			name: "lexicographic final tie break",
			names: []string{
				"b-linux-x64",
				"a-linux-x64",
			},
			target: Target{Arch: "amd64"},
			want:   "a-linux-x64",
		},
		{
			name: "literal matching selects binary",
			names: []string{
				"oxfmt-x86_64-unknown-linux-gnu.tar.gz",
				"oxlint-i686-pc-windows-msvc.zip",
				"oxlint-x86_64-unknown-linux-gnu.tar.gz",
				"oxfmt-aarch64-apple-darwin.tar.gz",
			},
			target: Target{Arch: "x64"},
			opts:   Options{Matching: "oxlint"},
			want:   "oxlint-x86_64-unknown-linux-gnu.tar.gz",
		},
		{
			name: "matching regex selects binary",
			names: []string{
				"buildozer-linux-arm64",
				"unused_deps-linux-arm64",
				"buildifier-linux-arm64",
				"buildifier-windows-arm64.exe",
			},
			target: Target{Arch: "arm64"},
			opts:   Options{MatchingRegex: "^buildifier-"},
			want:   "buildifier-linux-arm64",
		},
		{
			name: "literal and regex filters AND",
			names: []string{
				"oxfmt-x86_64-unknown-linux-gnu.tar.gz",
				"oxlint-x86_64-unknown-linux-gnu.tar.gz",
			},
			target: Target{Arch: "x64"},
			opts:   Options{Matching: "ox", MatchingRegex: "^oxlint-"},
			want:   "oxlint-x86_64-unknown-linux-gnu.tar.gz",
		},
		{
			name: "matching substring is literal not regex",
			names: []string{
				"abc-x86_64-unknown-linux-gnu.tar.gz",
				"mytool-a.c-x86_64-unknown-linux-gnu.tar.gz",
			},
			target: Target{Arch: "x64"},
			opts:   Options{Matching: "a.c"},
			want:   "mytool-a.c-x86_64-unknown-linux-gnu.tar.gz",
		},
		{
			name: "explicit musl option selects musl",
			names: []string{
				"fnox-x86_64-unknown-linux-gnu.tar.gz",
				"fnox-aarch64-apple-darwin.tar.gz",
				"fnox-x86_64-unknown-linux-musl.tar.gz",
			},
			target: Target{Arch: "x64"},
			opts:   Options{Libc: "musl"},
			want:   "fnox-x86_64-unknown-linux-musl.tar.gz",
		},
		{
			name: "target qualifier wins over conflicting option",
			names: []string{
				"fnox-x86_64-unknown-linux-gnu.tar.gz",
				"fnox-x86_64-unknown-linux-musl.tar.gz",
			},
			target: Target{Arch: "x64", Libc: "musl"},
			opts:   Options{Libc: "gnu"},
			want:   "fnox-x86_64-unknown-linux-musl.tar.gz",
		},
		{
			name:   "gnu EABI accepted for explicit gnu",
			names:  []string{"tool-armv7-unknown-linux-gnueabihf.tar.gz"},
			target: Target{Arch: "arm"},
			opts:   Options{Libc: "glibc"},
			want:   "tool-armv7-unknown-linux-gnueabihf.tar.gz",
		},
		{
			name:   "musl EABI accepted for explicit musl",
			names:  []string{"tool-arm-unknown-linux-musleabi.tar.gz"},
			target: Target{Arch: "arm"},
			opts:   Options{Libc: "musl"},
			want:   "tool-arm-unknown-linux-musleabi.tar.gz",
		},
		{
			name:   "unqualified asset fits strict libc",
			names:  []string{"fnox-linux-x86_64.tar.gz"},
			target: Target{Arch: "x64"},
			opts:   Options{Libc: "gnu"},
			want:   "fnox-linux-x86_64.tar.gz",
		},
		{
			name:   "platform agnostic runtime archive",
			names:  []string{"tool.jar.sha256", "tool.jar"},
			target: Target{Arch: "amd64"},
			want:   "tool.jar",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			for _, names := range [][]string{test.names, reversed(test.names)} {
				got, err := Pick(names, test.target, test.opts)
				if err != nil {
					t.Fatalf("Pick() error: %v", err)
				}
				if got != test.want {
					t.Fatalf("Pick() = %q, want %q", got, test.want)
				}
			}
		})
	}
}

func TestPickRejectsUnsuitableAssets(t *testing.T) {
	tests := []struct {
		name   string
		names  []string
		target Target
		opts   Options
	}{
		{
			name: "wrong architecture",
			names: []string{
				"tool-1.0.0-linux-x86_64.tar.gz",
				"tool-1.0.0-darwin-arm64.tar.gz",
				"tool-1.0.0-windows-x86_64.zip",
			},
			target: Target{Arch: "arm64"},
		},
		{
			name:   "explicit armv7 is not arm64",
			names:  []string{"tool-linux-armv7.gz"},
			target: Target{Arch: "arm64"},
		},
		{
			name: "metadata source packages and installers",
			names: []string{
				"source.tar.gz", "src.zip", "source-code.tar.xz",
				"tool-linux-amd64.deb", "tool-linux-amd64.rpm", "tool-linux-amd64.apk",
				"tool-linux-amd64.tar.gz.sha256", "tool-linux-amd64.intoto.jsonl",
				"tool-linux-amd64.whl", "tool-linux-amd64.gem",
			},
			target: Target{Arch: "x64"},
		},
		{
			name:   "windows executable without platform token",
			names:  []string{"foo.exe"},
			target: Target{Arch: "x64"},
		},
		{
			name:   "explicit non-Linux systems",
			names:  []string{"tool-freebsd-amd64.tar.gz", "tool-darwin-amd64.tar.gz", "tool-windows-amd64.zip"},
			target: Target{Arch: "x64"},
		},
		{
			name:   "strict libc refuses the other libc",
			names:  []string{"fnox-x86_64-unknown-linux-gnu.tar.gz"},
			target: Target{Arch: "x64"},
			opts:   Options{Libc: "musl"},
		},
		{
			name:   "matching target qualifier keeps option strict",
			names:  []string{"fnox-x86_64-unknown-linux-gnu.tar.gz"},
			target: Target{Arch: "x64", Libc: "musl"},
			opts:   Options{Libc: "musl"},
		},
		{
			name:   "strict libc rejects GNU EABI for musl",
			names:  []string{"tool-arm-unknown-linux-gnueabi.tar.gz"},
			target: Target{Arch: "arm"},
			opts:   Options{Libc: "musl"},
		},
		{
			name:   "filters do not fall back to another platform",
			names:  []string{"oxlint-i686-pc-windows-msvc.zip", "oxlint-x86_64-unknown-linux-gnu.tar.gz"},
			target: Target{Arch: "arm64"},
			opts:   Options{Matching: "oxlint"},
		},
		{
			name:   "score must be positive",
			names:  []string{"plain-executable"},
			target: Target{Arch: "amd64"},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got, err := Pick(test.names, test.target, test.opts); err == nil {
				t.Fatalf("Pick() = %q, want error", got)
			}
		})
	}
}

func TestPickMatchingRegexValidation(t *testing.T) {
	_, err := Pick([]string{"oxfmt-x86_64-unknown-linux-gnu.tar.gz"}, Target{Arch: "x64"}, Options{MatchingRegex: "oxlint("})
	if err == nil || !strings.Contains(err.Error(), "matching_regex") || !strings.Contains(err.Error(), "oxlint(") {
		t.Fatalf("invalid regex error = %v", err)
	}
}

func TestPickPattern(t *testing.T) {
	names := []string{
		"cloudflared-fips-linux-amd64",
		"cloudflared-linux-amd64",
		"cloudflared-linux-amd64.deb",
	}
	got, err := Pick(reversed(names), Target{}, Options{
		Pattern:       "*linux*64",
		Matching:      "does-not-match",
		MatchingRegex: "invalid(",
		Libc:          "not-a-libc",
	})
	if err != nil || got != "cloudflared-linux-amd64" {
		t.Fatalf("Pick(pattern) = %q, %v", got, err)
	}

	got, err = Pick(names, Target{}, Options{Pattern: "cloudflared-linux-amd6?"})
	if err != nil || got != "cloudflared-linux-amd64" {
		t.Fatalf("Pick(? pattern) = %q, %v", got, err)
	}
	if _, err = Pick(names, Target{}, Options{Pattern: "CLOUDFLARED-*"}); err == nil {
		t.Fatal("case-sensitive pattern unexpectedly matched")
	}
	got, err = Pick([]string{"tool-linux-amd64.deb"}, Target{}, Options{Pattern: "*.deb"})
	if err != nil || got != "tool-linux-amd64.deb" {
		t.Fatalf("explicit pattern must bypass installer exclusion: %q, %v", got, err)
	}
}
