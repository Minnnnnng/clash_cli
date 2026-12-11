package dashboard

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"clashctl/internal/core"
	"clashctl/internal/doctor"
	"clashctl/internal/mihomo"
)

func (m Model) collectFastCmd() tea.Cmd {
	ctx := m.ctx
	deps := m.deps
	sampler := m.sampler
	defaultPort := m.opts.MixedPort

	return func() tea.Msg {
		now := time.Now()
		callCtx, cancel := context.WithTimeout(ctx, 900*time.Millisecond)
		defer cancel()

		msg := fastMetricsMsg{
			now:       now,
			mixedPort: defaultPort,
		}

		if deps.Client != nil {
			if ver, err := deps.Client.Version(callCtx); err == nil && ver != nil {
				msg.coreOnline = true
				msg.mihomoVersion = ver.Version
			}
			if msg.coreOnline {
				if cfg, err := deps.Client.Configs(callCtx); err == nil && cfg != nil {
					msg.mode = cfg.Mode
					msg.tunEnabled = cfg.Tun.Enable
					if cfg.MixedPort > 0 {
						msg.mixedPort = cfg.MixedPort
					}
				}
				if conns, err := deps.Client.Connections(callCtx); err == nil {
					msg.conns = conns
				}
				if ev, ok := sampler.Latest(2500 * time.Millisecond); ok {
					msg.upRate = ev.Up
					msg.downRate = ev.Down
					msg.hasRate = true
				}
			}
		}

		if deps.SysProxy != nil {
			if statuses, err := deps.SysProxy.Status(callCtx); err == nil {
				msg.sysProxyKnown = true
				for _, s := range statuses {
					if s.HTTP.Enabled || s.HTTPS.Enabled || s.SOCKS.Enabled {
						msg.sysProxyOn = true
						break
					}
				}
			}
		}

		msg.mihomoProc, msg.clashctlProc = deps.ProcStatsFn(callCtx)
		return msg
	}
}

func (m Model) runProbesCmd() tea.Cmd {
	ctx := m.ctx
	probeFn := m.deps.ProbeFn
	port := m.snap.MixedPort
	if port <= 0 {
		port = m.opts.MixedPort
	}
	targets := m.targets
	timeout := m.opts.ProbeTimeout

	return func() tea.Msg {
		results := probeFn(ctx, port, targets, timeout)
		return probeResultsMsg{
			at:      time.Now(),
			results: results,
		}
	}
}

func (m Model) runDoctorCmd() tea.Cmd {
	ctx := m.ctx
	doc := m.deps.Doctor

	return func() tea.Msg {
		if doc == nil {
			return doctorSummaryMsg{}
		}
		callCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
		defer cancel()
		results := doc.RunAll(callCtx)
		return doctorSummaryMsg{
			summary: SummarizeDoctor(results),
		}
	}
}

// SummarizeDoctor aggregates 12-point doctor results into counts and the highest-severity issue.
func SummarizeDoctor(results []doctor.CheckResult) DoctorSummary {
	s := DoctorSummary{Total: len(results)}
	var firstWarn string
	for _, r := range results {
		switch r.Status {
		case doctor.OK:
			s.OK++
		case doctor.Warn:
			s.Warn++
			if firstWarn == "" {
				firstWarn = formatDoctorIssue(r)
			}
		case doctor.Fail:
			s.Fail++
			if s.TopIssue == "" {
				s.TopIssue = formatDoctorIssue(r)
			}
		}
	}
	if s.TopIssue == "" {
		s.TopIssue = firstWarn
	}
	return s
}

func formatDoctorIssue(r doctor.CheckResult) string {
	if r.FixHint != "" {
		return fmt.Sprintf("%s: %s (%s)", r.Name, r.Detail, r.FixHint)
	}
	return fmt.Sprintf("%s: %s", r.Name, r.Detail)
}

// ComputeTopConnections calculates per-connection upload/download rates from adjacent snapshots
// and returns the top N connections sorted by current total rate (falling back to cumulative traffic).
func ComputeTopConnections(curr []mihomo.Connection, prev map[string]mihomo.Connection, prevAt, now time.Time, limit int) []ConnRate {
	if len(curr) == 0 || limit <= 0 {
		return nil
	}
	dt := now.Sub(prevAt).Seconds()
	hasDelta := !prevAt.IsZero() && dt > 0.05

	rates := make([]ConnRate, 0, len(curr))
	for _, c := range curr {
		var upRate, downRate int64
		if hasDelta {
			if p, ok := prev[c.ID]; ok {
				if dUp := c.Upload - p.Upload; dUp > 0 {
					upRate = int64(float64(dUp) / dt)
				}
				if dDown := c.Download - p.Download; dDown > 0 {
					downRate = int64(float64(dDown) / dt)
				}
			}
		}
		rates = append(rates, ConnRate{
			ID:       c.ID,
			Dest:     connDest(c),
			Chain:    connChain(c),
			UpRate:   upRate,
			DownRate: downRate,
			Upload:   c.Upload,
			Download: c.Download,
		})
	}

	slices.SortStableFunc(rates, func(a, b ConnRate) int {
		aRate := a.UpRate + a.DownRate
		bRate := b.UpRate + b.DownRate
		if c := cmp.Compare(bRate, aRate); c != 0 {
			return c
		}
		aTotal := a.Upload + a.Download
		bTotal := b.Upload + b.Download
		if c := cmp.Compare(bTotal, aTotal); c != 0 {
			return c
		}
		return cmp.Compare(a.ID, b.ID)
	})

	if len(rates) > limit {
		rates = rates[:limit]
	}
	return rates
}

