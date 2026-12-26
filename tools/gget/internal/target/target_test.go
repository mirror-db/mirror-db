package target

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDetectLibc(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		osRelease string
		loaders   []string
		want      string
	}{
		{name: "Alpine", osRelease: "ID=alpine\n", want: "musl"},
		{name: "postmarketOS", osRelease: "ID=\"postmarketos\"\n", want: "musl"},
		{name: "Chimera", osRelease: "ID=chimera\n", want: "musl"},
		{name: "GNU loader", osRelease: "ID=debian\n", loaders: []string{"ld-linux-x86-64.so.2"}, want: "gnu"},
		{name: "musl loader", osRelease: "ID=other\n", loaders: []string{"ld-musl-x86_64.so.1"}, want: "musl"},
		{name: "fallback", osRelease: "ID=other\n", want: "gnu"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			release := filepath.Join(dir, "os-release")
			if err := os.WriteFile(release, []byte(tt.osRelease), 0o600); err != nil {
				t.Fatal(err)
			}
			lib := filepath.Join(dir, "lib")
			if err := os.Mkdir(lib, 0o700); err != nil {
				t.Fatal(err)
			}
			for _, loader := range tt.loaders {
				if err := os.WriteFile(filepath.Join(lib, loader), nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			got, err := detectLibc(release, []string{lib})
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Fatalf("detectLibc() = %q, want %q", got, tt.want)
			}
		})
	}
}
