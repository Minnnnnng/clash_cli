package profile

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"clashctl/internal/config"
	"gopkg.in/yaml.v3"
)

const validClashYAML = `mixed-port: 7890
proxies:
  - name: hk-1
    type: ss
    server: 1.1.1.1
    port: 443
    cipher: aes-256-gcm
    password: secret
  - name: jp-1
    type: ss
    server: 2.2.2.2
    port: 443
    cipher: aes-256-gcm
    password: secret
proxy-groups:
  - name: Proxy
    type: select
    proxies:
      - hk-1
      - jp-1
rules:
  - DOMAIN-SUFFIX,google.com,Proxy
  - MATCH,DIRECT
`

const updatedClashYAML = `mixed-port: 7890
proxies:
  - name: hk-1
    type: ss
    server: 1.1.1.1
    port: 443
    cipher: aes-256-gcm
    password: secret
  - name: sg-1
    type: ss
    server: 3.3.3.3
    port: 443
    cipher: aes-256-gcm
    password: secret
  - name: us-1
    type: ss
    server: 4.4.4.4
    port: 443
    cipher: aes-256-gcm
    password: secret
proxy-groups:
  - name: Proxy
    type: select
    proxies:
      - hk-1
      - sg-1
  - name: Streaming
    type: select
    proxies:
      - us-1
rules:
  - DOMAIN-SUFFIX,google.com,Proxy
  - DOMAIN-SUFFIX,netflix.com,Streaming
  - MATCH,DIRECT
`

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func newMockClient(fn roundTripFunc) *http.Client {
	return &http.Client{Transport: fn}
}

func makeResponse(status int, body string, headers map[string]string) *http.Response {
	h := make(http.Header)
	for k, v := range headers {
		h.Set(k, v)
	}
	return &http.Response{
		StatusCode: status,
		Header:     h,
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

type fakeReloader struct {
	running   bool
	putErr    error
	putCalls  int
	lastPath  string
	lastForce bool
}

func (f *fakeReloader) IsRunning(context.Context) bool {
	return f.running
}

func (f *fakeReloader) PutConfigs(_ context.Context, path string, force bool) error {
	f.putCalls++
	f.lastPath = path
	f.lastForce = force
	return f.putErr
}

func setupTestEnv(t *testing.T) (config.Paths, *config.Config) {
	t.Helper()
	home := t.TempDir()
	paths := config.PathsFromHome(home)
	if err := config.EnsureDirs(paths); err != nil {
		t.Fatalf("EnsureDirs: %v", err)
	}
	cfg := config.DefaultConfigWithPaths(paths)
	return paths, cfg
}

func TestParseSubscriptionUserInfo(t *testing.T) {
	got := ParseSubscriptionUserInfo("  upload=123 ; download = 456; total=789; expire=1800000000; foo=bar; bad=notint; ")
	want := config.ProfileExtra{
		Upload:   123,
		Download: 456,
		Total:    789,
		Expire:   1800000000,
	}
	if got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}

	empty := ParseSubscriptionUserInfo("")
	if empty != (config.ProfileExtra{}) {
		t.Fatalf("expected zero ProfileExtra, got %+v", empty)
	}
}

func TestValidateClashYAML(t *testing.T) {
	cases := []struct {
		name    string
		input   string
		wantErr bool
	}{
		{name: "valid proxies", input: validClashYAML, wantErr: false},
		{name: "valid proxy-providers", input: "proxy-providers:\n  airport:\n    type: http\n", wantErr: false},
		{name: "empty payload", input: "   \n", wantErr: true},
		{name: "html error page", input: "<html><body>Blocked</body></html>", wantErr: true},
		{name: "empty proxies list", input: "proxies: []\nrules:\n  - MATCH,DIRECT\n", wantErr: true},
		{name: "empty proxy-providers map", input: "proxy-providers: {}\n", wantErr: true},
		{name: "missing both keys", input: "mixed-port: 7890\nrules:\n  - MATCH,DIRECT\n", wantErr: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateClashYAML([]byte(tc.input))
			if (err != nil) != tc.wantErr {
				t.Fatalf("ValidateClashYAML() err=%v, wantErr=%v", err, tc.wantErr)
			}
		})
	}
}

