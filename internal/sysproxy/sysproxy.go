package sysproxy

import (
	"context"
	"fmt"
	"os/exec"
	"strconv"
	"strings"

	"clashctl/internal/config"
)

const proxyHost = "127.0.0.1"

// CmdRunner executes external commands such as networksetup.
type CmdRunner interface {
	Run(ctx context.Context, name string, args ...string) ([]byte, error)
}

// ExecRunner is the default CmdRunner backed by os/exec.
type ExecRunner struct{}

// Run executes the command with context and returns combined stdout/stderr output.
func (ExecRunner) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	return exec.CommandContext(ctx, name, args...).CombinedOutput()
}

// ProtoState represents the configuration state of a single macOS proxy protocol.
type ProtoState struct {
	Enabled bool
	Server  string
	Port    int
}

// ServiceStatus captures the HTTP, HTTPS, and SOCKS proxy states for a network service.
type ServiceStatus struct {
	Name  string
	HTTP  ProtoState
	HTTPS ProtoState
	SOCKS ProtoState
}

type protoSpec struct {
	label  string
	getCmd string
	offCmd string
}

var protoSpecs = []protoSpec{
	{label: "HTTP", getCmd: "-getwebproxy", offCmd: "-setwebproxystate"},
	{label: "HTTPS", getCmd: "-getsecurewebproxy", offCmd: "-setsecurewebproxystate"},
	{label: "SOCKS", getCmd: "-getsocksfirewallproxy", offCmd: "-setsocksfirewallproxystate"},
}

// Manager manages macOS system proxy settings via networksetup.
type Manager struct {
	cfg    config.ProxyConfig
	port   int
	runner CmdRunner
}

// NewManager creates a Manager for the given proxy configuration, port, and command runner.
func NewManager(cfg config.ProxyConfig, port int, runner CmdRunner) *Manager {
	if runner == nil {
		runner = ExecRunner{}
	}
	return &Manager{
		cfg:    cfg,
		port:   port,
		runner: runner,
	}
}

// Services lists active macOS network services, optionally filtered to cfg.Services.
func (m *Manager) Services(ctx context.Context) ([]string, error) {
	out, err := m.runner.Run(ctx, "networksetup", "-listallnetworkservices")
	if err != nil {
		return nil, formatCmdError("list network services", out, err)
	}

	var active []string
	headerChecked := false
	for _, raw := range strings.Split(string(out), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		if !headerChecked {
			headerChecked = true
			if strings.HasPrefix(line, "An asterisk") {
				continue
			}
		}
		if strings.HasPrefix(line, "*") {
			continue
		}
		active = append(active, line)
	}

	if len(m.cfg.Services) == 0 {
		return active, nil
	}

	allowed := make(map[string]struct{}, len(m.cfg.Services))
	for _, s := range m.cfg.Services {
		allowed[s] = struct{}{}
	}

	filtered := make([]string, 0, len(active))
	for _, svc := range active {
		if _, ok := allowed[svc]; ok {
			filtered = append(filtered, svc)
		}
	}
	return filtered, nil
}

// On enables HTTP, HTTPS, optional SOCKS proxy, and bypass domains on all target services.
func (m *Manager) On(ctx context.Context) ([]string, error) {
	if m.port < 1 || m.port > 65535 {
		return nil, fmt.Errorf("invalid proxy port %d", m.port)
	}

	services, err := m.Services(ctx)
	if err != nil {
		return nil, err
	}

	portStr := strconv.Itoa(m.port)
	modified := make([]string, 0, len(services))

	for _, svc := range services {
		if err := m.runNetworksetup(ctx, "-setwebproxy", svc, proxyHost, portStr); err != nil {
			return modified, err
		}
		if err := m.runNetworksetup(ctx, "-setsecurewebproxy", svc, proxyHost, portStr); err != nil {
			return modified, err
		}
		if m.cfg.Socks {
			if err := m.runNetworksetup(ctx, "-setsocksfirewallproxy", svc, proxyHost, portStr); err != nil {
				return modified, err
			}
		}

		bypassArgs := []string{"-setproxybypassdomains", svc}
		if len(m.cfg.Bypass) == 0 {
			bypassArgs = append(bypassArgs, "Empty")
		} else {
			bypassArgs = append(bypassArgs, m.cfg.Bypass...)
		}
		if err := m.runNetworksetup(ctx, bypassArgs...); err != nil {
			return modified, err
		}

		modified = append(modified, svc)
	}

	return modified, nil
}

