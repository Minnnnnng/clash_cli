package core

import (
	"context"
	"time"

	"clashctl/internal/autonomy"
)

// AutonomyDeps configures optional background autonomy hooks used by Manager.Boot.
type AutonomyDeps struct {
	TickInterval time.Duration
	GuardFn      autonomy.GuardFunc
	SubUpdater   autonomy.SubUpdateFunc
	GeoUpdater   autonomy.GeoUpdateFunc
}

// APIClient checks reachability and version of the running mihomo controller API.
type APIClient interface {
	Version(ctx context.Context) (string, error)
}

// ServiceController manages the macOS launchd service lifecycle for clashctl.
type ServiceController interface {
	PlistExists() bool
	IsLoaded(ctx context.Context) bool
	Bootstrap(ctx context.Context) error
	Kickstart(ctx context.Context) error
	Unload(ctx context.Context) error
}

// ProxyController toggles and inspects macOS system proxy settings.
type ProxyController interface {
	On(ctx context.Context) ([]string, error)
	Off(ctx context.Context) ([]string, error)
	IsAnyEnabled(ctx context.Context) (bool, error)
}

// ConfigBuilder rebuilds and validates the runtime mihomo configuration.
type ConfigBuilder interface {
	BuildAndValidate(ctx context.Context) error
}

// PortOwner describes the process listening on a local TCP port.
type PortOwner struct {
	PID          int
	Command      string
	User         string
	IsClashVerge bool
}

// CoreStatus summarizes the current runtime state of the mihomo core.
type CoreStatus struct {
	Running    bool
	PID        int
	User       string
	Version    string
	PortOpen   bool
	SocketUp   bool
	ViaLaunchd bool
}
