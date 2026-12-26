package staging

import (
	"archive/tar"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func installExpectError(t *testing.T, opts Options, input []byte) error {
	t.Helper()
	stage, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	defer stage.Close()
	if _, err := stage.Write(input); err != nil {
		t.Fatal(err)
	}
	_, err = stage.Install(context.Background())
	if err == nil {
		t.Fatal("Install succeeded, want error")
	}
	return err
}

func TestArchivePathTraversalAlwaysFails(t *testing.T) {
	paths := []string{"../escape", "/absolute", "safe/../../escape", `..\escape`}
	for _, name := range paths {
		t.Run(name, func(t *testing.T) {
			installDir := t.TempDir()
			old := filepath.Join(installDir, "tool")
			writeModeFile(t, old, "old", 0o700)
			input := makeTar(t, []tarEntry{{name: name, body: "malicious"}})
			installExpectError(t, Options{
				AssetName: "tool.tar", ToolName: "tool", InstallDir: installDir,
				AllowSymlinkEscape: true,
			}, input)
			requireFile(t, old, "old", 0o700)
			if _, err := os.Lstat(filepath.Join(filepath.Dir(installDir), "escape")); !os.IsNotExist(err) {
				t.Fatalf("traversal created a file: %v", err)
			}
		})
	}
}

func TestZipPathTraversalFails(t *testing.T) {
	installDir := t.TempDir()
	input := zipBytes(t, map[string]string{"../escape": "bad"}, nil)
	installExpectError(t, Options{AssetName: "tool.zip", ToolName: "tool", InstallDir: installDir}, input)
	if _, err := os.Lstat(filepath.Join(filepath.Dir(installDir), "escape")); !os.IsNotExist(err) {
		t.Fatalf("zip traversal created a file: %v", err)
	}
}

func TestSymlinkEscapeDeniedAndAllowedWithoutFollowing(t *testing.T) {
	input := makeTar(t, []tarEntry{
		{name: "bundle/", typeflag: tar.TypeDir},
		{name: "bundle/bin/", typeflag: tar.TypeDir},
		{name: "bundle/bin/current", typeflag: tar.TypeSymlink, linkname: "../../../outside"},
	})
	t.Run("denied", func(t *testing.T) {
		installDir := t.TempDir()
		installExpectError(t, Options{AssetName: "tool.tar", ToolName: "tool", InstallDir: installDir}, input)
		if _, err := os.Lstat(filepath.Join(installDir, "bin", "current")); !os.IsNotExist(err) {
			t.Fatalf("escaping symlink installed: %v", err)
		}
	})
	t.Run("allowed", func(t *testing.T) {
		installDir := t.TempDir()
		paths, _ := installBytes(t, "tool.tar", input, func(opts *Options) {
			opts.InstallDir = installDir
			opts.AllowSymlinkEscape = true
		})
		if len(paths) != 1 {
			t.Fatalf("paths = %v", paths)
		}
		link := filepath.Join(installDir, "bin", "current")
		target, err := os.Readlink(link)
		if err != nil {
			t.Fatal(err)
		}
		if target != "../../../outside" {
			t.Fatalf("link target = %q", target)
		}
		if _, err := os.Lstat(filepath.Join(filepath.Dir(installDir), "outside")); !os.IsNotExist(err) {
			t.Fatalf("installation followed escaping symlink: %v", err)
		}
	})
}

func TestAutoStripCannotTurnInternalArchiveLinkIntoEscape(t *testing.T) {
	input := makeTar(t, []tarEntry{
		{name: "bundle/", typeflag: tar.TypeDir},
		{name: "bundle/link", typeflag: tar.TypeSymlink, linkname: "../outside"},
	})
	installExpectError(t, Options{AssetName: "tool.tar", ToolName: "tool", InstallDir: t.TempDir()}, input)
}

func TestWriteThroughArchiveSymlinkFailsEvenWhenEscapeAllowed(t *testing.T) {
	input := makeTar(t, []tarEntry{
		{name: "link", typeflag: tar.TypeSymlink, linkname: "../outside"},
		{name: "link/tool", body: "bad"},
	})
	installExpectError(t, Options{
		AssetName: "tool.tar", ToolName: "tool", InstallDir: t.TempDir(), AllowSymlinkEscape: true,
	}, input)
}

func TestExistingInstallSymlinkProtection(t *testing.T) {
	t.Run("parent", func(t *testing.T) {
		installDir := t.TempDir()
		outside := t.TempDir()
		if err := os.Symlink(outside, filepath.Join(installDir, "bin")); err != nil {
			t.Fatal(err)
		}
		input := makeTar(t, []tarEntry{
			{name: "bin/", typeflag: tar.TypeDir},
			{name: "bin/tool", body: "bad"},
			{name: "README", body: "prevent auto-strip"},
		})
		installExpectError(t, Options{AssetName: "tool.tar", ToolName: "tool", InstallDir: installDir}, input)
		if _, err := os.Lstat(filepath.Join(outside, "tool")); !os.IsNotExist(err) {
			t.Fatalf("wrote through existing parent symlink: %v", err)
		}
	})
	t.Run("final target", func(t *testing.T) {
		installDir := t.TempDir()
		outside := filepath.Join(t.TempDir(), "outside")
		writeModeFile(t, outside, "outside", 0o600)
		if err := os.Symlink(outside, filepath.Join(installDir, "tool")); err != nil {
			t.Fatal(err)
		}
		installExpectError(t, Options{AssetName: "tool", ToolName: "tool", InstallDir: installDir}, []byte("bad"))
		requireFile(t, outside, "outside", 0o600)
		target, err := os.Readlink(filepath.Join(installDir, "tool"))
		if err != nil || target != outside {
			t.Fatalf("existing link changed: %q, %v", target, err)
		}
	})
}

func TestHardlinkTraversalAndSpecialFilesFail(t *testing.T) {
	t.Run("hardlink", func(t *testing.T) {
		input := makeTar(t, []tarEntry{
			{name: "tool", typeflag: tar.TypeLink, linkname: "../../outside"},
		})
		installExpectError(t, Options{
			AssetName: "tool.tar", ToolName: "tool", InstallDir: t.TempDir(), AllowSymlinkEscape: true,
		}, input)
	})
	t.Run("fifo", func(t *testing.T) {
		input := makeTar(t, []tarEntry{{name: "fifo", typeflag: tar.TypeFifo}})
		installExpectError(t, Options{AssetName: "tool.tar", ToolName: "tool", InstallDir: t.TempDir()}, input)
	})
}

func TestSafeHardlinkCopiesRegularContent(t *testing.T) {
	input := makeTar(t, []tarEntry{
		{name: "tool", body: "content", mode: 0o755},
		{name: "alias", typeflag: tar.TypeLink, linkname: "tool", mode: 0o755},
	})
	_, installDir := installBytes(t, "tool.tar", input, nil)
	requireFile(t, filepath.Join(installDir, "tool"), "content", 0o755)
	requireFile(t, filepath.Join(installDir, "alias"), "content", 0o755)
}

func TestDuplicateAndConflictingPathsFail(t *testing.T) {
	tests := [][]tarEntry{
		{{name: "tool", body: "one"}, {name: "./tool", body: "two"}},
		{{name: "tool", body: "file"}, {name: "tool/", typeflag: tar.TypeDir}},
	}
	for _, entries := range tests {
		input := makeTar(t, entries)
		installExpectError(t, Options{AssetName: "tool.tar", ToolName: "tool", InstallDir: t.TempDir()}, input)
	}
}

func TestFailureBeforeCommitLeavesOldFilesUnchanged(t *testing.T) {
	installDir := t.TempDir()
	writeModeFile(t, filepath.Join(installDir, "tool"), "old", 0o700)
	input := makeTar(t, []tarEntry{
		{name: "tool", body: "new"},
		{name: "../escape", body: "bad"},
	})
	installExpectError(t, Options{AssetName: "tool.tar", ToolName: "tool", InstallDir: installDir}, input)
	requireFile(t, filepath.Join(installDir, "tool"), "old", 0o700)
}

func TestContextCancellationBeforeCopy(t *testing.T) {
	installDir := t.TempDir()
	writeModeFile(t, filepath.Join(installDir, "tool"), "old", 0o700)
	stage, err := New(Options{AssetName: "tool", ToolName: "tool", InstallDir: installDir})
	if err != nil {
		t.Fatal(err)
	}
	defer stage.Close()
	if _, err := stage.Write([]byte("new")); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = stage.Install(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Install error = %v, want context.Canceled", err)
	}
	requireFile(t, filepath.Join(installDir, "tool"), "old", 0o700)
}

func TestInternalSymlinkIsPreserved(t *testing.T) {
	input := makeTar(t, []tarEntry{
		{name: "tool", body: "content", mode: 0o755},
		{name: "latest", typeflag: tar.TypeSymlink, linkname: "tool"},
	})
	_, installDir := installBytes(t, "tool.tar", input, nil)
	info, err := os.Lstat(filepath.Join(installDir, "latest"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&fs.ModeSymlink == 0 {
		t.Fatalf("latest mode = %s, want symlink", info.Mode())
	}
	data, err := os.ReadFile(filepath.Join(installDir, "latest"))
	if err != nil || string(data) != "content" {
		t.Fatalf("read internal link = %q, %v", data, err)
	}
}
