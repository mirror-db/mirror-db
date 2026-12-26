// Package install owns the complete installation sequence behind one seam.
package install

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/mirror-db/mirror-db/tools/gget/internal/asset"
	"github.com/mirror-db/mirror-db/tools/gget/internal/github"
	"github.com/mirror-db/mirror-db/tools/gget/internal/staging"
)

// GitHub is the release behavior the installation sequence needs. The real
// github.Client and focused test doubles are the two adapters at this seam.
type GitHub interface {
	Resolve(context.Context, string, string, asset.Target, asset.Options) (*github.Selection, error)
	PrepareTransfer(context.Context, *github.Selection) (github.Transfer, error)
}

// Stage is the staging behavior the installation sequence needs.
type Stage interface {
	io.Writer
	Install(context.Context) ([]string, error)
	Close() error
	Memory() bool
}

// StageFactory constructs staging for one selected asset.
type StageFactory func(staging.Options) (Stage, error)

// Config describes one installation and its output destinations.
type Config struct {
	Repo               string
	Version            string
	Target             asset.Target
	Asset              asset.Options
	InstallDir         string
	AllowSymlinkEscape bool
	Stdout             io.Writer
	Stderr             io.Writer
}

// Dependencies supplies the production or test adapters for an installation.
type Dependencies struct {
	GitHub   GitHub
	NewStage StageFactory
}

// Run resolves, verifies, and installs one release asset. Every ordering,
// warning, output, and cleanup rule lives behind this interface.
func Run(ctx context.Context, cfg Config, deps Dependencies) (returnErr error) {
	if deps.GitHub == nil || deps.NewStage == nil {
		return errors.New("install: GitHub and staging dependencies are required")
	}
	if cfg.Stdout == nil {
		cfg.Stdout = io.Discard
	}
	if cfg.Stderr == nil {
		cfg.Stderr = io.Discard
	}

	selection, err := deps.GitHub.Resolve(ctx, cfg.Repo, cfg.Version, cfg.Target, cfg.Asset)
	if err != nil {
		return err
	}
	transfer, err := deps.GitHub.PrepareTransfer(ctx, selection)
	if err != nil {
		return err
	}
	if !transfer.ChecksumPublished() {
		if _, err := fmt.Fprintf(cfg.Stderr, "gget: warning: no checksum is published for %s\n", selection.Asset.Name); err != nil {
			return err
		}
	}

	stage, err := deps.NewStage(staging.Options{
		AssetName:          selection.Asset.Name,
		ToolName:           cfg.Asset.PreferredName,
		InstallDir:         cfg.InstallDir,
		AllowSymlinkEscape: cfg.AllowSymlinkEscape,
		DeclaredSize:       selection.Asset.Size,
	})
	if err != nil {
		return fmt.Errorf("create installation staging: %w", err)
	}
	defer func() {
		if err := stage.Close(); err != nil && returnErr == nil {
			returnErr = fmt.Errorf("clean installation staging: %w", err)
		}
	}()
	if stage.Memory() {
		if _, err := fmt.Fprintln(cfg.Stderr, "gget: using memory staging"); err != nil {
			return err
		}
	}

	if err := transfer.Download(ctx, stage); err != nil {
		return err
	}
	paths, err := stage.Install(ctx)
	if err != nil {
		return fmt.Errorf("install %s: %w", selection.Asset.Name, err)
	}
	for _, path := range paths {
		if _, err := fmt.Fprintln(cfg.Stdout, path); err != nil {
			return err
		}
	}
	return nil
}
