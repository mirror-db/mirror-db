// Package staging downloads, extracts, and installs release assets without
// exposing partially written payload files.
package staging

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"

	"github.com/go-git/go-billy/v5/memfs"
)

const archiveName = "asset.download"

// Options describes one asset installation.
type Options struct {
	AssetName  string
	ToolName   string
	InstallDir string

	// DeclaredSize is the download's Content-Length. Values less than one mean
	// unknown and disable the in-memory optimization.
	DeclaredSize int64

	// AllowSymlinkEscape preserves archive symlinks which point outside the
	// installation tree. Installation never follows those links.
	AllowSymlinkEscape bool

	// MemoryStats replaces the system memory probe. It is primarily useful for
	// tests. A nil function reads /proc/meminfo and the process's cgroup files.
	MemoryStats func() (MemoryStats, error)
}

// Stage receives one downloaded asset and turns it into an installed payload.
// A Stage is not safe for concurrent Write, Install, or Close calls.
//
// Write makes Stage compatible with hashing wrappers such as io.MultiWriter.
// Call Install once the download is complete, and always call Close.
type Stage struct {
	mu sync.Mutex

	opts       Options
	installDir string
	format     assetFormat
	lifecycle  *lifecycle
	closed     bool
	installing bool
}

// New creates a Stage. Disk staging is placed below InstallDir so final
// installation can use same-filesystem atomic renames.
func New(opts Options) (*Stage, error) {
	if opts.AssetName == "" || opts.ToolName == "" || opts.InstallDir == "" {
		return nil, errors.New("staging: asset name, tool name, and install directory are required")
	}
	format, err := detectFormat(opts.AssetName)
	if err != nil {
		return nil, err
	}
	installDir, err := filepath.Abs(opts.InstallDir)
	if err != nil {
		return nil, fmt.Errorf("staging: resolve install directory: %w", err)
	}
	if err := os.MkdirAll(installDir, 0o755); err != nil {
		return nil, fmt.Errorf("staging: create install directory: %w", err)
	}
	if info, err := os.Lstat(installDir); err != nil {
		return nil, fmt.Errorf("staging: inspect install directory: %w", err)
	} else if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return nil, errors.New("staging: install directory must be a real directory, not a symlink")
	}

	s := &Stage{opts: opts, installDir: installDir, format: format, lifecycle: &lifecycle{}}
	if s.eligibleForMemory() {
		s.lifecycle.memory = true
		mem := memfs.New()
		s.lifecycle.budget = newBudgetFS(mem, s.lifecycle.memoryBudget())
		s.lifecycle.fs = s.lifecycle.budget
	} else if err := s.lifecycle.useDisk(s.installDir); err != nil {
		return nil, err
	}
	if err := s.lifecycle.openArchiveWriter(); err != nil {
		_ = s.Close()
		return nil, err
	}
	return s, nil
}

// NewStage is an explicit alias for New.
func NewStage(opts Options) (*Stage, error) { return New(opts) }

// Memory reports whether staging currently resides in memory. It becomes
// false if the budget forces a disk fallback or before an in-memory payload is
// committed to disk.
func (s *Stage) Memory() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lifecycle.memory
}

// Write receives the next downloaded bytes. Disk mode streams directly to the
// archive file and never buffers the complete asset in RAM.
func (s *Stage) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return 0, errors.New("staging: write after Close")
	}
	if s.installing {
		return 0, errors.New("staging: write after Install")
	}
	if len(p) == 0 {
		return 0, nil
	}

	n, err := s.lifecycle.archive.Write(p)
	if !errors.Is(err, errMemoryBudget) {
		return n, err
	}
	if closeErr := s.lifecycle.archive.Close(); closeErr != nil {
		return 0, closeErr
	}
	s.lifecycle.archive = nil
	if promoteErr := s.lifecycle.promoteArchiveToDisk(context.Background(), s.installDir); promoteErr != nil {
		return 0, fmt.Errorf("staging: fall back to disk: %w", promoteErr)
	}
	return s.lifecycle.archive.Write(p)
}

// Install extracts and validates the complete asset, then merges its payload
// into InstallDir. Existing unrelated files are left alone. Each payload file
// is installed by an atomic rename and the returned list contains final file
// and symlink paths in lexical order.
func (s *Stage) Install(ctx context.Context) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, errors.New("staging: install after Close")
	}
	if s.installing {
		return nil, errors.New("staging: Install may only be called once")
	}
	s.installing = true
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if s.lifecycle.archive != nil {
		if err := s.lifecycle.archive.Close(); err != nil {
			return nil, fmt.Errorf("staging: close downloaded asset: %w", err)
		}
		s.lifecycle.archive = nil
	}

	for {
		err := s.extract(ctx)
		if !errors.Is(err, errMemoryBudget) || !s.lifecycle.memory {
			if err != nil {
				return nil, err
			}
			break
		}
		if err := s.lifecycle.promoteArchiveToDisk(ctx, s.installDir); err != nil {
			return nil, fmt.Errorf("staging: fall back to disk: %w", err)
		}
	}

	if s.lifecycle.memory {
		if err := s.lifecycle.materializeTree(ctx, s.installDir); err != nil {
			return nil, fmt.Errorf("staging: prepare atomic installation: %w", err)
		}
	}
	return s.merge(ctx)
}

// Close removes all staging files. It is safe to call more than once.
func (s *Stage) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	return s.lifecycle.close()
}

func (s *Stage) eligibleForMemory() bool {
	if s.opts.DeclaredSize < 1 {
		return false
	}
	probe := s.opts.MemoryStats
	if probe == nil {
		probe = systemMemoryStats
	}
	stats, err := probe()
	if err != nil || stats.Total <= 0 || stats.Available < 0 {
		return false
	}
	eligible := s.opts.DeclaredSize < stats.Total/100 && stats.Available > stats.Total/20
	if eligible {
		s.lifecycle.memorySize = stats.Total
	}
	return eligible
}

func copyContext(ctx context.Context, dst io.Writer, src io.Reader) (int64, error) {
	buffer := make([]byte, 128*1024)
	var written int64
	for {
		if err := ctx.Err(); err != nil {
			return written, err
		}
		n, readErr := src.Read(buffer)
		if n > 0 {
			wn, writeErr := dst.Write(buffer[:n])
			written += int64(wn)
			if writeErr != nil {
				return written, writeErr
			}
			if wn != n {
				return written, io.ErrShortWrite
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				return written, nil
			}
			return written, readErr
		}
	}
}
