package ui

import (
	"bytes"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/mattn/go-runewidth"
)

var ansiCSIRe = regexp.MustCompile(`\x1b\[[0-9;]*m`)

func stripANSI(s string) string {
	return ansiCSIRe.ReplaceAllString(s, "")
}

func TestNewStyleTTYAndNoColor(t *testing.T) {
	t.Setenv("NO_COLOR", "")

	var buf bytes.Buffer
	if st := NewStyle(&buf, false); st.ColorEnabled() {
		t.Fatal("expected ColorEnabled=false for bytes.Buffer")
	}

	tmp, err := os.CreateTemp(t.TempDir(), "ui-test-*")
	if err != nil {
		t.Fatalf("CreateTemp: %v", err)
	}
	defer tmp.Close()
	if st := NewStyle(tmp, false); st.ColorEnabled() {
		t.Fatal("expected ColorEnabled=false for regular file")
	}

	devNull, err := os.Open("/dev/null")
	if err != nil {
		t.Fatalf("open /dev/null: %v", err)
	}
	defer devNull.Close()

	if st := NewStyle(devNull, false); !st.ColorEnabled() {
		t.Fatal("expected ColorEnabled=true for char device when NO_COLOR unset and noColor=false")
	}
	if st := NewStyle(devNull, true); st.ColorEnabled() {
		t.Fatal("expected ColorEnabled=false when noColor=true")
	}

	t.Setenv("NO_COLOR", "1")
	if st := NewStyle(devNull, false); st.ColorEnabled() {
		t.Fatal("expected ColorEnabled=false when NO_COLOR is set")
	}
}

func TestSplitRate(t *testing.T) {
	tests := []struct {
		in       string
		wantDisp string
		wantRate string
	}{
		{"🇭🇰 香港 01-流量倍率:0.5", "🇭🇰 香港 01", "0.5"},
		{"🇺🇸 美国 02-流量倍率:2", "🇺🇸 美国 02", "2"},
		{"🇯🇵 日本 流量倍率:1.25", "🇯🇵 日本 ", "1.25"},
		{"🇸🇬 新加坡 01", "🇸🇬 新加坡 01", "-"},
		{"节点-流量倍率:abc", "节点-流量倍率:abc", "-"},
	}

	for _, tc := range tests {
		disp, rate := SplitRate(tc.in)
		if disp != tc.wantDisp || rate != tc.wantRate {
			t.Fatalf("SplitRate(%q) = (%q, %q), want (%q, %q)", tc.in, disp, rate, tc.wantDisp, tc.wantRate)
		}
	}
}

func TestPadWidthAndNameField(t *testing.T) {
	plain := NewStyle(&bytes.Buffer{}, true)
	colored := &Style{enabled: true}

	samples := []string{
		"HK-01",
		"🇭🇰 香港 01",
		"🇯🇵 日本东京节点 🚀",
	}
	for _, sample := range samples {
		p := PadWidth(sample, 34)
		if w := runewidth.StringWidth(p); w != 34 {
			t.Fatalf("PadWidth(%q, 34) width = %d, want 34", sample, w)
		}

		nfPlain := plain.NameField(sample, true, 34)
		if strings.Contains(nfPlain, "\x1b[") {
			t.Fatalf("expected no ANSI codes in plain NameField, got %q", nfPlain)
		}
		if w := runewidth.StringWidth(nfPlain); w != 34 {
			t.Fatalf("NameField(%q, true, 34) width = %d, want 34", sample, w)
		}
		if !strings.Contains(nfPlain, sample+"    ←") {
			t.Fatalf("NameField(%q, true, 34) = %q missing arrow", sample, nfPlain)
		}

		nfColor := colored.NameField(sample, true, 34)
		if !strings.Contains(nfColor, ansiRed+sample+ansiReset+"    "+ansiRed+"←"+ansiReset) {
			t.Fatalf("colored NameField(%q) = %q unexpected", sample, nfColor)
		}
		if w := runewidth.StringWidth(stripANSI(nfColor)); w != 34 {
			t.Fatalf("stripped colored NameField width = %d, want 34", w)
		}
	}

	// Overflowing names are truncated to fit, with an ellipsis appended.
	longName := strings.Repeat("中", 20) // width 40 > 34
	wantTrunc := runewidth.Truncate(longName, 34, "…")
	if got := PadWidth(Truncate(longName, 34), 34); runewidth.StringWidth(got) != 34 || !strings.Contains(got, "…") {
		t.Fatalf("PadWidth(Truncate overflow, 34) = %q (width %d), want width 34 containing ellipsis", got, runewidth.StringWidth(got))
	}
	if got := plain.NameField(longName, false, 34); runewidth.StringWidth(got) != 34 || !strings.Contains(got, "…") {
		t.Fatalf("NameField overflow = %q, want width 34 containing ellipsis", stripANSI(got))
	}
	if got := stripANSI(colored.NameField(longName, true, 34)); runewidth.StringWidth(got) != 34 || !strings.Contains(got, "←") {
		t.Fatalf("NameField overflow current = %q, want width 34 with arrow", got)
	}
	if got := Truncate(longName, 34); got != wantTrunc {
		t.Fatalf("Truncate(longName, 34) = %q, want %q", got, wantTrunc)
	}
	// Short strings are returned unchanged.
	if got := Truncate("HK-01", 34); got != "HK-01" {
		t.Fatalf("Truncate short = %q, want unchanged", got)
	}
	// CJK ellipsis: 16 CJK chars = width 32, +1 ellipsis = 33 <= 34.
	cjk := strings.Repeat("中", 16)
	if got := Truncate(cjk, 34); got != cjk {
		t.Fatalf("Truncate exact-width CJK = %q, want unchanged", got)
	}
	// A name needing truncation to fit cols-5 (arrow field) still yields a full-width row.
	arrowLong := strings.Repeat("a", 50)
	if got := stripANSI(colored.NameField(arrowLong, true, 34)); runewidth.StringWidth(got) != 34 {
		t.Fatalf("NameField arrow overflow width = %d, want 34", runewidth.StringWidth(got))
	}
}

