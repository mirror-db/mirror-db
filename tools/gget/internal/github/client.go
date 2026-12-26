// Package github resolves and downloads GitHub release assets.
package github

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	defaultAPIURL = "https://api.github.com"
	defaultWebURL = "https://github.com"
	userAgent     = "gget/0.0.0-dev"
)

// Client talks to GitHub without sharing credentials with download CDNs or a
// GH_PROXY endpoint. APIURL and WebURL are replaceable for hermetic tests.
type Client struct {
	APIURL     string
	WebURL     string
	Token      string
	ProxyURL   string
	HTTPClient *http.Client
}

// NewClient validates proxyPrefix and builds a streaming-friendly HTTP client.
// There is deliberately no whole-request timeout: large release downloads may
// take arbitrarily long, while connection setup remains bounded.
func NewClient(token, proxyPrefix string) (*Client, error) {
	proxyPrefix, err := normalizeProxyPrefix(proxyPrefix)
	if err != nil {
		return nil, err
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = http.ProxyFromEnvironment
	transport.TLSHandshakeTimeout = 30 * time.Second
	transport.ResponseHeaderTimeout = 30 * time.Second
	return &Client{
		APIURL:   defaultAPIURL,
		WebURL:   defaultWebURL,
		Token:    token,
		ProxyURL: proxyPrefix,
		HTTPClient: &http.Client{
			Transport: transport,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= 10 {
					return errors.New("stopped after 10 redirects")
				}
				// A token belongs to the initial API request only, never to a
				// redirect target, even when the target reuses the hostname.
				req.Header.Del("Authorization")
				req.Header.Del("X-GitHub-Api-Version")
				return nil
			},
		},
	}, nil
}

func normalizeProxyPrefix(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", nil
	}
	u, err := url.Parse(value)
	if err != nil {
		return "", fmt.Errorf("parse GH_PROXY: %w", err)
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", errors.New("GH_PROXY must be an absolute HTTP or HTTPS URL")
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("GH_PROXY must not contain a query or fragment")
	}
	return strings.TrimRight(value, "/"), nil
}

func (c *Client) httpClient() *http.Client {
	if c.HTTPClient != nil {
		return c.HTTPClient
	}
	return http.DefaultClient
}

func (c *Client) apiURL() string {
	if c.APIURL != "" {
		return strings.TrimRight(c.APIURL, "/")
	}
	return defaultAPIURL
}

func (c *Client) webURL() string {
	if c.WebURL != "" {
		return strings.TrimRight(c.WebURL, "/")
	}
	return defaultWebURL
}

// requestURL applies GH_PROXY only to the initial public GitHub API/browser
// URLs. Redirects are followed by net/http directly and never get re-prefixed.
func (c *Client) requestURL(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("parse GitHub URL: %w", err)
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && isLoopback(u.Hostname())) {
		return "", fmt.Errorf("refusing non-HTTPS GitHub URL %q", raw)
	}
	if c.ProxyURL == "" || (u.Hostname() != "api.github.com" && u.Hostname() != "github.com") {
		return raw, nil
	}
	return c.ProxyURL + "/" + raw, nil
}

func isLoopback(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func (c *Client) newRequest(ctx context.Context, method, rawURL string) (*http.Request, error) {
	requestURL, err := c.requestURL(rawURL)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, method, requestURL, nil)
	if err != nil {
		return nil, fmt.Errorf("create GitHub request: %w", err)
	}
	req.Header.Set("User-Agent", userAgent)
	if isAPIURL(rawURL, c.apiURL()) {
		req.Header.Set("Accept", "application/vnd.github+json")
		if c.Token != "" && c.maySendToken(requestURL) {
			req.Header.Set("Authorization", "Bearer "+c.Token)
			req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
		}
	}
	return req, nil
}

func isAPIURL(rawURL, apiBase string) bool {
	u, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	base, err := url.Parse(apiBase)
	if err != nil {
		return false
	}
	if u.Scheme != base.Scheme || !strings.EqualFold(u.Host, base.Host) {
		return false
	}
	basePath := strings.TrimRight(base.EscapedPath(), "/")
	return u.EscapedPath() == basePath || strings.HasPrefix(u.EscapedPath(), basePath+"/")
}

func (c *Client) maySendToken(actualURL string) bool {
	u, err := url.Parse(actualURL)
	if err != nil || (u.Scheme != "https" && !isLoopback(u.Hostname())) {
		return false
	}
	base, err := url.Parse(c.apiURL())
	if err != nil {
		return false
	}
	return u.Scheme == base.Scheme && strings.EqualFold(u.Host, base.Host) && isAPIURL(actualURL, c.apiURL())
}

type statusError struct {
	Method     string
	URL        string
	StatusCode int
	Status     string
}

func (e *statusError) Error() string {
	return fmt.Sprintf("%s %s: %s", e.Method, e.URL, e.Status)
}

func checkResponse(resp *http.Response) error {
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	requestURL := *resp.Request.URL
	requestURL.RawQuery = ""
	requestURL.Fragment = ""
	return &statusError{
		Method:     resp.Request.Method,
		URL:        requestURL.Redacted(),
		StatusCode: resp.StatusCode,
		Status:     resp.Status,
	}
}

func isNotFound(err error) bool {
	var statusErr *statusError
	return errors.As(err, &statusErr) && statusErr.StatusCode == http.StatusNotFound
}

func isServerError(err error) bool {
	var statusErr *statusError
	return errors.As(err, &statusErr) && statusErr.StatusCode >= 500 && statusErr.StatusCode <= 599
}
