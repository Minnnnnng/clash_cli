package dashboard

import (
	"strings"
	"testing"
	"time"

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

func TestRenderBarChartAndSparkline(t *testing.T) {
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
