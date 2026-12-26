# gget

`gget` installs uploaded GitHub Release assets on Linux. It ports mise's
release/tag resolution, Linux asset scoring, filename cleanup, and extraction
behavior, but installs real files directly into your chosen directory. It does
not create shims, manage versions, or modify `PATH`.

## Build

You need Go 1.26 or newer. To build a static binary with stripped paths,
symbols, debug data, and build ID, run:

```bash
cd tools/gget
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -buildid=" -o gget .
```

To run the hermetic test suite, which does not access GitHub, run:

```bash
go test -race ./...
```

## Install a release

Pass `owner/repo@version`. If you omit `@version`, `gget` resolves `latest`:

```bash
gget BurntSushi/ripgrep@14.1.1
gget cli/cli@latest
```

A specific version tries mise's tag spellings in order, including `v1.2.3`,
`1.2.3`, `repo@1.2.3`, and `owner/repo@1.2.3`. `latest` first uses GitHub's
stable-release endpoint, then falls back to a bounded release listing when that
endpoint fails or returns an asset-less release. Prereleases and drafts are not
selected implicitly. Automatically generated source archives are not assets.

`gget` prints installed file paths to stdout and diagnostics to stderr.

### Choose the installation directory

The following settings control the destination, from highest to lowest
precedence:

1. `--path DIRECTORY`
2. `--global` or `-g`, equivalent to `--path /usr/local/bin`
3. `GH_INSTALL_PATH`
4. `GH_INSTALL_GLOBAL=true`, equivalent to `--global`
5. `~/.local/bin`

`--path` and `--global/-g` are mutually exclusive. A global install overrides
`GH_INSTALL_PATH`.

### Choose an asset

Automatic selection scores Linux OS, architecture, libc, archive format, and
repository-name matches. It rejects wrong architectures, metadata, signatures,
checksums, source packages, and system installer packages. Ties use the shortest
name, then lexical order.

The following flags handle multi-binary or unusually named releases:

| Flag | Behavior |
| --- | --- |
| `--asset GLOB` | Selects by an anchored, case-sensitive glob with `*` and `?`; replaces automatic scoring. |
| `--matching TEXT` | Requires a case-sensitive substring before scoring. |
| `--matching-regex REGEXP` | Requires a Go regular expression before scoring; combines with `--matching`. |
| `--libc gnu\|glibc\|musl` | Applies mise's Linux libc selection and strictness rules. |

## Network configuration

`HTTP_PROXY` and `HTTPS_PROXY`, including their lowercase forms, configure the
HTTP transport. `GH_PROXY` instead prefixes initial GitHub API and browser
asset URLs:

```bash
GH_PROXY=https://foo.bar/example gget owner/repo@latest
```

For example, `gget` requests
`https://foo.bar/example/https://api.github.com/repos/...`. Redirects are
followed normally and are not prefixed again.

Set `GH_TOKEN` or `GITHUB_TOKEN` to authenticate GitHub API requests;
`GH_TOKEN` takes precedence. The token is never sent to `GH_PROXY` or download
CDNs. Anonymous access remains supported but is subject to GitHub rate limits.

## Installation behavior

Raw files and decompressed single files install as executable files with their
platform and version suffixes cleaned. Archives extract in full; `gget` does not
select one executable from an archive. A single top-level archive directory is
stripped. An archive entry such as `bin/tool` therefore installs as
`INSTALL_DIR/bin/tool`.

The supported formats are tar, tar.gz/tgz, tar.xz/txz, tar.bz2/tbz/tbz2,
tar.zst/tzst, zip, and single-file gz, xz, bz2, or zst compression. System
installers and 7z archives are not supported.

Installation merges the payload into the destination without clearing unrelated
files. Only same-named payload files are replaced, using per-file atomic
renames. Before replacing anything, `gget` verifies and extracts the complete
payload into staging.

### Memory and disk staging

Small archives can use a memory filesystem. `gget` selects memory staging only
when the declared compressed size is below 1% of effective total memory and
available memory exceeds 5%. The compressed input and extracted logical file
contents share a 2% memory budget. Exceeding that budget switches to disk
staging automatically.

Effective memory uses Linux `MemTotal` and `MemAvailable`, tightened by cgroup
v1 or v2 limits. Unknown sizes or memory statistics select disk staging. Disk
staging uses a temporary directory on the destination filesystem.

### Integrity checks

`gget` verifies the GitHub API asset digest when present. Otherwise, it searches
release checksum files using mise's candidate order. A declared digest mismatch
aborts installation. If no digest is available, installation proceeds with a
warning on stderr.

### Symlink safety

Archive traversal, absolute entry paths, and writes through existing symlinks
outside the destination are always rejected. By default, archive symlinks must
also stay within the installation tree.

To preserve symlinks that point outside the tree, set
`GH_ALLOW_SYMLINK_ESCAPE=true` or pass `--allow-symlink-escape`. This option does
not let the installer follow those links or write payload files outside the
destination.

## Releases

Tags named `gget/v*` trigger the GitHub Actions release workflow. GoReleaser OSS
builds static Linux amd64 and arm64 raw binaries and SHA-256 checksums;
`softprops/action-gh-release` publishes them under the prefixed tag. No Docker,
system package, or non-Linux artifacts are produced.

## Attribution and scope

The resolver and test tables are derived from
[mise](https://github.com/jdx/mise), particularly its GitHub backend, asset
matcher, and static installation helpers. The mise MIT license is retained in
`LICENSE.mise`.

gget intentionally excludes aqua recipes, ubi behavior, attestations, SLSA,
lockfiles, install-option state, `.mise-bins`, shim generation, and non-Linux
targets.
