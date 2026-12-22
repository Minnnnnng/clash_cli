package obs

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"clashctl/internal/mihomo"
	"clashctl/internal/ui"
)

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

type fakeMihomoClient struct {
	mu sync.Mutex

	connsResp    *mihomo.ConnectionsResponse
	connsErr     error
	connsFn      func(ctx context.Context) (*mihomo.ConnectionsResponse, error)
	connsCalls   int
	deletedIDs   []string
	deleteAll    int
	deleteErr    map[string]error
	deleteAllErr error

	logsFn    func(ctx context.Context, level string) (<-chan mihomo.LogEvent, <-chan error)
	trafficFn func(ctx context.Context) (<-chan mihomo.TrafficEvent, <-chan error)

	proxyProviders   map[string]mihomo.ProviderInfo
	proxyProviderErr error
	ruleProviders    map[string]mihomo.RuleProviderInfo
	ruleProviderErr  error
	updatedProxies   []string
	updatedRules     []string
	updateProxyErr   map[string]error
	updateRuleErr    map[string]error
}

var _ mihomo.Client = (*fakeMihomoClient)(nil)

func (f *fakeMihomoClient) Version(context.Context) (*mihomo.VersionResponse, error) {
	return &mihomo.VersionResponse{}, nil
}
func (f *fakeMihomoClient) Configs(context.Context) (*mihomo.ConfigsResponse, error) {
	return &mihomo.ConfigsResponse{}, nil
}
func (f *fakeMihomoClient) PutConfigs(context.Context, string, bool) error { return nil }
func (f *fakeMihomoClient) PatchMode(context.Context, string) error       { return nil }
func (f *fakeMihomoClient) PatchTun(context.Context, bool) error          { return nil }
func (f *fakeMihomoClient) Proxies(context.Context) (*mihomo.ProxiesResponse, error) {
	return &mihomo.ProxiesResponse{}, nil
}
func (f *fakeMihomoClient) PutProxy(context.Context, string, string) error { return nil }
func (f *fakeMihomoClient) Delay(context.Context, string, string, int) (int, error) {
	return 0, nil
}
func (f *fakeMihomoClient) Rules(context.Context) (*mihomo.RulesResponse, error) {
	return &mihomo.RulesResponse{}, nil
}
func (f *fakeMihomoClient) DNSQuery(context.Context, string, string) (*mihomo.DNSQueryResponse, error) {
	return &mihomo.DNSQueryResponse{}, nil
}
func (f *fakeMihomoClient) GroupDelay(context.Context, string, string, int) (map[string]int, error) {
	return map[string]int{}, nil
}

func (f *fakeMihomoClient) Connections(ctx context.Context) (*mihomo.ConnectionsResponse, error) {
	f.mu.Lock()
	f.connsCalls++
	fn := f.connsFn
	resp := f.connsResp
	err := f.connsErr
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx)
	}
	return resp, err
}

func (f *fakeMihomoClient) DeleteConnection(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deletedIDs = append(f.deletedIDs, id)
	if f.deleteErr != nil {
		if err, ok := f.deleteErr[id]; ok {
			return err
		}
	}
	return nil
}

func (f *fakeMihomoClient) DeleteAllConnections(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deleteAll++
	return f.deleteAllErr
}

func (f *fakeMihomoClient) Logs(ctx context.Context, level string) (<-chan mihomo.LogEvent, <-chan error) {
	if f.logsFn != nil {
		return f.logsFn(ctx, level)
	}
	ev := make(chan mihomo.LogEvent)
	er := make(chan error)
	close(ev)
	close(er)
	return ev, er
}

func (f *fakeMihomoClient) Traffic(ctx context.Context) (<-chan mihomo.TrafficEvent, <-chan error) {
	if f.trafficFn != nil {
		return f.trafficFn(ctx)
	}
	ev := make(chan mihomo.TrafficEvent)
	er := make(chan error)
	close(ev)
	close(er)
	return ev, er
}

