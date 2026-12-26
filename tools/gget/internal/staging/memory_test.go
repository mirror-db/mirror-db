package staging

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func fixedMemory(total, available int64) func() (MemoryStats, error) {
	return func() (MemoryStats, error) {
		return MemoryStats{Total: total, Available: available}, nil
	}
}

func TestMemoryEligibility(t *testing.T) {
	tests := []struct {
		name       string
		size       int64
		stats      func() (MemoryStats, error)
		wantMemory bool
	}{
		{name: "eligible", size: 999, stats: fixedMemory(100_000, 5_001), wantMemory: true},
		{name: "size boundary is strict", size: 1_000, stats: fixedMemory(100_000, 100_000)},
		{name: "available boundary is strict", size: 100, stats: fixedMemory(100_000, 5_000)},
		{name: "unknown size", size: 0, stats: fixedMemory(100_000, 100_000)},
		{name: "unknown stats", size: 100, stats: func() (MemoryStats, error) { return MemoryStats{}, errors.New("unknown") }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			stage, err := New(Options{
				AssetName: "tool", ToolName: "tool", InstallDir: t.TempDir(),
				DeclaredSize: test.size, MemoryStats: test.stats,
			})
			if err != nil {
				t.Fatal(err)
			}
			defer stage.Close()
			if got := stage.Memory(); got != test.wantMemory {
				t.Fatalf("Memory() = %v, want %v", got, test.wantMemory)
			}
		})
	}
}

func TestExtractionBudgetFallsBackToDisk(t *testing.T) {
	logical := bytes.Repeat([]byte("A"), 30_000)
	input := zipBytes(t, map[string]string{"tool": string(logical)}, map[string]fs.FileMode{"tool": 0o755})
	if len(input) >= 1_000 {
		t.Fatalf("test zip is not compressible enough: %d", len(input))
	}
	installDir := t.TempDir()
	stage, err := New(Options{
		AssetName: "tool.zip", ToolName: "tool", InstallDir: installDir,
		DeclaredSize: int64(len(input)), MemoryStats: fixedMemory(1_000_000, 900_000),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer stage.Close()
	if !stage.Memory() {
		t.Fatal("stage did not start in memory")
	}
	if _, err := stage.Write(input); err != nil {
		t.Fatal(err)
	}
	paths, err := stage.Install(context.Background())
	if err != nil {
		t.Fatalf("budget fallback failed installation: %v", err)
	}
	if stage.Memory() {
		t.Fatal("stage remained in memory after exceeding extraction budget")
	}
	if len(paths) != 1 {
		t.Fatalf("paths = %v", paths)
	}
	requireFile(t, filepath.Join(installDir, "tool"), string(logical), 0o755)
}

func TestDownloadLargerThanDeclarationFallsBackWithoutFailure(t *testing.T) {
	input := bytes.Repeat([]byte("x"), 21_000)
	stage, err := New(Options{
		AssetName: "tool", ToolName: "tool", InstallDir: t.TempDir(),
		DeclaredSize: 1, MemoryStats: fixedMemory(1_000_000, 900_000),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer stage.Close()
	if !stage.Memory() {
		t.Fatal("stage did not start in memory")
	}
	if _, err := stage.Write(input); err != nil {
		t.Fatalf("Write returned budget error instead of falling back: %v", err)
	}
	if stage.Memory() {
		t.Fatal("stage did not fall back to disk")
	}
	if _, err := stage.Install(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestParseMeminfo(t *testing.T) {
	stats, err := parseMeminfo([]byte("MemTotal:        8192 kB\nMemFree: 1 kB\nMemAvailable:    6144 kB\n"))
	if err != nil {
		t.Fatal(err)
	}
	if stats.Total != 8192*1024 || stats.Available != 6144*1024 {
		t.Fatalf("stats = %+v", stats)
	}
	if _, err := parseMeminfo([]byte("MemTotal: 1 kB\n")); err == nil {
		t.Fatal("missing MemAvailable accepted")
	}
	if _, err := parseMeminfo([]byte("MemTotal: nope kB\nMemAvailable: 1 kB\n")); err == nil {
		t.Fatal("malformed MemTotal accepted")
	}
}

func TestCgroupV2TightensMemory(t *testing.T) {
	root := t.TempDir()
	proc := filepath.Join(root, "meminfo")
	v2 := filepath.Join(root, "v2")
	if err := os.Mkdir(v2, 0o755); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, proc, "MemTotal: 8388608 kB\nMemAvailable: 6291456 kB\n")
	writeTestFile(t, filepath.Join(v2, "memory.max"), "2147483648\n")
	writeTestFile(t, filepath.Join(v2, "memory.current"), "536870912\n")
	stats, err := readMemoryStats(memoryFileLayout{meminfo: proc, cgroupV2: v2, cgroupV1: filepath.Join(root, "missing")})
	if err != nil {
		t.Fatal(err)
	}
	if stats.Total != 2147483648 || stats.Available != 1610612736 {
		t.Fatalf("stats = %+v", stats)
	}
}

func TestCgroupV1TightensAndIgnoresUnlimited(t *testing.T) {
	root := t.TempDir()
	proc := filepath.Join(root, "meminfo")
	v1 := filepath.Join(root, "v1")
	if err := os.Mkdir(v1, 0o755); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, proc, "MemTotal: 8388608 kB\nMemAvailable: 6291456 kB\n")
	writeTestFile(t, filepath.Join(v1, "memory.limit_in_bytes"), "1073741824\n")
	writeTestFile(t, filepath.Join(v1, "memory.usage_in_bytes"), "805306368\n")
	stats, err := readMemoryStats(memoryFileLayout{meminfo: proc, cgroupV2: filepath.Join(root, "missing"), cgroupV1: v1})
	if err != nil {
		t.Fatal(err)
	}
	if stats.Total != 1073741824 || stats.Available != 268435456 {
		t.Fatalf("stats = %+v", stats)
	}
	writeTestFile(t, filepath.Join(v1, "memory.limit_in_bytes"), fmt.Sprintf("%d\n", int64(1<<62)))
	stats, err = readMemoryStats(memoryFileLayout{meminfo: proc, cgroupV2: filepath.Join(root, "missing"), cgroupV1: v1})
	if err != nil {
		t.Fatal(err)
	}
	if stats.Total != 8192*1024*1024 || stats.Available != 6144*1024*1024 {
		t.Fatalf("unlimited v1 stats = %+v", stats)
	}
}

func TestMalformedCgroupStatsDisableMemoryOptimization(t *testing.T) {
	root := t.TempDir()
	proc := filepath.Join(root, "meminfo")
	v2 := filepath.Join(root, "v2")
	if err := os.Mkdir(v2, 0o755); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, proc, "MemTotal: 8388608 kB\nMemAvailable: 6291456 kB\n")
	writeTestFile(t, filepath.Join(v2, "memory.max"), "invalid\n")
	_, err := readMemoryStats(memoryFileLayout{meminfo: proc, cgroupV2: v2})
	if err == nil {
		t.Fatal("malformed cgroup limit accepted")
	}
}

func writeTestFile(t *testing.T, name, content string) {
	t.Helper()
	if err := os.WriteFile(name, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}
