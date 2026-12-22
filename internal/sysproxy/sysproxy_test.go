package sysproxy

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"clashctl/internal/config"
)

type recordedCall struct {
	name string
	args []string
}

type mockRunner struct {
	calls []recordedCall
	fn    func(ctx context.Context, name string, args ...string) ([]byte, error)
}

func (m *mockRunner) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	cp := append([]string(nil), args...)
	m.calls = append(m.calls, recordedCall{name: name, args: cp})
	if m.fn != nil {
		return m.fn(ctx, name, args...)
	}
	return nil, nil
}

func TestServices(t *testing.T) {
	t.Parallel()

	sampleOutput := strings.Join([]string{
		"An asterisk (*) denotes that a network service is disabled.",
		"Wi-Fi",
		"*Bluetooth PAN",
		"USB 10/100/1000 LAN",
		"*iPhone USB",
		"Thunderbolt Bridge",
		"",
	}, "\n")

	t.Run("all active services", func(t *testing.T) {
		t.Parallel()
		runner := &mockRunner{
			fn: func(_ context.Context, name string, args ...string) ([]byte, error) {
				if name != "networksetup" || !reflect.DeepEqual(args, []string{"-listallnetworkservices"}) {
					t.Fatalf("unexpected command: %s %v", name, args)
				}
				return []byte(sampleOutput), nil
			},
		}

		mgr := NewManager(config.ProxyConfig{}, 7897, runner)
		got, err := mgr.Services(context.Background())
		if err != nil {
			t.Fatalf("Services() error = %v", err)
		}
		want := []string{"Wi-Fi", "USB 10/100/1000 LAN", "Thunderbolt Bridge"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("Services() = %v, want %v", got, want)
		}
	})

	t.Run("filtered to cfg.Services preserving order", func(t *testing.T) {
		t.Parallel()
		runner := &mockRunner{
			fn: func(_ context.Context, _ string, _ ...string) ([]byte, error) {
				return []byte(sampleOutput), nil
			},
		}

		cfg := config.ProxyConfig{
			Services: []string{"Thunderbolt Bridge", "Wi-Fi", "NonExistent"},
		}
		mgr := NewManager(cfg, 7897, runner)
		got, err := mgr.Services(context.Background())
		if err != nil {
			t.Fatalf("Services() error = %v", err)
		}
		want := []string{"Wi-Fi", "Thunderbolt Bridge"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("Services() = %v, want %v", got, want)
		}
	})

	t.Run("command error", func(t *testing.T) {
		t.Parallel()
		runner := &mockRunner{
			fn: func(_ context.Context, _ string, _ ...string) ([]byte, error) {
				return []byte("AuthorizationCreate() failed"), errors.New("exit status 1")
			},
		}

		mgr := NewManager(config.ProxyConfig{}, 7897, runner)
		if _, err := mgr.Services(context.Background()); err == nil {
			t.Fatal("expected error when networksetup fails")
		}
	})
}