func (f *fakeMihomoClient) ProxyProviders(context.Context) (map[string]mihomo.ProviderInfo, error) {
	return f.proxyProviders, f.proxyProviderErr
}

func (f *fakeMihomoClient) RuleProviders(context.Context) (map[string]mihomo.RuleProviderInfo, error) {
	return f.ruleProviders, f.ruleProviderErr
}

func (f *fakeMihomoClient) UpdateProxyProvider(_ context.Context, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.updatedProxies = append(f.updatedProxies, name)
	if f.updateProxyErr != nil {
		return f.updateProxyErr[name]
	}
	return nil
}

func (f *fakeMihomoClient) UpdateRuleProvider(_ context.Context, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.updatedRules = append(f.updatedRules, name)
	if f.updateRuleErr != nil {
		return f.updateRuleErr[name]
	}
	return nil
}

func (f *fakeMihomoClient) UpdateGeoData(context.Context) error { return nil }
func (f *fakeMihomoClient) FlushFakeIP(context.Context) error   { return nil }

func TestFormatBytesAndRate(t *testing.T) {
	tests := []struct {
		n    int64
		want string
	}{
		{0, "0 B"},
		{512, "512 B"},
		{1023, "1023 B"},
		{1024, "1.0 KB"},
		{1536, "1.5 KB"},
		{25480396, "24.3 MB"},
		{2 * 1024 * 1024 * 1024, "2.0 GB"},
		{3 * 1024 * 1024 * 1024 * 1024, "3.0 TB"},
		{-1536, "-1.5 KB"},
	}
	for _, tc := range tests {
		if got := FormatBytes(tc.n); got != tc.want {
			t.Errorf("FormatBytes(%d) = %q, want %q", tc.n, got, tc.want)
		}
		if got := FormatRate(tc.n); got != tc.want+"/s" {
			t.Errorf("FormatRate(%d) = %q, want %q", tc.n, got, tc.want+"/s")
		}
	}
}

func TestFormatDuration(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		start string
		want  string
	}{
		{now.Add(-12 * time.Second).Format(time.RFC3339), "12s"},
		{now.Add(-(3*time.Minute + 45*time.Second)).Format(time.RFC3339Nano), "3m45s"},
		{now.Add(-(2*time.Hour + 10*time.Minute + 5*time.Second)).Format(time.RFC3339), "2h10m"},
		{now.Add(5 * time.Second).Format(time.RFC3339), "0s"},
		{"", "-"},
		{"not-a-timestamp", "-"},
	}
	for _, tc := range tests {
		if got := FormatDuration(tc.start, now); got != tc.want {
			t.Errorf("FormatDuration(%q) = %q, want %q", tc.start, got, tc.want)
		}
	}
}

func TestReadLogFile(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "core.log")

	var lines []string
	for i := 1; i <= 60; i++ {
		lines = append(lines, "[INFO] line "+string(rune('a'+(i%26)))+" normal")
	}
	lines = append(lines,
		`raw stderr line without prefix`,
		`[INFO] error.example.com connected`,
		`time="2026-12-10T12:00:00Z" level=error msg="dial timeout to api.example.com"`,
		`[ERROR] DNS timeout on upstream`,
		`[WARNING] high latency detected`,
		`[ERROR] TLS handshake timeout`,
	)
	if err := os.WriteFile(logPath, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatalf("write log file: %v", err)
	}

	// Default lines <= 0 uses 50.
	gotDefault, err := ReadLogFile(logPath, 0, "", "")
	if err != nil {
		t.Fatalf("ReadLogFile default: %v", err)
	}
	if len(gotDefault) != 50 {
		t.Fatalf("expected 50 lines by default, got %d", len(gotDefault))
	}
	if !strings.Contains(strings.Join(gotDefault, "\n"), "raw stderr line without prefix") {
		t.Fatalf("expected empty level to include unprefixed lines")
	}

	// Threshold filtering: warning includes WARNING and ERROR, excludes INFO and unprefixed.
	gotWarn, err := ReadLogFile(logPath, 10, "warning", "")
	if err != nil {
		t.Fatalf("ReadLogFile warning threshold: %v", err)
	}
	if len(gotWarn) != 4 {
		t.Fatalf("expected 4 warning+ lines, got %d: %v", len(gotWarn), gotWarn)
	}

	// Level + grep + tail limit; must NOT match "[INFO] error.example.com connected".
	gotFiltered, err := ReadLogFile(logPath, 2, "ERROR", "TIMEOUT")
	if err != nil {
		t.Fatalf("ReadLogFile filtered: %v", err)
	}
	want := []string{
		`[ERROR] DNS timeout on upstream`,
		`[ERROR] TLS handshake timeout`,
	}
	if len(gotFiltered) != len(want) {
		t.Fatalf("got %d lines %v, want %v", len(gotFiltered), gotFiltered, want)
	}
	for i := range want {
		if gotFiltered[i] != want[i] {
			t.Errorf("line[%d] = %q, want %q", i, gotFiltered[i], want[i])
		}
	}

	// Missing file returns error.
	if _, err := ReadLogFile(filepath.Join(dir, "missing.log"), 10, "", ""); err == nil {
		t.Fatal("expected error for missing log file")
	}
}

