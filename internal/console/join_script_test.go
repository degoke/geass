package console

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/degoke/geass/pkg/platform"
)

func TestTheJoinCommandKeepsMemoryForTheSystemBeforeK3sStarts(t *testing.T) {
	script := joinScript("v1.36.5+k3s1", "https://c.example.com", "token", true, "198.51.100.4")
	reserve, install := strings.Index(script, platform.NodeReserveDropIn), strings.Index(script, "https://get.k3s.io")
	require.Positive(t, reserve)
	require.Less(t, reserve, install)
	out, err := exec.Command("sh", "-n", "-c", script).CombinedOutput()
	require.NoError(t, err, string(out))
}
