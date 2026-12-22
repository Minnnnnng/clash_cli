package mihomo

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	defaultAPITimeout       = 5 * time.Second
	slowAPITimeout          = 60 * time.Second
	maxErrorBodyBytes       = 512
	maxStreamScannerBytes   = 1024 * 1024
	streamChannelBufferSize = 16
)

// Client defines the mihomo REST API operations used by clashctl.
type Client interface {
	Version(ctx context.Context) (*VersionResponse, error)
	Configs(ctx context.Context) (*ConfigsResponse, error)
	PutConfigs(ctx context.Context, path string, force bool) error
	PatchMode(ctx context.Context, mode string) error
	PatchTun(ctx context.Context, enable bool) error

	Proxies(ctx context.Context) (*ProxiesResponse, error)
	PutProxy(ctx context.Context, group, name string) error
	Delay(ctx context.Context, name, testURL string, timeoutMs int) (int, error)

	Connections(ctx context.Context) (*ConnectionsResponse, error)
	DeleteConnection(ctx context.Context, id string) error
	DeleteAllConnections(ctx context.Context) error

	Logs(ctx context.Context, level string) (<-chan LogEvent, <-chan error)
	Traffic(ctx context.Context) (<-chan TrafficEvent, <-chan error)

	ProxyProviders(ctx context.Context) (map[string]ProviderInfo, error)
	RuleProviders(ctx context.Context) (map[string]RuleProviderInfo, error)
	UpdateProxyProvider(ctx context.Context, name string) error
	UpdateRuleProvider(ctx context.Context, name string) error
	UpdateGeoData(ctx context.Context) error
	FlushFakeIP(ctx context.Context) error
	Rules(ctx context.Context) (*RulesResponse, error)
	DNSQuery(ctx context.Context, name, qtype string) (*DNSQueryResponse, error)
	GroupDelay(ctx context.Context, group, testURL string, timeoutMs int) (map[string]int, error)
}

// APIError captures non-2xx HTTP responses from mihomo with socket and body context.
type APIError struct {
	SocketPath string
	Method     string
	Path       string
	StatusCode int
	Body       string
}

// Error formats the HTTP failure with socket path, status code, and truncated body.
func (e *APIError) Error() string {
	if e.Body == "" {
		return fmt.Sprintf("mihomo %s %s (socket %s): HTTP %d", e.Method, e.Path, e.SocketPath, e.StatusCode)
	}
	return fmt.Sprintf("mihomo %s %s (socket %s): HTTP %d: %s", e.Method, e.Path, e.SocketPath, e.StatusCode, e.Body)
}

// UnixClient communicates with mihomo over a Unix domain socket.
type UnixClient struct {
	socketPath   string
	secret       string
	transport    *http.Transport
	apiClient    *http.Client
	slowClient   *http.Client
	streamClient *http.Client
}

var _ Client = (*UnixClient)(nil)

// NewUnixClient creates a mihomo Client backed by a Unix domain socket and optional Bearer secret.
func NewUnixClient(socketPath, secret string) *UnixClient {
	dialer := &net.Dialer{Timeout: defaultAPITimeout}
	transport := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return dialer.DialContext(ctx, "unix", socketPath)
		},
		ResponseHeaderTimeout: defaultAPITimeout,
	}
	slowTransport := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return dialer.DialContext(ctx, "unix", socketPath)
		},
		ResponseHeaderTimeout: slowAPITimeout,
	}
	return &UnixClient{
		socketPath: socketPath,
		secret:     secret,
		transport:  transport,
		apiClient: &http.Client{
			Transport: transport,
			Timeout:   defaultAPITimeout,
		},
		slowClient: &http.Client{
			Transport: slowTransport,
			Timeout:   slowAPITimeout,
		},
		streamClient: &http.Client{
			Transport: transport,
			Timeout:   0,
		},
	}
}

