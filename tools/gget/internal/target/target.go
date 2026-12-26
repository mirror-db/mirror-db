// Package target detects the Linux architecture and C library used for asset
// selection. gget deliberately has no non-Linux target implementation.
package target

import (
	"fmt"
	"os"
	"runtime"
	"strings"

	"github.com/mirror-db/mirror-db/tools/gget/internal/asset"
)

// Current detects the running Linux target.
func Current() (asset.Target, error) {
	if runtime.GOOS != "linux" {
		return asset.Target{}, fmt.Errorf("gget supports Linux only (current OS is %s)", runtime.GOOS)
	}
	libc, err := DetectLibc()
	if err != nil {
		return asset.Target{}, err
	}
	return asset.Target{Arch: runtime.GOARCH, Libc: libc}, nil
}

// DetectLibc follows mise's Linux detection order: os-release, GNU loaders,
// musl loaders, then the GNU default.
func DetectLibc() (string, error) {
	return detectLibc("/etc/os-release", []string{"/lib", "/lib64"})
}

func detectLibc(osReleasePath string, libDirs []string) (string, error) {
	if data, err := os.ReadFile(osReleasePath); err == nil {
		id := osReleaseValue(data, "ID")
		switch id {
		case "alpine", "postmarketos", "chimera":
			return "musl", nil
		}
	} else if !os.IsNotExist(err) {
		return "", fmt.Errorf("read %s: %w", osReleasePath, err)
	}

	for _, dir := range libDirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			if os.IsNotExist(err) || os.IsPermission(err) {
				continue
			}
			return "", fmt.Errorf("read %s: %w", dir, err)
		}
		for _, entry := range entries {
			if strings.HasPrefix(entry.Name(), "ld-linux-") {
				return "gnu", nil
			}
		}
	}
	for _, dir := range libDirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if strings.HasPrefix(entry.Name(), "ld-musl-") {
				return "musl", nil
			}
		}
	}
	return "gnu", nil
}

func osReleaseValue(data []byte, key string) string {
	for _, line := range strings.Split(string(data), "\n") {
		name, value, ok := strings.Cut(line, "=")
		if !ok || name != key {
			continue
		}
		value = strings.TrimSpace(value)
		value = strings.Trim(value, `"'`)
		return strings.ToLower(value)
	}
	return ""
}
