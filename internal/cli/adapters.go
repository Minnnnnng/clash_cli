package cli

import (
	"context"
	"fmt"

	"clashctl/internal/config"
	"clashctl/internal/core"
	"clashctl/internal/doctor"
	"clashctl/internal/enhance"
	"clashctl/internal/mihomo"
	"clashctl/internal/sysproxy"
)

type apiVersionAdapter struct {
	client mihomo.Client
}

func (a apiVersionAdapter) Version(ctx context.Context) (string, error) {
	v, err := a.client.Version(ctx)
	if err != nil {
		return "", err
	}
	return v.Version, nil
}

type proxyControllerAdapter struct {
	mgr  *sysproxy.Manager
	port int
}

func (p proxyControllerAdapter) On(ctx context.Context) ([]string, error) {
	return p.mgr.On(ctx)
}

func (p proxyControllerAdapter) Off(ctx context.Context) ([]string, error) {
	return p.mgr.Off(ctx)
}

func (p proxyControllerAdapter) IsAnyEnabled(ctx context.Context) (bool, error) {
	statuses, err := p.mgr.Status(ctx)
	if err != nil {
		return false, err
	}
	for _, st := range statuses {
		if (st.HTTP.Enabled && st.HTTP.Server == "127.0.0.1" && st.HTTP.Port == p.port) ||
			(st.HTTPS.Enabled && st.HTTPS.Server == "127.0.0.1" && st.HTTPS.Port == p.port) ||
			(st.SOCKS.Enabled && st.SOCKS.Server == "127.0.0.1" && st.SOCKS.Port == p.port) {
			return true, nil
		}
	}
	return false, nil
}

type proxyInspectorAdapter struct {
	mgr *sysproxy.Manager
}

func (p proxyInspectorAdapter) Inspect(ctx context.Context) ([]doctor.ProxyServiceStatus, error) {
	statuses, err := p.mgr.Status(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]doctor.ProxyServiceStatus, 0, len(statuses))
	for _, st := range statuses {
		var httpPort, httpsPort, socksPort int
		if st.HTTP.Enabled && st.HTTP.Server == "127.0.0.1" {
			httpPort = st.HTTP.Port
		}
		if st.HTTPS.Enabled && st.HTTPS.Server == "127.0.0.1" {
			httpsPort = st.HTTPS.Port
		}
		if st.SOCKS.Enabled && st.SOCKS.Server == "127.0.0.1" {
			socksPort = st.SOCKS.Port
		}
		out = append(out, doctor.ProxyServiceStatus{
			Service:   st.Name,
			Enabled:   st.HTTP.Enabled || st.HTTPS.Enabled || st.SOCKS.Enabled,
			HTTPPort:  httpPort,
			HTTPSPort: httpsPort,
			SOCKSPort: socksPort,
		})
	}
	return out, nil
}

type runtimeConfigBuilder struct {
	cfg   *config.Config
	paths config.Paths
}

func (b runtimeConfigBuilder) BuildAndValidate(ctx context.Context) error {
	pf, err := config.LoadProfiles(b.paths.ProfilesFile)
	if err != nil {
		return err
	}
	prof, err := pf.CurrentProfile()
	if err != nil {
		return err
	}
	bin, err := config.ResolveBinary(b.cfg.Core.Binary)
	if err != nil {
		return err
	}
	data, _, err := enhance.BuildRuntimeConfig(b.cfg, prof, enhance.Options{
		ProfilesDir: b.paths.ProfilesDir,
	})
	if err != nil {
		return err
	}
	target := b.cfg.Core.Config
	if target == "" {
		target = b.paths.RuntimeConfig
	}
	workdir := b.cfg.Core.Workdir
	if workdir == "" {
		workdir = b.paths.RuntimeDir
	}
	if err := enhance.WriteRuntimeConfigAtomic(target, data, func(tmpPath string) error {
		return core.ValidateConfig(ctx, bin, workdir, tmpPath)
	}); err != nil {
		return fmt.Errorf("rebuild runtime config: %w", err)
	}
	return nil
}

type profileReloaderAdapter struct {
	client mihomo.Client
}

func (p profileReloaderAdapter) PutConfigs(ctx context.Context, path string, force bool) error {
	return p.client.PutConfigs(ctx, path, force)
}

func (p profileReloaderAdapter) IsRunning(ctx context.Context) bool {
	_, err := p.client.Version(ctx)
	return err == nil
}