// Version fetches the running mihomo version metadata.
func (c *UnixClient) Version(ctx context.Context) (*VersionResponse, error) {
	var out VersionResponse
	if err := c.doJSON(ctx, c.apiClient, http.MethodGet, buildEndpoint("", "version"), nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Configs fetches the active mihomo runtime configuration.
func (c *UnixClient) Configs(ctx context.Context) (*ConfigsResponse, error) {
	var out ConfigsResponse
	if err := c.doJSON(ctx, c.apiClient, http.MethodGet, buildEndpoint("", "configs"), nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// PutConfigs reloads mihomo configuration from the given file path.
func (c *UnixClient) PutConfigs(ctx context.Context, path string, force bool) error {
	rawQuery := ""
	if force {
		rawQuery = "force=true"
	}
	body := struct {
		Path string `json:"path"`
	}{Path: path}
	return c.doJSON(ctx, c.slowClient, http.MethodPut, buildEndpoint(rawQuery, "configs"), body, nil)
}

// PatchMode updates the mihomo routing mode (rule, global, or direct).
func (c *UnixClient) PatchMode(ctx context.Context, mode string) error {
	body := struct {
		Mode string `json:"mode"`
	}{Mode: mode}
	return c.doJSON(ctx, c.apiClient, http.MethodPatch, buildEndpoint("", "configs"), body, nil)
}

// PatchTun enables or disables the mihomo TUN interface.
func (c *UnixClient) PatchTun(ctx context.Context, enable bool) error {
	body := struct {
		Tun struct {
			Enable bool `json:"enable"`
		} `json:"tun"`
	}{}
	body.Tun.Enable = enable
	return c.doJSON(ctx, c.apiClient, http.MethodPatch, buildEndpoint("", "configs"), body, nil)
}

// Proxies returns all proxy nodes and selector groups known to mihomo.
func (c *UnixClient) Proxies(ctx context.Context) (*ProxiesResponse, error) {
	var out ProxiesResponse
	if err := c.doJSON(ctx, c.apiClient, http.MethodGet, buildEndpoint("", "proxies"), nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// PutProxy selects a node within the specified selector group.
func (c *UnixClient) PutProxy(ctx context.Context, group, name string) error {
	body := struct {
		Name string `json:"name"`
	}{Name: name}
	return c.doJSON(ctx, c.apiClient, http.MethodPut, buildEndpoint("", "proxies", group), body, nil)
}

// Delay measures proxy latency in milliseconds using testURL and timeoutMs.
func (c *UnixClient) Delay(ctx context.Context, name, testURL string, timeoutMs int) (int, error) {
	q := url.Values{}
	q.Set("url", testURL)
	q.Set("timeout", strconv.Itoa(timeoutMs))

	waitMs := timeoutMs
	if waitMs < 0 {
		waitMs = 0
	}
	client := &http.Client{
		Transport: c.transport,
		Timeout:   time.Duration(waitMs)*time.Millisecond + defaultAPITimeout,
	}

	var out struct {
		Delay int `json:"delay"`
	}
	if err := c.doJSON(ctx, client, http.MethodGet, buildEndpoint(q.Encode(), "proxies", name, "delay"), nil, &out); err != nil {
		return 0, err
	}
	return out.Delay, nil
}

// Connections returns active connections and cumulative traffic totals.
func (c *UnixClient) Connections(ctx context.Context) (*ConnectionsResponse, error) {
	var out ConnectionsResponse
	if err := c.doJSON(ctx, c.apiClient, http.MethodGet, buildEndpoint("", "connections"), nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// DeleteConnection closes a single active connection by ID.
func (c *UnixClient) DeleteConnection(ctx context.Context, id string) error {
	return c.doJSON(ctx, c.apiClient, http.MethodDelete, buildEndpoint("", "connections", id), nil, nil)
}

// DeleteAllConnections closes all active connections.
func (c *UnixClient) DeleteAllConnections(ctx context.Context) error {
	return c.doJSON(ctx, c.apiClient, http.MethodDelete, buildEndpoint("", "connections"), nil, nil)
}

// Logs streams newline-delimited log events until ctx is cancelled or the stream ends.
func (c *UnixClient) Logs(ctx context.Context, level string) (<-chan LogEvent, <-chan error) {
	rawQuery := ""
	if level != "" {
		q := url.Values{}
		q.Set("level", level)
		rawQuery = q.Encode()
	}
	return streamEvents[LogEvent](ctx, c, buildEndpoint(rawQuery, "logs"))
}

// Traffic streams real-time up/down byte rate samples until ctx is cancelled or the stream ends.
func (c *UnixClient) Traffic(ctx context.Context) (<-chan TrafficEvent, <-chan error) {
	return streamEvents[TrafficEvent](ctx, c, buildEndpoint("", "traffic"))
}

// ProxyProviders returns all configured proxy providers keyed by provider name.
func (c *UnixClient) ProxyProviders(ctx context.Context) (map[string]ProviderInfo, error) {
	var out struct {
		Providers map[string]ProviderInfo `json:"providers"`
	}
	if err := c.doJSON(ctx, c.apiClient, http.MethodGet, buildEndpoint("", "providers", "proxies"), nil, &out); err != nil {
		return nil, err
	}
	if out.Providers == nil {
		return map[string]ProviderInfo{}, nil
	}
	return out.Providers, nil
}

// RuleProviders returns all configured rule providers keyed by provider name.
func (c *UnixClient) RuleProviders(ctx context.Context) (map[string]RuleProviderInfo, error) {
	var out struct {
		Providers map[string]RuleProviderInfo `json:"providers"`
	}
	if err := c.doJSON(ctx, c.apiClient, http.MethodGet, buildEndpoint("", "providers", "rules"), nil, &out); err != nil {
		return nil, err
	}
	if out.Providers == nil {
		return map[string]RuleProviderInfo{}, nil
	}
	return out.Providers, nil
}

// UpdateProxyProvider triggers a refresh of the named proxy provider.
func (c *UnixClient) UpdateProxyProvider(ctx context.Context, name string) error {
	return c.doJSON(ctx, c.slowClient, http.MethodPut, buildEndpoint("", "providers", "proxies", name), nil, nil)
}

// UpdateRuleProvider triggers a refresh of the named rule provider.
func (c *UnixClient) UpdateRuleProvider(ctx context.Context, name string) error {
	return c.doJSON(ctx, c.slowClient, http.MethodPut, buildEndpoint("", "providers", "rules", name), nil, nil)
}

// UpdateGeoData triggers mihomo to refresh its GeoIP/GeoSite/MMDB databases.
func (c *UnixClient) UpdateGeoData(ctx context.Context) error {
	return c.doJSON(ctx, c.slowClient, http.MethodPost, buildEndpoint("", "configs", "geo"), nil, nil)
}

// FlushFakeIP clears mihomo's FakeIP DNS cache via POST /cache/fakeip/flush.
func (c *UnixClient) FlushFakeIP(ctx context.Context) error {
	return c.doJSON(ctx, c.apiClient, http.MethodPost, buildEndpoint("", "cache", "fakeip", "flush"), nil, nil)
}

// Rules returns all active routing rules from GET /rules.
func (c *UnixClient) Rules(ctx context.Context) (*RulesResponse, error) {
	var out RulesResponse
	if err := c.doJSON(ctx, c.apiClient, http.MethodGet, buildEndpoint("", "rules"), nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// DNSQuery queries mihomo's internal DNS resolver via GET /dns/query.
func (c *UnixClient) DNSQuery(ctx context.Context, name, qtype string) (*DNSQueryResponse, error) {
	q := url.Values{}
	q.Set("name", name)
	if strings.TrimSpace(qtype) != "" {
		q.Set("type", strings.ToUpper(strings.TrimSpace(qtype)))
	}
	var out DNSQueryResponse
	if err := c.doJSON(ctx, c.apiClient, http.MethodGet, buildEndpoint(q.Encode(), "dns", "query"), nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// GroupDelay tests latency for all nodes in a proxy group via GET /group/{name}/delay.
func (c *UnixClient) GroupDelay(ctx context.Context, group, testURL string, timeoutMs int) (map[string]int, error) {
	q := url.Values{}
	q.Set("url", testURL)
	q.Set("timeout", strconv.Itoa(timeoutMs))

	waitMs := timeoutMs
	if waitMs < 0 {
		waitMs = 0
	}
	client := &http.Client{
		Transport: c.transport,
		Timeout:   time.Duration(waitMs)*time.Millisecond + defaultAPITimeout,
	}

	var out map[string]int
	if err := c.doJSON(ctx, client, http.MethodGet, buildEndpoint(q.Encode(), "group", group, "delay"), nil, &out); err != nil {
		return nil, err
	}
	if out == nil {
		out = map[string]int{}
	}
	return out, nil
}

func buildEndpoint(rawQuery string, segments ...string) *url.URL {
	escaped := make([]string, len(segments))
	for i, seg := range segments {
		escaped[i] = url.PathEscape(seg)
	}
	return &url.URL{
		Scheme:   "http",
		Host:     "mihomo",
		Path:     "/" + strings.Join(segments, "/"),
		RawPath:  "/" + strings.Join(escaped, "/"),
		RawQuery: rawQuery,
	}
}

func (c *UnixClient) newRequest(ctx context.Context, method string, endpoint *url.URL, body io.Reader) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, "http://mihomo", body)
	if err != nil {
		return nil, err
	}
	req.URL = endpoint
	req.Host = endpoint.Host
	if c.secret != "" {
		req.Header.Set("Authorization", "Bearer "+c.secret)
	}
	return req, nil
}

func (c *UnixClient) doJSON(ctx context.Context, client *http.Client, method string, endpoint *url.URL, reqBody any, respOut any) error {
	var bodyReader io.Reader
	if reqBody != nil {
		data, err := json.Marshal(reqBody)
		if err != nil {
			return fmt.Errorf("marshal mihomo %s %s request (socket %s): %w", method, endpoint.EscapedPath(), c.socketPath, err)
		}
		bodyReader = bytes.NewReader(data)
	}

	req, err := c.newRequest(ctx, method, endpoint, bodyReader)
	if err != nil {
		return fmt.Errorf("build mihomo %s %s request (socket %s): %w", method, endpoint.EscapedPath(), c.socketPath, err)
	}
	if reqBody != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("mihomo %s %s (socket %s): %w", method, endpoint.EscapedPath(), c.socketPath, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return readAPIError(c.socketPath, method, endpoint.EscapedPath(), resp)
	}

	if respOut != nil {
		if err := json.NewDecoder(resp.Body).Decode(respOut); err != nil {
			return fmt.Errorf("decode mihomo %s %s response (socket %s): %w", method, endpoint.EscapedPath(), c.socketPath, err)
		}
		return nil
	}

	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	return nil
}

func readAPIError(socketPath, method, escapedPath string, resp *http.Response) error {
	data, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBodyBytes+1))
	if len(data) > maxErrorBodyBytes {
		data = data[:maxErrorBodyBytes]
	}
	return &APIError{
		SocketPath: socketPath,
		Method:     method,
		Path:       escapedPath,
		StatusCode: resp.StatusCode,
		Body:       strings.TrimSpace(string(data)),
	}
}

func streamEvents[T any](ctx context.Context, c *UnixClient, endpoint *url.URL) (<-chan T, <-chan error) {
	events := make(chan T, streamChannelBufferSize)
	errs := make(chan error, 1)

	go func() {
		defer close(events)
		defer close(errs)

		req, err := c.newRequest(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			if ctx.Err() == nil {
				errs <- fmt.Errorf("build mihomo GET %s request (socket %s): %w", endpoint.EscapedPath(), c.socketPath, err)
			}
			return
		}

		resp, err := c.streamClient.Do(req)
		if err != nil {
			if ctx.Err() == nil {
				errs <- fmt.Errorf("mihomo GET %s (socket %s): %w", endpoint.EscapedPath(), c.socketPath, err)
			}
			return
		}
		defer resp.Body.Close()
		stop := context.AfterFunc(ctx, func() {
			_ = resp.Body.Close()
		})
		defer stop()

		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			errs <- readAPIError(c.socketPath, http.MethodGet, endpoint.EscapedPath(), resp)
			return
		}

		scanner := bufio.NewScanner(resp.Body)
		scanner.Buffer(make([]byte, 4096), maxStreamScannerBytes)
		for scanner.Scan() {
			line := bytes.TrimSpace(scanner.Bytes())
			if len(line) == 0 {
				continue
			}
			var ev T
			if err := json.Unmarshal(line, &ev); err != nil {
				if ctx.Err() == nil {
					errs <- fmt.Errorf("decode mihomo %s event (socket %s): %w", endpoint.EscapedPath(), c.socketPath, err)
				}
				return
			}
			select {
			case events <- ev:
			case <-ctx.Done():
				return
			}
		}
		if err := scanner.Err(); err != nil && ctx.Err() == nil {
			errs <- fmt.Errorf("read mihomo %s stream (socket %s): %w", endpoint.EscapedPath(), c.socketPath, err)
		}
	}()

	return events, errs
}
