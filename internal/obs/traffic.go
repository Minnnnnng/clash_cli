package obs

import (
	"context"
	"fmt"
	"io"

	"clashctl/internal/mihomo"
	"clashctl/internal/ui"
)

// TrafficSnapshot captures a single bandwidth sample and cumulative totals.
type TrafficSnapshot struct {
	UpBps         int64 `json:"up_bps"`
	DownBps       int64 `json:"down_bps"`
	UploadTotal   int64 `json:"upload_total"`
	DownloadTotal int64 `json:"download_total"`
	hasTotals     bool
}

// FetchTrafficSnapshot reads a single bandwidth sample from /traffic and
// enriches it with cumulative upload/download totals from /connections.
func FetchTrafficSnapshot(ctx context.Context, client mihomo.Client) (*TrafficSnapshot, error) {
	streamCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	events, errs := client.Traffic(streamCtx)
	var first mihomo.TrafficEvent
	gotEvent := false

	for !gotEvent && (events != nil || errs != nil) {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case err, ok := <-errs:
			if !ok {
				errs = nil
				continue
			}
			if err != nil {
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				return nil, err
			}
		case ev, ok := <-events:
			if !ok {
				events = nil
				continue
			}
			first = ev
			gotEvent = true
			cancel()
		}
	}

	if !gotEvent {
		return nil, fmt.Errorf("traffic stream closed without events")
	}

	snap := &TrafficSnapshot{
		UpBps:   first.Up,
		DownBps: first.Down,
	}
	if conns, err := client.Connections(ctx); err == nil && conns != nil {
		snap.UploadTotal = conns.UploadTotal
		snap.DownloadTotal = conns.DownloadTotal
		snap.hasTotals = true
	}
	return snap, nil
}

// ShowTraffic prints either a single bandwidth snapshot with cumulative totals (watch=false)
// or a continuous live UP/DOWN rate stream until ctx is cancelled (watch=true).
func ShowTraffic(ctx context.Context, client mihomo.Client, watch bool, out io.Writer, style *ui.Style) error {
	if !watch {
		return showTrafficSnapshot(ctx, client, out, style)
	}
	return streamTraffic(ctx, client, out, style)
}

func showTrafficSnapshot(ctx context.Context, client mihomo.Client, out io.Writer, style *ui.Style) error {
	snap, err := FetchTrafficSnapshot(ctx, client)
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return err
	}

	upRate := FormatRate(snap.UpBps)
	downRate := FormatRate(snap.DownBps)
	fmt.Fprintf(out, "%s %s  %s %s\n", style.Cyan("UP:"), upRate, style.Green("DOWN:"), downRate)

	if snap.hasTotals {
		fmt.Fprintf(
			out,
			"%s %s  %s %s\n",
			style.Dim("Total UP:"),
			FormatBytes(snap.UploadTotal),
			style.Dim("Total DOWN:"),
			FormatBytes(snap.DownloadTotal),
		)
	}
	return nil
}

func streamTraffic(ctx context.Context, client mihomo.Client, out io.Writer, style *ui.Style) error {
	events, errs := client.Traffic(ctx)

	for events != nil || errs != nil {
		select {
		case <-ctx.Done():
			return nil
		case err, ok := <-errs:
			if !ok {
				errs = nil
				continue
			}
			if err != nil {
				if ctx.Err() != nil {
					return nil
				}
				return err
			}
		case ev, ok := <-events:
			if !ok {
				events = nil
				continue
			}
			fmt.Fprintf(
				out,
				"%s %s  %s %s\n",
				style.Cyan("UP:"),
				FormatRate(ev.Up),
				style.Green("DOWN:"),
				FormatRate(ev.Down),
			)
		}
	}
	return nil
}
