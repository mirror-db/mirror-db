// gget installs uploaded GitHub Release assets directly into a directory.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/mirror-db/mirror-db/tools/gget/internal/github"
	"github.com/mirror-db/mirror-db/tools/gget/internal/install"
	"github.com/mirror-db/mirror-db/tools/gget/internal/staging"
	"github.com/mirror-db/mirror-db/tools/gget/internal/target"
)

var (
	version = "dev"
	commit  = ""
	date    = ""
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	err := run(ctx, os.Args[1:], os.Getenv, os.Stdout, os.Stderr)
	if err == nil || errors.Is(err, flag.ErrHelp) {
		return
	}
	fmt.Fprintf(os.Stderr, "gget: %v\n", err)
	var usage *usageError
	if errors.As(err, &usage) {
		os.Exit(2)
	}
	os.Exit(1)
}

func run(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer) error {
	cfg, err := parseConfig(args, getenv, stderr)
	if err != nil {
		return err
	}
	if cfg.showVersion {
		parts := []string{"gget", version}
		if commit != "" {
			parts = append(parts, commit)
		}
		if date != "" {
			parts = append(parts, date)
		}
		_, err := fmt.Fprintln(stdout, strings.Join(parts, " "))
		return err
	}

	currentTarget, err := target.Current()
	if err != nil {
		return err
	}
	client, err := github.NewClient(cfg.token, cfg.proxy)
	if err != nil {
		return err
	}
	return install.Run(ctx, install.Config{
		Repo:               cfg.repo,
		Version:            cfg.version,
		Target:             currentTarget,
		Asset:              cfg.asset,
		InstallDir:         cfg.installPath,
		AllowSymlinkEscape: cfg.allowSymlinkEscape,
		Stdout:             stdout,
		Stderr:             stderr,
	}, install.Dependencies{
		GitHub: client,
		NewStage: func(opts staging.Options) (install.Stage, error) {
			return staging.New(opts)
		},
	})
}
