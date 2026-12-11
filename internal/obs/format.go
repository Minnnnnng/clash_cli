package obs

import (
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"clashctl/internal/ui"

	"github.com/mattn/go-runewidth"
)

var byteUnits = []string{"B", "KB", "MB", "GB", "TB"}

// FormatBytes formats a byte count into a human-readable string using B, KB, MB, GB, or TB.
func FormatBytes(n int64) string {
	if n < 0 {
		// Guard against math.MinInt64 negation overflow.
		if n == -1<<63 {
			return "-8388608.0 TB"
		}
		return "-" + FormatBytes(-n)
	}
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	val := float64(n)
	unitIdx := 0
	for val >= 1024 && unitIdx < len(byteUnits)-1 {
		val /= 1024
		unitIdx++
	}
	return fmt.Sprintf("%.1f %s", val, byteUnits[unitIdx])
}

// FormatRate formats a per-second byte rate as "<FormatBytes>/s".
func FormatRate(n int64) string {
	return FormatBytes(n) + "/s"
}

// FormatDuration parses an RFC3339 or RFC3339Nano timestamp and formats the elapsed
// duration relative to now (e.g. "12s", "3m45s", "2h10m"). Invalid timestamps return "-".
func FormatDuration(startRFC3339 string, now time.Time) string {
	s := strings.TrimSpace(startRFC3339)
	if s == "" {
		return "-"
	}
	start, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return "-"
	}
	d := now.Sub(start)
	if d < 0 {
		d = 0
	}
	secs := int64(d.Seconds())
	switch {
	case secs < 60:
		return strconv.FormatInt(secs, 10) + "s"
	case secs < 3600:
		return fmt.Sprintf("%dm%ds", secs/60, secs%60)
	default:
		return fmt.Sprintf("%dh%dm", secs/3600, (secs%3600)/60)
	}
}

type tableColumn struct {
	header     string
	rightAlign bool
}

type tableCell struct {
	plain   string
	colored string
}

// writeAlignedTable writes a header and rows with column widths measured on plain text
// so ANSI color escapes do not affect alignment.
func writeAlignedTable(w io.Writer, cols []tableColumn, rows [][]tableCell, style *ui.Style) {
	widths := make([]int, len(cols))
	for i, col := range cols {
		widths[i] = runewidth.StringWidth(col.header)
	}
	for _, row := range rows {
		for i := 0; i < len(cols) && i < len(row); i++ {
			if w := runewidth.StringWidth(row[i].plain); w > widths[i] {
				widths[i] = w
			}
		}
	}

	var hdr strings.Builder
	for i, col := range cols {
		text := formatTableCell(col.header, col.header, widths[i], col.rightAlign, i == len(cols)-1)
		hdr.WriteString(style.Bold(text))
		if i < len(cols)-1 {
			hdr.WriteString("  ")
		}
	}
	fmt.Fprintln(w, strings.TrimRight(hdr.String(), " "))

	for _, row := range rows {
		var line strings.Builder
		for i, col := range cols {
			var cell tableCell
			if i < len(row) {
				cell = row[i]
			}
			line.WriteString(formatTableCell(cell.plain, cell.colored, widths[i], col.rightAlign, i == len(cols)-1))
			if i < len(cols)-1 {
				line.WriteString("  ")
			}
		}
		fmt.Fprintln(w, line.String())
	}
}

func formatTableCell(plain, colored string, width int, rightAlign, isLast bool) string {
	if colored == "" {
		colored = plain
	}
	pad := width - runewidth.StringWidth(plain)
	if pad < 0 {
		pad = 0
	}
	if rightAlign {
		return strings.Repeat(" ", pad) + colored
	}
	if isLast {
		return colored
	}
	return colored + strings.Repeat(" ", pad)
}
