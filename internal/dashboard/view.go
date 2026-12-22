package dashboard

import "strings"

var sparkBlocks = []rune{'▁', '▂', '▃', '▄', '▅', '▆', '▇', '█'}

// RenderBarChart renders a multi-row vertical block-character bar chart (top row first).
func RenderBarChart(samples []int64, width, height int) []string {
	if height <= 0 {
		height = 1
	}
	if width <= 0 {
		return make([]string, height)
	}

	vals := make([]int64, width)
	if len(samples) > 0 {
		start := 0
		if len(samples) > width {
			start = len(samples) - width
		}
		view := samples[start:]
		offset := width - len(view)
		copy(vals[offset:], view)
	}

	peak := peakValue(vals)
	rows := make([]string, height)
	levels := len(sparkBlocks)

	for r := 0; r < height; r++ {
		band := height - 1 - r
		var line strings.Builder
		for _, v := range vals {
			if peak <= 0 || v <= 0 {
				if band == 0 {
					line.WriteRune(sparkBlocks[0])
				} else {
					line.WriteByte(' ')
				}
				continue
			}
			scaled := float64(v) / float64(peak) * float64(height)
			cell := scaled - float64(band)
			switch {
			case cell >= 1.0:
				line.WriteRune(sparkBlocks[levels-1])
			case cell <= 0:
				if band == 0 {
					line.WriteRune(sparkBlocks[0])
				} else {
					line.WriteByte(' ')
				}
			default:
				idx := int(cell * float64(levels-1))
				if idx < 0 {
					idx = 0
				} else if idx >= levels {
					idx = levels - 1
				}
				line.WriteRune(sparkBlocks[idx])
			}
		}
		rows[r] = line.String()
	}
	return rows
}

// RenderSparkline renders a single-row vertical block-character trend chart for recent samples.
func RenderSparkline(samples []int64, width int) string {
	rows := RenderBarChart(samples, width, 1)
	if len(rows) == 0 {
		return ""
	}
	return rows[0]
}

func peakValue(vals []int64) int64 {
	var peak int64
	for _, v := range vals {
		if v > peak {
			peak = v
		}
	}
	return peak
}
