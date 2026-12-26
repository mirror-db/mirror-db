package staging

import (
	"archive/tar"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"

	"github.com/go-git/go-billy/v5"
	"github.com/mirror-db/mirror-db/tools/gget/internal/asset"
)

type entryKind uint8

const (
	entryDirectory entryKind = iota + 1
	entryRegular
	entrySymlink
	entryHardlink
)

type hardlink struct {
	name   string
	target string
}

type archiveState struct {
	allowEscape bool
	entries     map[string]entryKind
	hardlinks   []hardlink
}

func newArchiveState(allowEscape bool) *archiveState {
	return &archiveState{allowEscape: allowEscape, entries: make(map[string]entryKind)}
}

func cleanArchivePath(name string, directory bool) (string, error) {
	if name == "" || strings.IndexByte(name, 0) >= 0 {
		return "", errors.New("archive contains an empty or NUL path")
	}
	if strings.HasPrefix(name, "/") || strings.HasPrefix(name, `\`) {
		return "", fmt.Errorf("archive contains absolute path %q", name)
	}
	// Reject backslashes rather than allowing a Windows traversal spelling to
	// become a surprising filename on Linux.
	if strings.Contains(name, `\`) {
		return "", fmt.Errorf("archive path %q contains a backslash", name)
	}
	for len(name) > 1 && strings.HasPrefix(name, "./") {
		name = strings.TrimPrefix(name, "./")
	}
	if directory {
		name = strings.TrimSuffix(name, "/")
	}
	clean := path.Clean(name)
	if clean == "." {
		return "", nil
	}
	if clean == ".." || strings.HasPrefix(clean, "../") {
		return "", fmt.Errorf("archive path %q escapes the extraction tree", name)
	}
	if !fs.ValidPath(clean) {
		return "", fmt.Errorf("archive path %q is not local", name)
	}
	return clean, nil
}

func safeFileMode(mode fs.FileMode, single bool) fs.FileMode {
	if single {
		return 0o755
	}
	perm := mode.Perm() & 0o777
	// Never propagate group/world-writable archive modes. Owner permissions
	// and mise's executable-bit behavior stay intact.
	perm &^= 0o022
	if perm == 0 {
		perm = 0o644
	}
	return perm
}

func singleFileName(name, toolName string, raw bool) string {
	base := path.Base(name)
	if !raw {
		base = strings.TrimSuffix(base, path.Ext(base))
	}
	return asset.CleanBinaryName(base, toolName)
}

func (s *Stage) writeSingle(ctx context.Context, source io.Reader, name string) error {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\`) {
		return fmt.Errorf("unsafe installed binary name %q", name)
	}
	state := newArchiveState(false)
	if err := state.regularStart(name); err != nil {
		return err
	}
	return state.writeRegular(ctx, s.lifecycle.fs, name, source, 0o755)
}

func (state *archiveState) reserve(name string, kind entryKind) error {
	if previous, exists := state.entries[name]; exists && !(previous == entryDirectory && kind == entryDirectory) {
		return fmt.Errorf("duplicate or conflicting archive path %q", name)
	}
	state.entries[name] = kind
	return nil
}

func (state *archiveState) directory(filesystem billy.Filesystem, name string) error {
	if previous, exists := state.entries[name]; exists && previous != entryDirectory {
		return fmt.Errorf("archive path %q is both a file and directory", name)
	}
	if err := secureMkdirAll(filesystem, path.Join("tree", name)); err != nil {
		return err
	}
	state.entries[name] = entryDirectory
	return nil
}

func (state *archiveState) regularStart(name string) error {
	return state.reserve(name, entryRegular)
}

func (state *archiveState) writeRegular(ctx context.Context, filesystem billy.Filesystem, name string, source io.Reader, mode fs.FileMode) error {
	fullName := path.Join("tree", name)
	if err := secureMkdirAll(filesystem, path.Dir(fullName)); err != nil {
		return err
	}
	file, err := secureCreate(filesystem, fullName, mode)
	if err != nil {
		return err
	}
	_, copyErr := copyContext(ctx, file, source)
	closeErr := file.Close()
	if copyErr != nil {
		return copyErr
	}
	return closeErr
}

func (state *archiveState) symlink(filesystem billy.Filesystem, name, target string) error {
	if target == "" || strings.IndexByte(target, 0) >= 0 {
		return fmt.Errorf("archive symlink %q has an invalid target", name)
	}
	if !state.allowEscape && symlinkEscapes(name, target) {
		return fmt.Errorf("archive symlink %q escapes the installation tree", name)
	}
	if err := secureMkdirAll(filesystem, path.Dir(path.Join("tree", name))); err != nil {
		return err
	}
	return secureSymlink(filesystem, path.Join("tree", name), target)
}

func symlinkEscapes(name, target string) bool {
	if path.IsAbs(target) || strings.HasPrefix(target, `\`) {
		return true
	}
	resolved := path.Clean(path.Join(path.Dir(name), target))
	return resolved == ".." || strings.HasPrefix(resolved, "../")
}

func (state *archiveState) finish(ctx context.Context, filesystem billy.Filesystem) error {
	for _, link := range state.hardlinks {
		targetInfo, err := filesystem.Lstat(path.Join("tree", link.target))
		if err != nil {
			return fmt.Errorf("hardlink %q target: %w", link.name, err)
		}
		if !targetInfo.Mode().IsRegular() {
			return fmt.Errorf("hardlink %q does not target a regular file", link.name)
		}
		source, err := filesystem.Open(path.Join("tree", link.target))
		if err != nil {
			return err
		}
		writeErr := state.writeRegular(ctx, filesystem, link.name, source, safeFileMode(targetInfo.Mode(), false))
		closeErr := source.Close()
		if writeErr != nil {
			return writeErr
		}
		if closeErr != nil {
			return closeErr
		}
	}
	return nil
}

func (s *Stage) extractTar(ctx context.Context, reader *tar.Reader) error {
	state := newArchiveState(s.opts.AllowSymlinkEscape)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		isDir := header.Typeflag == tar.TypeDir
		rel, err := cleanArchivePath(header.Name, isDir)
		if err != nil {
			return err
		}
		if rel == "" {
			if isDir {
				continue
			}
			return errors.New("empty tar entry name")
		}
		switch header.Typeflag {
		case tar.TypeXGlobalHeader:
			continue
		case tar.TypeDir:
			err = state.directory(s.lifecycle.fs, rel)
		case tar.TypeReg, tar.TypeRegA:
			if err = state.regularStart(rel); err == nil {
				err = state.writeRegular(ctx, s.lifecycle.fs, rel, reader, safeFileMode(header.FileInfo().Mode(), false))
			}
		case tar.TypeSymlink:
			if err = state.reserve(rel, entrySymlink); err == nil {
				err = state.symlink(s.lifecycle.fs, rel, header.Linkname)
			}
		case tar.TypeLink:
			var target string
			target, err = cleanArchivePath(header.Linkname, false)
			if err == nil && target == "" {
				err = errors.New("empty hardlink target")
			}
			if err == nil {
				err = state.reserve(rel, entryHardlink)
			}
			if err == nil {
				state.hardlinks = append(state.hardlinks, hardlink{name: rel, target: target})
			}
		default:
			return fmt.Errorf("unsupported tar entry type %d for %q", header.Typeflag, rel)
		}
		if err != nil {
			return err
		}
	}
	return state.finish(ctx, s.lifecycle.fs)
}

func secureMkdirAll(filesystem billy.Filesystem, name string) error {
	if name == "." || name == "" {
		return nil
	}
	parts := strings.Split(path.Clean(name), "/")
	current := ""
	for _, part := range parts {
		if part == "" || part == "." {
			continue
		}
		current = path.Join(current, part)
		info, err := filesystem.Lstat(current)
		if err == nil {
			if info.Mode()&fs.ModeSymlink != 0 || !info.IsDir() {
				return fmt.Errorf("extraction parent %q is not a real directory", current)
			}
			continue
		}
		if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err := filesystem.MkdirAll(current, 0o755); err != nil {
			return err
		}
		info, err = filesystem.Lstat(current)
		if err != nil {
			return err
		}
		if info.Mode()&fs.ModeSymlink != 0 || !info.IsDir() {
			return fmt.Errorf("extraction parent %q is not a real directory", current)
		}
	}
	return nil
}

func secureCreate(filesystem billy.Filesystem, name string, mode fs.FileMode) (billy.File, error) {
	if info, err := filesystem.Lstat(name); err == nil {
		return nil, fmt.Errorf("extraction target %q already exists (%s)", name, info.Mode())
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	file, err := filesystem.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return nil, err
	}
	if changer, ok := file.(interface{ Chmod(os.FileMode) error }); ok {
		if err := changer.Chmod(mode); err != nil {
			_ = file.Close()
			return nil, err
		}
	}
	return file, nil
}

func secureSymlink(filesystem billy.Filesystem, name, target string) error {
	if _, err := filesystem.Lstat(name); err == nil {
		return fmt.Errorf("extraction target %q already exists", name)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return filesystem.Symlink(target, name)
}

func (s *Stage) payloadRoot() (string, error) {
	entries, err := s.lifecycle.fs.ReadDir("tree")
	if err != nil {
		return "", err
	}
	if len(entries) == 1 && entries[0].IsDir() && entries[0].Mode()&fs.ModeSymlink == 0 {
		return path.Join("tree", entries[0].Name()), nil
	}
	return "tree", nil
}

func (s *Stage) repairLoneZipBinary(ctx context.Context) error {
	root, err := s.payloadRoot()
	if err != nil {
		return err
	}
	var files []string
	var walk func(string) error
	walk = func(directory string) error {
		entries, err := s.lifecycle.fs.ReadDir(directory)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			name := path.Join(directory, entry.Name())
			if entry.Mode()&fs.ModeSymlink != 0 {
				continue
			}
			if entry.IsDir() {
				if err := walk(name); err != nil {
					return err
				}
			} else if entry.Mode().IsRegular() {
				files = append(files, name)
			}
		}
		return nil
	}
	if err := walk(root); err != nil {
		return err
	}
	if len(files) != 1 {
		return nil
	}
	info, err := s.lifecycle.fs.Lstat(files[0])
	if err != nil {
		return err
	}
	if info.Mode().Perm()&0o111 != 0 {
		return nil
	}
	input, err := s.lifecycle.fs.Open(files[0])
	if err != nil {
		return err
	}
	temporary := files[0] + ".gget-mode-repair"
	output, err := secureCreate(s.lifecycle.fs, temporary, 0o755)
	if err != nil {
		_ = input.Close()
		return err
	}
	_, copyErr := copyContext(ctx, output, input)
	outputCloseErr := output.Close()
	inputCloseErr := input.Close()
	if copyErr != nil {
		return copyErr
	}
	if outputCloseErr != nil {
		return outputCloseErr
	}
	if inputCloseErr != nil {
		return inputCloseErr
	}
	if err := s.lifecycle.fs.Remove(files[0]); err != nil {
		return err
	}
	return s.lifecycle.fs.Rename(temporary, files[0])
}
