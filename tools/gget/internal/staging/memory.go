package staging

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/go-git/go-billy/v5"
)

// MemoryStats contains effective memory available to this process, in bytes.
// Total and Available already include cgroup limits when read from the system.
type MemoryStats struct {
	Total     int64
	Available int64
}

type memoryFileLayout struct {
	meminfo  string
	cgroupV2 string
	cgroupV1 string
}

func systemMemoryStats() (MemoryStats, error) {
	return readMemoryStats(memoryFileLayout{
		meminfo:  "/proc/meminfo",
		cgroupV2: "/sys/fs/cgroup",
		cgroupV1: "/sys/fs/cgroup/memory",
	})
}

func readMemoryStats(layout memoryFileLayout) (MemoryStats, error) {
	data, err := os.ReadFile(layout.meminfo)
	if err != nil {
		return MemoryStats{}, err
	}
	stats, err := parseMeminfo(data)
	if err != nil {
		return MemoryStats{}, err
	}

	v2Limit, v2Limited, err := readCgroupLimit(filepath.Join(layout.cgroupV2, "memory.max"))
	if err != nil {
		return MemoryStats{}, err
	}
	if v2Limited {
		current, err := readCgroupValue(filepath.Join(layout.cgroupV2, "memory.current"))
		if err != nil {
			return MemoryStats{}, err
		}
		return tightenMemory(stats, v2Limit, current), nil
	}

	v1Limit, v1Limited, err := readCgroupLimit(filepath.Join(layout.cgroupV1, "memory.limit_in_bytes"))
	if err != nil {
		return MemoryStats{}, err
	}
	if v1Limited {
		current, err := readCgroupValue(filepath.Join(layout.cgroupV1, "memory.usage_in_bytes"))
		if err != nil {
			return MemoryStats{}, err
		}
		return tightenMemory(stats, v1Limit, current), nil
	}
	return stats, nil
}

func parseMeminfo(data []byte) (MemoryStats, error) {
	values := make(map[string]int64, 2)
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 || (fields[0] != "MemTotal:" && fields[0] != "MemAvailable:") {
			continue
		}
		value, err := strconv.ParseInt(fields[1], 10, 64)
		if err != nil || value < 0 {
			return MemoryStats{}, fmt.Errorf("invalid %s", fields[0])
		}
		if len(fields) >= 3 {
			if fields[2] != "kB" {
				return MemoryStats{}, fmt.Errorf("unsupported %s unit", fields[0])
			}
			if value > (int64(^uint64(0)>>1) / 1024) {
				return MemoryStats{}, fmt.Errorf("%s overflows bytes", fields[0])
			}
			value *= 1024
		}
		values[fields[0]] = value
	}
	total, hasTotal := values["MemTotal:"]
	available, hasAvailable := values["MemAvailable:"]
	if !hasTotal || !hasAvailable || total <= 0 || available < 0 {
		return MemoryStats{}, errors.New("MemTotal and MemAvailable are required")
	}
	return MemoryStats{Total: total, Available: available}, nil
}

// readCgroupLimit returns limited=false for an absent file or an explicit
// unlimited value. A present malformed file is an error, which makes memory
// staging fail closed to disk.
func readCgroupLimit(name string) (limit int64, limited bool, err error) {
	data, err := os.ReadFile(name)
	if errors.Is(err, os.ErrNotExist) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	text := strings.TrimSpace(string(data))
	if text == "max" {
		return 0, false, nil
	}
	value, err := strconv.ParseInt(text, 10, 64)
	if err != nil || value <= 0 {
		return 0, false, errors.New("invalid cgroup memory limit")
	}
	// Linux v1 reports an unlimited limit as a very large page-aligned value.
	if strings.HasSuffix(name, "memory.limit_in_bytes") && value >= 1<<60 {
		return 0, false, nil
	}
	return value, true, nil
}

func readCgroupValue(name string) (int64, error) {
	data, err := os.ReadFile(name)
	if err != nil {
		return 0, err
	}
	value, err := strconv.ParseInt(strings.TrimSpace(string(data)), 10, 64)
	if err != nil || value < 0 {
		return 0, errors.New("invalid cgroup memory usage")
	}
	return value, nil
}

func tightenMemory(stats MemoryStats, limit, current int64) MemoryStats {
	if limit > 0 && limit < stats.Total {
		stats.Total = limit
	}
	remaining := limit - current
	if remaining < 0 {
		remaining = 0
	}
	if remaining < stats.Available {
		stats.Available = remaining
	}
	return stats
}

var errMemoryBudget = errors.New("staging: memory budget exceeded")

// budgetFS accounts for the compressed input plus every logical file byte
// written during extraction. It refuses a write before exceeding the budget;
// Stage recognizes errMemoryBudget and retries on disk.
type budgetFS struct {
	billy.Filesystem
	limit int64

	mu   sync.Mutex
	used int64
}

func newBudgetFS(fs billy.Filesystem, limit int64) *budgetFS {
	return &budgetFS{Filesystem: fs, limit: limit}
}

func (fs *budgetFS) Create(name string) (billy.File, error) {
	file, err := fs.Filesystem.Create(name)
	if err != nil {
		return nil, err
	}
	return &budgetFile{File: file, fs: fs}, nil
}

func (fs *budgetFS) OpenFile(name string, flag int, perm os.FileMode) (billy.File, error) {
	file, err := fs.Filesystem.OpenFile(name, flag, perm)
	if err != nil {
		return nil, err
	}
	return &budgetFile{File: file, fs: fs}, nil
}

func (fs *budgetFS) charge(n int) error {
	if n == 0 {
		return nil
	}
	fs.mu.Lock()
	defer fs.mu.Unlock()
	if n < 0 || fs.limit < 0 || int64(n) > fs.limit-fs.used {
		return errMemoryBudget
	}
	fs.used += int64(n)
	return nil
}

type budgetFile struct {
	billy.File
	fs *budgetFS
}

func (file *budgetFile) Write(p []byte) (int, error) {
	if err := file.fs.charge(len(p)); err != nil {
		return 0, err
	}
	n, err := file.File.Write(p)
	if err != nil || n != len(p) {
		file.fs.mu.Lock()
		file.fs.used -= int64(len(p) - n)
		file.fs.mu.Unlock()
	}
	if err == nil && n != len(p) {
		err = io.ErrShortWrite
	}
	return n, err
}
