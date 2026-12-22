package obs

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"net"
	"slices"
	"strings"
	"time"

	"clashctl/internal/mihomo"
	"clashctl/internal/ui"
)

const defaultWatchInterval = time.Second

// FilterConnections returns connections matching optional network ("tcp"|"udp") and substring filter.
func FilterConnections(conns []mihomo.Connection, network, filter string) []mihomo.Connection {
	netFilter := strings.ToLower(strings.TrimSpace(network))
	kw := strings.ToLower(strings.TrimSpace(filter))
	if netFilter == "" && kw == "" {
		return conns
	}
	out := make([]mihomo.Connection, 0, len(conns))
	for _, c := range conns {
		if netFilter != "" && netFilter != "all" && !strings.EqualFold(c.Metadata.Network, netFilter) {
			continue
		}
		if kw != "" {
			host := strings.ToLower(c.Metadata.Host)
			ip := strings.ToLower(c.Metadata.DestinationIP)
			rule := strings.ToLower(c.Rule + " " + c.RulePayload)
			chain := strings.ToLower(strings.Join(c.Chains, " "))
			if !strings.Contains(host, kw) && !strings.Contains(ip, kw) && !strings.Contains(rule, kw) && !strings.Contains(chain, kw) {
				continue
			}
		}
		out = append(out, c)
	}
	return out
}

// SortConnections returns a sorted copy of conns without mutating the caller's slice.
// Supported sortBy values are "traffic" (upload+download descending, default),
// "time" (oldest Start timestamp first), and "host" (destination host or IP ascending).
func SortConnections(conns []mihomo.Connection, sortBy string) []mihomo.Connection {
	if len(conns) == 0 {
		return []mihomo.Connection{}
	}
	out := slices.Clone(conns)
	mode := strings.ToLower(strings.TrimSpace(sortBy))

	slices.SortStableFunc(out, func(a, b mihomo.Connection) int {
		switch mode {
		case "time":
			if c := compareConnTime(a.Start, b.Start); c != 0 {
				return c
			}
			return cmp.Compare(a.ID, b.ID)
		case "host":
			ha := strings.ToLower(connectionHost(a))
			hb := strings.ToLower(connectionHost(b))
			if c := cmp.Compare(ha, hb); c != 0 {
				return c
			}
			if c := cmp.Compare(connectionDest(a), connectionDest(b)); c != 0 {
				return c
			}
			return cmp.Compare(a.ID, b.ID)
		default: // "traffic"
			ta := a.Upload + a.Download
			tb := b.Upload + b.Download
			if c := cmp.Compare(tb, ta); c != 0 {
				return c
			}
			return cmp.Compare(a.ID, b.ID)
		}
	})
	return out
}

// RenderConnections formats active connections as an aligned table followed by a summary footer.
func RenderConnections(w io.Writer, resp *mihomo.ConnectionsResponse, sortBy string, wide bool, now time.Time, style *ui.Style) {
	if resp == nil {
		resp = &mihomo.ConnectionsResponse{}
	}
	sorted := SortConnections(resp.Connections, sortBy)

	if len(sorted) == 0 {
		fmt.Fprintln(w, style.Dim("No active connections."))
	} else {
		cols := []tableColumn{
			{header: "ID"},
			{header: "DESTINATION"},
			{header: "CHAIN"},
			{header: "UPLOAD", rightAlign: true},
			{header: "DOWNLOAD", rightAlign: true},
			{header: "AGE", rightAlign: true},
		}

		rows := make([][]tableCell, 0, len(sorted))
		for _, c := range sorted {
			idText := c.ID
			if !wide && len(idText) > 8 {
				idText = idText[:8]
			}
			dest := connectionDest(c)
			chain := strings.Join(c.Chains, " -> ")
			if chain == "" {
				chain = "-"
			}
			up := FormatBytes(c.Upload)
			down := FormatBytes(c.Download)
			age := FormatDuration(c.Start, now)

			rows = append(rows, []tableCell{
				{plain: idText, colored: style.Dim(idText)},
				{plain: dest},
				{plain: chain},
				{plain: up, colored: style.Cyan(up)},
				{plain: down, colored: style.Green(down)},
				{plain: age, colored: style.Dim(age)},
			})
		}
		writeAlignedTable(w, cols, rows, style)
	}

	fmt.Fprintf(
		w,
		"\nConnections: %d  Upload: %s  Download: %s\n",
		len(sorted),
		FormatBytes(resp.UploadTotal),
		FormatBytes(resp.DownloadTotal),
	)
}

