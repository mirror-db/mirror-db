package github

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	assetpkg "github.com/mirror-db/mirror-db/tools/gget/internal/asset"
)

const maxReleaseJSONBytes = 64 << 20

// Asset is one uploaded GitHub release asset. Automatically generated source
// archives are intentionally absent: they are not part of Release.Assets.
type Asset struct {
	ID                 int64  `json:"id"`
	Name               string `json:"name"`
	Size               int64  `json:"size"`
	Digest             string `json:"digest"`
	BrowserDownloadURL string `json:"browser_download_url"`
	URL                string `json:"url"`
}

// Release is the subset of GitHub's release representation used by gget.
type Release struct {
	TagName    string  `json:"tag_name"`
	Draft      bool    `json:"draft"`
	Prerelease bool    `json:"prerelease"`
	Assets     []Asset `json:"assets"`
}

// Selection identifies a concrete release and its selected uploaded asset.
type Selection struct {
	Release Release
	Asset   Asset
}

// Resolve follows mise's GitHub release lookup order: latest uses the stable
// endpoint with a bounded release-list fallback; exact versions try the
// reconstructed tag candidates in order.
func (c *Client) Resolve(ctx context.Context, repo, version string, target assetpkg.Target, opts assetpkg.Options) (*Selection, error) {
	if version == "latest" {
		return c.resolveLatest(ctx, repo, target, opts)
	}
	var lastErr error
	for _, candidate := range tagCandidates(version, repo) {
		release, err := c.releaseByTag(ctx, repo, candidate)
		if err != nil {
			if isNotFound(err) {
				lastErr = err
				continue
			}
			return nil, fmt.Errorf("resolve %s@%s: %w", repo, candidate, err)
		}
		if release.TagName != candidate {
			return nil, fmt.Errorf("resolve %s@%s: API returned tag %q", repo, candidate, release.TagName)
		}
		selection, err := c.selectAsset(repo, *release, target, opts)
		if err != nil {
			return nil, err
		}
		return selection, nil
	}
	if lastErr != nil {
		return nil, fmt.Errorf("no release of %s matches %s: %w", repo, version, lastErr)
	}
	return nil, fmt.Errorf("no release of %s matches %s", repo, version)
}

func (c *Client) resolveLatest(ctx context.Context, repo string, target assetpkg.Target, opts assetpkg.Options) (*Selection, error) {
	release, latestErr := c.releaseByTag(ctx, repo, "latest")
	if latestErr == nil && !release.Draft && len(release.Assets) > 0 {
		return c.selectAsset(repo, *release, target, opts)
	}

	releases, err := c.listReleases(ctx, repo)
	if err != nil {
		if latestErr != nil {
			return nil, fmt.Errorf("resolve latest release of %s: %w", repo, errorsJoin(latestErr, err))
		}
		return nil, fmt.Errorf("resolve latest release of %s: %w", repo, err)
	}
	for i := range releases {
		release := &releases[i]
		if release.Draft || release.Prerelease || len(release.Assets) == 0 {
			continue
		}
		return c.selectAsset(repo, *release, target, opts)
	}
	if latestErr != nil {
		return nil, fmt.Errorf("no stable release with uploaded assets found for %s: %w", repo, latestErr)
	}
	return nil, fmt.Errorf("no stable release with uploaded assets found for %s", repo)
}

// errorsJoin keeps both lookup failures without exposing an implementation
// specific wrapper in the public API.
func errorsJoin(first, second error) error {
	return fmt.Errorf("latest endpoint failed: %v; release listing failed: %w", first, second)
}

func (c *Client) selectAsset(repo string, release Release, target assetpkg.Target, opts assetpkg.Options) (*Selection, error) {
	names := make([]string, len(release.Assets))
	for i := range release.Assets {
		names[i] = release.Assets[i].Name
	}
	name, err := assetpkg.Pick(names, target, opts)
	if err != nil {
		return nil, fmt.Errorf("select asset from %s@%s: %w", repo, release.TagName, err)
	}
	selected := -1
	for i := range release.Assets {
		if release.Assets[i].Name == name {
			selected = i
			break
		}
	}
	if selected < 0 {
		for i := range release.Assets {
			if strings.EqualFold(release.Assets[i].Name, name) {
				selected = i
				break
			}
		}
	}
	if selected < 0 {
		return nil, fmt.Errorf("selected asset %q is absent from %s@%s", name, repo, release.TagName)
	}
	return &Selection{Release: release, Asset: release.Assets[selected]}, nil
}

func (c *Client) releaseByTag(ctx context.Context, repo, tag string) (*Release, error) {
	var raw string
	if tag == "latest" {
		raw = fmt.Sprintf("%s/repos/%s/releases/latest", c.apiURL(), repo)
	} else {
		raw = fmt.Sprintf("%s/repos/%s/releases/tags/%s", c.apiURL(), repo, url.PathEscape(tag))
	}
	var release Release
	if err := c.getJSON(ctx, raw, &release); err != nil {
		return nil, err
	}
	return &release, nil
}