func TestCountSummary(t *testing.T) {
	nodes, groups, rules, nodeNames, groupNames, err := CountSummary([]byte(validClashYAML))
	if err != nil {
		t.Fatalf("CountSummary: %v", err)
	}
	if nodes != 2 || groups != 1 || rules != 2 {
		t.Fatalf("got counts (%d, %d, %d), want (2, 1, 2)", nodes, groups, rules)
	}
	if strings.Join(nodeNames, ",") != "hk-1,jp-1" {
		t.Fatalf("unexpected nodeNames: %v", nodeNames)
	}
	if strings.Join(groupNames, ",") != "Proxy" {
		t.Fatalf("unexpected groupNames: %v", groupNames)
	}
}

func TestDownloadModes(t *testing.T) {
	ctx := context.Background()
	subURL := "https://example.com/sub.yaml"

	t.Run("auto direct succeeds with default UA and userinfo", func(t *testing.T) {
		proxyCalled := false
		var seenUA string
		direct := newMockClient(func(r *http.Request) (*http.Response, error) {
			seenUA = r.Header.Get("User-Agent")
			return makeResponse(200, validClashYAML, map[string]string{
				"Subscription-Userinfo": "upload=10; download=20; total=100; expire=2000000000",
			}), nil
		})
		proxy := newMockClient(func(r *http.Request) (*http.Response, error) {
			proxyCalled = true
			return nil, errors.New("should not be called")
		})

		body, extra, usedProxy, err := Download(ctx, subURL, DownloadOptions{
			ProxyMode:    "auto",
			DirectClient: direct,
			ProxyClient:  proxy,
		})
		if err != nil {
			t.Fatalf("Download: %v", err)
		}
		if usedProxy || proxyCalled {
			t.Fatalf("expected direct download without proxy fallback")
		}
		if seenUA != defaultUserAgent {
			t.Fatalf("User-Agent=%q, want %q", seenUA, defaultUserAgent)
		}
		if extra.Upload != 10 || extra.Download != 20 || extra.Total != 100 || extra.Expire != 2000000000 {
			t.Fatalf("unexpected extra: %+v", extra)
		}
		if !bytes.Contains(body, []byte("hk-1")) {
			t.Fatalf("unexpected body: %s", string(body))
		}
	})

	t.Run("auto retries via proxy on network, HTTP, or YAML error", func(t *testing.T) {
		failureModes := []struct {
			name string
			fn   roundTripFunc
		}{
			{
				name: "network error",
				fn: func(*http.Request) (*http.Response, error) {
					return nil, errors.New("connection reset")
				},
			},
			{
				name: "non-2xx status",
				fn: func(*http.Request) (*http.Response, error) {
					return makeResponse(503, validClashYAML, nil), nil
				},
			},
			{
				name: "invalid YAML body",
				fn: func(*http.Request) (*http.Response, error) {
					return makeResponse(200, "<html>challenge</html>", nil), nil
				},
			},
		}

		for _, fm := range failureModes {
			t.Run(fm.name, func(t *testing.T) {
				proxyCalls := 0
				proxy := newMockClient(func(r *http.Request) (*http.Response, error) {
					proxyCalls++
					return makeResponse(200, validClashYAML, nil), nil
				})
				body, _, usedProxy, err := Download(ctx, subURL, DownloadOptions{
					UserAgent:    "custom-ua/1.0",
					ProxyMode:    "auto",
					DirectClient: newMockClient(fm.fn),
					ProxyClient:  proxy,
				})
				if err != nil {
					t.Fatalf("Download: %v", err)
				}
				if !usedProxy || proxyCalls != 1 {
					t.Fatalf("expected 1 proxy call and usedProxy=true, got calls=%d usedProxy=%v", proxyCalls, usedProxy)
				}
				if len(body) == 0 {
					t.Fatalf("expected non-empty body")
				}
			})
		}
	})

	t.Run("direct mode never falls back to proxy", func(t *testing.T) {
		proxyCalled := false
		_, _, usedProxy, err := Download(ctx, subURL, DownloadOptions{
			ProxyMode: "direct",
			DirectClient: newMockClient(func(*http.Request) (*http.Response, error) {
				return makeResponse(500, "err", nil), nil
			}),
			ProxyClient: newMockClient(func(*http.Request) (*http.Response, error) {
				proxyCalled = true
				return makeResponse(200, validClashYAML, nil), nil
			}),
		})
		if err == nil {
			t.Fatalf("expected error in direct mode")
		}
		if proxyCalled || usedProxy {
			t.Fatalf("proxy should not be called in direct mode")
		}
	})

	t.Run("force mode skips direct and requires proxy config", func(t *testing.T) {
		if _, _, _, err := Download(ctx, subURL, DownloadOptions{ProxyMode: "force"}); err == nil {
			t.Fatalf("expected error when force mode has no proxy configured")
		}

		directCalled := false
		_, _, usedProxy, err := Download(ctx, subURL, DownloadOptions{
			ProxyMode: "force",
			DirectClient: newMockClient(func(*http.Request) (*http.Response, error) {
				directCalled = true
				return makeResponse(200, validClashYAML, nil), nil
			}),
			ProxyClient: newMockClient(func(*http.Request) (*http.Response, error) {
				return makeResponse(200, validClashYAML, nil), nil
			}),
		})
		if err != nil {
			t.Fatalf("Download force: %v", err)
		}
		if directCalled || !usedProxy {
			t.Fatalf("expected force mode to skip direct and set usedProxy=true")
		}
	})
}