// WatchConnections immediately fetches and renders connections, then polls on interval
// (default 1s) until ctx is cancelled.
func WatchConnections(ctx context.Context, client mihomo.Client, interval time.Duration, sortBy string, wide bool, out io.Writer, style *ui.Style) error {
	if interval <= 0 {
		interval = defaultWatchInterval
	}

	renderOnce := func(clear bool) error {
		resp, err := client.Connections(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return fmt.Errorf("fetch connections: %w", err)
		}
		if clear {
			if style.ColorEnabled() {
				fmt.Fprint(out, "\x1b[H\x1b[2J")
			} else {
				fmt.Fprintln(out)
			}
		}
		RenderConnections(out, resp, sortBy, wide, time.Now(), style)
		return nil
	}

	if err := renderOnce(false); err != nil {
		return err
	}

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			if err := renderOnce(true); err != nil {
				return err
			}
		}
	}
}

// KillConnections closes connections matching either all=true, an ID/unique prefix,
// or a domain/destination IP substring, returning the number of closed connections.
func KillConnections(ctx context.Context, client mihomo.Client, id, domain string, all bool) (int, error) {
	if all {
		count := 0
		if resp, err := client.Connections(ctx); err == nil && resp != nil {
			count = len(resp.Connections)
		}
		if err := client.DeleteAllConnections(ctx); err != nil {
			return 0, fmt.Errorf("delete all connections: %w", err)
		}
		return count, nil
	}

	if id != "" {
		return killConnectionByID(ctx, client, id)
	}

	if domain != "" {
		return killConnectionsByDomain(ctx, client, domain)
	}

	return 0, fmt.Errorf("must specify a connection ID, domain filter, or --all")
}

func killConnectionByID(ctx context.Context, client mihomo.Client, id string) (int, error) {
	resp, err := client.Connections(ctx)
	if err != nil && ctx.Err() != nil {
		return 0, ctx.Err()
	}

	targetID := id
	if err == nil && resp != nil {
		var prefixMatches []string
		exactFound := false
		lowerID := strings.ToLower(id)
		for _, c := range resp.Connections {
			if c.ID == id {
				exactFound = true
				targetID = c.ID
				break
			}
			if strings.HasPrefix(strings.ToLower(c.ID), lowerID) {
				prefixMatches = append(prefixMatches, c.ID)
			}
		}
		if !exactFound {
			if len(prefixMatches) > 1 {
				return 0, fmt.Errorf("ambiguous connection ID prefix %q matches %d connections", id, len(prefixMatches))
			}
			if len(prefixMatches) == 1 {
				targetID = prefixMatches[0]
			}
		}
	}

	if err := client.DeleteConnection(ctx, targetID); err != nil {
		return 0, fmt.Errorf("delete connection %s: %w", targetID, err)
	}
	return 1, nil
}

func killConnectionsByDomain(ctx context.Context, client mihomo.Client, domain string) (int, error) {
	resp, err := client.Connections(ctx)
	if err != nil {
		return 0, fmt.Errorf("list connections: %w", err)
	}
	needle := strings.ToLower(strings.TrimSpace(domain))
	killed := 0
	for _, c := range resp.Connections {
		host := strings.ToLower(c.Metadata.Host)
		dstIP := strings.ToLower(c.Metadata.DestinationIP)
		if (host != "" && strings.Contains(host, needle)) || (dstIP != "" && strings.Contains(dstIP, needle)) {
			if err := client.DeleteConnection(ctx, c.ID); err != nil {
				return killed, fmt.Errorf("delete connection %s: %w", c.ID, err)
			}
			killed++
		}
	}
	return killed, nil
}

func compareConnTime(a, b string) int {
	ta, errA := time.Parse(time.RFC3339Nano, strings.TrimSpace(a))
	tb, errB := time.Parse(time.RFC3339Nano, strings.TrimSpace(b))
	switch {
	case errA == nil && errB == nil:
		return ta.Compare(tb)
	case errA == nil:
		return -1
	case errB == nil:
		return 1
	default:
		return cmp.Compare(a, b)
	}
}

func connectionHost(c mihomo.Connection) string {
	if c.Metadata.Host != "" {
		return c.Metadata.Host
	}
	return c.Metadata.DestinationIP
}

func connectionDest(c mihomo.Connection) string {
	host := connectionHost(c)
	port := c.Metadata.DestinationPort
	if host == "" && port == "" {
		return "-"
	}
	if port == "" {
		return host
	}
	if strings.Contains(host, ":") {
		return net.JoinHostPort(host, port)
	}
	return host + ":" + port
}
