package asset

// Raw filename cleanup cases ported from mise's static_helpers.rs tests.

import "testing"

func TestCleanBinaryName(t *testing.T) {
	tests := []struct {
		name     string
		toolName string
		want     string
	}{
		{name: "docker-compose-linux-x86_64", want: "docker-compose"},
		{name: "docker-compose-linux-x86_64.exe", want: "docker-compose.exe"},
		{name: "tool-darwin-arm64", want: "tool"},
		{name: "mytool-v1.2.3-windows-amd64", want: "mytool"},
		{name: "app_linux_amd64", want: "app"},
		{name: "app-linux_x64", want: "app"},
		{name: "app_darwin-arm64", want: "app"},
		{name: "tool-x86_64-linux", want: "tool"},
		{name: "tool_amd64_windows", want: "tool"},
		{name: "code2prompt-x86_64-pc-windows-msvc.exe", toolName: "mufeedvh/code2prompt", want: "code2prompt.exe"},
		{name: "docker-compose-linux-x86_64", toolName: "docker-compose", want: "docker-compose"},
		{name: "compose-linux-x86_64", toolName: "compose", want: "compose"},
		{name: "binary-linux", want: "binary"},
		{name: "binary-x86_64", want: "binary"},
		{name: "binary_arm64", want: "binary"},
		{name: "tool-v1.2.3", want: "tool"},
		{name: "app-2.0.0", want: "app"},
		{name: "binary_v3.2.1", want: "binary"},
		{name: "tool-1.0.0-alpha", want: "tool"},
		{name: "app-v2.0.0-rc1", want: "app"},
		{name: "docker-compose-v2.29.1", toolName: "docker-compose", want: "docker-compose"},
		{name: "compose-2.29.1", toolName: "compose", want: "compose"},
		{name: "simple-tool", want: "simple-tool"},
		{name: "app-linux-x64.exe", want: "app.exe"},
		{name: "tool-v1.2.3-windows.bat", want: "tool.bat"},
		{name: "script-darwin-arm64.sh", want: "script.sh"},
		{name: "app-linux.AppImage", want: "app.AppImage"},
		{name: "opengrep_osx_arm64", toolName: "opengrep/opengrep", want: "opengrep"},
		{name: "opengrep_manylinux_x86", toolName: "opengrep/opengrep", want: "opengrep"},
		{name: "opengrep_musllinux_x86", toolName: "opengrep/opengrep", want: "opengrep"},
		{name: "linux", want: "linux"},
		{name: "", want: ""},
	}
	for _, test := range tests {
		if got := CleanBinaryName(test.name, test.toolName); got != test.want {
			t.Errorf("CleanBinaryName(%q, %q) = %q, want %q", test.name, test.toolName, got, test.want)
		}
	}
}

func TestCleanBinaryNameUsesNearestValidPlatformSuffix(t *testing.T) {
	for _, test := range []struct {
		name string
		want string
	}{
		{name: "code2prompt-x86_64-pc-windows-msvc", want: "code2prompt"},
		{name: "tool-v1.2.3-linux-x86_64", want: "tool"},
	} {
		if got := CleanBinaryName(test.name, ""); got != test.want {
			t.Errorf("CleanBinaryName(%q) = %q, want %q", test.name, got, test.want)
		}
	}
}