func TestBackupCreateListPruneAndRestore(t *testing.T) {
	paths, _ := setupTestEnv(t)

	// Seed initial state.
	pf := &config.ProfilesFile{
		Current: "main",
		Profiles: []config.Profile{
			{Name: "main", Type: "remote", URL: "https://example.com/sub", File: "main.yaml"},
		},
	}
	if err := config.SaveProfiles(paths.ProfilesFile, pf); err != nil {
		t.Fatalf("SaveProfiles: %v", err)
	}
	if err := os.WriteFile(filepath.Join(paths.ProfilesDir, "main.yaml"), []byte(validClashYAML), 0o644); err != nil {
		t.Fatalf("write profile: %v", err)
	}
	if err := os.WriteFile(paths.RuntimeConfig, []byte("mixed-port: 7897\n"), 0o644); err != nil {
		t.Fatalf("write runtime config: %v", err)
	}
	// Make cache.db a directory to simulate an unreadable/busy cache.db and verify backup does not fail.
	if err := os.MkdirAll(filepath.Join(paths.RuntimeDir, "cache.db"), 0o755); err != nil {
		t.Fatalf("mkdir cache.db: %v", err)
	}

	// Create 12 backups rapidly; verify unique names and pruning to MaxBackups (10).
	for i := 0; i < MaxBackups+2; i++ {
		if _, err := CreateBackup(paths, "main.yaml"); err != nil {
			t.Fatalf("CreateBackup #%d: %v", i, err)
		}
	}

	backups, err := ListBackups(paths.BackupsDir)
	if err != nil {
		t.Fatalf("ListBackups: %v", err)
	}
	if len(backups) != MaxBackups {
		t.Fatalf("got %d backups, want %d", len(backups), MaxBackups)
	}
	for i := 1; i < len(backups); i++ {
		if backups[i].CreatedAt.After(backups[i-1].CreatedAt) {
			t.Fatalf("backups not sorted newest-first at index %d: %v > %v", i, backups[i].CreatedAt, backups[i-1].CreatedAt)
		}
	}

	// Mutate live files, then test RestoreBackup failure on bad validator (live files untouched).
	if err := os.WriteFile(filepath.Join(paths.ProfilesDir, "main.yaml"), []byte(updatedClashYAML), 0o644); err != nil {
		t.Fatalf("mutate profile: %v", err)
	}
	if err := os.WriteFile(paths.RuntimeConfig, []byte("mixed-port: 9999\n"), 0o644); err != nil {
		t.Fatalf("mutate runtime config: %v", err)
	}

	reloader := &fakeReloader{running: true}
	err = RestoreBackup(context.Background(), paths, "", func(tmpPath string) error {
		return errors.New("validation failed")
	}, reloader)
	if err == nil {
		t.Fatalf("expected RestoreBackup to fail when validator fails")
	}
	if reloader.putCalls != 0 {
		t.Fatalf("reloader should not be called on failed validation")
	}
	gotRT, _ := os.ReadFile(paths.RuntimeConfig)
	if string(gotRT) != "mixed-port: 9999\n" {
		t.Fatalf("live runtime config was modified despite validation failure: %q", string(gotRT))
	}

	// Now restore with passing validator and verify live files + reload.
	err = RestoreBackup(context.Background(), paths, "", func(tmpPath string) error {
		b, readErr := os.ReadFile(tmpPath)
		if readErr != nil || !bytes.Contains(b, []byte("7897")) {
			return errors.New("unexpected temp file content")
		}
		return nil
	}, reloader)
	if err != nil {
		t.Fatalf("RestoreBackup: %v", err)
	}
	gotProf, _ := os.ReadFile(filepath.Join(paths.ProfilesDir, "main.yaml"))
	if string(gotProf) != validClashYAML {
		t.Fatalf("restored profile mismatch")
	}
	gotRT, _ = os.ReadFile(paths.RuntimeConfig)
	if string(gotRT) != "mixed-port: 7897\n" {
		t.Fatalf("restored runtime config=%q", string(gotRT))
	}
	if reloader.putCalls != 1 || reloader.lastPath != paths.RuntimeConfig || !reloader.lastForce {
		t.Fatalf("unexpected reloader state: %+v", reloader)
	}
}

