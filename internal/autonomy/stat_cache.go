package autonomy

import (
	"os"
	"time"

	"clashctl/internal/config"
)

// FileStamp captures os.Stat metadata used for zero-allocation change gating.
type FileStamp struct {
	Exists  bool
	ModTime time.Time
	Size    int64
}

func statStamp(path string) FileStamp {
	if path == "" {
		return FileStamp{}
	}
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return FileStamp{Exists: false}
	}
	return FileStamp{
		Exists:  true,
		ModTime: info.ModTime(),
		Size:    info.Size(),
	}
}

func (a FileStamp) equal(b FileStamp) bool {
	return a.Exists == b.Exists && a.Size == b.Size && a.ModTime.Equal(b.ModTime)
}

// ConfigCache caches config.yaml, profiles.yaml, and autonomy.json in memory,
// re-reading from disk only when os.Stat ModTime or Size changes.
type ConfigCache struct {
	paths   config.Paths
	logger  *Logger
	fallback *config.Config

	cfg      *config.Config
	profiles *config.ProfilesFile
	state    *State

	cfgStamp   FileStamp
	profStamp  FileStamp
	stateStamp FileStamp

	cfgInit   bool
	profInit  bool
	stateInit bool

	lastCfgErr  string
	lastProfErr string

	// Parse counters exposed for deterministic unit tests.
	ConfigLoads   int
	ProfilesLoads int
	StateLoads    int
}

// NewConfigCache creates a ConfigCache anchored at paths with optional fallback config and logger.
func NewConfigCache(paths config.Paths, fallbackCfg *config.Config, logger *Logger) *ConfigCache {
	if fallbackCfg == nil {
		fallbackCfg = config.DefaultConfigWithPaths(paths)
	}
	return &ConfigCache{
		paths:    paths,
		logger:   logger,
		fallback: fallbackCfg,
		cfg:      fallbackCfg,
		profiles: &config.ProfilesFile{},
		state:    &State{},
	}
}

// InvalidateProfiles forces the next Refresh to re-stat and reload profiles.yaml.
func (c *ConfigCache) InvalidateProfiles() {
	c.profInit = false
}

// InvalidateState forces the next Refresh to re-stat and reload autonomy.json.
func (c *ConfigCache) InvalidateState() {
	c.stateInit = false
}

// Refresh checks os.Stat stamps and reloads only files whose ModTime or Size changed.
// On YAML parse errors, it logs once and retains the previous valid snapshot.
func (c *ConfigCache) Refresh() (*config.Config, *config.ProfilesFile, *State) {
	c.refreshConfig()
	c.refreshProfiles()
	c.refreshState()
	return c.cfg, c.profiles, c.state
}

func (c *ConfigCache) refreshConfig() {
	cur := statStamp(c.paths.ConfigFile)
	if c.cfgInit && cur.equal(c.cfgStamp) {
		return
	}
	c.cfgStamp = cur
	c.cfgInit = true

	if !cur.Exists {
		if c.fallback != nil {
			c.cfg = c.fallback
		}
		c.lastCfgErr = ""
		return
	}

	c.ConfigLoads++
	loaded, err := config.LoadConfigWithPaths(c.paths.ConfigFile, c.paths)
	if err != nil {
		errMsg := err.Error()
		if c.logger != nil && errMsg != c.lastCfgErr {
			c.logger.Warnf("reload config.yaml failed (retaining previous snapshot): %v", err)
		}
		c.lastCfgErr = errMsg
		return
	}
	c.lastCfgErr = ""
	c.cfg = loaded
}

func (c *ConfigCache) refreshProfiles() {
	cur := statStamp(c.paths.ProfilesFile)
	if c.profInit && cur.equal(c.profStamp) {
		return
	}
	c.profStamp = cur
	c.profInit = true

	if !cur.Exists {
		c.profiles = &config.ProfilesFile{}
		c.lastProfErr = ""
		return
	}

	c.ProfilesLoads++
	loaded, err := config.LoadProfiles(c.paths.ProfilesFile)
	if err != nil {
		errMsg := err.Error()
		if c.logger != nil && errMsg != c.lastProfErr {
			c.logger.Warnf("reload profiles.yaml failed (retaining previous snapshot): %v", err)
		}
		c.lastProfErr = errMsg
		return
	}
	c.lastProfErr = ""
	c.profiles = loaded
}

func (c *ConfigCache) refreshState() {
	cur := statStamp(c.paths.AutonomyStateFile)
	if c.stateInit && cur.equal(c.stateStamp) {
		return
	}
	c.stateStamp = cur
	c.stateInit = true

	if !cur.Exists {
		c.state = &State{}
		return
	}

	c.StateLoads++
	loaded, err := LoadState(c.paths.AutonomyStateFile)
	if err != nil {
		return
	}
	c.state = loaded
}