func TestStreamLogs(t *testing.T) {
	t.Run("filters grep writes out and fileOut and exits on stream close", func(t *testing.T) {
		var gotLevel string
		fake := &fakeMihomoClient{
			logsFn: func(_ context.Context, level string) (<-chan mihomo.LogEvent, <-chan error) {
				gotLevel = level
				ev := make(chan mihomo.LogEvent, 3)
				er := make(chan error)
				ev <- mihomo.LogEvent{Type: "info", Payload: "TCP example.com:443"}
				ev <- mihomo.LogEvent{Type: "warning", Payload: "ignored line"}
				ev <- mihomo.LogEvent{Type: "error", Payload: "DNS Example.COM failed"}
				close(ev)
				close(er)
				return ev, er
			},
		}

		var out, fileOut bytes.Buffer
		style := ui.NewStyle(&out, true)
		if err := StreamLogs(context.Background(), fake, "info", "example.com", &out, &fileOut, style); err != nil {
			t.Fatalf("StreamLogs error: %v", err)
		}
		if gotLevel != "info" {
			t.Errorf("level passed to client.Logs = %q, want %q", gotLevel, "info")
		}
		wantOut := "[INFO] TCP example.com:443\n[ERROR] DNS Example.COM failed\n"
		if out.String() != wantOut {
			t.Errorf("out = %q, want %q", out.String(), wantOut)
		}
		if fileOut.String() != wantOut {
			t.Errorf("fileOut = %q, want %q", fileOut.String(), wantOut)
		}
	})

	t.Run("exits cleanly on context cancel", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		fake := &fakeMihomoClient{
			logsFn: func(ctx context.Context, _ string) (<-chan mihomo.LogEvent, <-chan error) {
				ev := make(chan mihomo.LogEvent, 1)
				er := make(chan error)
				ev <- mihomo.LogEvent{Type: "info", Payload: "started"}
				go func() {
					<-ctx.Done()
					close(ev)
					close(er)
				}()
				return ev, er
			},
		}

		var out syncBuffer
		done := make(chan error, 1)
		go func() {
			done <- StreamLogs(ctx, fake, "", "", &out, nil, nil)
		}()

		deadline := time.After(2 * time.Second)
		for !strings.Contains(out.String(), "[INFO] started") {
			select {
			case <-deadline:
				t.Fatal("timed out waiting for first log line")
			default:
				time.Sleep(5 * time.Millisecond)
			}
		}
		cancel()

		if err := <-done; err != nil {
			t.Fatalf("expected nil error on cancel, got %v", err)
		}
	})

	t.Run("propagates stream error", func(t *testing.T) {
		wantErr := errors.New("stream broke")
		fake := &fakeMihomoClient{
			logsFn: func(_ context.Context, _ string) (<-chan mihomo.LogEvent, <-chan error) {
				ev := make(chan mihomo.LogEvent)
				er := make(chan error, 1)
				er <- wantErr
				close(ev)
				close(er)
				return ev, er
			},
		}
		var out bytes.Buffer
		err := StreamLogs(context.Background(), fake, "", "", &out, nil, nil)
		if !errors.Is(err, wantErr) {
			t.Fatalf("expected %v, got %v", wantErr, err)
		}
	})
}

