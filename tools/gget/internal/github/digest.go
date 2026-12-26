package github

import (
	"bytes"
	"context"
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"path"
	"regexp"
	"strings"
)

const maxChecksumFileBytes = 1 << 20

// Digest is an expected content digest declared by GitHub or a release
// checksum file. It is an expectation, never a substitute for TLS.
type Digest struct {
	Algorithm string
	Hex       string
	Source    string
}

// NewHash returns a fresh hash for the declared algorithm.
func (d Digest) NewHash() (hash.Hash, error) {
	switch d.Algorithm {
	case "sha256":
		return sha256.New(), nil
	case "sha512":
		return sha512.New(), nil
	case "sha1":
		return sha1.New(), nil // GitHub releases still publish legacy SHA-1 sums.
	case "md5":
		return md5.New(), nil // Compatibility only; a mismatch still fails closed.
	default:
		return nil, fmt.Errorf("unsupported digest algorithm %q", d.Algorithm)
	}
}

// expectedDigest prefers the API asset digest, then searches release checksum
// files in mise's most-specific-first order. No declaration returns (nil, nil).
func (c *Client) expectedDigest(ctx context.Context, selection *Selection) (*Digest, error) {
	if digest, err := parseDigest(selection.Asset.Digest, "GitHub API asset digest"); err != nil {
		return nil, err
	} else if digest != nil {
		return digest, nil
	}

	names := make([]string, len(selection.Release.Assets))
	byName := make(map[string]Asset, len(selection.Release.Assets))
	for _, candidate := range selection.Release.Assets {
		names = append(names, candidate.Name)
		byName[candidate.Name] = candidate
	}
	candidates := checksumFiles(selection.Asset.Name, names)
	var fetchErrors []error
	var weak *Digest
	for _, name := range candidates {
		asset := byName[name]
		var body cappedBuffer
		if err := c.download(ctx, asset, &body); err != nil {
			fetchErrors = append(fetchErrors, fmt.Errorf("fetch checksum file %s: %w", name, err))
			continue
		}
		digest, err := digestFromChecksumFile(body.String(), selection.Asset.Name, name)
		if err != nil {
			fetchErrors = append(fetchErrors, err)
			continue
		}
		if digest != nil {
			if digest.Algorithm == "md5" || digest.Algorithm == "sha1" {
				if weak == nil {
					weak = digest
				}
				continue
			}
			return digest, nil
		}
	}
	if weak != nil {
		return weak, nil
	}
	if len(fetchErrors) > 0 {
		return nil, errors.Join(fetchErrors...)
	}
	return nil, nil
}

func parseDigest(value, source string) (*Digest, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil, nil
	}
	algorithm, encoded, ok := strings.Cut(value, ":")
	if !ok {
		return nil, fmt.Errorf("invalid digest in %s", source)
	}
	algorithm = strings.ToLower(algorithm)
	if !validDigestHex(algorithm, encoded) {
		return nil, fmt.Errorf("invalid %s digest in %s", algorithm, source)
	}
	return &Digest{Algorithm: algorithm, Hex: strings.ToLower(encoded), Source: source}, nil
}