func TestNodeNameWidth(t *testing.T) {
	var buf bytes.Buffer
	if got := NodeNameWidth(&buf); got != 34 {
		t.Fatalf("NodeNameWidth(non-tty) = %d, want fixed 34", got)
	}

	cases := []struct {
		cols int
		want int
	}{
		{80, 55},  // 80-24-1
		{120, 95}, // no 64 cap on wide terminals
		{40, 15},  // 40-24-1
		{32, 12},  // clamped min 12
		{20, 12},  // below floor
	}
	for _, tc := range cases {
		t.Setenv("COLUMNS", strconv.Itoa(tc.cols))
		if got := clampNameWidth(tc.cols); got != tc.want {
			t.Fatalf("clampNameWidth(%d) = %d, want %d", tc.cols, got, tc.want)
		}
	}
	t.Setenv("COLUMNS", "")

	// A full node table row built from the name width fits its assumed terminal width:
	// 4 (ID) + 2 + 5 (rate) + 2 + 7 (delay) + 2 + 1 (mark) + 1 + name = 24 + name.
	// Only terminals at least 24 + floor (12) + 1 = 37 columns wide can hold a no-wrap row.
	for _, tc := range cases {
		nameW := clampNameWidth(tc.cols)
		if tc.cols < nodeTablePrefixWidth+12+1 {
			continue
		}
		name := Truncate(strings.Repeat("中", 60), nameW)
		plain := NewStyle(&buf, true)
		line := fmt.Sprintf("%-4d  %s  %s  %s %s", 1, plain.ColorRate("1"), plain.ColorDelay("123ms"), ">", name)
		if w := runewidth.StringWidth(line); w > tc.cols {
			t.Fatalf("row width %d exceeds terminal %d: %q", w, tc.cols, line)
		}
	}
}

func TestFormatAndColorDelay(t *testing.T) {
	if got := FormatDelay(0, false); got != "-" {
		t.Fatalf("FormatDelay(0, false) = %q, want -", got)
	}
	if got := FormatDelay(0, true); got != "FAIL" {
		t.Fatalf("FormatDelay(0, true) = %q, want FAIL", got)
	}
	if got := FormatDelay(79, true); got != "79ms" {
		t.Fatalf("FormatDelay(79, true) = %q, want 79ms", got)
	}

	colored := &Style{enabled: true}
	plain := NewStyle(&bytes.Buffer{}, true)

	cases := []struct {
		in       string
		wantANSI string
		wantText string
	}{
		{"-", ansiDim, "-      "},
		{"FAIL", ansiRed, "FAIL   "},
		{"150ms", ansiGreen, "150ms  "},
		{"151ms", ansiYellow, "151ms  "},
		{"300ms", ansiYellow, "300ms  "},
		{"301ms", ansiRed, "301ms  "},
	}

	for _, tc := range cases {
		gotC := colored.ColorDelay(tc.in)
		if gotC != tc.wantANSI+tc.wantText+ansiReset {
			t.Fatalf("colored ColorDelay(%q) = %q, want %q", tc.in, gotC, tc.wantANSI+tc.wantText+ansiReset)
		}
		gotP := plain.ColorDelay(tc.in)
		if gotP != tc.wantText {
			t.Fatalf("plain ColorDelay(%q) = %q, want %q", tc.in, gotP, tc.wantText)
		}
	}
}

func TestColorRateAndTunAndHelpers(t *testing.T) {
	colored := &Style{enabled: true}
	plain := NewStyle(&bytes.Buffer{}, true)

	rateCases := []struct {
		in       string
		wantANSI string
		wantText string
	}{
		{"-", ansiDim, "-    "},
		{"0.5", ansiCyan, "0.5  "},
		{"1", "", "1    "},
		{"2", ansiYellow, "2    "},
		{"1.5", ansiYellow, "1.5  "},
	}
	for _, tc := range rateCases {
		gotC := colored.ColorRate(tc.in)
		wantC := tc.wantText
		if tc.wantANSI != "" {
			wantC = tc.wantANSI + tc.wantText + ansiReset
		}
		if gotC != wantC {
			t.Fatalf("colored ColorRate(%q) = %q, want %q", tc.in, gotC, wantC)
		}
		if gotP := plain.ColorRate(tc.in); gotP != tc.wantText {
			t.Fatalf("plain ColorRate(%q) = %q, want %q", tc.in, gotP, tc.wantText)
		}
	}

	if got := colored.ColorTun(true); got != ansiGreen+"on"+ansiReset {
		t.Fatalf("ColorTun(true) = %q", got)
	}
	if got := colored.ColorTun(false); got != ansiRed+"off"+ansiReset {
		t.Fatalf("ColorTun(false) = %q", got)
	}
	if got := plain.ColorTun(true); got != "on" {
		t.Fatalf("plain ColorTun(true) = %q", got)
	}
	if got := plain.ColorTun(false); got != "off" {
		t.Fatalf("plain ColorTun(false) = %q", got)
	}

	if colored.Bold("x") != ansiBold+"x"+ansiReset {
		t.Fatalf("Bold mismatch")
	}
	if plain.Green("x") != "x" || plain.Red("x") != "x" || plain.Yellow("x") != "x" ||
		plain.Cyan("x") != "x" || plain.Bold("x") != "x" || plain.Dim("x") != "x" {
		t.Fatalf("plain helpers must not add ANSI escapes")
	}
}
