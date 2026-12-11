package dashboard

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/lipgloss"
	tea "github.com/charmbracelet/bubbletea"

	"clashctl/internal/doctor"
	"clashctl/internal/mihomo"
)

func TestComputeTopConnections_RatesAndSort(t *testing.T) {
	t0 := time.Unix(1000, 0)
	t1 := t0.Add(2 * time.Second)

	prev := map[string]mihomo.Connection{
		"c1": {ID: "c1", Upload: 1000, Download: 2000},
		"c2": {ID: "c2", Upload: 500, Download: 500},
	}
	curr := []mihomo.Connection{
		{
			ID:       "c1",
			Upload:   3000, // +2000 / 2s = 1000 B/s
			Download: 4000, // +2000 / 2s = 1000 B/s -> total 2000 B/s
			Chains:   []string{"HK-01"},
			Metadata: mihomo.ConnectionMetadata{Host: "slow.example.com", DestinationPort: "443"},
		},
		{
			ID:       "c2",
			Upload:   2500,  // +2000 / 2s = 1000 B/s
			Download: 20500, // +20000 / 2s = 10000 B/s -> total 11000 B/s
			Chains:   []string{"SG-02"},
			Metadata: mihomo.ConnectionMetadata{Host: "fast.example.com", DestinationPort: "443"},
		},
		{
			ID:       "c3",
			Upload:   100,
			Download: 500,
			Chains:   []string{"DIRECT"},
			Metadata: mihomo.ConnectionMetadata{DestinationIP: "1.1.1.1", DestinationPort: "443"},
		},
	}

	top := ComputeTopConnections(curr, prev, t0, t1, 2)
	if len(top) != 2 {
		t.Fatalf("len(top) = %d, want 2", len(top))
	}
	if top[0].ID != "c2" || top[0].DownRate != 10000 || top[0].UpRate != 1000 {
		t.Fatalf("unexpected top[0]: %+v", top[0])
	}
	if top[1].ID != "c1" || top[1].Dest != "slow.example.com:443" {
		t.Fatalf("unexpected top[1]: %+v", top[1])
	}
}

func TestRenderSparklineAndLatencyBar(t *testing.T) {
	sp := RenderSparkline([]int64{0, 50, 100}, 5)
	if len([]rune(sp)) != 5 {
		t.Fatalf("sparkline width = %d, want 5 (%q)", len([]rune(sp)), sp)
	}
	if !strings.HasPrefix(sp, "▁▁▁") || !strings.HasSuffix(sp, "█") {
		t.Fatalf("unexpected sparkline: %q", sp)
	}

	chart := RenderBarChart([]int64{0, 50, 100}, 5, 3)
	if len(chart) != 3 {
		t.Fatalf("chart height = %d, want 3", len(chart))
	}
	if !strings.HasSuffix(chart[0], "█") || !strings.HasSuffix(chart[2], "█") {
		t.Fatalf("expected peak column to span all 3 rows, got: %#v", chart)
	}

	downChart := RenderDownwardBarChart([]int64{0, 50, 100}, 5, 2)
	if len(downChart) != 2 {
		t.Fatalf("downChart height = %d, want 2", len(downChart))
	}
	if !strings.HasSuffix(downChart[0], "█") || !strings.HasSuffix(downChart[1], "█") {
		t.Fatalf("expected downward peak column to span 2 rows, got: %#v", downChart)
	}

	bar, label := RenderLatencyBar(ProbeResult{Name: "baidu", LatencyMs: 25, OK: true}, 10)
	if !strings.Contains(label, "25ms") || bar == "" {
		t.Fatalf("unexpected latency bar: bar=%q label=%q", bar, label)
	}

	failBar, failLabel := RenderLatencyBar(ProbeResult{Name: "youtube", OK: false, Err: "timeout"}, 10)
	if !strings.Contains(failLabel, "FAIL") || failBar == "" {
		t.Fatalf("unexpected fail bar: bar=%q label=%q", failBar, failLabel)
	}

	dotSmall := RenderTotalDotBar(2, 10, 10, styleMag)
	if lipgloss.Width(dotSmall) != 10 || !strings.Contains(dotSmall, "●") || !strings.Contains(dotSmall, "○") {
		t.Fatalf("unexpected RenderTotalDotBar(2,10,10): %q", dotSmall)
	}
}

func TestSummarizeDoctor(t *testing.T) {
	s := SummarizeDoctor([]doctor.CheckResult{
		{Name: "config", Status: doctor.OK, Detail: "ok"},
		{Name: "system proxy", Status: doctor.Warn, Detail: "off", FixHint: "clashctl on"},
		{Name: "core process", Status: doctor.Fail, Detail: "not running", FixHint: "clashctl start"},
	})
	if s.Total != 3 || s.OK != 1 || s.Warn != 1 || s.Fail != 1 {
		t.Fatalf("unexpected summary counts: %+v", s)
	}
	if !strings.Contains(s.TopIssue, "core process") {
		t.Fatalf("expected Fail to take precedence over Warn, got: %q", s.TopIssue)
	}
}