func TestSortAndRenderConnections(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 5, 0, 0, time.UTC)
	conns := []mihomo.Connection{
		{
			ID:       "bbbbbbbb-2222",
			Metadata: mihomo.ConnectionMetadata{Host: "zeta.example.com", DestinationPort: "443"},
			Upload:   100,
			Download: 200,
			Start:    now.Add(-10 * time.Second).Format(time.RFC3339),
			Chains:   []string{"HK-01", "Proxy"},
		},
		{
			ID:       "aaaaaaaa-1111",
			Metadata: mihomo.ConnectionMetadata{DestinationIP: "1.1.1.1", DestinationPort: "53"},
			Upload:   2048,
			Download: 4096,
			Start:    now.Add(-90 * time.Second).Format(time.RFC3339),
			Chains:   []string{"DIRECT"},
		},
		{
			ID:       "cccccccc-3333",
			Metadata: mihomo.ConnectionMetadata{Host: "alpha.example.com", DestinationPort: "80"},
			Upload:   500,
			Download: 500,
			Start:    now.Add(-30 * time.Second).Format(time.RFC3339),
			Chains:   []string{"US-02", "Auto", "Proxy"},
		},
	}

	origFirst := conns[0].ID
	byTraffic := SortConnections(conns, "traffic")
	if conns[0].ID != origFirst {
		t.Fatalf("SortConnections mutated input slice")
	}
	if byTraffic[0].ID != "aaaaaaaa-1111" || byTraffic[1].ID != "cccccccc-3333" || byTraffic[2].ID != "bbbbbbbb-2222" {
		t.Fatalf("unexpected traffic order: %v", []string{byTraffic[0].ID, byTraffic[1].ID, byTraffic[2].ID})
	}

	byTime := SortConnections(conns, "time")
	if byTime[0].ID != "aaaaaaaa-1111" || byTime[1].ID != "cccccccc-3333" || byTime[2].ID != "bbbbbbbb-2222" {
		t.Fatalf("unexpected time order: %v", []string{byTime[0].ID, byTime[1].ID, byTime[2].ID})
	}

	byHost := SortConnections(conns, "host")
	if byHost[0].ID != "aaaaaaaa-1111" || byHost[1].ID != "cccccccc-3333" || byHost[2].ID != "bbbbbbbb-2222" {
		t.Fatalf("unexpected host order: %v", []string{byHost[0].ID, byHost[1].ID, byHost[2].ID})
	}

	resp := &mihomo.ConnectionsResponse{
		UploadTotal:   3072,
		DownloadTotal: 5120,
		Connections:   conns,
	}

	var narrowBuf bytes.Buffer
	RenderConnections(&narrowBuf, resp, "traffic", false, now, nil)
	narrowOut := narrowBuf.String()
	if !strings.Contains(narrowOut, "aaaaaaaa ") || strings.Contains(narrowOut, "aaaaaaaa-1111") {
		t.Errorf("expected 8-char ID prefix in non-wide mode, got:\n%s", narrowOut)
	}
	if !strings.Contains(narrowOut, "US-02 -> Auto -> Proxy") {
		t.Errorf("expected chain join in output, got:\n%s", narrowOut)
	}
	if !strings.Contains(narrowOut, "1.1.1.1:53") || !strings.Contains(narrowOut, "alpha.example.com:80") {
		t.Errorf("expected destination host/ip:port in output, got:\n%s", narrowOut)
	}
	if !strings.Contains(narrowOut, "Connections: 3") || !strings.Contains(narrowOut, "3.0 KB") || !strings.Contains(narrowOut, "5.0 KB") {
		t.Errorf("expected footer summary in output, got:\n%s", narrowOut)
	}

	var wideBuf bytes.Buffer
	RenderConnections(&wideBuf, resp, "host", true, now, nil)
	if !strings.Contains(wideBuf.String(), "cccccccc-3333") {
		t.Errorf("expected full ID in wide mode, got:\n%s", wideBuf.String())
	}
}

