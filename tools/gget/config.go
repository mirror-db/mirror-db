package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/mirror-db/mirror-db/tools/gget/internal/asset"
)

type cliConfig struct {
	repo               string
	version            string
	installPath        string
	asset              asset.Options
	proxy              string
	token              string
	allowSymlinkEscape bool
	showVersion        bool
}

type usageError struct {
	err error
}

func (e *usageError) Error() string { return e.err.Error() }
func (e *usageError) Unwrap() error { return e.err }

func parseConfig(args []string, getenv func(string) string, stderr io.Writer) (cliConfig, error) {
	var cfg cliConfig
	if getenv == nil {
		getenv = os.Getenv
	}
	fs := flag.NewFlagSet("gget", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { printUsage(fs, stderr) }
	var path string
	var global bool
	fs.StringVar(&path, "path", "", "installation directory")
	fs.BoolVar(&global, "global", false, "install into /usr/local/bin")
	fs.BoolVar(&global, "g", false, "install into /usr/local/bin (shorthand)")
	fs.StringVar(&cfg.asset.Pattern, "asset", "", "select an asset by anchored glob (* and ?)")
	fs.StringVar(&cfg.asset.Matching, "matching", "", "require a case-sensitive asset-name substring")
	fs.StringVar(&cfg.asset.MatchingRegex, "matching-regex", "", "require an asset-name regular expression")
	fs.StringVar(&cfg.asset.Libc, "libc", "", "Linux C library: gnu, glibc, or musl")
	fs.BoolVar(&cfg.allowSymlinkEscape, "allow-symlink-escape", false, "preserve symlinks pointing outside the install tree")
	fs.BoolVar(&cfg.showVersion, "version", false, "print version information")
	if err := fs.Parse(args); err != nil {
		return cfg, &usageError{err: err}
	}

	seen := make(map[string]bool)
	fs.Visit(func(f *flag.Flag) { seen[f.Name] = true })
	globalFlag := seen["global"] || seen["g"]
	if seen["path"] && globalFlag {
		return cfg, &usageError{err: errors.New("--path and --global/-g are mutually exclusive")}
	}
	if !globalFlag && !seen["path"] && getenv("GH_INSTALL_GLOBAL") != "" {
		value, err := strconv.ParseBool(getenv("GH_INSTALL_GLOBAL"))
		if err != nil {
			return cfg, &usageError{err: fmt.Errorf("invalid GH_INSTALL_GLOBAL: %w", err)}
		}
		global = value
	}
	if !seen["allow-symlink-escape"] && getenv("GH_ALLOW_SYMLINK_ESCAPE") != "" {
		value, err := strconv.ParseBool(getenv("GH_ALLOW_SYMLINK_ESCAPE"))
		if err != nil {
			return cfg, &usageError{err: fmt.Errorf("invalid GH_ALLOW_SYMLINK_ESCAPE: %w", err)}
		}
		cfg.allowSymlinkEscape = value
	}

	switch {
	case global:
		cfg.installPath = "/usr/local/bin"
	case seen["path"]:
		if path == "" {
			return cfg, &usageError{err: errors.New("--path must not be empty")}
		}
		cfg.installPath = path
	case getenv("GH_INSTALL_PATH") != "":
		cfg.installPath = getenv("GH_INSTALL_PATH")
	default:
		home := getenv("HOME")
		if home == "" {
			var err error
			home, err = os.UserHomeDir()
			if err != nil {
				return cfg, fmt.Errorf("find home directory: %w", err)
			}
		}
		cfg.installPath = filepath.Join(home, ".local", "bin")
	}

	cfg.proxy = getenv("GH_PROXY")
	cfg.token = getenv("GH_TOKEN")
	if cfg.token == "" {
		cfg.token = getenv("GITHUB_TOKEN")
	}
	if cfg.showVersion {
		if fs.NArg() != 0 {
			return cfg, &usageError{err: errors.New("--version does not accept a package")}
		}
		return cfg, nil
	}
	if fs.NArg() != 1 {
		return cfg, &usageError{err: fmt.Errorf("expected one owner/repo@version package, got %d arguments", fs.NArg())}
	}
	repo, version, err := parsePackage(fs.Arg(0))
	if err != nil {
		return cfg, &usageError{err: err}
	}
	cfg.repo, cfg.version = repo, version
	cfg.asset.PreferredName = repo[strings.LastIndex(repo, "/")+1:]
	return cfg, nil
}

func parsePackage(value string) (string, string, error) {
	repo, version, hasVersion := strings.Cut(value, "@")
	if !hasVersion {
		version = "latest"
	}
	parts := strings.Split(repo, "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", "", fmt.Errorf("invalid package %q: expected owner/repo@version", value)
	}
	for _, part := range parts {
		if strings.ContainsAny(part, " \t\r\n?#\\:") {
			return "", "", fmt.Errorf("invalid repository in package %q", value)
		}
	}
	if version == "" || strings.TrimSpace(version) != version {
		return "", "", fmt.Errorf("invalid version in package %q", value)
	}
	return repo, version, nil
}

func printUsage(fs *flag.FlagSet, w io.Writer) {
	_, _ = fmt.Fprintln(w, "Usage: gget [options] owner/repo@version")
	_, _ = fmt.Fprintln(w, "       gget [options] owner/repo   # resolves @latest")
	_, _ = fmt.Fprintln(w, "\nOptions:")
	fs.PrintDefaults()
	_, _ = fmt.Fprintln(w, "\nEnvironment:")
	_, _ = fmt.Fprintln(w, "  GH_PROXY                     URL prefix for GitHub API and download URLs")
	_, _ = fmt.Fprintln(w, "  HTTP_PROXY / HTTPS_PROXY     transport proxy (lowercase forms also work)")
	_, _ = fmt.Fprintln(w, "  GH_TOKEN / GITHUB_TOKEN      optional GitHub API token")
	_, _ = fmt.Fprintln(w, "  GH_INSTALL_PATH              installation directory")
	_, _ = fmt.Fprintln(w, "  GH_INSTALL_GLOBAL=true       equivalent to --global")
	_, _ = fmt.Fprintln(w, "  GH_ALLOW_SYMLINK_ESCAPE=true equivalent to --allow-symlink-escape")
}