func TestDiffProfile(t *testing.T) {
	paths, _ := setupTestEnv(t)

	pf := &config.ProfilesFile{
		Current: "main",
		Profiles: []config.Profile{
			{Name: "main", Type: "remote", URL: "https://example.com/sub", File: "main.yaml"},
		},
	}
	if err := config.SaveProfiles(paths.ProfilesFile, pf); err != nil {
		t.Fatalf("SaveProfiles: %v", err)
	}
	profPath := filepath.Join(paths.ProfilesDir, "main.yaml")
	if err := os.WriteFile(profPath, []byte(validClashYAML), 0o644); err != nil {
		t.Fatalf("write old profile: %v", err)
	}

	bInfo, err := CreateBackup(paths, "main.yaml")
	if err != nil {
		t.Fatalf("CreateBackup: %v", err)
	}

	if err := os.WriteFile(profPath, []byte(updatedClashYAML), 0o644); err != nil {
		t.Fatalf("write updated profile: %v", err)
	}

	diff, err := DiffProfile(paths, "", "")
	if err != nil {
		t.Fatalf("DiffProfile: %v", err)
	}
	if diff.BackupName != bInfo.Name {
		t.Fatalf("BackupName=%q, want %q", diff.BackupName, bInfo.Name)
	}
	if diff.OldNodes != 2 || diff.NewNodes != 3 {
		t.Fatalf("nodes (%d -> %d), want (2 -> 3)", diff.OldNodes, diff.NewNodes)
	}
	if strings.Join(diff.AddedNodes, ",") != "sg-1,us-1" {
		t.Fatalf("AddedNodes=%v", diff.AddedNodes)
	}
	if strings.Join(diff.RemovedNodes, ",") != "jp-1" {
		t.Fatalf("RemovedNodes=%v", diff.RemovedNodes)
	}
	if diff.OldGroups != 1 || diff.NewGroups != 2 {
		t.Fatalf("groups (%d -> %d), want (1 -> 2)", diff.OldGroups, diff.NewGroups)
	}
	if strings.Join(diff.AddedGroups, ",") != "Streaming" || len(diff.RemovedGroups) != 0 {
		t.Fatalf("group diff added=%v removed=%v", diff.AddedGroups, diff.RemovedGroups)
	}
	if diff.OldRules != 2 || diff.NewRules != 3 {
		t.Fatalf("rules (%d -> %d), want (2 -> 3)", diff.OldRules, diff.NewRules)
	}
}

