package installer

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// reserveHost is a server with 4 GiB of memory that offers what it is told, and runs a pod that reserves this much.
func reserveHost(t *testing.T, allocatable, reserved string) *fakeHost {
	t.Helper()
	useThisNode(t, "server-1")
	f := &fakeHost{answer: func(c fakeCall) ([]byte, error) {
		switch command := c.String(); {
		case strings.Contains(command, "get node server-1"):
			return fmt.Appendf(nil, `{"metadata":{"name":"server-1","labels":{"node-role.kubernetes.io/control-plane":"true"}},"status":{"capacity":{"cpu":"2","memory":"4Gi"},"allocatable":{"cpu":"2","memory":%q}}}`, allocatable), nil
		case strings.Contains(command, "get pods"):
			return fmt.Appendf(nil, `{"items":[{"spec":{"nodeName":"server-1","containers":[{"name":"a","resources":{"requests":{"memory":%q}}}]}}]}`, reserved), nil
		}
		return nil, nil
	}}
	useHost(t, f)
	return f
}

func restartsK3s(f *fakeHost) bool {
	return slices.ContainsFunc(f.commands(), func(c string) bool { return strings.Contains(c, "systemctl restart --no-block k3s\n") })
}

func TestAnUpdateTurnsTheReserveOnWhereItFits(t *testing.T) {
	for name, tt := range map[string]struct {
		allocatable, reserved string
		restarts              bool
	}{
		"there is room":     {"4Gi", "1Gi", true},
		"it is too full":    {"4Gi", "3900Mi", false},
		"it has it":         {"2400Mi", "1Gi", false},
		"it has too little": {"3Gi", "1Gi", true},
	} {
		f := reserveHost(t, tt.allocatable, tt.reserved)
		require.NoError(t, (&TurnOnNodeMemoryReserve{}).Run(), name)
		require.Equal(t, tt.restarts, restartsK3s(f), name)
	}
}

func TestAServerThatJoinsIsGivenTheReserveBeforeK3sStarts(t *testing.T) {
	steps := JoinServerSteps(Options{})
	reserve := slices.IndexFunc(steps, func(s Step) bool { _, ok := s.(*NodeMemoryReserve); return ok })
	join := slices.IndexFunc(steps, func(s Step) bool { _, ok := s.(*K3sServerJoin); return ok })
	require.GreaterOrEqual(t, reserve, 0)
	require.Less(t, reserve, join)
}
