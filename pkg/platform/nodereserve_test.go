package platform

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/yaml"
)

func reserveNode(cpu, memory, allocatableMemory string) *corev1.Node {
	return &corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: "n"}, Status: corev1.NodeStatus{
		Capacity:    corev1.ResourceList{corev1.ResourceCPU: resource.MustParse(cpu), corev1.ResourceMemory: resource.MustParse(memory)},
		Allocatable: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse(cpu), corev1.ResourceMemory: resource.MustParse(allocatableMemory)},
	}}
}

func reservePod(node, cpu, memory string) corev1.Pod {
	return corev1.Pod{Spec: corev1.PodSpec{NodeName: node, Containers: []corev1.Container{{Resources: corev1.ResourceRequirements{
		Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse(cpu), corev1.ResourceMemory: resource.MustParse(memory)}}}}}}
}

func TestAServerKeepsWhatItsSystemUses(t *testing.T) {
	for mib, want := range map[int64]struct{ worker, controlPlane NodeReserve }{
		2048:  {NodeReserve{System: 692, Eviction: 102}, NodeReserve{System: 1204, Eviction: 102}},
		4096:  {NodeReserve{System: 884, Eviction: 204}, NodeReserve{System: 1396, Eviction: 204}},
		8192:  {NodeReserve{System: 1268, Eviction: 250}, NodeReserve{System: 2292, Eviction: 250}},
		65536: {NodeReserve{System: 2560, Eviction: 250}, NodeReserve{System: 4608, Eviction: 250}},
	} {
		require.Equal(t, want.worker, NodeReserveFor(mib<<20, false), "%d MiB", mib)
		require.Equal(t, want.controlPlane, NodeReserveFor(mib<<20, true), "%d MiB", mib)
	}
	// What was measured on servers under load. With less than this kept, the machine runs out before its pods reach their cap.
	require.Greater(t, NodeReserveFor(3832<<20, false).System, int64(850))
	require.Greater(t, NodeReserveFor(7816<<20, true).System, int64(1590))
}

func TestTheNodeItselfSaysWhetherItKeepsMemory(t *testing.T) {
	require.False(t, HasNodeReserve(reserveNode("2", "2048Mi", "2048Mi")))
	require.False(t, HasNodeReserve(reserveNode("2", "2048Mi", "1948Mi")), "the kubelet's own 100Mi is not enough")
	require.False(t, HasNodeReserve(reserveNode("2", "2048Mi", "1400Mi")), "less than what it should keep")
	require.True(t, HasNodeReserve(reserveNode("2", "2048Mi", "1254Mi")))
	server := reserveNode("2", "2048Mi", "1254Mi")
	server.Labels = map[string]string{"node-role.kubernetes.io/control-plane": "true"}
	require.False(t, HasNodeReserve(server), "a control plane server keeps more")
	require.False(t, HasNodeReserve(&corev1.Node{}), "a node that has not reported yet")
}

func TestAServerWhoseWorkloadsWouldNotFitIsNotGivenTheReserve(t *testing.T) {
	node := reserveNode("2", "2048Mi", "2048Mi")
	require.Empty(t, NodeReserveShortfall(node, []corev1.Pod{reservePod("n", "1", "1200Mi"), reservePod("other", "2", "2Gi")}))
	require.Contains(t, NodeReserveShortfall(node, []corev1.Pod{reservePod("n", "1", "1300Mi")}), "more memory than would be left")
	require.Contains(t, NodeReserveShortfall(node, []corev1.Pod{reservePod("n", "1950m", "1Gi")}), "CPU more than would be left")

	finished := reservePod("n", "2", "2Gi")
	finished.Status.Phase = corev1.PodSucceeded
	require.Empty(t, NodeReserveShortfall(node, []corev1.Pod{finished}))
}

// runReserve runs a script with /etc and /proc/meminfo in a directory of the test's, and returns that directory.
func runReserve(t *testing.T, script string, memoryMiB int64, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	write := func(name, content string) {
		path := filepath.Join(root, name)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
	}
	write("proc/meminfo", "MemTotal:       "+strconv.FormatInt(memoryMiB*1024, 10)+" kB\nMemAvailable:   1000000 kB\n")
	for name, content := range files {
		write(name, content)
	}
	script = strings.NewReplacer("/etc/", root+"/etc/", "/proc/meminfo", root+"/proc/meminfo").Replace(script)
	out, err := exec.Command("sh", "-c", script).CombinedOutput()
	require.NoError(t, err, string(out))
	return root
}

func TestTheScriptWritesTheSizesThatTheOperatorExpects(t *testing.T) {
	for _, mib := range []int64{1024, 1987, 3911, 7900, 64000, -1987, -7900, -64000} {
		controlPlane := mib < 0
		mib = max(mib, -mib)
		root := runReserve(t, NewNodeReserveScript(controlPlane), mib, nil)
		raw, err := os.ReadFile(filepath.Join(root, NodeReserveDropIn))
		require.NoError(t, err)
		var config map[string][]string
		require.NoError(t, yaml.Unmarshal(raw, &config), string(raw))
		want := NodeReserveFor(mib<<20, controlPlane)
		require.Equal(t, append(append([]string{}, KubeletLogArgs...),
			"system-reserved=cpu=100m,memory="+strconv.FormatInt(want.System, 10)+"Mi",
			"eviction-hard=memory.available<"+strconv.FormatInt(want.Eviction, 10)+"Mi,nodefs.available<5%,imagefs.available<5%",
			"eviction-pressure-transition-period=1m",
		), config["kubelet-arg+"], "a plain kubelet-arg would replace what the main file sets")
	}
}

func TestTheScriptLeavesAServerThatRunsK3sOrHasItsOwnSettings(t *testing.T) {
	for name, files := range map[string]map[string]string{
		"runs K3s":        {"etc/systemd/system/k3s-agent.service": ""},
		"its own config":  {"etc/rancher/k3s/config.yaml": "kubelet-arg:\n- system-reserved=memory=2Gi\n"},
		"its own drop-in": {"etc/rancher/k3s/config.yaml.d/10-mine.yaml": "kubelet-arg+:\n- eviction-hard=memory.available<1Gi\n"},
	} {
		root := runReserve(t, NewNodeReserveScript(false), 2048, files)
		require.NoFileExists(t, filepath.Join(root, NodeReserveDropIn), name)
	}
}

func TestTheScriptsAreValidShell(t *testing.T) {
	for _, script := range []string{NewNodeReserveScript(false), NewNodeReserveScript(true), ApplyNodeReserveScript("k3s", false), ApplyNodeReserveScript("k3s-agent", true)} {
		out, err := exec.Command("sh", "-n", "-c", script).CombinedOutput()
		require.NoError(t, err, string(out))
	}
}

func TestSystemdPassesTheRestartScriptOnUnchanged(t *testing.T) {
	_, restart, ok := strings.Cut(ApplyNodeReserveScript("k3s-agent", true), "systemd-run ")
	require.True(t, ok)
	require.NotContains(t, restart, "${", "systemd puts its own variables in the place of these")
	require.NotContains(t, restart, "%")
}

func TestMemoryIsDescribedForAPerson(t *testing.T) {
	for bytes, want := range map[int64]string{1: "1 MiB", 300 << 20: "300 MiB", 2 << 30: "2 GiB", 1717986919: "1.6 GiB"} {
		require.Equal(t, want, DescribeMemory(bytes))
	}
}