func TestManagerAddListRemoveAndUse(t *testing.T) {
	paths, cfg := setupTestEnv(t)
	reloader := &fakeReloader{running: false}
	mgr := NewManager(cfg, paths, reloader, func(tmpPath string) error {
		data, err := os.ReadFile(tmpPath)
		if err != nil {
			return err
		}
		return ValidateClashYAML(data)
	})

	ctx := context.Background()

	// Add first profile from local file -> auto-activated as current.
	localSrc := filepath.Join(t.TempDir(), "local.yaml")
	if err := os.WriteFile(localSrc, []byte(validClashYAML), 0o644); err != nil {
		t.Fatalf("write localSrc: %v", err)
	}
	p1, err := mgr.Add(ctx, "My Local / Profile", localSrc, false, DownloadOptions{})
	if err != nil {
		t.Fatalf("Add local: %v", err)
	}
	if p1.File != "My-Local-Profile.yaml" || p1.Type != "local" {
		t.Fatalf("unexpected profile1: %+v", p1)
	}
	if _, err := os.Stat(paths.RuntimeConfig); err != nil {
		t.Fatalf("expected runtime config after first Add: %v", err)
	}

	// Add second remote profile without setting current.
	p2, err := mgr.Add(ctx, "Work Sub", "https://example.com/work.yaml", false, DownloadOptions{
		DirectClient: newMockClient(func(*http.Request) (*http.Response, error) {
			return makeResponse(200, updatedClashYAML, map[string]string{
				"Subscription-Userinfo": "upload=1; download=2; total=3; expire=4",
			}), nil
		}),
	})
	if err != nil {
		t.Fatalf("Add remote: %v", err)
	}
	if p2.Type != "remote" || p2.Extra.Total != 3 {
		t.Fatalf("unexpected profile2: %+v", p2)
	}

	summaries, err := mgr.List()
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(summaries) != 2 || !summaries[0].IsCurrent || summaries[0].Nodes != 2 || summaries[1].IsCurrent || summaries[1].Nodes != 3 {
		t.Fatalf("unexpected summaries: %+v", summaries)
	}

	// Remove current without force -> rejected.
	if err := mgr.Remove(ctx, "My Local / Profile", false); err == nil {
		t.Fatalf("expected error removing current profile without force")
	}

	// Add with setCurrent=true while reloader is running -> PutConfigs failure rolls back.
	reloader.running = true
	reloader.putErr = errors.New("core rejected new add")
	if _, err := mgr.Add(ctx, "Temp Bad Sub", localSrc, true, DownloadOptions{}); err == nil {
		t.Fatalf("expected Add(setCurrent=true) to fail on reload error")
	}
	pfCheck, _ := config.LoadProfiles(paths.ProfilesFile)
	if pfCheck.Current != "My Local / Profile" || len(pfCheck.Profiles) != 2 {
		t.Fatalf("expected Add rollback to preserve previous current and count, got %+v", pfCheck)
	}
	if _, err := os.Stat(filepath.Join(paths.ProfilesDir, "Temp-Bad-Sub.yaml")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected rolled-back Add file removed, stat err=%v", err)
	}

	// Add with setCurrent=true succeeds and triggers PutConfigs.
	reloader.putErr = nil
	reloader.putCalls = 0
	if _, err := mgr.Add(ctx, "Third Active", localSrc, true, DownloadOptions{}); err != nil {
		t.Fatalf("Add(setCurrent=true): %v", err)
	}
	if reloader.putCalls != 1 {
		t.Fatalf("expected PutConfigs on Add(setCurrent=true), got %d", reloader.putCalls)
	}
	if err := mgr.Remove(ctx, "Third Active", true); err != nil {
		t.Fatalf("Remove Third Active: %v", err)
	}

	// Use second profile while reloader is running; simulate PutConfigs failure -> verify rollback!
	reloader.running = true
	reloader.putErr = errors.New("core rejected config")
	if err := mgr.Use(ctx, "Work Sub", false); err == nil {
		t.Fatalf("expected Use to fail on reload error")
	}
	pf, err := config.LoadProfiles(paths.ProfilesFile)
	if err != nil {
		t.Fatalf("LoadProfiles: %v", err)
	}
	if pf.Current != "My Local / Profile" {
		t.Fatalf("expected current rolled back to %q, got %q", "My Local / Profile", pf.Current)
	}

	// Now succeed Use.
	reloader.putErr = nil
	if err := mgr.Use(ctx, "Work Sub", false); err != nil {
		t.Fatalf("Use: %v", err)
	}
	pf, _ = config.LoadProfiles(paths.ProfilesFile)
	if pf.Current != "Work Sub" {
		t.Fatalf("expected current=%q, got %q", "Work Sub", pf.Current)
	}
	rtData, err := os.ReadFile(paths.RuntimeConfig)
	if err != nil {
		t.Fatalf("read runtime config: %v", err)
	}
	var rtMap map[string]any
	if err := yaml.Unmarshal(rtData, &rtMap); err != nil {
		t.Fatalf("unmarshal runtime config: %v", err)
	}
	if rtMap["external-controller-unix"] != paths.SocketPath {
		t.Fatalf("control-plane socket missing in runtime config: %v", rtMap["external-controller-unix"])
	}

	// Remove current with force -> selects remaining profile, rebuilds runtime config, reloads, and deletes YAML.
	reloader.putCalls = 0
	if err := mgr.Remove(ctx, "Work Sub", true); err != nil {
		t.Fatalf("Remove force: %v", err)
	}
	if reloader.putCalls != 1 {
		t.Fatalf("expected Remove(force=true) of current to trigger PutConfigs, got %d", reloader.putCalls)
	}
	pf, _ = config.LoadProfiles(paths.ProfilesFile)
	if pf.Current != "My Local / Profile" || len(pf.Profiles) != 1 {
		t.Fatalf("unexpected profiles after forced remove: %+v", pf)
	}
	if _, err := os.Stat(filepath.Join(paths.ProfilesDir, p2.File)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected removed profile YAML to be deleted, stat err=%v", err)
	}
}