func connDest(c mihomo.Connection) string {
	host := c.Metadata.Host
	if host == "" {
		host = c.Metadata.DestinationIP
	}
	if host == "" {
		return "-"
	}
	if c.Metadata.DestinationPort != "" {
		return host + ":" + c.Metadata.DestinationPort
	}
	return host
}

func connChain(c mihomo.Connection) string {
	if len(c.Chains) == 0 {
		return "-"
	}
	return c.Chains[0]
}

// ProbeTargetsViaProxy concurrently probes each target URL through the local mixed-port HTTP proxy.
func ProbeTargetsViaProxy(ctx context.Context, mixedPort int, targets []ProbeTarget, timeout time.Duration) []ProbeResult {
	proxyURL, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", mixedPort))
	transport := &http.Transport{
		Proxy:               http.ProxyURL(proxyURL),
		DisableKeepAlives:   true,
		TLSHandshakeTimeout: timeout,
	}
	defer transport.CloseIdleConnections()

	client := &http.Client{
		Transport: transport,
		Timeout:   timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	results := make([]ProbeResult, len(targets))
	var wg sync.WaitGroup
	for i, target := range targets {
		wg.Add(1)
		go func(idx int, t ProbeTarget) {
			defer wg.Done()
			reqCtx, cancel := context.WithTimeout(ctx, timeout)
			defer cancel()

			req, err := http.NewRequestWithContext(reqCtx, http.MethodHead, t.URL, nil)
			if err != nil {
				results[idx] = ProbeResult{Name: t.Name, URL: t.URL, Err: err.Error()}
				return
			}
			req.Header.Set("User-Agent", "clashctl-dashboard/1.0")

			start := time.Now()
			resp, err := client.Do(req)
			elapsed := int(time.Since(start).Milliseconds())
			if err != nil {
				results[idx] = ProbeResult{Name: t.Name, URL: t.URL, Err: err.Error()}
				return
			}
			resp.Body.Close()
			if elapsed < 1 {
				elapsed = 1
			}
			results[idx] = ProbeResult{
				Name:      t.Name,
				URL:       t.URL,
				LatencyMs: elapsed,
				OK:        true,
			}
		}(i, target)
	}
	wg.Wait()
	return results
}

// CollectProcessStats inspects CPU and RSS memory for the running mihomo process and clashctl itself.
func CollectProcessStats(ctx context.Context) (mihomoProc, clashctlProc ProcStats) {
	clashctlPID := os.Getpid()
	clashctlProc = ProcStats{Name: "clashctl", PID: clashctlPID, Running: true}
	if cpu, mem, ok := readPSByPID(ctx, clashctlPID); ok {
		clashctlProc.CPUPercent = cpu
		clashctlProc.MemoryBytes = mem
	} else {
		var ms runtime.MemStats
		runtime.ReadMemStats(&ms)
		clashctlProc.MemoryBytes = int64(ms.Sys)
	}

	mihomoProc = ProcStats{Name: "mihomo"}
	if pid, _, err := core.FindProcessOwner(ctx, "mihomo"); err == nil && pid > 0 {
		mihomoProc.PID = pid
		mihomoProc.Running = true
		if cpu, mem, ok := readPSByPID(ctx, pid); ok {
			mihomoProc.CPUPercent = cpu
			mihomoProc.MemoryBytes = mem
		}
	}
	return mihomoProc, clashctlProc
}

func readPSByPID(ctx context.Context, pid int) (cpuPercent float64, rssBytes int64, ok bool) {
	out, err := exec.CommandContext(ctx, "ps", "-p", strconv.Itoa(pid), "-o", "%cpu=,rss=").Output()
	if err != nil {
		return 0, 0, false
	}
	return ParsePSResourceLine(string(out))
}

// ParsePSResourceLine parses `ps -o %cpu=,rss=` output (RSS in KiB on macOS/BSD).
func ParsePSResourceLine(line string) (cpuPercent float64, rssBytes int64, ok bool) {
	fields := strings.Fields(strings.TrimSpace(line))
	if len(fields) < 2 {
		return 0, 0, false
	}
	cpu, err1 := strconv.ParseFloat(fields[0], 64)
	rssKB, err2 := strconv.ParseInt(fields[1], 10, 64)
	if err1 != nil || err2 != nil {
		return 0, 0, false
	}
	return cpu, rssKB * 1024, true
}
