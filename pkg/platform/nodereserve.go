package platform

import (
	"fmt"
	"strings"

	corev1 "k8s.io/api/core/v1"
)

// Every server keeps some memory and CPU for its operating system and K3s. Without it the scheduler gives all of the
// machine to workloads, and a server whose workloads use what they were promised has nothing left for sshd, K3s or the
// kernel: it stops answering, and a restart starts the same workloads again.
//
// Two kubelet settings do it. system-reserved takes the memory out of what the server offers, and caps what all pods
// together can use at the rest. The cap is what protects the server, so system-reserved has to be what the system really
// uses: with less, the machine runs out before the pods reach their cap, and Linux then reads its own programs from the
// disk again and again and answers nobody. eviction-hard stops the pod that is furthest over its reservation when the pods
// or the machine are nearly out of memory. The kubelet looks every ten seconds, so a fast app reaches the cap first. K3s
// sets eviction-hard for the disks only, and the kubelet turns off each signal that the setting does not name, so on K3s
// nothing is stopped for memory unless it is named here.
//
// After it stopped a pod, the kubelet lets no pod start on the server for eviction-pressure-transition-period. The default
// is five minutes, which is how long a service of a customer with one server would be down.

const (
	// NodeReserveDropIn is the K3s configuration file the settings are in. K3s adds a "kubelet-arg+" of a drop-in to the
	// kubelet-arg of the main file.
	NodeReserveDropIn = "/etc/rancher/k3s/config.yaml.d/45-geass-reserve.yaml"

	// NodeReserveCPUMillis is the CPU a server keeps.
	NodeReserveCPUMillis = 100

	// AnnotationNodeReserveOff, on a node, says in words why the server keeps no memory for its system.
	AnnotationNodeReserveOff = "geass.dev/memory-reserve-off"
	// AnnotationNodeReserveTried, on a node, is the NodeReserveVersion that was tried and is not to be tried again.
	AnnotationNodeReserveTried = "geass.dev/memory-reserve-tried"
	// NodeReserveVersion changes when the settings or the script change in a way that is worth another try.
	NodeReserveVersion = "1"

	mebibyte = 1 << 20
)

// Exit codes of ApplyNodeReserveScript.
const (
	// NodeReserveExitOwnSettings is a server whose configuration already sets one of the two: somebody chose it.
	NodeReserveExitOwnSettings = 3
	// NodeReserveExitBusy is a server that uses too much memory now for the settings to be safe to turn on.
	NodeReserveExitBusy = 4
)

// NodeReserve is the memory a server keeps, in MiB.
type NodeReserve struct {
	// System is system-reserved.
	System int64
	// Eviction is the free memory below which a pod is stopped: a twentieth, from 100 MiB to 250 MiB.
	Eviction int64
}

// NodeReserveFor is what a server with this much memory keeps. A 4 GiB worker with 37 containers needs about 850 MiB for the
// system, K3s and the kernel: 550 MiB that cannot be freed, 200 MiB of programs that are read all the time, and 100 MiB that
// Linux keeps free. With 640 MiB, a slow leak took the server down or not, by when the kubelet looked. Bigger servers run
// more containers, and each has a process of containerd's. A control plane server also runs the API server and etcd.
func NodeReserveFor(memoryBytes int64, controlPlane bool) NodeReserve {
	mib := memoryBytes / mebibyte
	system := min(500+mib*3/32, 2560)
	if controlPlane {
		system += min(max(mib/8, 512), 2048)
	}
	return NodeReserve{System: system, Eviction: min(max(mib/20, 100), 250)}
}

func isControlPlaneNode(node *corev1.Node) bool {
	_, ok := node.Labels["node-role.kubernetes.io/control-plane"]
	return ok
}

// Bytes is how much less memory the server offers to pods.
func (r NodeReserve) Bytes() int64 { return (r.System + r.Eviction) * mebibyte }

