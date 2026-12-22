package mihomo

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

func startUnixServer(t *testing.T, handler http.HandlerFunc) string {
	t.Helper()

	f, err := os.CreateTemp("/tmp", "cc-*.sock")
	if err != nil {
		t.Fatalf("CreateTemp: %v", err)
	}
	sockPath := f.Name()
	_ = f.Close()
	if err := os.Remove(sockPath); err != nil {
		t.Fatalf("Remove placeholder socket: %v", err)
	}
	if len(sockPath) >= 104 {
		t.Fatalf("socket path %q exceeds macOS sun_path limit (%d >= 104)", sockPath, len(sockPath))
	}

	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatalf("net.Listen unix %s: %v", sockPath, err)
	}

	srv := &http.Server{Handler: handler}
	go func() {
		_ = srv.Serve(ln)
	}()

	t.Cleanup(func() {
		_ = srv.Close()
		_ = ln.Close()
		_ = os.Remove(sockPath)
	})

	return sockPath
}

func TestUnixClientAuthAndVersionConfigs(t *testing.T) {
	var seenAuth []string
	sock := startUnixServer(t, func(w http.ResponseWriter, r *http.Request) {
		seenAuth = append(seenAuth, r.Header.Get("Authorization"))
		switch r.URL.Path {
		case "/version":
			_, _ = io.WriteString(w, `{"version":"v1.19.0","meta":true,"premium":false}`)
		case "/configs":
			_, _ = io.WriteString(w, `{"port":7890,"socks-port":7891,"mixed-port":7897,"mode":"rule","log-level":"info","tun":{"enable":true,"stack":"system"}}`)
		default:
			http.NotFound(w, r)
		}
	})

	c := NewUnixClient(sock, "top-secret")
	ctx := context.Background()

	ver, err := c.Version(ctx)
	if err != nil {
		t.Fatalf("Version: %v", err)
	}
	if ver.Version != "v1.19.0" || !ver.Meta || ver.Premium {
		t.Fatalf("unexpected VersionResponse: %+v", ver)
	}

	cfg, err := c.Configs(ctx)
	if err != nil {
		t.Fatalf("Configs: %v", err)
	}
	if cfg.MixedPort != 7897 || cfg.Mode != "rule" || !cfg.Tun.Enable || cfg.Tun.Stack != "system" {
		t.Fatalf("unexpected ConfigsResponse: %+v", cfg)
	}

	for i, auth := range seenAuth {
		if auth != "Bearer top-secret" {
			t.Fatalf("request %d Authorization = %q, want %q", i, auth, "Bearer top-secret")
		}
	}

	// Empty secret must omit Authorization header.
	seenAuth = nil
	cNoAuth := NewUnixClient(sock, "")
	if _, err := cNoAuth.Version(ctx); err != nil {
		t.Fatalf("Version without secret: %v", err)
	}
	if len(seenAuth) != 1 || seenAuth[0] != "" {
		t.Fatalf("expected empty Authorization header, got %v", seenAuth)
	}
}

