package staging

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"

	"github.com/go-git/go-billy/v5"
	"github.com/go-git/go-billy/v5/osfs"
)

// lifecycle owns every memory/disk state and transition used by Stage. Tar/ZIP
// extraction and merge validation deliberately live outside this module.
type lifecycle struct {
	memory     bool
	memorySize int64
	budget     *budgetFS
	fs         billy.Filesystem
	tempDir    string
	archive    billy.File
}

func (l *lifecycle) memoryBudget() int64 {
	return l.memorySize / 50
}

func (l *lifecycle) openArchiveWriter() error {
	file, err := l.fs.OpenFile(archiveName, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("staging: create download file: %w", err)
	}
	l.archive = file
	return nil
}

func (l *lifecycle) useDisk(installDir string) error {
	tempDir, err := os.MkdirTemp(installDir, ".gget-stage-*")
	if err != nil {
		return fmt.Errorf("staging: create temporary directory: %w", err)
	}
	l.tempDir = tempDir
	l.fs = osfs.New(tempDir)
	l.budget = nil
	l.memory = false
	return nil
}

// promoteArchiveToDisk preserves the downloaded bytes and abandons any partial
// extracted tree. The caller subsequently restarts extraction from the archive.
func (l *lifecycle) promoteArchiveToDisk(ctx context.Context, installDir string) error {
	if !l.memory {
		if l.archive == nil {
			return l.openArchiveAppend()
		}
		return nil
	}
	source, err := l.fs.Open(archiveName)
	if err != nil {
		return err
	}
	defer source.Close()
	if err := l.useDisk(installDir); err != nil {
		return err
	}
	destination, err := l.fs.OpenFile(archiveName, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := copyContext(ctx, destination, source); err != nil {
		_ = destination.Close()
		return err
	}
	if err := destination.Close(); err != nil {
		return err
	}
	return l.openArchiveAppend()
}

func (l *lifecycle) openArchiveAppend() error {
	file, err := l.fs.OpenFile(archiveName, os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	l.archive = file
	return nil
}

// materializeTree copies only the validated extracted tree to disk. The
// download archive is no longer needed. Renaming from this directory into
// InstallDir is atomic because both are on the same filesystem.
func (l *lifecycle) materializeTree(ctx context.Context, installDir string) error {
	oldFS := l.fs
	if err := l.useDisk(installDir); err != nil {
		return err
	}
	return copyTree(ctx, oldFS, "tree", l.fs, "tree")
}

func copyTree(ctx context.Context, source billy.Filesystem, sourceRoot string, destination billy.Filesystem, destinationRoot string) error {
	if err := secureMkdirAll(destination, destinationRoot); err != nil {
		return err
	}
	entries, err := source.ReadDir(sourceRoot)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		sourceName := path.Join(sourceRoot, entry.Name())
		destinationName := path.Join(destinationRoot, entry.Name())
		info, err := source.Lstat(sourceName)
		if err != nil {
			return err
		}
		switch {
		case info.Mode()&fs.ModeSymlink != 0:
			target, err := source.Readlink(sourceName)
			if err != nil {
				return err
			}
			if err := secureSymlink(destination, destinationName, target); err != nil {
				return err
			}
		case info.IsDir():
			if err := copyTree(ctx, source, sourceName, destination, destinationName); err != nil {
				return err
			}
		case info.Mode().IsRegular():
			input, err := source.Open(sourceName)
			if err != nil {
				return err
			}
			if err := secureMkdirAll(destination, path.Dir(destinationName)); err != nil {
				_ = input.Close()
				return err
			}
			output, err := secureCreate(destination, destinationName, info.Mode().Perm())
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
		default:
			return fmt.Errorf("unsupported staged file type %s", info.Mode())
		}
	}
	return nil
}

func (l *lifecycle) close() error {
	var err error
	if l.archive != nil {
		err = l.archive.Close()
		l.archive = nil
	}
	if l.tempDir != "" {
		err = errors.Join(err, os.RemoveAll(l.tempDir))
		l.tempDir = ""
	}
	l.fs = nil
	l.budget = nil
	return err
}
