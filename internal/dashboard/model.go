package dashboard

import (
	"context"
	"sync"
	"time"

	"clashctl/internal/mihomo"
)

// ProbeTarget defines a website latency probe target.
type ProbeTarget struct {
	Name string
	URL  string
}

// DefaultProbeTargets returns the 4 built-in latency probe targets.
func DefaultProbeTargets() []ProbeTarget {
	return []ProbeTarget{
		{Name: "baidu", URL: "https://www.baidu.com"},
		{Name: "github", URL: "https://github.com"},
		{Name: "google", URL: "https://www.google.com/generate_204"},
		{Name: "youtube", URL: "https://www.youtube.com/generate_204"},
	}
}

// ProbeResult stores the latest latency check result for one target.
type ProbeResult struct {
	Name      string
	URL       string
	LatencyMs int
	OK        bool
	Err       string
}

// ConnRate describes an active connection with computed per-second rates.
type ConnRate struct {
	ID       string
	Dest     string
	Chain    string
	UpRate   int64
	DownRate int64
	Upload   int64
	Download int64
}

// ProcStats holds CPU and memory usage for a single process.
type ProcStats struct {
	Name        string
	PID         int
	CPUPercent  float64
	MemoryBytes int64
	Running     bool
}

// DoctorSummary condenses clashctl doctor check results for the overview banner.
type DoctorSummary struct {
	Total    int
	OK       int
	Warn     int
	Fail     int
	TopIssue string
}

// Snapshot holds telemetry state rendered by the TUI overview tab.
type Snapshot struct {
	ClashctlVersion string
	MihomoVersion   string
	CoreOnline      bool
	Mode            string
	TunEnabled      bool
	MixedPort       int
	SysProxyOn      bool
	SysProxyKnown   bool

	ActiveConns   int
	UploadTotal   int64
	DownloadTotal int64
	UpRate        int64
	DownRate      int64
	UpHistory     []int64
	DownHistory   []int64
	TopConns      []ConnRate

	MihomoProc   ProcStats
	ClashctlProc ProcStats

	Probes      []ProbeResult
	LastProbeAt time.Time
	Probing     bool

	Doctor      DoctorSummary
	LastUpdated time.Time
}

// TrafficSampler subscribes to mihomo's /traffic stream in the background
// and retains the latest sample, reconnecting automatically if the core restarts.
type TrafficSampler struct {
	client mihomo.Client

	mu     sync.RWMutex
	latest mihomo.TrafficEvent
	at     time.Time
}

// NewTrafficSampler creates a TrafficSampler for client.
func NewTrafficSampler(client mihomo.Client) *TrafficSampler {
	return &TrafficSampler{client: client}
}

// Start runs the auto-reconnecting traffic stream loop until ctx is cancelled.
func (s *TrafficSampler) Start(ctx context.Context) {
	if s.client == nil {
		return
	}
	go func() {
		for {
			if ctx.Err() != nil {
				return
			}
			events, errs := s.client.Traffic(ctx)
			streamOpen := true
			for streamOpen {
				select {
				case <-ctx.Done():
					return
				case ev, ok := <-events:
					if !ok {
						streamOpen = false
						break
					}
					s.mu.Lock()
					s.latest = ev
					s.at = time.Now()
					s.mu.Unlock()
				case _, ok := <-errs:
					if !ok {
						streamOpen = false
						break
					}
					streamOpen = false
				}
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Second):
			}
		}
	}()
}

// Latest returns the most recent TrafficEvent if it was received within maxAge.
func (s *TrafficSampler) Latest(maxAge time.Duration) (mihomo.TrafficEvent, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.at.IsZero() || time.Since(s.at) > maxAge {
		return mihomo.TrafficEvent{}, false
	}
	return s.latest, true
}