func TestUnixClientPutConfigsAndPatches(t *testing.T) {
	type recorded struct {
		Method   string
		RawQuery string
		Body     string
	}
	var got []recorded

	sock := startUnixServer(t, func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		got = append(got, recorded{
			Method:   r.Method,
			RawQuery: r.URL.RawQuery,
			Body:     string(body),
		})
		w.WriteHeader(http.StatusNoContent)
	})

	c := NewUnixClient(sock, "")
	if c.slowClient == nil || c.slowClient.Timeout != slowAPITimeout || c.slowClient.Timeout <= c.apiClient.Timeout {
		t.Fatalf("expected slowClient timeout %s > apiClient timeout %s, got %v", slowAPITimeout, c.apiClient.Timeout, c.slowClient)
	}
	ctx := context.Background()

	if err := c.PutConfigs(ctx, "/tmp/runtime.yaml", false); err != nil {
		t.Fatalf("PutConfigs(force=false): %v", err)
	}
	if err := c.PutConfigs(ctx, "/tmp/runtime.yaml", true); err != nil {
		t.Fatalf("PutConfigs(force=true): %v", err)
	}
	if err := c.PatchMode(ctx, "global"); err != nil {
		t.Fatalf("PatchMode: %v", err)
	}
	if err := c.PatchTun(ctx, true); err != nil {
		t.Fatalf("PatchTun: %v", err)
	}

	if len(got) != 4 {
		t.Fatalf("expected 4 requests, got %d", len(got))
	}
	if got[0].Method != http.MethodPut || got[0].RawQuery != "" || got[0].Body != `{"path":"/tmp/runtime.yaml"}` {
		t.Fatalf("PutConfigs(false) = %+v", got[0])
	}
	if got[1].Method != http.MethodPut || got[1].RawQuery != "force=true" || got[1].Body != `{"path":"/tmp/runtime.yaml"}` {
		t.Fatalf("PutConfigs(true) = %+v", got[1])
	}
	if got[2].Method != http.MethodPatch || got[2].Body != `{"mode":"global"}` {
		t.Fatalf("PatchMode = %+v", got[2])
	}
	if got[3].Method != http.MethodPatch || got[3].Body != `{"tun":{"enable":true}}` {
		t.Fatalf("PatchTun = %+v", got[3])
	}
}

func TestUnixClientPatchTunReadbackDetectsRollback(t *testing.T) {
	sock := startUnixServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPatch && r.URL.Path == "/configs":
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodGet && r.URL.Path == "/configs":
			// Simulate mihomo accepting PATCH 204 but silently rolling back tun.enable to false.
			_, _ = io.WriteString(w, `{"mode":"rule","tun":{"enable":false}}`)
		default:
			http.NotFound(w, r)
		}
	})

	c := NewUnixClient(sock, "")
	if c.slowClient == nil || c.slowClient.Timeout != slowAPITimeout || c.slowClient.Timeout <= c.apiClient.Timeout {
		t.Fatalf("expected slowClient timeout %s > apiClient timeout %s, got %v", slowAPITimeout, c.apiClient.Timeout, c.slowClient)
	}
	ctx := context.Background()
	if err := c.PatchTun(ctx, true); err != nil {
		t.Fatalf("PatchTun: %v", err)
	}
	cfg, err := c.Configs(ctx)
	if err != nil {
		t.Fatalf("Configs readback: %v", err)
	}
	if cfg.Tun.Enable {
		t.Fatalf("expected simulated rollback Tun.Enable=false")
	}
}

