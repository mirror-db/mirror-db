package staging

import (
	"io/fs"
	"testing"
)

func TestSafeFileMode(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		mode   fs.FileMode
		single bool
		want   fs.FileMode
	}{
		{name: "raw executable", mode: 0o600, single: true, want: 0o755},
		{name: "archive executable", mode: 0o751, want: 0o751},
		{name: "archive document", mode: 0o640, want: 0o640},
		{name: "world writable", mode: 0o777, want: 0o755},
		{name: "group writable", mode: 0o666, want: 0o644},
		{name: "zero mode", mode: 0, want: 0o644},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := safeFileMode(tt.mode, tt.single); got != tt.want {
				t.Fatalf("safeFileMode(%#o, %v) = %#o, want %#o", tt.mode, tt.single, got, tt.want)
			}
		})
	}
}