func validDigestHex(algorithm, value string) bool {
	expected := map[string]int{"md5": 32, "sha1": 40, "sha256": 64, "sha512": 128}[algorithm]
	if expected == 0 || len(value) != expected {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

var bsdChecksumPattern = regexp.MustCompile(`(?i)^(MD5|SHA1|SHA256|SHA512|SHA2-256|SHA2-512)\s*\((.+)\)\s*=\s*([0-9a-f]+)$`)

func digestFromChecksumFile(contents, assetName, source string) (*Digest, error) {
	var weak *Digest
	for _, line := range strings.Split(contents, "\n") {
		line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if match := bsdChecksumPattern.FindStringSubmatch(line); match != nil {
			if checksumFilenameMatches(match[2], assetName) {
				algorithm := strings.ToLower(match[1])
				algorithm = strings.ReplaceAll(algorithm, "sha2-", "sha")
				digest, err := parseDigest(algorithm+":"+match[3], source)
				if err == nil && (digest.Algorithm == "md5" || digest.Algorithm == "sha1") {
					weak = digest
					continue
				}
				return digest, err
			}
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		encoded := fields[0]
		filename := strings.TrimPrefix(fields[len(fields)-1], "*")
		if !checksumFilenameMatches(filename, assetName) {
			continue
		}
		algorithm := digestAlgorithmByLength(len(encoded))
		if algorithm == "" || !validDigestHex(algorithm, encoded) {
			return nil, fmt.Errorf("invalid checksum for %s in %s", assetName, source)
		}
		digest := &Digest{Algorithm: algorithm, Hex: strings.ToLower(encoded), Source: source}
		if algorithm == "md5" || algorithm == "sha1" {
			weak = digest
			continue
		}
		return digest, nil
	}
	if weak != nil {
		return weak, nil
	}
	if isChecksumSidecar(source, assetName) {
		fields := strings.Fields(contents)
		if len(fields) > 0 {
			algorithm := digestAlgorithmByLength(len(fields[0]))
			if algorithm != "" && validDigestHex(algorithm, fields[0]) {
				return &Digest{Algorithm: algorithm, Hex: strings.ToLower(fields[0]), Source: source}, nil
			}
		}
		return nil, fmt.Errorf("checksum sidecar %s holds no readable checksum for %s", source, assetName)
	}
	return nil, nil
}

func digestAlgorithmByLength(length int) string {
	switch length {
	case 32:
		return "md5"
	case 40:
		return "sha1"
	case 64:
		return "sha256"
	case 128:
		return "sha512"
	default:
		return ""
	}
}

func isChecksumSidecar(source, assetName string) bool {
	for _, suffix := range checksumSidecarExtensions {
		if strings.EqualFold(source, assetName+suffix) {
			return true
		}
	}
	stem := assetName
	if suffixLen := checksumArchiveSuffixLen(assetName); suffixLen != 0 {
		stem = assetName[:len(assetName)-suffixLen]
	}
	if stem == assetName {
		return false
	}
	for _, suffix := range checksumSidecarExtensions {
		if strings.EqualFold(source, stem+suffix) {
			return true
		}
	}
	return false
}

func checksumFilenameMatches(candidate, assetName string) bool {
	candidate = strings.TrimSpace(strings.TrimPrefix(candidate, "./"))
	candidate = strings.ReplaceAll(candidate, "\\", "/")
	return candidate == assetName || path.Base(candidate) == path.Base(assetName)
}

// Checksum-candidate discovery is ported from mise's asset_matcher.rs and kept
// beside its only production workflow.
var checksumExtensions = []string{
	".sha256", ".sha256sum", ".sha256sums", ".SHA256", ".SHA256SUM", ".SHA256SUMS",
	".sha512", ".sha512sum", ".sha512sums", ".SHA512", ".SHA512SUM", ".SHA512SUMS",
	".md5", ".md5sum", ".checksums", ".CHECKSUMS",
}

var checksumSidecarExtensions = []string{
	".sha256", ".sha256sum", ".sha256sums", ".sha512", ".sha512sum", ".sha512sums",
	".sha1", ".sha1sum", ".sha1sums", ".md5", ".md5sum", ".md5sums", ".checksum", ".checksums",
}

var checksumPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)^sha256sums?\.txt$`),
	regexp.MustCompile(`(?i)^sha512sums?\.txt$`),
	regexp.MustCompile(`(?i)^checksums?\.txt$`),
	regexp.MustCompile(`(?i)^SHASUMS`),
	regexp.MustCompile(`(?i)checksums?\.sha256$`),
}

var signatureSuffixes = []string{
	".asc", ".gpg", ".p7s", ".sig", ".sign", ".minisig", ".pem", ".cert", ".cer",
	".crt", ".key", ".pub", ".sigstore", ".sigstore.json", ".bundle", ".intoto.jsonl",
}

func isSignatureFile(name string) bool {
	lower := strings.ToLower(name)
	for _, suffix := range signatureSuffixes {
		if strings.HasSuffix(lower, suffix) {
			return true
		}
	}
	return false
}

func isPackageFile(name string) bool {
	lower := strings.ToLower(name)
	if checksumArchiveSuffixLen(lower) != 0 {
		return true
	}
	for _, suffix := range []string{
		".exe", ".msi", ".dmg", ".pkg", ".deb", ".rpm", ".apk", ".appimage",
		".jar", ".phar", ".pyz", ".whl",
	} {
		if strings.HasSuffix(lower, suffix) {
			return true
		}
	}
	return false
}

func checksumArchiveSuffixLen(name string) int {
	lower := strings.ToLower(name)
	for _, suffix := range []string{
		".tar.gz", ".tar.xz", ".tar.bz2", ".tar.zst", ".tar",
		".tgz", ".txz", ".tbz2", ".tbz", ".tzst",
		".gz", ".xz", ".bz2", ".zst", ".zip",
	} {
		if strings.HasSuffix(lower, suffix) {
			return len(suffix)
		}
	}
	return 0
}

// checksumFiles lists files that may hold assetName's digest, most specific
// first. It preserves release order within each class and removes duplicates.
func checksumFiles(assetName string, names []string) []string {
	baseName := assetName
	if suffixLen := checksumArchiveSuffixLen(assetName); suffixLen != 0 {
		baseName = assetName[:len(assetName)-suffixLen]
	}
	found := make([]string, 0)
	seen := make(map[string]bool)
	add := func(name string) {
		if !seen[name] && !isSignatureFile(name) {
			seen[name] = true
			found = append(found, name)
		}
	}

	for _, extension := range checksumExtensions {
		for _, checksumName := range []string{assetName + extension, baseName + extension} {
			for _, name := range names {
				if name == checksumName {
					add(name)
				}
			}
		}
	}
	for _, pattern := range checksumPatterns {
		for _, name := range names {
			if pattern.MatchString(name) {
				add(name)
			}
		}
	}
	for _, global := range []string{"checksums.txt", "SHA256SUMS", "SHASUMS256.txt", "sha256sums.txt"} {
		for _, name := range names {
			if strings.EqualFold(name, global) {
				add(name)
			}
		}
	}
	for _, name := range names {
		if name != assetName && strings.Contains(strings.ToLower(name), "checksum") && !isPackageFile(name) {
			add(name)
		}
	}
	return found
}

type cappedBuffer struct {
	bytes.Buffer
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	if b.Len()+len(p) > maxChecksumFileBytes {
		return 0, fmt.Errorf("checksum file exceeds %d bytes", maxChecksumFileBytes)
	}
	return b.Buffer.Write(p)
}
