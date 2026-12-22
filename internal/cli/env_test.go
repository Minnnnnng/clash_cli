package cli

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestEnvOnAndOff(t *testing.T) {
	app, out, errOut := newTestApp(t, "/tmp/unused.sock")
	app.Config.Core.MixedPort = 7899

	if err := runCLI(t, app, out, errOut, "env", "on", "--shell", "zsh"); err != nil {
		t.Fatalf("env on: %v", err)
	}
	wantExport := `export https_proxy="http://127.0.0.1:7899" http_proxy="http://127.0.0.1:7899" all_proxy="socks5://127.0.0.1:7899"`
	if strings.TrimSpace(out.String()) != wantExport {
		t.Fatalf("env on stdout = %q, want %q", out.String(), wantExport)
	}
	if !strings.Contains(errOut.String(), "terminal proxy on -> 127.0.0.1:7899") {
		t.Fatalf("env on stderr status missing: %q", errOut.String())
	}

	if err := runCLI(t, app, out, errOut, "env", "off", "--shell", "zsh"); err != nil {
		t.Fatalf("env off: %v", err)
	}
	wantUnset := "unset https_proxy http_proxy all_proxy HTTPS_PROXY HTTP_PROXY ALL_PROXY"
	if strings.TrimSpace(out.String()) != wantUnset {
		t.Fatalf("env off stdout = %q, want %q", out.String(), wantUnset)
	}
	if !strings.Contains(errOut.String(), "terminal proxy off") {
		t.Fatalf("env off stderr status missing: %q", errOut.String())
	}
}

func TestEnvFishAndJSON(t *testing.T) {
	app, out, errOut := newTestApp(t, "/tmp/unused.sock")

	if err := runCLI(t, app, out, errOut, "env", "on", "--shell", "fish"); err != nil {
		t.Fatalf("env on fish: %v", err)
	}
	if !strings.Contains(out.String(), `set -gx https_proxy "http://127.0.0.1:7897"`) {
		t.Fatalf("expected fish set -gx, got %q", out.String())
	}

	if err := runCLI(t, app, out, errOut, "env", "on", "--shell", "zsh", "--json"); err != nil {
		t.Fatalf("env on json: %v", err)
	}
	var payload map[string]any
	if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
		t.Fatalf("unmarshal json: %v (%s)", err, out.String())
	}
	if payload["active"] != true {
		t.Fatalf("expected active=true, got %#v", payload["active"])
	}
	if errOut.Len() != 0 {
		t.Fatalf("expected no stderr in --json mode, got %q", errOut.String())
	}
}

func TestEnvInit(t *testing.T) {
	app, out, errOut := newTestApp(t, "/tmp/unused.sock")

	if err := runCLI(t, app, out, errOut, "env", "init", "--shell", "zsh", "--auto"); err != nil {
		t.Fatalf("env init: %v", err)
	}
	got := out.String()
	for _, substr := range []string{"clashctl()", "proxyon()", "proxyoff()", "\nclashctl env on\n"} {
		if !strings.Contains(got, substr) {
			t.Fatalf("expected %q in init script:\n%s", substr, got)
		}
	}

	if err := runCLI(t, app, out, errOut, "env", "init", "--shell", "fish"); err != nil {
		t.Fatalf("env init fish: %v", err)
	}
	if !strings.Contains(out.String(), "function clashctl") || strings.Contains(out.String(), "\nclashctl env on\n") {
		t.Fatalf("unexpected fish init script:\n%s", out.String())
	}
}

func TestEnvStatus(t *testing.T) {
	app, out, errOut := newTestApp(t, "/tmp/unused.sock")

	t.Setenv("https_proxy", "")
	t.Setenv("http_proxy", "")
	t.Setenv("all_proxy", "")
	t.Setenv("HTTPS_PROXY", "")
	t.Setenv("HTTP_PROXY", "")
	t.Setenv("ALL_PROXY", "")

	if err := runCLI(t, app, out, errOut, "env"); err != nil {
		t.Fatalf("env status off: %v", err)
	}
	if !strings.Contains(out.String(), "terminal proxy: off") {
		t.Fatalf("expected off status, got %q", out.String())
	}

	t.Setenv("https_proxy", "http://127.0.0.1:7897")
	t.Setenv("http_proxy", "http://127.0.0.1:7897")
	t.Setenv("all_proxy", "socks5://127.0.0.1:7897")

	if err := runCLI(t, app, out, errOut, "env", "status"); err != nil {
		t.Fatalf("env status on: %v", err)
	}
	if !strings.Contains(out.String(), "terminal proxy: on (127.0.0.1:7897)") {
		t.Fatalf("expected on status, got %q", out.String())
	}

	t.Setenv("https_proxy", "http://127.0.0.1:9999")
	if err := runCLI(t, app, out, errOut, "env", "status", "--json"); err != nil {
		t.Fatalf("env status mismatch json: %v", err)
	}
	var payload struct {
		Active     bool     `json:"active"`
		MixedPort  int      `json:"mixed_port"`
		Mismatches []string `json:"mismatches"`
	}
	if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
		t.Fatalf("unmarshal json: %v", err)
	}
	if !payload.Active || payload.MixedPort != 7897 || len(payload.Mismatches) != 1 {
		t.Fatalf("unexpected mismatch json: %+v", payload)
	}
}

func TestResolveEnvShell(t *testing.T) {
	sh, err := resolveEnvShell("", func(string) string { return "/bin/zsh" })
	if err != nil || sh != "zsh" {
		t.Fatalf("got (%q, %v), want (zsh, nil)", sh, err)
	}
	sh, err = resolveEnvShell("", func(string) string { return "" })
	if err != nil || sh != "sh" {
		t.Fatalf("got (%q, %v), want (sh, nil)", sh, err)
	}
	if _, err := resolveEnvShell("powershell", func(string) string { return "" }); err == nil {
		t.Fatal("expected error for unsupported shell")
	}
}
