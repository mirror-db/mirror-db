package main

import (
	"errors"
	"flag"
	"io"
	"testing"
)

func env(values map[string]string) func(string) string {
	return func(key string) string { return values[key] }
}

func TestParseConfigPrecedence(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		args     []string
		env      map[string]string
		wantPath string
	}{
		{name: "default", args: []string{"o/r"}, env: map[string]string{"HOME": "/home/test"}, wantPath: "/home/test/.local/bin"},
		{name: "environment path", args: []string{"o/r"}, env: map[string]string{"GH_INSTALL_PATH": "/opt/bin"}, wantPath: "/opt/bin"},
		{name: "flag beats environment", args: []string{"--path", "/flag/bin", "o/r"}, env: map[string]string{"GH_INSTALL_PATH": "/env/bin"}, wantPath: "/flag/bin"},
		{name: "path flag beats global environment", args: []string{"--path", "/flag/bin", "o/r"}, env: map[string]string{"GH_INSTALL_GLOBAL": "true"}, wantPath: "/flag/bin"},
		{name: "global flag", args: []string{"-g", "o/r"}, env: map[string]string{"GH_INSTALL_PATH": "/env/bin"}, wantPath: "/usr/local/bin"},
		{name: "global environment", args: []string{"o/r"}, env: map[string]string{"GH_INSTALL_PATH": "/env/bin", "GH_INSTALL_GLOBAL": "true"}, wantPath: "/usr/local/bin"},
		{name: "false global environment", args: []string{"o/r"}, env: map[string]string{"GH_INSTALL_PATH": "/env/bin", "GH_INSTALL_GLOBAL": "false"}, wantPath: "/env/bin"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			cfg, err := parseConfig(tt.args, env(tt.env), io.Discard)
			if err != nil {
				t.Fatal(err)
			}
			if cfg.installPath != tt.wantPath {
				t.Fatalf("install path = %q, want %q", cfg.installPath, tt.wantPath)
			}
			if cfg.repo != "o/r" || cfg.version != "latest" {
				t.Fatalf("package = %s@%s", cfg.repo, cfg.version)
			}
		})
	}
}

func TestParseConfigPackageAndOptions(t *testing.T) {
	t.Parallel()
	cfg, err := parseConfig([]string{
		"--asset", "tool-*",
		"--matching", "linux",
		"--matching-regex", "amd64$",
		"--libc", "musl",
		"--allow-symlink-escape",
		"owner/tool@v1.2.3",
	}, env(map[string]string{"GH_TOKEN": "first", "GITHUB_TOKEN": "second", "GH_PROXY": "https://proxy.example/p"}), io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.repo != "owner/tool" || cfg.version != "v1.2.3" {
		t.Fatalf("package = %s@%s", cfg.repo, cfg.version)
	}
	if cfg.asset.PreferredName != "tool" || cfg.asset.Pattern != "tool-*" || cfg.asset.Libc != "musl" {
		t.Fatalf("asset options = %#v", cfg.asset)
	}
	if cfg.token != "first" || cfg.proxy != "https://proxy.example/p" || !cfg.allowSymlinkEscape {
		t.Fatalf("config = %#v", cfg)
	}
}

func TestParseConfigErrors(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		args []string
		env  map[string]string
	}{
		{name: "missing package", args: nil},
		{name: "colon version", args: []string{"o/r:latest"}},
		{name: "missing owner", args: []string{"/r"}},
		{name: "extra slash", args: []string{"o/r/x@latest"}},
		{name: "empty version", args: []string{"o/r@"}},
		{name: "path global conflict", args: []string{"--path", "/x", "--global", "o/r"}},
		{name: "bad global environment", args: []string{"o/r"}, env: map[string]string{"GH_INSTALL_GLOBAL": "yes"}},
		{name: "bad symlink environment", args: []string{"o/r"}, env: map[string]string{"GH_ALLOW_SYMLINK_ESCAPE": "maybe"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if _, err := parseConfig(tt.args, env(tt.env), io.Discard); err == nil {
				t.Fatal("expected an error")
			}
		})
	}
}

func TestParseConfigHelp(t *testing.T) {
	t.Parallel()
	_, err := parseConfig([]string{"--help"}, nil, io.Discard)
	if !errors.Is(err, flag.ErrHelp) {
		t.Fatalf("error = %v, want flag.ErrHelp", err)
	}
}

func TestParseConfigVersion(t *testing.T) {
	t.Parallel()
	cfg, err := parseConfig([]string{"--version"}, nil, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.showVersion {
		t.Fatal("showVersion is false")
	}
}