func TestManagerUpdateValidationAndRollback(t *testing.T) {
	paths, cfg := setupTestEnv(t)
	cfg.Core.MixedPort = 7897

	ctx := context.Background()
	reloader := &fakeReloader{running: true}

	var failValidation bool
	mgr := NewManager(cfg, paths, reloader, func(tmpPath string) error {
		if failValidation {
			return errors.New("mihomo -t failed")
		}
		data, err := os.ReadFile(tmpPath)
		if err != nil {
			return err
		}
		return ValidateClashYAML(data)
	})

	// Seed a remote current profile and a local profile.
	if _, err := mgr.Add(ctx, "sub", "https://example.com/sub.yaml", true, DownloadOptions{
		DirectClient: newMockClient(func(*http.Request) (*http.Response, error) {
			return makeResponse(200, validClashYAML, map[string]string{
				"Subscription-Userinfo": "upload=10; download=20; total=100; expire=1700000000",
			}), nil
		}),
	}); err != nil {
		t.Fatalf("Add sub: %v", err)
	}

	localSrc := filepath.Join(t.TempDir(), "local.yaml")
	if err := os.WriteFile(localSrc, []byte(validClashYAML), 0o644); err != nil {
		t.Fatalf("write localSrc: %v", err)
	}
	if _, err := mgr.Add(ctx, "local-only", localSrc, false, DownloadOptions{}); err != nil {
		t.Fatalf("Add local-only: %v", err)
	}

	// Reject updating local profile.
	if _, err := mgr.Update(ctx, "local-only", UpdateOptions{}); err == nil {
		t.Fatalf("expected error updating local profile")
	}

	// Validation failure before touching live files leaves live profile untouched and creates no backup.
	failValidation = true
	_, err := mgr.Update(ctx, "", UpdateOptions{
		DirectClient: newMockClient(func(*http.Request) (*http.Response, error) {
			return makeResponse(200, updatedClashYAML, nil), nil
		}),
	})
	if err == nil {
		t.Fatalf("expected Update to fail when validator fails")
	}
	liveSub, _ := os.ReadFile(filepath.Join(paths.ProfilesDir, "sub.yaml"))
	if string(liveSub) != validClashYAML {
		t.Fatalf("live profile modified despite pre-validation failure")
	}
	backups, _ := ListBackups(paths.BackupsDir)
	if len(backups) != 0 {
		t.Fatalf("expected 0 backups on pre-validation failure, got %d", len(backups))
	}

	// Reload failure triggers automatic RestoreBackup rollback.
	failValidation = false
	reloader.putErr = errors.New("reload error")
	_, err = mgr.Update(ctx, "sub", UpdateOptions{
		DirectClient: newMockClient(func(*http.Request) (*http.Response, error) {
			return makeResponse(200, updatedClashYAML, map[string]string{
				"Subscription-Userinfo": "upload=99; download=99; total=999; expire=1900000000",
			}), nil
		}),
	})
	if err == nil {
		t.Fatalf("expected Update to fail when reload fails")
	}
	liveSub, _ = os.ReadFile(filepath.Join(paths.ProfilesDir, "sub.yaml"))
	if string(liveSub) != validClashYAML {
		t.Fatalf("expected profile YAML rolled back to validClashYAML")
	}
	pf, _ := config.LoadProfiles(paths.ProfilesFile)
	if pf.Profiles[0].Extra.Total != 100 {
		t.Fatalf("expected profiles.yaml Extra rolled back to 100, got %d", pf.Profiles[0].Extra.Total)
	}

	// Successful update via proxy fallback with non-trivial Script.js ignored via IgnoreScript.
	reloader.putErr = nil
	if err := os.WriteFile(filepath.Join(paths.ProfilesDir, "Script.js"), []byte("function main(c) { c.test = 1; return c; }"), 0o644); err != nil {
		t.Fatalf("write Script.js: %v", err)
	}
	// First verify without IgnoreScript it fails pre-validation.
	if _, err := mgr.Update(ctx, "", UpdateOptions{
		DirectClient: newMockClient(func(*http.Request) (*http.Response, error) {
			return makeResponse(200, updatedClashYAML, nil), nil
		}),
	}); err == nil {
		t.Fatalf("expected Update to fail on non-trivial Script.js when IgnoreScript=false")
	}

	// Ensure deterministic timestamp separation before next backup.
	time.Sleep(2 * time.Millisecond)

	res, err := mgr.Update(ctx, "", UpdateOptions{
		IgnoreScript: true,
		DirectClient: newMockClient(func(*http.Request) (*http.Response, error) {
			return nil, errors.New("direct blocked")
		}),
		ProxyClient: newMockClient(func(*http.Request) (*http.Response, error) {
			return makeResponse(200, updatedClashYAML, map[string]string{
				"Subscription-Userinfo": "upload=50; download=60; total=500; expire=1950000000",
			}), nil
		}),
	})
	if err != nil {
		t.Fatalf("Update with IgnoreScript & proxy fallback: %v", err)
	}
	if res.Name != "sub" || res.OldNodes != 2 || res.NewNodes != 3 || !res.Reloaded || !res.UsedProxy || res.BackupName == "" || len(res.Warnings) != 1 {
		t.Fatalf("unexpected UpdateResult: %+v", res)
	}

	// Update without Subscription-Userinfo header preserves previously recorded Extra quota.
	if _, err := mgr.Update(ctx, "sub", UpdateOptions{
		IgnoreScript: true,
		DirectClient: newMockClient(func(*http.Request) (*http.Response, error) {
			return makeResponse(200, updatedClashYAML, nil), nil
		}),
	}); err != nil {
		t.Fatalf("Update without userinfo: %v", err)
	}
	pfAfter, err := config.LoadProfiles(paths.ProfilesFile)
	if err != nil {
		t.Fatalf("LoadProfiles: %v", err)
	}
	if pfAfter.Profiles[0].Extra.Total != 500 || pfAfter.Profiles[0].Extra.Upload != 50 {
		t.Fatalf("expected Extra quota preserved when header missing, got %+v", pfAfter.Profiles[0].Extra)
	}

	// UpdateAll skips local-only and updates sub.
	results, err := mgr.UpdateAll(ctx, UpdateOptions{
		IgnoreScript: true,
		DirectClient: newMockClient(func(*http.Request) (*http.Response, error) {
			return makeResponse(200, updatedClashYAML, nil), nil
		}),
	})
	if err != nil {
		t.Fatalf("UpdateAll: %v", err)
	}
	if len(results) != 1 || results[0].Name != "sub" {
		t.Fatalf("unexpected UpdateAll results: %+v", results)
	}
}