// HasNodeReserve says whether the server already keeps at least what it should. The kubelet takes both settings out of
// what the node offers, so the node itself says it.
func HasNodeReserve(node *corev1.Node) bool {
	capacity := QuantityBytes(node.Status.Capacity[corev1.ResourceMemory])
	allocatable := QuantityBytes(node.Status.Allocatable[corev1.ResourceMemory])
	return capacity > 0 && allocatable > 0 && capacity-allocatable >= NodeReserveFor(capacity, isControlPlaneNode(node)).Bytes()
}

// NodeReserveShortfall says why the server cannot start to keep its reserve now, or "" when it can. A kubelet that starts
// admits its pods again, and refuses the ones that no longer fit, so what the pods reserve has to fit in what is left.
func NodeReserveShortfall(node *corev1.Node, pods []corev1.Pod) string {
	var cpu, memory int64
	for i := range pods {
		if pods[i].Spec.NodeName != node.Name || !podCounts(&pods[i]) {
			continue
		}
		podCPU, podMemory := PodRequests(&pods[i])
		cpu, memory = cpu+podCPU, memory+podMemory
	}
	capacity := QuantityBytes(node.Status.Capacity[corev1.ResourceMemory])
	reserve := NodeReserveFor(capacity, isControlPlaneNode(node)).Bytes()
	if over := memory - (capacity - reserve); over > 0 {
		return fmt.Sprintf("its workloads reserve %s more memory than would be left", DescribeMemory(over))
	}
	if over := cpu - (QuantityMillis(node.Status.Capacity[corev1.ResourceCPU]) - NodeReserveCPUMillis); over > 0 {
		return fmt.Sprintf("its workloads reserve %s CPU more than would be left", FormatCPUMillis(over))
	}
	return ""
}

// DescribeMemory is an amount of memory for a person to read, whatever the exact number is.
func DescribeMemory(bytes int64) string {
	if bytes >= 1<<30 {
		return strings.TrimSuffix(fmt.Sprintf("%.1f", float64(bytes)/(1<<30)), ".0") + " GiB"
	}
	return fmt.Sprintf("%d MiB", (bytes+mebibyte-1)/mebibyte)
}

// writeNodeReserve is the shell that sizes the reserve from the machine and writes the drop-in. The sizes are those of
// NodeReserveFor. It leaves a machine alone when its K3s configuration already sets one of the two.
const writeNodeReserve = `reserve_file=` + NodeReserveDropIn + `
reserve_mib=$(( $(awk '/^MemTotal:/ {print $2}' /proc/meminfo) / 1024 ))
reserve_clamp() { if [ "$1" -lt "$2" ]; then echo "$2"; elif [ "$1" -gt "$3" ]; then echo "$3"; else echo "$1"; fi; }
reserve_system=$(reserve_clamp $((500 + reserve_mib * 3 / 32)) 0 2560)
CONTROL_PLANE_SHAREreserve_eviction=$(reserve_clamp $((reserve_mib / 20)) 100 250)
reserve_own_settings() {
  for f in /etc/rancher/k3s/config.yaml /etc/rancher/k3s/config.yaml.d/*.yaml /etc/rancher/k3s/config.yaml.d/*.yml; do
    if [ "$f" != "$reserve_file" ] && grep -qsE 'system-reserved|eviction-hard' "$f"; then return 0; fi
  done
  return 1
}
reserve_write() {
  mkdir -p /etc/rancher/k3s/config.yaml.d
  cat > "$reserve_file" <<GEASS_RESERVE
# Written by Geass. Keeps memory for the operating system and K3s, so that workloads cannot use all of it.
kubelet-arg+:
KUBELET_LOG_ARGS
- system-reserved=cpu=RESERVE_CPUm,memory=${reserve_system}Mi
- eviction-hard=memory.available<${reserve_eviction}Mi,nodefs.available<5%,imagefs.available<5%
- eviction-pressure-transition-period=1m
GEASS_RESERVE
}
`

