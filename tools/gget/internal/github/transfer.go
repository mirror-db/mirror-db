package github

import (
	"context"
	"encoding/hex"
	"fmt"
	"hash"
	"io"
	"strings"
)

// Transfer is one selected-asset download with its integrity expectation.
// ChecksumPublished distinguishes an unverified transfer from a verified one.
type Transfer interface {
	ChecksumPublished() bool
	Download(context.Context, io.Writer) error
}

type verifiedTransfer struct {
	client *Client
	asset  Asset
	digest *Digest
}

// PrepareTransfer resolves the selected asset's digest before a caller creates
// its destination. The returned transfer owns counting, hashing, and comparison.
func (c *Client) PrepareTransfer(ctx context.Context, selection *Selection) (Transfer, error) {
	digest, err := c.expectedDigest(ctx, selection)
	if err != nil {
		return nil, fmt.Errorf("resolve checksum for %s: %w", selection.Asset.Name, err)
	}
	return &verifiedTransfer{client: c, asset: selection.Asset, digest: digest}, nil
}

func (t *verifiedTransfer) ChecksumPublished() bool { return t.digest != nil }

// Download streams the selected asset and enforces its declared size and digest.
func (t *verifiedTransfer) Download(ctx context.Context, dst io.Writer) error {
	var writer io.Writer = dst
	var contentHash hash.Hash
	var err error
	if t.digest != nil {
		contentHash, err = t.digest.NewHash()
		if err != nil {
			return err
		}
		writer = io.MultiWriter(dst, contentHash)
	}
	downloadWriter := &countingWriter{writer: writer}
	if err := t.client.download(ctx, t.asset, downloadWriter); err != nil {
		return err
	}
	if t.asset.Size > 0 && downloadWriter.written != t.asset.Size {
		return fmt.Errorf("download size mismatch for %s: expected %d bytes, got %d", t.asset.Name, t.asset.Size, downloadWriter.written)
	}
	if t.digest != nil && !strings.EqualFold(hex.EncodeToString(contentHash.Sum(nil)), t.digest.Hex) {
		return fmt.Errorf("checksum mismatch for %s: expected %s:%s, got %s:%x", t.asset.Name, t.digest.Algorithm, t.digest.Hex, t.digest.Algorithm, contentHash.Sum(nil))
	}
	return nil
}

type countingWriter struct {
	writer  io.Writer
	written int64
}

func (w *countingWriter) Write(p []byte) (int, error) {
	n, err := w.writer.Write(p)
	w.written += int64(n)
	return n, err
}
