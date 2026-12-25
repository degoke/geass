package servernet

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestUnreachableNamesEachPairOnce(t *testing.T) {
	now := start.Add(time.Hour)
	down := func(names ...string) Report {
		r := Report{At: now}
		for _, name := range names {
			r.Peers = append(r.Peers, PeerState{Name: name, Since: start})
		}
		return r
	}
	names := []string{"a", "b", "c", "d"}
	require.Equal(t, [][2]string{{"a", "b"}, {"a", "c"}},
		Unreachable(map[string]Report{"b": down("a"), "a": down("b", "c", "gone"), "gone": down("d")}, names, now))

	stale := down("b")
	stale.At = now.Add(-time.Hour)
	fresh := Report{At: now, Peers: []PeerState{{Name: "b", Since: now.Add(-time.Minute)}, {Name: "c", Connected: true}}}
	require.Empty(t, Unreachable(map[string]Report{"a": fresh, "d": stale}, names, now))
}
