package servernet

import (
	"slices"
	"strings"
	"time"
)

// brokenAfter is how long two servers cannot reach each other before it is a problem. A new server tries its addresses
// first.
const brokenAfter = 3 * time.Minute

// Unreachable are the pairs of servers that cannot reach each other, from the reports of the servers in names.
func Unreachable(reports map[string]Report, names []string, now time.Time) [][2]string {
	var out [][2]string
	for name, report := range reports {
		if !slices.Contains(names, name) || now.Sub(report.At) > 2*ReportEvery {
			continue
		}
		for _, peer := range report.Peers {
			if peer.Connected || now.Sub(peer.Since) < brokenAfter || !slices.Contains(names, peer.Name) {
				continue
			}
			pair := [2]string{min(name, peer.Name), max(name, peer.Name)}
			if !slices.Contains(out, pair) {
				out = append(out, pair)
			}
		}
	}
	slices.SortFunc(out, func(a, b [2]string) int { return strings.Compare(a[0]+" "+a[1], b[0]+" "+b[1]) })
	return out
}
