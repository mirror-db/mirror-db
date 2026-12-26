package staging

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

type installItem struct {
	rel    string
	source string
	target string
}

// merge performs a complete source and target validation before creating or
// replacing anything. Thus extraction, validation, cancellation, and preflight
// failures leave every old payload file untouched.
func (s *Stage) merge(ctx context.Context) ([]string, error) {
	root, err := s.payloadRoot()
	if err != nil {
		return nil, fmt.Errorf("staging: select payload root: %w", err)
	}
	sourceRoot := filepath.Join(s.lifecycle.tempDir, filepath.FromSlash(root))
	items, directories, err := s.planMerge(ctx, sourceRoot)
	if err != nil {
		return nil, err
	}
	for _, directory := range directories {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err := makeInstallDirectory(s.installDir, directory); err != nil {
			return nil, fmt.Errorf("staging: create payload directory: %w", err)
		}
	}
	installed := make([]string, 0, len(items))
	for _, item := range items {
		if err := ctx.Err(); err != nil {
			return installed, err
		}
		// Repeat the link/type checks immediately before rename. Rename replaces
		// a final directory entry atomically and never writes through a symlink.
		if err := validateInstallTarget(s.installDir, item.rel, false); err != nil {
			return installed, err
		}
		if err := os.Rename(item.source, item.target); err != nil {
			return installed, fmt.Errorf("staging: atomically install %s: %w", item.rel, err)
		}
		installed = append(installed, item.target)
	}
	sort.Strings(installed)
	return installed, nil
}

func (s *Stage) planMerge(ctx context.Context, sourceRoot string) ([]installItem, []string, error) {
	var items []installItem
	directorySet := make(map[string]struct{})
	err := filepath.WalkDir(sourceRoot, func(name string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if name == sourceRoot {
			return nil
		}
		rel, err := filepath.Rel(sourceRoot, name)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if !fs.ValidPath(rel) || rel == "." || rel == ".." || strings.HasPrefix(rel, "../") {
			return fmt.Errorf("staging: unsafe payload path %q", rel)
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		target := filepath.Join(s.installDir, filepath.FromSlash(rel))
		switch {
		case info.Mode()&fs.ModeSymlink != 0:
			linkTarget, err := os.Readlink(name)
			if err != nil {
				return err
			}
			// Auto-strip changes the link's location. Validate again against the
			// final installation-relative path, never against the old archive root.
			if !s.opts.AllowSymlinkEscape && symlinkEscapes(rel, linkTarget) {
				return fmt.Errorf("staging: payload symlink %q escapes after auto-strip", rel)
			}
			items = append(items, installItem{rel: rel, source: name, target: target})
		case info.IsDir():
			directorySet[rel] = struct{}{}
			for parent := path.Dir(rel); parent != "." && parent != "/"; parent = path.Dir(parent) {
				directorySet[parent] = struct{}{}
			}
		case info.Mode().IsRegular():
			items = append(items, installItem{rel: rel, source: name, target: target})
			for parent := path.Dir(rel); parent != "." && parent != "/"; parent = path.Dir(parent) {
				directorySet[parent] = struct{}{}
			}
		default:
			return fmt.Errorf("staging: payload %q has unsupported mode %s", rel, info.Mode())
		}
		return nil
	})
	if err != nil {
		return nil, nil, fmt.Errorf("staging: inspect payload: %w", err)
	}
	for _, item := range items {
		if err := validateInstallTarget(s.installDir, item.rel, false); err != nil {
			return nil, nil, err
		}
	}
	directories := make([]string, 0, len(directorySet))
	for directory := range directorySet {
		if err := validateInstallTarget(s.installDir, directory, true); err != nil {
			return nil, nil, err
		}
		directories = append(directories, directory)
	}
	sort.Slice(directories, func(i, j int) bool {
		left, right := strings.Count(directories[i], "/"), strings.Count(directories[j], "/")
		if left == right {
			return directories[i] < directories[j]
		}
		return left < right
	})
	sort.Slice(items, func(i, j int) bool { return items[i].rel < items[j].rel })
	return items, directories, nil
}

func validateInstallTarget(root, rel string, directory bool) error {
	if !fs.ValidPath(rel) || rel == "." {
		return fmt.Errorf("staging: invalid install path %q", rel)
	}
	parts := strings.Split(rel, "/")
	current := root
	for index, part := range parts {
		current = filepath.Join(current, part)
		info, err := os.Lstat(current)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return fmt.Errorf("staging: inspect install target %q: %w", rel, err)
		}
		last := index == len(parts)-1
		if !last {
			if info.Mode()&fs.ModeSymlink != 0 || !info.IsDir() {
				return fmt.Errorf("staging: install parent %q is a symlink or non-directory", current)
			}
			continue
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			return fmt.Errorf("staging: refusing to replace or traverse install symlink %q", current)
		}
		if directory && !info.IsDir() {
			return fmt.Errorf("staging: install directory %q conflicts with a file", current)
		}
		if !directory && !info.Mode().IsRegular() {
			return fmt.Errorf("staging: install file %q conflicts with a non-regular file", current)
		}
	}
	return nil
}

func makeInstallDirectory(root, rel string) error {
	parts := strings.Split(rel, "/")
	current := root
	for _, part := range parts {
		current = filepath.Join(current, part)
		info, err := os.Lstat(current)
		if err == nil {
			if info.Mode()&fs.ModeSymlink != 0 || !info.IsDir() {
				return fmt.Errorf("%q is a symlink or non-directory", current)
			}
			continue
		}
		if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err := os.Mkdir(current, 0o755); err != nil && !errors.Is(err, os.ErrExist) {
			return err
		}
	}
	return nil
}