func TestUnixClientPathEscapingAndProxies(t *testing.T) {
	specialGroup := "Proxy / 节点 🚀 100%"
	specialNode := "HK / 01 % 🚀 测试?#"
	var rawRequestURI string
	var putBody string

	sock := startUnixServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/proxies":
			_, _ = io.WriteString(w, `{"proxies":{"GLOBAL":{"name":"GLOBAL","type":"Selector","now":"Proxy","all":["Proxy"]},"Proxy":{"name":"Proxy","type":"Selector","now":"HK 01","all":["HK 01"],"history":[{"time":"2026-01-01T00:00:00Z","delay":42}]}}}`)
		case r.Method == http.MethodPut && strings.HasPrefix(r.RequestURI, "/proxies/"):
			rawRequestURI = r.RequestURI
			b, _ := io.ReadAll(r.Body)
			putBody = string(b)
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/delay"):
			rawRequestURI = r.RequestURI
			_, _ = io.WriteString(w, `{"delay":88}`)
		default:
			http.NotFound(w, r)
		}
	})

	c := NewUnixClient(sock, "")
	if c.slowClient == nil || c.slowClient.Timeout != slowAPITimeout || c.slowClient.Timeout <= c.apiClient.Timeout {
		t.Fatalf("expected slowClient timeout %s > apiClient timeout %s, got %v", slowAPITimeout, c.apiClient.Timeout, c.slowClient)
	}
	ctx := context.Background()

	proxies, err := c.Proxies(ctx)
	if err != nil {
		t.Fatalf("Proxies: %v", err)
	}
	if proxies.Proxies["Proxy"].Now != "HK 01" || len(proxies.Proxies["Proxy"].History) != 1 {
		t.Fatalf("unexpected proxies response: %+v", proxies)
	}

	if err := c.PutProxy(ctx, specialGroup, specialNode); err != nil {
		t.Fatalf("PutProxy: %v", err)
	}
	wantRawGroup := "/proxies/Proxy%20%2F%20%E8%8A%82%E7%82%B9%20%F0%9F%9A%80%20100%25"
	if rawRequestURI != wantRawGroup {
		t.Fatalf("PutProxy RequestURI = %q, want %q", rawRequestURI, wantRawGroup)
	}
	var payload struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal([]byte(putBody), &payload); err != nil {
		t.Fatalf("unmarshal PutProxy body: %v", err)
	}
	if payload.Name != specialNode {
		t.Fatalf("PutProxy body name = %q, want %q", payload.Name, specialNode)
	}

	delay, err := c.Delay(ctx, specialNode, "http://www.gstatic.com/generate_204", 5000)
	if err != nil {
		t.Fatalf("Delay: %v", err)
	}
	if delay != 88 {
		t.Fatalf("Delay = %d, want 88", delay)
	}
	wantDelayPrefix := "/proxies/HK%20%2F%2001%20%25%20%F0%9F%9A%80%20%E6%B5%8B%E8%AF%95%3F%23/delay?"
	if !strings.HasPrefix(rawRequestURI, wantDelayPrefix) {
		t.Fatalf("Delay RequestURI = %q, want prefix %q", rawRequestURI, wantDelayPrefix)
	}
}

func TestUnixClientDelayTimeoutPolicy(t *testing.T) {
	// Server sleeps 150ms while timeoutMs=100; client timeout must be 100ms + 5s so it succeeds.
	sock := startUnixServer(t, func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(150 * time.Millisecond)
		_, _ = io.WriteString(w, `{"delay":150}`)
	})

	c := NewUnixClient(sock, "")
	delay, err := c.Delay(context.Background(), "node1", "http://www.gstatic.com/generate_204", 100)
	if err != nil {
		t.Fatalf("Delay expected to succeed with +5s buffer, got error: %v", err)
	}
	if delay != 150 {
		t.Fatalf("Delay = %d, want 150", delay)
	}

	// Caller context deadline must still cancel Delay promptly.
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	if _, err := c.Delay(ctx, "node1", "http://www.gstatic.com/generate_204", 5000); err == nil {
		t.Fatalf("expected error when caller ctx expires")
	}
}