func TestWatchConnections(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	fake := &fakeMihomoClient{
		connsResp: &mihomo.ConnectionsResponse{
			UploadTotal:   1024,
			DownloadTotal: 2048,
			Connections: []mihomo.Connection{
				{
					ID:       "12345678-abcd",
					Metadata: mihomo.ConnectionMetadata{Host: "example.com", DestinationPort: "443"},
					Start:    time.Now().Add(-5 * time.Second).Format(time.RFC3339),
				},
			},
		},
	}

	var out syncBuffer
	done := make(chan error, 1)
	go func() {
		done <- WatchConnections(ctx, fake, 15*time.Millisecond, "traffic", false, &out, nil)
	}()

	deadline := time.After(2 * time.Second)
	for {
		fake.mu.Lock()
		calls := fake.connsCalls
		fake.mu.Unlock()
		if calls >= 2 {
			break
		}
		select {
		case <-deadline:
			t.Fatalf("timed out waiting for watch polls (got %d calls)", calls)
		default:
			time.Sleep(5 * time.Millisecond)
		}
	}
	cancel()

	if err := <-done; err != nil {
		t.Fatalf("WatchConnections error: %v", err)
	}
	if !strings.Contains(out.String(), "example.com:443") {
		t.Errorf("expected rendered connection in watch output, got:\n%s", out.String())
	}
}

func TestKillConnections(t *testing.T) {
	baseConns := &mihomo.ConnectionsResponse{
		Connections: []mihomo.Connection{
			{ID: "abc11111-0001", Metadata: mihomo.ConnectionMetadata{Host: "api.github.com"}},
			{ID: "abc22222-0002", Metadata: mihomo.ConnectionMetadata{Host: "gist.github.com"}},
			{ID: "def33333-0003", Metadata: mihomo.ConnectionMetadata{DestinationIP: "8.8.8.8"}},
		},
	}

	t.Run("kill all", func(t *testing.T) {
		fake := &fakeMihomoClient{connsResp: baseConns}
		n, err := KillConnections(context.Background(), fake, "", "", true)
		if err != nil {
			t.Fatalf("KillConnections all: %v", err)
		}
		if n != 3 || fake.deleteAll != 1 {
			t.Fatalf("got count=%d deleteAll=%d, want 3 and 1", n, fake.deleteAll)
		}
	})

	t.Run("kill by unique prefix", func(t *testing.T) {
		fake := &fakeMihomoClient{connsResp: baseConns}
		n, err := KillConnections(context.Background(), fake, "def3", "", false)
		if err != nil {
			t.Fatalf("KillConnections prefix: %v", err)
		}
		if n != 1 || len(fake.deletedIDs) != 1 || fake.deletedIDs[0] != "def33333-0003" {
			t.Fatalf("got n=%d deleted=%v", n, fake.deletedIDs)
		}
	})

	t.Run("ambiguous prefix errors", func(t *testing.T) {
		fake := &fakeMihomoClient{connsResp: baseConns}
		_, err := KillConnections(context.Background(), fake, "abc", "", false)
		if err == nil || !strings.Contains(err.Error(), "ambiguous") {
			t.Fatalf("expected ambiguous error, got %v", err)
		}
		if len(fake.deletedIDs) != 0 {
			t.Fatalf("expected no deletions on ambiguous prefix, got %v", fake.deletedIDs)
		}
	})

	t.Run("unlisted id still attempts delete", func(t *testing.T) {
		fake := &fakeMihomoClient{connsResp: baseConns}
		n, err := KillConnections(context.Background(), fake, "zzz-exact", "", false)
		if err != nil {
			t.Fatalf("expected delete attempt to succeed, got %v", err)
		}
		if n != 1 || len(fake.deletedIDs) != 1 || fake.deletedIDs[0] != "zzz-exact" {
			t.Fatalf("got n=%d deleted=%v", n, fake.deletedIDs)
		}
	})

	t.Run("kill by domain and destination IP", func(t *testing.T) {
		fake := &fakeMihomoClient{connsResp: baseConns}
		n, err := KillConnections(context.Background(), fake, "", "GITHUB.COM", false)
		if err != nil {
			t.Fatalf("KillConnections domain: %v", err)
		}
		if n != 2 || len(fake.deletedIDs) != 2 {
			t.Fatalf("got n=%d deleted=%v, want 2", n, fake.deletedIDs)
		}

		fake2 := &fakeMihomoClient{connsResp: baseConns}
		n2, err := KillConnections(context.Background(), fake2, "", "8.8.8.8", false)
		if err != nil {
			t.Fatalf("KillConnections ip: %v", err)
		}
		if n2 != 1 || fake2.deletedIDs[0] != "def33333-0003" {
			t.Fatalf("got n2=%d deleted=%v", n2, fake2.deletedIDs)
		}
	})

	t.Run("missing selector errors", func(t *testing.T) {
		fake := &fakeMihomoClient{connsResp: baseConns}
		if _, err := KillConnections(context.Background(), fake, "", "", false); err == nil {
			t.Fatal("expected error when no filter or --all provided")
		}
	})
}