func TestOn(t *testing.T) {
	t.Parallel()

	t.Run("with socks and bypass domains", func(t *testing.T) {
		t.Parallel()
		runner := &mockRunner{
			fn: func(_ context.Context, _ string, args ...string) ([]byte, error) {
				if len(args) == 1 && args[0] == "-listallnetworkservices" {
					return []byte("An asterisk (*) denotes that a network service is disabled.\nWi-Fi\n*Bluetooth PAN\nEthernet\n"), nil
				}
				return nil, nil
			},
		}

		cfg := config.ProxyConfig{
			Socks:  true,
			Bypass: []string{"127.0.0.1", "localhost", "*.local"},
		}
		mgr := NewManager(cfg, 7897, runner)
		got, err := mgr.On(context.Background())
		if err != nil {
			t.Fatalf("On() error = %v", err)
		}
		wantServices := []string{"Wi-Fi", "Ethernet"}
		if !reflect.DeepEqual(got, wantServices) {
			t.Fatalf("On() = %v, want %v", got, wantServices)
		}

		wantCalls := []recordedCall{
			{name: "networksetup", args: []string{"-listallnetworkservices"}},
			{name: "networksetup", args: []string{"-setwebproxy", "Wi-Fi", "127.0.0.1", "7897"}},
			{name: "networksetup", args: []string{"-setsecurewebproxy", "Wi-Fi", "127.0.0.1", "7897"}},
			{name: "networksetup", args: []string{"-setsocksfirewallproxy", "Wi-Fi", "127.0.0.1", "7897"}},
			{name: "networksetup", args: []string{"-setproxybypassdomains", "Wi-Fi", "127.0.0.1", "localhost", "*.local"}},
			{name: "networksetup", args: []string{"-setwebproxy", "Ethernet", "127.0.0.1", "7897"}},
			{name: "networksetup", args: []string{"-setsecurewebproxy", "Ethernet", "127.0.0.1", "7897"}},
			{name: "networksetup", args: []string{"-setsocksfirewallproxy", "Ethernet", "127.0.0.1", "7897"}},
			{name: "networksetup", args: []string{"-setproxybypassdomains", "Ethernet", "127.0.0.1", "localhost", "*.local"}},
		}
		if !reflect.DeepEqual(runner.calls, wantCalls) {
			t.Fatalf("calls mismatch:\ngot:  %#v\nwant: %#v", runner.calls, wantCalls)
		}
	})

	t.Run("without socks and empty bypass passes Empty", func(t *testing.T) {
		t.Parallel()
		runner := &mockRunner{
			fn: func(_ context.Context, _ string, args ...string) ([]byte, error) {
				if len(args) == 1 && args[0] == "-listallnetworkservices" {
					return []byte("An asterisk (*) denotes that a network service is disabled.\nWi-Fi\n"), nil
				}
				return nil, nil
			},
		}

		cfg := config.ProxyConfig{
			Socks:  false,
			Bypass: nil,
		}
		mgr := NewManager(cfg, 7897, runner)
		got, err := mgr.On(context.Background())
		if err != nil {
			t.Fatalf("On() error = %v", err)
		}
		if !reflect.DeepEqual(got, []string{"Wi-Fi"}) {
			t.Fatalf("On() = %v, want [Wi-Fi]", got)
		}

		wantCalls := []recordedCall{
			{name: "networksetup", args: []string{"-listallnetworkservices"}},
			{name: "networksetup", args: []string{"-setwebproxy", "Wi-Fi", "127.0.0.1", "7897"}},
			{name: "networksetup", args: []string{"-setsecurewebproxy", "Wi-Fi", "127.0.0.1", "7897"}},
			{name: "networksetup", args: []string{"-setproxybypassdomains", "Wi-Fi", "Empty"}},
		}
		if !reflect.DeepEqual(runner.calls, wantCalls) {
			t.Fatalf("calls mismatch:\ngot:  %#v\nwant: %#v", runner.calls, wantCalls)
		}
	})
}

func TestOff_PreservesForeignProxies(t *testing.T) {
	t.Parallel()

	runner := &mockRunner{
		fn: func(_ context.Context, _ string, args ...string) ([]byte, error) {
			if len(args) == 1 && args[0] == "-listallnetworkservices" {
				return []byte("An asterisk (*) denotes that a network service is disabled.\nWi-Fi\nEthernet\nVPN\n"), nil
			}
			if len(args) == 2 {
				cmd, svc := args[0], args[1]
				switch svc {
				case "Wi-Fi":
					switch cmd {
					case "-getwebproxy":
						// Matches 127.0.0.1:7897 and enabled -> should turn off
						return []byte("Enabled: Yes\nServer: 127.0.0.1\nPort: 7897\nAuthenticated Proxy Enabled: 0\n"), nil
					case "-getsecurewebproxy":
						// Belongs to Charles/mitmproxy on another port -> MUST NOT touch
						return []byte("Enabled: Yes\nServer: 127.0.0.1\nPort: 8888\n"), nil
					case "-getsocksfirewallproxy":
						// Matches 127.0.0.1:7897 and enabled -> should turn off
						return []byte("Enabled: Yes\nServer: 127.0.0.1\nPort: 7897\n"), nil
					}
				case "Ethernet":
					switch cmd {
					case "-getwebproxy":
						// Different server -> MUST NOT touch
						return []byte("Enabled: Yes\nServer: 10.0.0.5\nPort: 7897\n"), nil
					case "-getsecurewebproxy":
						// Already disabled even though server/port match -> MUST NOT touch
						return []byte("Enabled: No\nServer: 127.0.0.1\nPort: 7897\n"), nil
					case "-getsocksfirewallproxy":
						return []byte("Enabled: No\nServer: \nPort: 0\n"), nil
					}
				case "VPN":
					switch cmd {
					case "-getwebproxy":
						return []byte("Enabled: No\nServer: \nPort: 0\n"), nil
					case "-getsecurewebproxy":
						// Only HTTPS matches -> should turn off only HTTPS
						return []byte("Enabled: Yes\nServer: 127.0.0.1\nPort: 7897\n"), nil
					case "-getsocksfirewallproxy":
						return []byte("Enabled: Yes\nServer: 192.168.1.1\nPort: 1080\n"), nil
					}
				}
			}
			return nil, nil
		},
	}

	mgr := NewManager(config.ProxyConfig{}, 7897, runner)
	got, err := mgr.Off(context.Background())
	if err != nil {
		t.Fatalf("Off() error = %v", err)
	}

	wantModified := []string{"Wi-Fi", "VPN"}
	if !reflect.DeepEqual(got, wantModified) {
		t.Fatalf("Off() = %v, want %v", got, wantModified)
	}

	var offCalls [][]string
	for _, c := range runner.calls {
		if len(c.args) > 0 && strings.HasSuffix(c.args[0], "proxystate") {
			offCalls = append(offCalls, c.args)
		}
	}

	wantOffCalls := [][]string{
		{"-setwebproxystate", "Wi-Fi", "off"},
		{"-setsocksfirewallproxystate", "Wi-Fi", "off"},
		{"-setsecurewebproxystate", "VPN", "off"},
	}
	if !reflect.DeepEqual(offCalls, wantOffCalls) {
		t.Fatalf("off calls mismatch:\ngot:  %#v\nwant: %#v", offCalls, wantOffCalls)
	}
}