func TestParsePSResourceLine(t *testing.T) {
	cpu, mem, ok := ParsePSResourceLine("  4.2  88576 ")
	if !ok || cpu != 4.2 || mem != 88576*1024 {
		t.Fatalf("unexpected parse result: cpu=%v mem=%v ok=%v", cpu, mem, ok)
	}
	if _, _, ok := ParsePSResourceLine("invalid"); ok {
		t.Fatalf("expected invalid ps line to fail")
	}
}

func TestModelUpdateAndResponsiveView(t *testing.T) {
	m := NewModel(context.Background(), Options{ClashctlVersion: "v0.2.0", MixedPort: 7897}, Deps{})

	updated, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m = updated.(Model)

	updated, _ = m.Update(fastMetricsMsg{
		now:           time.Now(),
		coreOnline:    true,
		mihomoVersion: "v1.19.2",
		mode:          "rule",
		tunEnabled:    false,
		mixedPort:     7897,
		sysProxyOn:    true,
		sysProxyKnown: true,
		upRate:        1024,
		downRate:      2048 * 1024,
		hasRate:       true,
		conns: &mihomo.ConnectionsResponse{
			UploadTotal:   1024 * 1024,
			DownloadTotal: 5 * 1024 * 1024,
			Connections: []mihomo.Connection{
				{ID: "1", Metadata: mihomo.ConnectionMetadata{Host: "github.com", DestinationPort: "443"}, Chains: []string{"HK-01"}},
			},
		},
		mihomoProc:   ProcStats{Name: "mihomo", PID: 4120, CPUPercent: 3.1, MemoryBytes: 64 * 1024 * 1024, Running: true},
		clashctlProc: ProcStats{Name: "clashctl", PID: 8932, CPUPercent: 0.4, MemoryBytes: 12 * 1024 * 1024, Running: true},
	})
	m = updated.(Model)

	updated, _ = m.Update(doctorSummaryMsg{summary: DoctorSummary{Total: 12, OK: 12}})
	m = updated.(Model)

	updated, _ = m.Update(probeResultsMsg{
		at: time.Now(),
		results: []ProbeResult{
			{Name: "baidu", LatencyMs: 24, OK: true},
			{Name: "github", LatencyMs: 118, OK: true},
			{Name: "google", LatencyMs: 146, OK: true},
			{Name: "youtube", LatencyMs: 184, OK: true},
		},
	})
	m = updated.(Model)

	wideOut := m.View()
	for _, want := range []string{"v0.2.0", "v1.19.2", "Online (rule)", "SysProxy: ON", "上传 ▲", "下载 ▼", "峰值 1.0 KB/s", "峰值 2.0 MB/s", "活动连接: 1", "流量总计", "github.com:443", "baidu", "youtube", iconTraffic, iconConns, iconTotals, iconProc, iconLatency} {
		if !strings.Contains(wideOut, want) {
			t.Fatalf("wide view missing %q\n%s", want, wideOut)
		}
	}
	// Header, top row, and bottom row must share exact same outer width (100).
	lines := strings.Split(wideOut, "\n")
	headerW := lipgloss.Width(lines[0])
	topRowW := lipgloss.Width(lines[3])
	botRowW := lipgloss.Width(lines[17])
	if headerW != 100 || topRowW != 100 || botRowW != 100 {
		t.Fatalf("row widths mismatched: header=%d top=%d bot=%d", headerW, topRowW, botRowW)
	}

	// Traffic and connections cards must match height in wide mode, and remain constant for 0 vs 1 conns.
	hTraffic := strings.Count(m.renderTrafficCard(30, 12), "\n")
	hConns1 := strings.Count(m.renderConnsCard(62, 12), "\n")
	m.snap.TopConns = nil
	hConns0 := strings.Count(m.renderConnsCard(62, 12), "\n")
	if hTraffic != hConns1 || hConns0 != hConns1 {
		t.Fatalf("top row card heights mismatched: traffic=%d conns1=%d conns0=%d", hTraffic, hConns1, hConns0)
	}

	// Narrow terminal layout (<= 80 cols)
	updated, _ = m.Update(tea.WindowSizeMsg{Width: 72, Height: 30})
	m = updated.(Model)
	narrowOut := m.View()
	if !strings.Contains(narrowOut, "clashctl v0.2.0") || !strings.Contains(narrowOut, "youtube") {
		t.Fatalf("narrow view missing expected content:\n%s", narrowOut)
	}

	// Offline transition
	updated, _ = m.Update(fastMetricsMsg{now: time.Now(), coreOnline: false})
	m = updated.(Model)
	if !strings.Contains(m.View(), "Offline") {
		t.Fatalf("expected Offline indicator when core is down")
	}
}