func TestShowTraffic(t *testing.T) {
	t.Run("non-watch cancels stream after first event and prints totals", func(t *testing.T) {
		streamCancelled := make(chan struct{})
		fake := &fakeMihomoClient{
			connsResp: &mihomo.ConnectionsResponse{
				UploadTotal:   10 * 1024 * 1024,
				DownloadTotal: 50 * 1024 * 1024,
			},
			trafficFn: func(ctx context.Context) (<-chan mihomo.TrafficEvent, <-chan error) {
				ev := make(chan mihomo.TrafficEvent, 1)
				er := make(chan error)
				ev <- mihomo.TrafficEvent{Up: 1536, Down: 2048 * 1024}
				go func() {
					<-ctx.Done()
					close(streamCancelled)
					close(ev)
					close(er)
				}()
				return ev, er
			},
		}

		var out bytes.Buffer
		if err := ShowTraffic(context.Background(), fake, false, &out, nil); err != nil {
			t.Fatalf("ShowTraffic non-watch: %v", err)
		}

		select {
		case <-streamCancelled:
		case <-time.After(time.Second):
			t.Fatal("expected traffic stream context to be cancelled after first event")
		}

		got := out.String()
		if !strings.Contains(got, "1.5 KB/s") || !strings.Contains(got, "2.0 MB/s") {
			t.Errorf("expected formatted rates in output, got:\n%s", got)
		}
		if !strings.Contains(got, "10.0 MB") || !strings.Contains(got, "50.0 MB") {
			t.Errorf("expected session totals in output, got:\n%s", got)
		}
	})

	t.Run("watch streams until ctx cancel", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		fake := &fakeMihomoClient{
			trafficFn: func(ctx context.Context) (<-chan mihomo.TrafficEvent, <-chan error) {
				ev := make(chan mihomo.TrafficEvent, 2)
				er := make(chan error)
				ev <- mihomo.TrafficEvent{Up: 512, Down: 1024}
				ev <- mihomo.TrafficEvent{Up: 2048, Down: 4096}
				go func() {
					<-ctx.Done()
					close(ev)
					close(er)
				}()
				return ev, er
			},
		}

		var out syncBuffer
		done := make(chan error, 1)
		go func() {
			done <- ShowTraffic(ctx, fake, true, &out, nil)
		}()

		deadline := time.After(2 * time.Second)
		for !strings.Contains(out.String(), "4.0 KB/s") {
			select {
			case <-deadline:
				t.Fatalf("timed out waiting for watch traffic output, got %q", out.String())
			default:
				time.Sleep(5 * time.Millisecond)
			}
		}
		cancel()

		if err := <-done; err != nil {
			t.Fatalf("ShowTraffic watch: %v", err)
		}
		if !strings.Contains(out.String(), "512 B/s") {
			t.Errorf("expected first sample in watch output, got:\n%s", out.String())
		}
	})
}