func TestUnixClientConnectionsAndProviders(t *testing.T) {
	var paths []string
	sock := startUnixServer(t, func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.Method+" "+r.RequestURI)
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/connections":
			_, _ = io.WriteString(w, `{"downloadTotal":1024,"uploadTotal":512,"connections":[{"id":"conn/1","metadata":{"network":"tcp","type":"HTTP","sourceIP":"127.0.0.1","destinationIP":"1.1.1.1","sourcePort":"12345","destinationPort":"443","host":"example.com"},"upload":10,"download":20,"start":"2026-01-01T00:00:00Z","chains":["Proxy"],"rule":"MATCH","rulePayload":""}]}`)
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/connections"):
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodGet && r.URL.Path == "/providers/proxies":
			_, _ = io.WriteString(w, `{"providers":{"my sub":{"name":"my sub","type":"Proxy","vehicleType":"HTTP","proxies":[{"name":"n1","type":"Shadowsocks"}],"updatedAt":"2026-01-01T00:00:00Z"}}}`)
		case r.Method == http.MethodGet && r.URL.Path == "/providers/rules":
			_, _ = io.WriteString(w, `{"providers":{"reject":{"name":"reject","type":"Rule","vehicleType":"HTTP","behavior":"domain","format":"yaml","updatedAt":"2026-01-01T00:00:00Z","ruleCount":42}}}`)
		case r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/providers/"):
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && r.URL.Path == "/configs/geo":
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	})

	c := NewUnixClient(sock, "")
	if c.slowClient == nil || c.slowClient.Timeout != slowAPITimeout || c.slowClient.Timeout <= c.apiClient.Timeout {
		t.Fatalf("expected slowClient timeout %s > apiClient timeout %s, got %v", slowAPITimeout, c.apiClient.Timeout, c.slowClient)
	}
	ctx := context.Background()

	conns, err := c.Connections(ctx)
	if err != nil {
		t.Fatalf("Connections: %v", err)
	}
	if conns.DownloadTotal != 1024 || len(conns.Connections) != 1 || conns.Connections[0].Metadata.Host != "example.com" {
		t.Fatalf("unexpected ConnectionsResponse: %+v", conns)
	}

	if err := c.DeleteConnection(ctx, "conn/1"); err != nil {
		t.Fatalf("DeleteConnection: %v", err)
	}
	if err := c.DeleteAllConnections(ctx); err != nil {
		t.Fatalf("DeleteAllConnections: %v", err)
	}

	pp, err := c.ProxyProviders(ctx)
	if err != nil {
		t.Fatalf("ProxyProviders: %v", err)
	}
	if pp["my sub"].VehicleType != "HTTP" || len(pp["my sub"].Proxies) != 1 {
		t.Fatalf("unexpected ProxyProviders: %+v", pp)
	}

	rp, err := c.RuleProviders(ctx)
	if err != nil {
		t.Fatalf("RuleProviders: %v", err)
	}
	if rp["reject"].RuleCount != 42 || rp["reject"].Behavior != "domain" {
		t.Fatalf("unexpected RuleProviders: %+v", rp)
	}

	if err := c.UpdateProxyProvider(ctx, "my sub"); err != nil {
		t.Fatalf("UpdateProxyProvider: %v", err)
	}
	if err := c.UpdateRuleProvider(ctx, "rule/set"); err != nil {
		t.Fatalf("UpdateRuleProvider: %v", err)
	}
	if err := c.UpdateGeoData(ctx); err != nil {
		t.Fatalf("UpdateGeoData: %v", err)
	}

	want := []string{
		"GET /connections",
		"DELETE /connections/conn%2F1",
		"DELETE /connections",
		"GET /providers/proxies",
		"GET /providers/rules",
		"PUT /providers/proxies/my%20sub",
		"PUT /providers/rules/rule%2Fset",
		"POST /configs/geo",
	}
	if len(paths) != len(want) {
		t.Fatalf("got paths %v, want %v", paths, want)
	}
	for i := range want {
		if paths[i] != want[i] {
			t.Fatalf("path[%d] = %q, want %q", i, paths[i], want[i])
		}
	}
}

func TestUnixClientErrorWrappingAndTruncation(t *testing.T) {
	longBody := strings.Repeat("x", 900)
	sock := startUnixServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		_, _ = io.WriteString(w, longBody)
	})

	c := NewUnixClient(sock, "")
	_, err := c.Version(context.Background())
	if err == nil {
		t.Fatal("expected error on 502 response")
	}

	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("expected *APIError, got %T: %v", err, err)
	}
	if apiErr.StatusCode != http.StatusBadGateway {
		t.Fatalf("StatusCode = %d, want 502", apiErr.StatusCode)
	}
	if apiErr.SocketPath != sock {
		t.Fatalf("SocketPath = %q, want %q", apiErr.SocketPath, sock)
	}
	if len(apiErr.Body) != maxErrorBodyBytes {
		t.Fatalf("len(Body) = %d, want %d", len(apiErr.Body), maxErrorBodyBytes)
	}
	msg := err.Error()
	if !strings.Contains(msg, sock) || !strings.Contains(msg, "502") {
		t.Fatalf("error message %q missing socket or status code", msg)
	}

	// Nonexistent socket error wraps socket path too.
	badSock := "/tmp/cc-does-not-exist-test.sock"
	_, err = NewUnixClient(badSock, "").Version(context.Background())
	if err == nil || !strings.Contains(err.Error(), badSock) {
		t.Fatalf("expected dial error containing %q, got %v", badSock, err)
	}
}

