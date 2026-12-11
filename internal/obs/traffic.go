package obs

import (
	"context"
	"fmt"
	"io"

	"clashctl/internal/mihomo"
	"clashctl/internal/ui"
)

// ShowTraffic prints either a single bandwidth snapshot with cumulative totals (watch=false)
// or a continuous live UP/DOWN rate stream until ctx is cancelled (watch=true).
func ShowTraffic(ctx context.Context, client mihomo.Client, watch bool, out io.Writer, style *ui.Style) error {
	if !watch {
		return showTrafficSnapshot(ctx, client, out, style)
	}
	return streamTraffic(ctx, client, out, style)
}

func showTrafficSnapshot(ctx context.Context, client mihomo.Client, out io.Writer, style *ui.Style) error {
	streamCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	events, errs := client.Traffic(streamCtx)
	var first mihomo.TrafficEvent
	gotEvent := false

	for !gotEvent && (events != nil || errs != nil) {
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
			first = ev
			gotEvent = true
			cancel()
		}
	}

	if !gotEvent {
		return fmt.Errorf("traffic stream closed without events")
	}

	upRate := FormatRate(first.Up)
	downRate := FormatRate(first.Down)
	fmt.Fprintf(out, "%s %s  %s %s\n", style.Cyan("UP:"), upRate, style.Green("DOWN:"), downRate)

	if conns, err := client.Connections(ctx); err == nil && conns != nil {
		fmt.Fprintf(
			out,
			"%s %s  %s %s\n",
			style.Dim("Total UP:"),
			FormatBytes(conns.UploadTotal),
			style.Dim("Total DOWN:"),
			FormatBytes(conns.DownloadTotal),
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