func TestProviders(t *testing.T) {
	fake := &fakeMihomoClient{
		proxyProviders: map[string]mihomo.ProviderInfo{
			"sub-b": {
				Name:        "sub-b",
				VehicleType: "HTTP",
				UpdatedAt:   "2026-12-10T10:00:00Z",
				Proxies:     make([]mihomo.ProxyInfo, 12),
			},
			"sub-a": {
				Name:        "sub-a",
				VehicleType: "File",
				UpdatedAt:   "2026-12-10T09:00:00Z",
				Proxies:     make([]mihomo.ProxyInfo, 3),
			},
		},
		ruleProviders: map[string]mihomo.RuleProviderInfo{
			"direct": {
				Name:        "direct",
				VehicleType: "HTTP",
				Behavior:    "domain",
				UpdatedAt:   "2026-12-10T08:00:00Z",
				RuleCount:   250,
			},
			"ads": {
				Name:        "ads",
				VehicleType: "HTTP",
				Behavior:    "classical",
				UpdatedAt:   "2026-12-10T08:30:00Z",
				RuleCount:   1200,
			},
		},
		updateRuleErr: map[string]error{
			"ads": errors.New("upstream 503"),
		},
	}

	rows, err := ListProviders(context.Background(), fake, "all")
	if err != nil {
		t.Fatalf("ListProviders all: %v", err)
	}
	if len(rows) != 4 {
		t.Fatalf("expected 4 rows, got %d", len(rows))
	}
	wantOrder := []string{"proxy:sub-a", "proxy:sub-b", "rule:ads", "rule:direct"}
	for i, w := range wantOrder {
		if got := rows[i].Kind + ":" + rows[i].Name; got != w {
			t.Errorf("row[%d] = %q, want %q", i, got, w)
		}
	}

	if _, err := ListProviders(context.Background(), fake, "invalid"); err == nil {
		t.Fatal("expected error for invalid provider kind")
	}

	var buf bytes.Buffer
	RenderProviders(&buf, rows, nil)
	rendered := buf.String()
	for _, want := range []string{"sub-a", "sub-b", "ads", "direct", "1200", "classical"} {
		if !strings.Contains(rendered, want) {
			t.Errorf("rendered providers missing %q:\n%s", want, rendered)
		}
	}

	var emptyBuf bytes.Buffer
	RenderProviders(&emptyBuf, nil, nil)
	if !strings.Contains(emptyBuf.String(), "No providers") {
		t.Errorf("unexpected empty render: %q", emptyBuf.String())
	}

	// Update single named provider.
	resOne, err := UpdateProviders(context.Background(), fake, "sub-b", "proxy")
	if err != nil {
		t.Fatalf("UpdateProviders named: %v", err)
	}
	if len(resOne) != 1 || resOne[0].Name != "sub-b" || resOne[0].Err != nil {
		t.Fatalf("unexpected single update result: %+v", resOne)
	}

	// Missing named provider returns error.
	if _, err := UpdateProviders(context.Background(), fake, "nope", "all"); err == nil {
		t.Fatal("expected error for unknown provider name")
	}

	// Update all rule providers captures per-provider error without aborting others.
	resRules, err := UpdateProviders(context.Background(), fake, "", "rule")
	if err != nil {
		t.Fatalf("UpdateProviders rule: %v", err)
	}
	if len(resRules) != 2 {
		t.Fatalf("expected 2 rule results, got %d", len(resRules))
	}
	if resRules[0].Name != "ads" || resRules[0].Err == nil {
		t.Errorf("expected ads error, got %+v", resRules[0])
	}
	if resRules[1].Name != "direct" || resRules[1].Err != nil {
		t.Errorf("expected direct success, got %+v", resRules[1])
	}
}