func (c *Client) getJSON(ctx context.Context, raw string, dst any) error {
	req, err := c.newRequest(ctx, http.MethodGet, raw)
	if err != nil {
		return err
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return fmt.Errorf("request GitHub API: %w", err)
	}
	if err := checkResponse(resp); err != nil {
		return err
	}
	defer resp.Body.Close()
	decoder := json.NewDecoder(io.LimitReader(resp.Body, maxReleaseJSONBytes))
	if err := decoder.Decode(dst); err != nil {
		return fmt.Errorf("decode GitHub API response: %w", err)
	}
	return nil
}

func (c *Client) listReleases(ctx context.Context, repo string) ([]Release, error) {
	var lastErr error
	var firstURL string
	for _, size := range []int{100, 30, 10} {
		firstURL = fmt.Sprintf("%s/repos/%s/releases?per_page=%d", c.apiURL(), repo, size)
		releases, next, err := c.releasePage(ctx, firstURL)
		if err != nil {
			lastErr = err
			if isServerError(err) && size != 10 {
				continue
			}
			return nil, err
		}
		return c.remainingReleasePages(ctx, firstURL, releases, next)
	}
	return nil, lastErr
}

func (c *Client) remainingReleasePages(ctx context.Context, currentURL string, releases []Release, next string) ([]Release, error) {
	for page := 1; next != "" && page < 3; page++ {
		if hasStableAssetRelease(releases) {
			break
		}
		nextURL, err := resolvePaginationURL(currentURL, next, c.apiURL())
		if err != nil {
			return nil, err
		}
		more, following, err := c.releasePage(ctx, nextURL)
		if err != nil {
			return nil, err
		}
		releases = append(releases, more...)
		currentURL, next = nextURL, following
	}
	filtered := releases[:0]
	for _, release := range releases {
		if !release.Draft {
			filtered = append(filtered, release)
		}
	}
	return filtered, nil
}

func hasStableAssetRelease(releases []Release) bool {
	for _, release := range releases {
		if !release.Draft && !release.Prerelease && len(release.Assets) > 0 {
			return true
		}
	}
	return false
}

func (c *Client) releasePage(ctx context.Context, raw string) ([]Release, string, error) {
	req, err := c.newRequest(ctx, http.MethodGet, raw)
	if err != nil {
		return nil, "", err
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("list GitHub releases: %w", err)
	}
	if err := checkResponse(resp); err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	var releases []Release
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxReleaseJSONBytes)).Decode(&releases); err != nil {
		return nil, "", fmt.Errorf("decode GitHub release list: %w", err)
	}
	return releases, parseNextLink(resp.Header.Get("Link")), nil
}

func parseNextLink(header string) string {
	for _, part := range strings.Split(header, ",") {
		segments := strings.Split(part, ";")
		if len(segments) < 2 {
			continue
		}
		isNext := false
		for _, param := range segments[1:] {
			if strings.TrimSpace(param) == `rel="next"` {
				isNext = true
				break
			}
		}
		if !isNext {
			continue
		}
		target := strings.TrimSpace(segments[0])
		if strings.HasPrefix(target, "<") && strings.HasSuffix(target, ">") {
			return strings.TrimSuffix(strings.TrimPrefix(target, "<"), ">")
		}
	}
	return ""
}

func resolvePaginationURL(current, next, apiBase string) (string, error) {
	base, err := url.Parse(current)
	if err != nil {
		return "", fmt.Errorf("parse release pagination base: %w", err)
	}
	reference, err := url.Parse(next)
	if err != nil {
		return "", fmt.Errorf("parse release pagination link: %w", err)
	}
	resolved := base.ResolveReference(reference)
	api, err := url.Parse(apiBase)
	if err != nil {
		return "", fmt.Errorf("parse GitHub API base: %w", err)
	}
	if resolved.Scheme != api.Scheme || !strings.EqualFold(resolved.Host, api.Host) {
		return "", fmt.Errorf("refusing cross-origin release pagination URL %q", resolved.Redacted())
	}
	return resolved.String(), nil
}

// tagCandidates returns release tag spellings to try, in order, without
// duplicates. It is ported from mise's static_helpers.rs.
func tagCandidates(version, repo string) []string {
	var candidates []string
	switch {
	case version == "latest":
		candidates = []string{version}
	case strings.HasPrefix(version, "v"):
		candidates = []string{version, strings.TrimLeft(version, "v")}
	case len(version) > 0 && version[0] >= '0' && version[0] <= '9':
		candidates = []string{"v" + version, version}
	default:
		candidates = []string{version, "v" + version}
	}
	if version != "latest" && repo != "" {
		shortName := repo
		if slash := strings.LastIndex(shortName, "/"); slash >= 0 {
			shortName = shortName[slash+1:]
		}
		candidates = append(candidates, shortName+"@"+version, repo+"@"+version)
	}
	return uniqueStrings(candidates)
}

func uniqueStrings(values []string) []string {
	seen := make(map[string]bool, len(values))
	result := make([]string, 0, len(values))
	for _, value := range values {
		if !seen[value] {
			seen[value] = true
			result = append(result, value)
		}
	}
	return result
}
