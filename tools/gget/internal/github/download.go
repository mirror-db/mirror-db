package github

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// download streams an asset to dst. As in mise, a failed or HTML browser URL
// probe falls back to the API asset endpoint, which also covers private
// repositories when a token is available.
func (c *Client) download(ctx context.Context, asset Asset, dst io.Writer) error {
	rawURL, err := c.reachableAssetURL(ctx, asset)
	if err != nil {
		return err
	}
	req, err := c.newRequest(ctx, http.MethodGet, rawURL)
	if err != nil {
		return err
	}
	if rawURL == asset.URL || isAPIURL(rawURL, c.apiURL()) {
		req.Header.Set("Accept", "application/octet-stream")
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return fmt.Errorf("download %s: %w", asset.Name, err)
	}
	if err := checkResponse(resp); err != nil {
		return fmt.Errorf("download %s: %w", asset.Name, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download %s: unexpected response status %s", asset.Name, resp.Status)
	}
	if _, err := io.Copy(dst, resp.Body); err != nil {
		return fmt.Errorf("download %s: %w", asset.Name, err)
	}
	return nil
}

func (c *Client) reachableAssetURL(ctx context.Context, asset Asset) (string, error) {
	browser := asset.BrowserDownloadURL
	if browser == "" {
		if asset.URL != "" {
			return asset.URL, nil
		}
		return "", fmt.Errorf("asset %q has no download URL", asset.Name)
	}
	if asset.URL == "" {
		return browser, nil
	}
	if browser == asset.URL {
		return browser, nil
	}
	req, err := c.newRequest(ctx, http.MethodHead, browser)
	if err != nil {
		return asset.URL, nil
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return asset.URL, nil
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return asset.URL, nil
	}
	if strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "text/html") {
		return asset.URL, nil
	}
	return browser, nil
}