func TestReadLimitedBody(t *testing.T) {
	if got, err := readLimitedBody(strings.NewReader("hello"), 5); err != nil || string(got) != "hello" {
		t.Fatalf("expected exact-limit read to succeed, got (%q, %v)", string(got), err)
	}
	if _, err := readLimitedBody(strings.NewReader("hello!"), 5); err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("expected size limit error, got %v", err)
	}
}

func TestManagerUpdateSkipIfUnchangedAndSetInterval(t *testing.T) {
	paths, cfg := setupTestEnv(t)
	reloader := &fakeReloader{running: true}
	mgr := NewManager(cfg, paths, reloader, func(tmpPath string) error {
		data, err := os.ReadFile(tmpPath)
		if err != nil {
			return err
		}
		return ValidateClashYAML(data)
	})

	ctx := context.Background()
	_, err := mgr.Add(ctx, "sub", "https://example.com/sub", true, DownloadOptions{
		DirectClient: newMockClient(func(*http.Request) (*http.Response, error) {
			return makeResponse(200, validClashYAML, map[string]string{
				"Subscription-Userinfo": "upload=10; download=20; total=100; expire=1800000000",
			}), nil
		}),
	})
	if err != nil {
		t.Fatalf("Add: %v", err)
	}

	backupsBefore, _ := ListBackups(paths.BackupsDir)
	putsBefore := reloader.putCalls

	// Identical payload with SkipIfUnchanged=true must skip backup & PutConfigs while updating quota.
	res, err := mgr.Update(ctx, "sub", UpdateOptions{
		SkipIfUnchanged: true,
		DirectClient: newMockClient(func(*http.Request) (*http.Response, error) {
			return makeResponse(200, validClashYAML, map[string]string{
				"Subscription-Userinfo": "upload=30; download=40; total=200; expire=1900000000",
			}), nil
		}),
	})
	if err != nil {
		t.Fatalf("Update(SkipIfUnchanged): %v", err)
	}
	if !res.Unchanged || res.Reloaded || res.BackupName != "" {
		t.Fatalf("expected Unchanged=true, Reloaded=false, BackupName='', got %+v", res)
	}
	backupsAfter, _ := ListBackups(paths.BackupsDir)
	if len(backupsAfter) != len(backupsBefore) {
		t.Fatalf("expected no new backup on unchanged update: before=%d after=%d", len(backupsBefore), len(backupsAfter))
	}
	if reloader.putCalls != putsBefore {
		t.Fatalf("expected no PutConfigs reload on unchanged update, got %d -> %d", putsBefore, reloader.putCalls)
	}

	pf, _ := config.LoadProfiles(paths.ProfilesFile)
	if pf.Profiles[0].Extra.Total != 200 || pf.Profiles[0].Extra.Upload != 30 {
		t.Fatalf("expected quota updated even when unchanged, got %+v", pf.Profiles[0].Extra)
	}

	// Changed payload with SkipIfUnchanged=true must create backup and reload.
	res2, err := mgr.Update(ctx, "sub", UpdateOptions{
		SkipIfUnchanged: true,
		DirectClient: newMockClient(func(*http.Request) (*http.Response, error) {
			return makeResponse(200, updatedClashYAML, nil), nil
		}),
	})
	if err != nil {
		t.Fatalf("Update(changed): %v", err)
	}
	if res2.Unchanged || !res2.Reloaded || res2.BackupName == "" {
		t.Fatalf("expected changed update to reload & backup, got %+v", res2)
	}
	if reloader.putCalls != putsBefore+1 {
		t.Fatalf("expected PutConfigs called on changed update")
	}

	// SetInterval updates option.update_interval and reflects in List().
	if _, err := mgr.SetInterval("sub", 120); err != nil {
		t.Fatalf("SetInterval(120): %v", err)
	}
	items, err := mgr.List()
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(items) != 1 || items[0].OptionIntervalMin != 120 || items[0].EffectiveIntervalMin != 120 || items[0].IntervalSource != "profile" {
		t.Fatalf("unexpected profile summary interval: %+v", items)
	}
	if _, err := mgr.SetInterval("sub", 5); err == nil {
		t.Fatal("expected invalid interval 5 to fail")
	}
}