func nodeReserveShell(controlPlane bool) string {
	share := ""
	if controlPlane {
		share = "reserve_system=$((reserve_system + $(reserve_clamp $((reserve_mib / 8)) 512 2048)))\n"
	}
	logArgs := make([]string, 0, len(KubeletLogArgs))
	for _, arg := range KubeletLogArgs {
		logArgs = append(logArgs, "- "+arg)
	}
	return strings.NewReplacer("KUBELET_LOG_ARGS", strings.Join(logArgs, "\n"), "RESERVE_CPU", fmt.Sprint(NodeReserveCPUMillis),
		"CONTROL_PLANE_SHARE", share).
		Replace(writeNodeReserve)
}

// NewNodeReserveScript writes the settings on a machine that K3s is about to be installed on. On a machine that already
// has K3s it does nothing: the settings could turn away pods that run there, which ApplyNodeReserveScript checks first.
func NewNodeReserveScript(controlPlane bool) string {
	return "set -e\n" + nodeReserveShell(controlPlane) + `
for f in /etc/systemd/system/k3s.service /etc/systemd/system/k3s-agent.service /etc/init.d/k3s /etc/init.d/k3s-agent; do
  if [ -e "$f" ]; then exit 0; fi
done
if reserve_own_settings; then exit 0; fi
reserve_write
`
}

// ApplyNodeReserveScript turns the settings on on a server that is in the cluster, by restarting its K3s service (k3s or
// k3s-agent). Containers keep running through the restart. When the kubelet is not healthy within two minutes the file is
// removed and K3s is restarted without it.
//
// With detached, the restart is handed to systemd and begins ten seconds after the script ends: a pod that runs the script
// is gone by then, and does not have to live through it.
func ApplyNodeReserveScript(unit string, detached bool) string {
	restart := `healthy() {
  sleep 5
  i=0
  while [ "$i" -lt 60 ]; do
    if systemctl is-active --quiet ` + unit + ` &&
      { ! command -v curl >/dev/null 2>&1 || curl -fsS -m 2 http://127.0.0.1:10248/healthz >/dev/null 2>&1; }; then return 0; fi
    i=$((i + 1))
    sleep 2
  done
  return 1
}
systemctl restart --no-block ` + unit + `
if ! healthy; then
  rm -f ` + NodeReserveDropIn + `
  systemctl restart --no-block ` + unit + `
  echo "K3s did not start with the memory reserve, so it was turned off again" >&2
  exit 1
fi
`
	run := "sh -c " + shellQuote(restart) + "\n"
	if detached {
		run = "systemd-run --quiet --collect --unit=geass-memory-reserve --on-active=10s sh -c " + shellQuote(restart) + "\n"
	}
	return "set -e\n" + nodeReserveShell(unit == "k3s") + fmt.Sprintf(`
if ! command -v systemd-run >/dev/null 2>&1 || ! systemctl is-active --quiet %[1]s; then
  echo "%[1]s does not run as a systemd service" >&2
  exit 1
fi
if reserve_own_settings; then
  echo "its K3s configuration already sets what it keeps" >&2
  exit %[2]d
fi
available=$(( $(awk '/^MemAvailable:/ {print $2}' /proc/meminfo) / 1024 ))
if [ "$available" -lt $((reserve_eviction + 100)) ]; then
  echo "only $available MiB of its memory is free now" >&2
  exit %[3]d
fi
for pods in /sys/fs/cgroup/kubepods.slice /sys/fs/cgroup/kubepods; do
  [ -r "$pods/memory.stat" ] || continue
  used=$(( $(awk '$1 == "anon" {print $2}' "$pods/memory.stat") / 1048576 ))
  if [ "$used" -gt $(( (reserve_mib - reserve_system) * 95 / 100 )) ]; then
    echo "its workloads use $used MiB of memory now, which is more than they could then use" >&2
    exit %[3]d
  fi
done
reserve_write
`, unit, NodeReserveExitOwnSettings, NodeReserveExitBusy) + run
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
