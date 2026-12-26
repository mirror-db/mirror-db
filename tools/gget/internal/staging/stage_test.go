package staging

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/klauspost/compress/zstd"
	"github.com/ulikunitz/xz"
)

type tarEntry struct {
	name     string
	body     string
	mode     int64
	typeflag byte
	linkname string
}

func makeTar(t *testing.T, entries []tarEntry) []byte {
	t.Helper()
	var buffer bytes.Buffer
	writer := tar.NewWriter(&buffer)
	for _, entry := range entries {
		mode := entry.mode
		if mode == 0 {
			mode = 0o644
		}
		typeflag := entry.typeflag
		if typeflag == 0 {
			typeflag = tar.TypeReg
		}
		header := &tar.Header{
			Name:     entry.name,
			Mode:     mode,
			Typeflag: typeflag,
			Linkname: entry.linkname,
		}
		if typeflag == tar.TypeReg || typeflag == tar.TypeRegA {
			header.Size = int64(len(entry.body))
		}
		if err := writer.WriteHeader(header); err != nil {
			t.Fatal(err)
		}
		if header.Size > 0 {
			if _, err := io.WriteString(writer, entry.body); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func gzipBytes(t *testing.T, input []byte) []byte {
	t.Helper()
	var buffer bytes.Buffer
	writer := gzip.NewWriter(&buffer)
	if _, err := writer.Write(input); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func xzBytes(t *testing.T, input []byte) []byte {
	t.Helper()
	var buffer bytes.Buffer
	writer, err := xz.NewWriter(&buffer)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := writer.Write(input); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func bzip2Bytes(t *testing.T, input []byte) []byte {
	t.Helper()
	if string(input) != "decompressed" {
		t.Fatal("static bzip2 fixture only encodes the shared test payload")
	}
	return []byte{
		0x42, 0x5a, 0x68, 0x39, 0x31, 0x41, 0x59, 0x26, 0x53, 0x59, 0x0c, 0xa8, 0x3c, 0x15, 0x00, 0x00,
		0x01, 0x01, 0x80, 0x0e, 0x02, 0xd8, 0x00, 0x20, 0x00, 0x21, 0xa0, 0x66, 0xa1, 0x0c, 0x08, 0xc5,
		0x88, 0x23, 0x83, 0x3c, 0x5d, 0xc9, 0x14, 0xe1, 0x42, 0x40, 0x32, 0xa0, 0xf0, 0x54,
	}
}

func zstdBytes(t *testing.T, input []byte) []byte {
	t.Helper()
	var buffer bytes.Buffer
	writer, err := zstd.NewWriter(&buffer)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := writer.Write(input); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func zipBytes(t *testing.T, files map[string]string, modes map[string]fs.FileMode) []byte {
	t.Helper()
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	// Two entries are enough for deterministic tests without importing sort in
	// every caller.
	for i := 0; i < len(names); i++ {
		for j := i + 1; j < len(names); j++ {
			if names[j] < names[i] {
				names[i], names[j] = names[j], names[i]
			}
		}
	}
	for _, name := range names {
		header := &zip.FileHeader{Name: name, Method: zip.Deflate}
		mode, ok := modes[name]
		if !ok {
			mode = 0o644
		}
		header.SetMode(mode)
		entry, err := writer.CreateHeader(header)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(entry, files[name]); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func installBytes(t *testing.T, assetName string, input []byte, mutate func(*Options)) ([]string, string) {
	t.Helper()
	installDir := t.TempDir()
	opts := Options{AssetName: assetName, ToolName: "tool", InstallDir: installDir}
	if mutate != nil {
		mutate(&opts)
	}
	stage, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	defer stage.Close()
	if _, err := stage.Write(input); err != nil {
		t.Fatal(err)
	}
	paths, err := stage.Install(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return paths, installDir
}

func writeModeFile(t *testing.T, name, content string, mode fs.FileMode) {
	t.Helper()
	if err := os.WriteFile(name, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}

func requireFile(t *testing.T, name, content string, mode fs.FileMode) {
	t.Helper()
	info, err := os.Lstat(name)
	if err != nil {
		t.Fatal(err)
	}
	if !info.Mode().IsRegular() {
		t.Fatalf("%s mode = %s, want regular", name, info.Mode())
	}
	if mode != 0 && info.Mode().Perm() != mode {
		t.Fatalf("%s mode = %#o, want %#o", name, info.Mode().Perm(), mode)
	}
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != content {
		t.Fatalf("%s content = %q, want %q", name, data, content)
	}
}

func TestRawInstallNamingModeAndHashWrapper(t *testing.T) {
	installDir := t.TempDir()
	stage, err := New(Options{
		AssetName:  "tool-v1.2.3-linux-amd64",
		ToolName:   "tool",
		InstallDir: installDir,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer stage.Close()
	input := []byte("raw executable")
	hash := sha256.New()
	if _, err := io.Copy(io.MultiWriter(stage, hash), bytes.NewReader(input)); err != nil {
		t.Fatal(err)
	}
	wantHash := sha256.Sum256(input)
	if got := hex.EncodeToString(hash.Sum(nil)); got != hex.EncodeToString(wantHash[:]) {
		t.Fatalf("hash wrapper changed bytes: %s", got)
	}
	paths, err := stage.Install(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	wantPath := filepath.Join(installDir, "tool")
	if len(paths) != 1 || paths[0] != wantPath {
		t.Fatalf("paths = %v, want [%s]", paths, wantPath)
	}
	requireFile(t, wantPath, string(input), 0o755)
}

func TestSingleFileCompression(t *testing.T) {
	tests := []struct {
		name  string
		asset string
		data  func(*testing.T, []byte) []byte
	}{
		{name: "gzip", asset: "tool-v1.2.3-linux-amd64.gz", data: gzipBytes},
		{name: "xz", asset: "tool-v1.2.3-linux-amd64.xz", data: xzBytes},
		{name: "bzip2", asset: "tool-v1.2.3-linux-amd64.bz2", data: bzip2Bytes},
		{name: "zstd", asset: "tool-v1.2.3-linux-amd64.zst", data: zstdBytes},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			compressed := test.data(t, []byte("decompressed"))
			paths, installDir := installBytes(t, test.asset, compressed, nil)
			if len(paths) != 1 || filepath.Base(paths[0]) != "tool" {
				t.Fatalf("unexpected paths: %v", paths)
			}
			requireFile(t, filepath.Join(installDir, "tool"), "decompressed", 0o755)
		})
	}
}

func TestTarFormatsAutoStripAndExecutableMode(t *testing.T) {
	plain := makeTar(t, []tarEntry{
		{name: "package/", typeflag: tar.TypeDir, mode: 0o755},
		{name: "package/bin/", typeflag: tar.TypeDir, mode: 0o755},
		{name: "package/bin/tool", body: "tar executable", mode: 0o4751},
		{name: "package/README", body: "read me", mode: 0o640},
	})
	tests := []struct {
		name  string
		asset string
		data  []byte
	}{
		{name: "tar", asset: "tool.tar", data: plain},
		{name: "tar gzip", asset: "tool.tgz", data: gzipBytes(t, plain)},
		{name: "tar xz", asset: "tool.tar.xz", data: xzBytes(t, plain)},
		{name: "tar zstd", asset: "tool.tzst", data: zstdBytes(t, plain)},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			paths, installDir := installBytes(t, test.asset, test.data, nil)
			if len(paths) != 2 {
				t.Fatalf("paths = %v, want two files", paths)
			}
			requireFile(t, filepath.Join(installDir, "bin", "tool"), "tar executable", 0o751)
			requireFile(t, filepath.Join(installDir, "README"), "read me", 0o640)
			if _, err := os.Lstat(filepath.Join(installDir, "package")); !os.IsNotExist(err) {
				t.Fatalf("top-level directory was not stripped: %v", err)
			}
		})
	}
}

func TestArchiveTopLevelDirectoryNamedTree(t *testing.T) {
	input := makeTar(t, []tarEntry{
		{name: "tree/", typeflag: tar.TypeDir},
		{name: "tree/bin/", typeflag: tar.TypeDir},
		{name: "tree/bin/tool", body: "nested", mode: 0o755},
	})
	_, installDir := installBytes(t, "tool.tar", input, nil)
	requireFile(t, filepath.Join(installDir, "bin", "tool"), "nested", 0o755)
}

func TestZipInstallAndLoneBinaryModeRepair(t *testing.T) {
	input := zipBytes(t, map[string]string{"tool": "zip executable"}, map[string]fs.FileMode{"tool": 0o666})
	paths, installDir := installBytes(t, "tool.zip", input, nil)
	if len(paths) != 1 {
		t.Fatalf("paths = %v", paths)
	}
	requireFile(t, filepath.Join(installDir, "tool"), "zip executable", 0o755)
}

func TestMergePreservesUnrelatedAndReplacesPayload(t *testing.T) {
	installDir := t.TempDir()
	writeModeFile(t, filepath.Join(installDir, "tool"), "old", 0o700)
	writeModeFile(t, filepath.Join(installDir, "keep.txt"), "keep", 0o600)
	if err := os.Mkdir(filepath.Join(installDir, "old-dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeModeFile(t, filepath.Join(installDir, "old-dir", "old"), "old", 0o600)

	input := makeTar(t, []tarEntry{
		{name: "tool", body: "new", mode: 0o755},
		{name: "newdir/", typeflag: tar.TypeDir},
		{name: "newdir/new", body: "new file"},
	})
	stage, err := New(Options{AssetName: "tool.tar", ToolName: "tool", InstallDir: installDir})
	if err != nil {
		t.Fatal(err)
	}
	defer stage.Close()
	if _, err := stage.Write(input); err != nil {
		t.Fatal(err)
	}
	paths, err := stage.Install(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) != 2 || !strings.HasSuffix(paths[0], "newdir/new") || !strings.HasSuffix(paths[1], "tool") {
		t.Fatalf("unexpected installed paths: %v", paths)
	}
	requireFile(t, filepath.Join(installDir, "tool"), "new", 0o755)
	requireFile(t, filepath.Join(installDir, "keep.txt"), "keep", 0o600)
	requireFile(t, filepath.Join(installDir, "old-dir", "old"), "old", 0o600)
	requireFile(t, filepath.Join(installDir, "newdir", "new"), "new file", 0o644)
}

func TestCloseRemovesDiskStaging(t *testing.T) {
	installDir := t.TempDir()
	stage, err := New(Options{AssetName: "tool", ToolName: "tool", InstallDir: installDir})
	if err != nil {
		t.Fatal(err)
	}
	matches, err := filepath.Glob(filepath.Join(installDir, ".gget-stage-*"))
	if err != nil || len(matches) != 1 {
		t.Fatalf("staging directories = %v, %v", matches, err)
	}
	if err := stage.Close(); err != nil {
		t.Fatal(err)
	}
	if err := stage.Close(); err != nil {
		t.Fatal(err)
	}
	matches, _ = filepath.Glob(filepath.Join(installDir, ".gget-stage-*"))
	if len(matches) != 0 {
		t.Fatalf("staging directories remain: %v", matches)
	}
}
