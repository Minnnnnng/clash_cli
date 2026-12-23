package profile

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"clashctl/internal/config"
	"gopkg.in/yaml.v3"
)

const (
	defaultUserAgent       = "clash-verge/v2.4.2"
	defaultDownloadTimeout = 60 * time.Second
	autoDirectTimeoutCap   = 10 * time.Second
	maxSubscriptionBytes   = 50 << 20
)

// Reloader reloads runtime configuration on a running mihomo instance.
type Reloader interface {
	PutConfigs(ctx context.Context, path string, force bool) error
	IsRunning(ctx context.Context) bool
}

// DownloadOptions configures subscription download behavior and proxy fallback.
type DownloadOptions struct {
	UserAgent     string
	ProxyMode     string
	LocalProxyURL string
	Timeout       time.Duration
	DirectClient  *http.Client
	ProxyClient   *http.Client
}

// ParseSubscriptionUserInfo parses a Subscription-Userinfo header such as
// "upload=123; download=456; total=789; expire=1800000000", ignoring
// whitespace, missing fields, and invalid entries.
func ParseSubscriptionUserInfo(header string) config.ProfileExtra {
	return mergeSubscriptionUserInfo(config.ProfileExtra{}, header)
}

func mergeSubscriptionUserInfo(base config.ProfileExtra, header string) config.ProfileExtra {
	extra := base
	for _, part := range strings.Split(header, ";") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		k, v, ok := strings.Cut(part, "=")
		if !ok {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(k))
		val, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
		if err != nil {
			continue
		}
		switch key {
		case "upload":
			extra.Upload = val
		case "download":
			extra.Download = val
		case "total":
			extra.Total = val
		case "expire":
			extra.Expire = val
		}
	}
	return extra
}

// ValidateClashYAML verifies that data is valid YAML containing a non-empty
// top-level "proxies" or "proxy-providers" section.
func ValidateClashYAML(data []byte) error {
	if len(bytes.TrimSpace(data)) == 0 {
		return fmt.Errorf("empty YAML payload")
	}

	var doc map[string]any
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return fmt.Errorf("invalid Clash YAML: %w", err)
	}
	if len(doc) == 0 {
		return fmt.Errorf("Clash YAML must be a non-empty mapping")
	}

	if isNonEmptyCollection(doc["proxies"]) || isNonEmptyCollection(doc["proxy-providers"]) {
		return nil
	}
	return fmt.Errorf("Clash YAML missing non-empty \"proxies\" or \"proxy-providers\"")
}

// CountSummary counts proxies, proxy-groups, and rules in a Clash YAML payload
// and extracts proxy and proxy-group names in order.
func CountSummary(data []byte) (nodes, groups, rules int, nodeNames, groupNames []string, err error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return 0, 0, 0, nil, nil, nil
	}

	var doc map[string]any
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return 0, 0, 0, nil, nil, fmt.Errorf("parse Clash YAML: %w", err)
	}
	if doc == nil {
		return 0, 0, 0, nil, nil, nil
	}

	if list, ok := doc["proxies"].([]any); ok {
		nodes = len(list)
		nodeNames = extractNames(list)
	}
	if list, ok := doc["proxy-groups"].([]any); ok {
		groups = len(list)
		groupNames = extractNames(list)
	}
	if list, ok := doc["rules"].([]any); ok {
		rules = len(list)
	}
	return nodes, groups, rules, nodeNames, groupNames, nil
}

// Download fetches a Clash subscription YAML over HTTP(S), supporting
// "auto", "direct", and "force" proxy modes and returning parsed traffic metadata.
func Download(ctx context.Context, rawURL string, opts DownloadOptions) ([]byte, config.ProfileExtra, bool, error) {
	body, extra, _, usedProxy, err := downloadWithRawHeader(ctx, rawURL, opts)
	return body, extra, usedProxy, err
}