func TestUnixClientStreamingLogsAndTrafficCancel(t *testing.T) {
	sock := startUnixServer(t, func(w http.ResponseWriter, r *http.Request) {
		flusher, ok := w.(http.Flusher)
		if !ok {
			http.Error(w, "no flusher", http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusOK)
		switch r.URL.Path {
		case "/logs":
			if r.URL.Query().Get("level") != "debug" {
				http.Error(w, "bad level", http.StatusBadRequest)
				return
			}
			_, _ = fmt.Fprintln(w, `{"type":"info","payload":"first"}`)
			_, _ = fmt.Fprintln(w, `{"type":"debug","payload":"second"}`)
			flusher.Flush()
		case "/traffic":
			_, _ = fmt.Fprintln(w, `{"up":100,"down":200}`)
			flusher.Flush()
		default:
			http.NotFound(w, r)
		}
		<-r.Context().Done()
	})

	c := NewUnixClient(sock, "")

	// Logs stream
	logCtx, logCancel := context.WithCancel(context.Background())
	defer logCancel()
	logCh, logErrCh := c.Logs(logCtx, "debug")

	var logs []LogEvent
	for len(logs) < 2 {
		select {
		case ev, ok := <-logCh:
			if !ok {
				t.Fatalf("logCh closed prematurely")
			}
			logs = append(logs, ev)
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for log events")
		}
	}
	if logs[0].Payload != "first" || logs[1].Type != "debug" {
		t.Fatalf("unexpected logs: %+v", logs)
	}
	logCancel()
	for range logCh {
	}
	if err := <-logErrCh; err != nil {
		t.Fatalf("expected nil error on cancelled Logs stream, got: %v", err)
	}

	// Traffic stream
	trCtx, trCancel := context.WithCancel(context.Background())
	defer trCancel()
	trCh, trErrCh := c.Traffic(trCtx)

	select {
	case ev, ok := <-trCh:
		if !ok {
			t.Fatal("trCh closed prematurely")
		}
		if ev.Up != 100 || ev.Down != 200 {
			t.Fatalf("unexpected TrafficEvent: %+v", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for traffic event")
	}
	trCancel()
	for range trCh {
	}
	if err := <-trErrCh; err != nil {
		t.Fatalf("expected nil error on cancelled Traffic stream, got: %v", err)
	}
}

func TestUnixClientStreamHTTPError(t *testing.T) {
	sock := startUnixServer(t, func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	})

	c := NewUnixClient(sock, "wrong")
	ch, errCh := c.Logs(context.Background(), "info")
	for range ch {
	}
	err := <-errCh
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 *APIError, got %v", err)
	}
}

func TestUnixClientFlushFakeIP(t *testing.T) {
	called := 0
	var gotMethod, gotPath string
	sock := startUnixServer(t, func(w http.ResponseWriter, r *http.Request) {
		called++
		gotMethod = r.Method
		gotPath = r.URL.Path
		w.WriteHeader(http.StatusNoContent)
	})

	c := NewUnixClient(sock, "")
	if err := c.FlushFakeIP(context.Background()); err != nil {
		t.Fatalf("FlushFakeIP: %v", err)
	}
	if called != 1 || gotMethod != http.MethodPost || gotPath != "/cache/fakeip/flush" {
		t.Fatalf("unexpected request: called=%d method=%s path=%s", called, gotMethod, gotPath)
	}
}
