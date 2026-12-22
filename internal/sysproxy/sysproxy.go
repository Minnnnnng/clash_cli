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

	modified := make([]string, 0, len(services))
	for _, svc := range services {
		if err := m.ApplyService(ctx, svc); err != nil {
			return modified, err
		}
		modified = append(modified, svc)
	}

	return modified, nil
}

// ApplyService configures HTTP, HTTPS, optional SOCKS proxy, and bypass domains on a single service.
func (m *Manager) ApplyService(ctx context.Context, svc string) error {
	if m.port < 1 || m.port > 65535 {
		return fmt.Errorf("invalid proxy port %d", m.port)
	}
	portStr := strconv.Itoa(m.port)
	if err := m.runNetworksetup(ctx, "-setwebproxy", svc, proxyHost, portStr); err != nil {
		return err
	}
	if err := m.runNetworksetup(ctx, "-setsecurewebproxy", svc, proxyHost, portStr); err != nil {
		return err
	}
	if m.cfg.Socks {
		if err := m.runNetworksetup(ctx, "-setsocksfirewallproxy", svc, proxyHost, portStr); err != nil {
			return err
		}
	}

	bypassArgs := []string{"-setproxybypassdomains", svc}
	if len(m.cfg.Bypass) == 0 {
		bypassArgs = append(bypassArgs, "Empty")
	} else {
		bypassArgs = append(bypassArgs, m.cfg.Bypass...)
	}
	return m.runNetworksetup(ctx, bypassArgs...)
}

// GuardInspectAndHeal inspects target network services read-first:
//   - Services already pointing to 127.0.0.1:<port> perform zero write calls.
//   - Services with any active protocol pointing elsewhere (third-party proxy) are skipped and reported in conflicts.
//   - Missing/disabled services are healed via ApplyService.
func (m *Manager) GuardInspectAndHeal(ctx context.Context) (healed []string, conflicts map[string]string, err error) {
	if m.port < 1 || m.port > 65535 {
		return nil, nil, fmt.Errorf("invalid proxy port %d", m.port)
	}
	statuses, err := m.Status(ctx)
	if err != nil {
		return nil, nil, err
	}

	for _, st := range statuses {
		if conflict := m.detectForeignProxy(st); conflict != "" {
			if conflicts == nil {
				conflicts = make(map[string]string)
			}
			conflicts[st.Name] = conflict
			continue
		}
		if m.isServiceAligned(st) {
			continue
		}
		if err := m.ApplyService(ctx, st.Name); err != nil {
			return healed, conflicts, err
		}
		healed = append(healed, st.Name)
	}
	return healed, conflicts, nil
}

func (m *Manager) detectForeignProxy(st ServiceStatus) string {
	for _, p := range []struct {
		label string
		state ProtoState
	}{
		{label: "HTTP", state: st.HTTP},
		{label: "HTTPS", state: st.HTTPS},
		{label: "SOCKS", state: st.SOCKS},
	} {
		if !p.state.Enabled {
			continue
		}
		if (p.state.Server != "" || p.state.Port > 0) && (p.state.Server != proxyHost || p.state.Port != m.port) {
			return fmt.Sprintf("%s=%s:%d", p.label, p.state.Server, p.state.Port)
		}
	}
	return ""
}

func (m *Manager) isServiceAligned(st ServiceStatus) bool {
	httpOK := st.HTTP.Enabled && st.HTTP.Server == proxyHost && st.HTTP.Port == m.port
	httpsOK := st.HTTPS.Enabled && st.HTTPS.Server == proxyHost && st.HTTPS.Port == m.port
	socksOK := !m.cfg.Socks || (st.SOCKS.Enabled && st.SOCKS.Server == proxyHost && st.SOCKS.Port == m.port)
	return httpOK && httpsOK && socksOK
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