// Off disables only proxy protocols currently pointing to 127.0.0.1 on the configured port.
func (m *Manager) Off(ctx context.Context) ([]string, error) {
	services, err := m.Services(ctx)
	if err != nil {
		return nil, err
	}

	modified := make([]string, 0, len(services))
	for _, svc := range services {
		turnedOff := false
		for _, spec := range protoSpecs {
			state, err := m.getProtoState(ctx, svc, spec.getCmd)
			if err != nil {
				return modified, err
			}
			if state.Enabled && state.Server == proxyHost && state.Port == m.port {
				if err := m.runNetworksetup(ctx, spec.offCmd, svc, "off"); err != nil {
					return modified, err
				}
				turnedOff = true
			}
		}
		if turnedOff {
			modified = append(modified, svc)
		}
	}

	return modified, nil
}

// Status inspects HTTP, HTTPS, and SOCKS proxy states for each target service.
func (m *Manager) Status(ctx context.Context) ([]ServiceStatus, error) {
	services, err := m.Services(ctx)
	if err != nil {
		return nil, err
	}

	statuses := make([]ServiceStatus, 0, len(services))
	for _, svc := range services {
		httpState, err := m.getProtoState(ctx, svc, "-getwebproxy")
		if err != nil {
			return nil, err
		}
		httpsState, err := m.getProtoState(ctx, svc, "-getsecurewebproxy")
		if err != nil {
			return nil, err
		}
		socksState, err := m.getProtoState(ctx, svc, "-getsocksfirewallproxy")
		if err != nil {
			return nil, err
		}
		statuses = append(statuses, ServiceStatus{
			Name:  svc,
			HTTP:  httpState,
			HTTPS: httpsState,
			SOCKS: socksState,
		})
	}

	return statuses, nil
}

func (m *Manager) runNetworksetup(ctx context.Context, args ...string) error {
	out, err := m.runner.Run(ctx, "networksetup", args...)
	if err != nil {
		return formatCmdError(strings.Join(append([]string{"networksetup"}, args...), " "), out, err)
	}
	return nil
}

func (m *Manager) getProtoState(ctx context.Context, svc, getCmd string) (ProtoState, error) {
	out, err := m.runner.Run(ctx, "networksetup", getCmd, svc)
	if err != nil {
		return ProtoState{}, formatCmdError(fmt.Sprintf("networksetup %s %s", getCmd, svc), out, err)
	}
	return parseProtoState(out)
}

func parseProtoState(out []byte) (ProtoState, error) {
	var state ProtoState
	for _, raw := range strings.Split(string(out), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		key, val, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		key = strings.ToLower(strings.TrimSpace(key))
		val = strings.TrimSpace(val)

		switch key {
		case "enabled":
			state.Enabled = strings.EqualFold(val, "yes") || strings.EqualFold(val, "true") || val == "1"
		case "server":
			state.Server = val
		case "port":
			if val == "" {
				state.Port = 0
				continue
			}
			p, err := strconv.Atoi(val)
			if err != nil {
				return ProtoState{}, fmt.Errorf("parse proxy port %q: %w", val, err)
			}
			state.Port = p
		}
	}
	return state, nil
}

func formatCmdError(action string, out []byte, err error) error {
	msg := strings.TrimSpace(string(out))
	if msg == "" {
		return fmt.Errorf("%s: %w", action, err)
	}
	return fmt.Errorf("%s: %w (%s)", action, err, msg)
}