func downloadWithRawHeader(ctx context.Context, rawURL string, opts DownloadOptions) ([]byte, config.ProfileExtra, string, bool, error) {
	parsedURL, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (parsedURL.Scheme != "http" && parsedURL.Scheme != "https") || parsedURL.Host == "" {
		return nil, config.ProfileExtra{}, "", false, fmt.Errorf("invalid subscription URL %q", rawURL)
	}

	ua := strings.TrimSpace(opts.UserAgent)
	if ua == "" {
		ua = defaultUserAgent
	}

	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = defaultDownloadTimeout
	}

	mode := strings.ToLower(strings.TrimSpace(opts.ProxyMode))
	if mode == "" {
		mode = "auto"
	}

	switch mode {
	case "direct":
		client, cleanup := resolveDirectClient(opts.DirectClient, timeout)
		defer cleanup()
		body, extra, rawHeader, err := fetchAndValidate(ctx, client, parsedURL.String(), ua)
		return body, extra, rawHeader, false, err

	case "force":
		client, cleanup, err := resolveProxyClient(opts.ProxyClient, opts.LocalProxyURL, timeout)
		if err != nil {
			return nil, config.ProfileExtra{}, "", false, err
		}
		defer cleanup()
		body, extra, rawHeader, err := fetchAndValidate(ctx, client, parsedURL.String(), ua)
		if err != nil {
			return nil, config.ProfileExtra{}, "", true, err
		}
		return body, extra, rawHeader, true, nil

	case "auto":
		directTimeout := min(timeout, autoDirectTimeoutCap)
		directClient, directCleanup := resolveDirectClient(opts.DirectClient, directTimeout)
		defer directCleanup()
		body, extra, rawHeader, directErr := fetchAndValidate(ctx, directClient, parsedURL.String(), ua)
		if directErr == nil {
			return body, extra, rawHeader, false, nil
		}

		proxyClient, proxyCleanup, proxyCfgErr := resolveProxyClient(opts.ProxyClient, opts.LocalProxyURL, timeout)
		if proxyCfgErr != nil {
			return nil, config.ProfileExtra{}, "", false, directErr
		}
		defer proxyCleanup()

		body, extra, rawHeader, proxyErr := fetchAndValidate(ctx, proxyClient, parsedURL.String(), ua)
		if proxyErr != nil {
			return nil, config.ProfileExtra{}, "", true, fmt.Errorf("direct download failed (%w); proxy fallback failed: %w", directErr, proxyErr)
		}
		return body, extra, rawHeader, true, nil

	default:
		return nil, config.ProfileExtra{}, "", false, fmt.Errorf("unsupported proxy_mode %q (expected auto, direct, or force)", opts.ProxyMode)
	}
}

func resolveDirectClient(injected *http.Client, timeout time.Duration) (*http.Client, func()) {
	if injected != nil {
		return injected, func() {}
	}
	tr := &http.Transport{Proxy: nil}
	return &http.Client{
		Timeout:   timeout,
		Transport: tr,
	}, tr.CloseIdleConnections
}

func resolveProxyClient(injected *http.Client, localProxyURL string, timeout time.Duration) (*http.Client, func(), error) {
	if injected != nil {
		return injected, func() {}, nil
	}
	raw := strings.TrimSpace(localProxyURL)
	if raw == "" {
		return nil, nil, errors.New("local proxy URL is not configured")
	}
	proxyURL, err := url.Parse(raw)
	if err != nil || proxyURL.Scheme == "" || proxyURL.Host == "" {
		return nil, nil, fmt.Errorf("invalid local proxy URL %q", localProxyURL)
	}
	tr := &http.Transport{Proxy: http.ProxyURL(proxyURL)}
	return &http.Client{
		Timeout:   timeout,
		Transport: tr,
	}, tr.CloseIdleConnections, nil
}

func fetchAndValidate(ctx context.Context, client *http.Client, targetURL, userAgent string) ([]byte, config.ProfileExtra, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return nil, config.ProfileExtra{}, "", fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("User-Agent", userAgent)

	resp, err := client.Do(req)
	if err != nil {
		return nil, config.ProfileExtra{}, "", fmt.Errorf("http get %s: %w", targetURL, err)
	}
	defer resp.Body.Close()

	body, err := readLimitedBody(resp.Body, maxSubscriptionBytes)
	if err != nil {
		return nil, config.ProfileExtra{}, "", err
	}

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return nil, config.ProfileExtra{}, "", fmt.Errorf("unexpected HTTP status %d", resp.StatusCode)
	}

	if err := ValidateClashYAML(body); err != nil {
		return nil, config.ProfileExtra{}, "", err
	}

	rawHeader := resp.Header.Get("Subscription-Userinfo")
	extra := ParseSubscriptionUserInfo(rawHeader)
	return body, extra, rawHeader, nil
}

func readLimitedBody(r io.Reader, limit int64) ([]byte, error) {
	body, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, fmt.Errorf("read response body: %w", err)
	}
	if int64(len(body)) > limit {
		return nil, fmt.Errorf("subscription payload exceeds %d bytes limit", limit)
	}
	return body, nil
}

func isNonEmptyCollection(v any) bool {
	switch val := v.(type) {
	case []any:
		return len(val) > 0
	case map[string]any:
		return len(val) > 0
	case map[any]any:
		return len(val) > 0
	default:
		return false
	}
}

func extractNames(items []any) []string {
	names := make([]string, 0, len(items))
	for _, item := range items {
		switch m := item.(type) {
		case map[string]any:
			if name, ok := m["name"].(string); ok && name != "" {
				names = append(names, name)
			}
		case map[any]any:
			if name, ok := m["name"].(string); ok && name != "" {
				names = append(names, name)
			}
		}
	}
	return names
}