func TestStatus(t *testing.T) {
	t.Parallel()

	runner := &mockRunner{
		fn: func(_ context.Context, _ string, args ...string) ([]byte, error) {
			if len(args) == 1 && args[0] == "-listallnetworkservices" {
				return []byte("An asterisk (*) denotes that a network service is disabled.\nWi-Fi\n"), nil
			}
			switch args[0] {
			case "-getwebproxy":
				return []byte("Enabled: Yes\nServer: 127.0.0.1\nPort: 7897\nAuthenticated Proxy Enabled: 0\n"), nil
			case "-getsecurewebproxy":
				return []byte("Enabled: Yes\nServer: 127.0.0.1\nPort: 7897\n"), nil
			case "-getsocksfirewallproxy":
				return []byte("Enabled: No\nServer: \nPort: 0\n"), nil
			default:
				t.Fatalf("unexpected args: %v", args)
				return nil, nil
			}
		},
	}

	mgr := NewManager(config.ProxyConfig{}, 7897, runner)
	got, err := mgr.Status(context.Background())
	if err != nil {
		t.Fatalf("Status() error = %v", err)
	}

	want := []ServiceStatus{
		{
			Name:  "Wi-Fi",
			HTTP:  ProtoState{Enabled: true, Server: "127.0.0.1", Port: 7897},
			HTTPS: ProtoState{Enabled: true, Server: "127.0.0.1", Port: 7897},
			SOCKS: ProtoState{Enabled: false, Server: "", Port: 0},
		},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("Status() = %#v, want %#v", got, want)
	}
}

func TestNewManagerDefaultsRunner(t *testing.T) {
	t.Parallel()
	mgr := NewManager(config.ProxyConfig{}, 7897, nil)
	if mgr.runner == nil {
		t.Fatal("expected non-nil default runner")
	}
	if _, ok := mgr.runner.(ExecRunner); !ok {
		t.Fatalf("expected ExecRunner, got %T", mgr.runner)
	}
}

func TestGuardInspectAndHeal(t *testing.T) {
	t.Parallel()

	runner := &mockRunner{
		fn: func(_ context.Context, _ string, args ...string) ([]byte, error) {
			if len(args) == 1 && args[0] == "-listallnetworkservices" {
				return []byte("An asterisk (*) denotes that a network service is disabled.\nWi-Fi\nCharles-LAN\nUSB-C LAN\n"), nil
			}
			if len(args) == 2 {
				cmd, svc := args[0], args[1]
				switch svc {
				case "Wi-Fi":
					// Already aligned -> zero writes expected
					return []byte("Enabled: Yes\nServer: 127.0.0.1\nPort: 7897\n"), nil
				case "Charles-LAN":
					if cmd == "-getwebproxy" {
						return []byte("Enabled: Yes\nServer: 127.0.0.1\nPort: 8888\n"), nil
					}
					return []byte("Enabled: No\nServer: \nPort: 0\n"), nil
				case "USB-C LAN":
					// New / cleared interface -> should be healed
					return []byte("Enabled: No\nServer: \nPort: 0\n"), nil
				}
			}
			return nil, nil
		},
	}

	cfg := config.ProxyConfig{
		Socks:  true,
		Bypass: []string{"127.0.0.1"},
	}
	mgr := NewManager(cfg, 7897, runner)
	healed, conflicts, err := mgr.GuardInspectAndHeal(context.Background())
	if err != nil {
		t.Fatalf("GuardInspectAndHeal: %v", err)
	}
	if !reflect.DeepEqual(healed, []string{"USB-C LAN"}) {
		t.Fatalf("healed = %v, want [USB-C LAN]", healed)
	}
	if conflicts["Charles-LAN"] != "HTTP=127.0.0.1:8888" {
		t.Fatalf("conflicts = %v, want Charles-LAN HTTP=127.0.0.1:8888", conflicts)
	}

	for _, c := range runner.calls {
		if len(c.args) >= 2 && strings.HasPrefix(c.args[0], "-set") && c.args[1] != "USB-C LAN" {
			t.Fatalf("unexpected write call on %q: %v", c.args[1], c.args)
		}
	}
}
