package platform

import (
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
)

func TestABuildMayUseHalfOfTheLargestServer(t *testing.T) {
	for name, tt := range map[string]struct {
		nodes       []corev1.Node
		memory, cpu string
		atOnce      int
	}{
		"no server is known":  {nil, "1Gi", "1", 1},
		"a small server":      {[]corev1.Node{*reserveNode("1", "2Gi", "1700Mi")}, "1Gi", "1", 1},
		"a middle server":     {[]corev1.Node{*reserveNode("4", "4Gi", "4Gi")}, "2Gi", "2", 1},
		"a large server":      {[]corev1.Node{*reserveNode("16", "32Gi", "32Gi")}, "4Gi", "4", 4},
		"each server has one": {[]corev1.Node{*reserveNode("4", "8Gi", "8Gi"), *reserveNode("2", "2Gi", "2Gi")}, "4Gi", "2", 2},
		"never more than ten": {[]corev1.Node{*reserveNode("64", "256Gi", "256Gi")}, "4Gi", "4", 10},
	} {
		resources, atOnce := BuildResources(tt.nodes, Placement{})
		require.Equal(t, tt.memory, resources.Limits.Memory().String(), name)
		require.Equal(t, tt.cpu, resources.Limits.Cpu().String(), name)
		require.Equal(t, tt.atOnce, atOnce, name)
		require.Equal(t, "128Mi", resources.Requests.Memory().String(), name)
	}
}

func TestABuildIsSizedFromTheServersItMayRunOn(t *testing.T) {
	big := *reserveNode("8", "16Gi", "16Gi")
	big.Spec.Unschedulable = true
	resources, atOnce := BuildResources([]corev1.Node{big, *reserveNode("2", "3Gi", "3Gi")}, Placement{})
	require.Equal(t, int64(3<<29), resources.Limits.Memory().Value())
	require.Equal(t, 1, atOnce)
}
