package staging

import (
	"archive/tar"
	"archive/zip"
	"compress/bzip2"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"strings"
	"sync"

	"github.com/klauspost/compress/zstd"
	"github.com/ulikunitz/xz"
)

type assetFormat int

const (
	formatRaw assetFormat = iota
	formatTar
	formatTarGzip
	formatTarXZ
	formatTarBzip2
	formatTarZstd
	formatZip
	formatGzip
	formatXZ
	formatBzip2
	formatZstd
)

func detectFormat(name string) (assetFormat, error) {
	lower := strings.ToLower(path.Base(name))
	for _, suffix := range []string{".7z", ".msi", ".dmg", ".pkg", ".deb", ".rpm"} {
		if strings.HasSuffix(lower, suffix) {
			return 0, fmt.Errorf("staging: unsupported installer or archive format %q", suffix)
		}
	}
	switch {
	case strings.HasSuffix(lower, ".tar.gz"), strings.HasSuffix(lower, ".tgz"):
		return formatTarGzip, nil
	case strings.HasSuffix(lower, ".tar.xz"), strings.HasSuffix(lower, ".txz"):
		return formatTarXZ, nil
	case strings.HasSuffix(lower, ".tar.bz2"), strings.HasSuffix(lower, ".tbz"), strings.HasSuffix(lower, ".tbz2"):
		return formatTarBzip2, nil
	case strings.HasSuffix(lower, ".tar.zst"), strings.HasSuffix(lower, ".tzst"):
		return formatTarZstd, nil
	case strings.HasSuffix(lower, ".tar"):
		return formatTar, nil
	case strings.HasSuffix(lower, ".zip"):
		return formatZip, nil
	case strings.HasSuffix(lower, ".gz"):
		return formatGzip, nil
	case strings.HasSuffix(lower, ".xz"):
		return formatXZ, nil
	case strings.HasSuffix(lower, ".bz2"):
		return formatBzip2, nil
	case strings.HasSuffix(lower, ".zst"):
		return formatZstd, nil
	default:
		return formatRaw, nil
	}
}

func (s *Stage) extract(ctx context.Context) error {
	if err := s.lifecycle.fs.MkdirAll("tree", 0o755); err != nil {
		return fmt.Errorf("staging: create extraction directory: %w", err)
	}
	source, err := s.lifecycle.fs.Open(archiveName)
	if err != nil {
		return fmt.Errorf("staging: open downloaded asset: %w", err)
	}
	defer source.Close()

	switch s.format {
	case formatRaw:
		err = s.extractSingle(ctx, source, s.opts.AssetName, s.opts.ToolName, true)
	case formatGzip, formatXZ, formatBzip2, formatZstd:
		var reader io.Reader
		reader, err = decompress(s.format, source)
		if err == nil {
			err = s.extractSingle(ctx, reader, s.opts.AssetName, s.opts.ToolName, false)
			if closer, ok := reader.(io.Closer); ok {
				err = errors.Join(err, closer.Close())
			}
		}
	case formatTar, formatTarGzip, formatTarXZ, formatTarBzip2, formatTarZstd:
		var reader io.Reader
		reader, err = decompress(s.format, source)
		if err == nil {
			err = s.extractTar(ctx, tar.NewReader(reader))
			if s.format != formatTar {
				if closer, ok := reader.(io.Closer); ok {
					err = errors.Join(err, closer.Close())
				}
			}
		}
	case formatZip:
		err = s.extractZip(ctx, source)
	default:
		err = errors.New("staging: unknown asset format")
	}
	if err != nil {
		return fmt.Errorf("staging: extract %s: %w", s.opts.AssetName, err)
	}
	if s.format == formatZip {
		if err := s.repairLoneZipBinary(ctx); err != nil {
			return fmt.Errorf("staging: repair zip executable mode: %w", err)
		}
	}
	return nil
}

func decompress(format assetFormat, source io.Reader) (io.Reader, error) {
	switch format {
	case formatRaw, formatTar:
		return source, nil
	case formatGzip, formatTarGzip:
		return gzip.NewReader(source)
	case formatXZ, formatTarXZ:
		return xz.NewReader(source)
	case formatBzip2, formatTarBzip2:
		return bzip2.NewReader(source), nil
	case formatZstd, formatTarZstd:
		reader, err := zstd.NewReader(source)
		if err != nil {
			return nil, err
		}
		return reader.IOReadCloser(), nil
	default:
		return nil, errors.New("not a compressed stream")
	}
}

func (s *Stage) extractSingle(ctx context.Context, source io.Reader, name, toolName string, raw bool) error {
	cleanName := singleFileName(name, toolName, raw)
	return s.writeSingle(ctx, source, cleanName)
}

// readSeekerAt adapts a billy file to io.ReaderAt without buffering a zip in
// memory. archive/zip does not require concurrent ReadAt calls here, but the
// mutex also keeps shared file offset use correct if its implementation changes.
type readSeekerAt struct {
	mu sync.Mutex
	r  io.ReadSeeker
}

func (r *readSeekerAt) ReadAt(p []byte, offset int64) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, err := r.r.Seek(offset, io.SeekStart); err != nil {
		return 0, err
	}
	n, err := io.ReadFull(r.r, p)
	if err == io.ErrUnexpectedEOF {
		err = io.EOF
	}
	return n, err
}

func (s *Stage) extractZip(ctx context.Context, source interface {
	io.Reader
	io.Seeker
}) error {
	info, err := s.lifecycle.fs.Stat(archiveName)
	if err != nil {
		return err
	}
	reader, err := zip.NewReader(&readSeekerAt{r: source}, info.Size())
	if err != nil {
		return err
	}
	state := newArchiveState(s.opts.AllowSymlinkEscape)
	for _, entry := range reader.File {
		if err := ctx.Err(); err != nil {
			return err
		}
		name := entry.Name
		isDir := entry.FileInfo().IsDir() || strings.HasSuffix(name, "/")
		rel, err := cleanArchivePath(name, isDir)
		if err != nil {
			return err
		}
		if rel == "" {
			if isDir {
				continue
			}
			return errors.New("empty zip entry name")
		}
		mode := entry.Mode()
		switch {
		case isDir:
			if err := state.directory(s.lifecycle.fs, rel); err != nil {
				return err
			}
		case mode&fs.ModeSymlink != 0:
			if err := state.reserve(rel, entrySymlink); err != nil {
				return err
			}
			reader, err := entry.Open()
			if err != nil {
				return err
			}
			target, readErr := io.ReadAll(io.LimitReader(reader, 4097))
			closeErr := reader.Close()
			if readErr != nil {
				return readErr
			}
			if closeErr != nil {
				return closeErr
			}
			if len(target) == 0 || len(target) > 4096 {
				return errors.New("invalid zip symlink target")
			}
			if err := state.symlink(s.lifecycle.fs, rel, string(target)); err != nil {
				return err
			}
		case mode.IsRegular():
			if err := state.regularStart(rel); err != nil {
				return err
			}
			reader, err := entry.Open()
			if err != nil {
				return err
			}
			writeErr := state.writeRegular(ctx, s.lifecycle.fs, rel, reader, safeFileMode(mode, false))
			closeErr := reader.Close()
			if writeErr != nil {
				return writeErr
			}
			if closeErr != nil {
				return closeErr
			}
		default:
			return fmt.Errorf("unsupported zip entry type for %q", rel)
		}
	}
	return state.finish(ctx, s.lifecycle.fs)
}
