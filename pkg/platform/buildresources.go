package platform

import (
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	geassv1alpha1 "github.com/degoke/geass/api/v1alpha1"
)

const (
	// ConditionBuildQueued, on a build, says that it waits for other builds to finish.
	ConditionBuildQueued = "Queued"
	// BuildQueuedReason is the condition's reason, and BuildQueuedMessage what a person reads.
	BuildQueuedReason = "OtherBuildsRunning"
	// BuildWaitsForServerReason is the reason when no server of a runner can take the build.
	BuildWaitsForServerReason = "NoServer"
	BuildQueuedMessage        = "Waiting for another build to finish. The servers can run only a few builds at the same time"

	minBuildMemoryBytes = 1 << 30
	maxBuildMemoryBytes = 4 << 30
	minBuildCPUMillis   = 1000
	maxBuildCPUMillis   = 4000
	// MaxBuildsAtOnce bounds the builds of a cluster, however large its servers are.
	MaxBuildsAtOnce = 10
)

// BuildResources is what one build may use, and how many builds the nodes a placement allows may run at once.
//
// A build may use half of the largest server, from 1 to 4 GiB of memory and from 1 to 4 CPUs. It reserves very little, so
// that it starts on a server that is nearly full, and so that it, and not a service, is what is stopped when the server
// runs short. The builds of a server together may use half of its memory, and every server may run one.
func BuildResources(nodes []corev1.Node, placement Placement) (corev1.ResourceRequirements, int) {
	var cpu, memory int64
	var offered []int64
	for i := range nodes {
		if !placement.Eligible(&nodes[i]) {
			continue
		}
		nodeMemory := QuantityBytes(nodes[i].Status.Allocatable[corev1.ResourceMemory])
		offered = append(offered, nodeMemory)
		memory = max(memory, nodeMemory)
		cpu = max(cpu, QuantityMillis(nodes[i].Status.Allocatable[corev1.ResourceCPU]))
	}
	memory = min(max(memory/2, minBuildMemoryBytes), maxBuildMemoryBytes) / mebibyte * mebibyte
	cpu = min(max(cpu/2, minBuildCPUMillis), maxBuildCPUMillis)
	atOnce := 0
	for _, nodeMemory := range offered {
		atOnce += int(max(nodeMemory/2/memory, 1))
	}
	return corev1.ResourceRequirements{
		Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("100m"), corev1.ResourceMemory: resource.MustParse("128Mi")},
		Limits: corev1.ResourceList{
			corev1.ResourceCPU:    *resource.NewMilliQuantity(cpu, resource.DecimalSI),
			corev1.ResourceMemory: *resource.NewQuantity(memory, resource.BinarySI),
		},
	}, min(max(atOnce, 1), MaxBuildsAtOnce)
}

// BuildWaitsFor is what a build that has not started waits for on its runner, or empty.
func BuildWaitsFor(build *geassv1alpha1.GeassBuild) string {
	condition := meta.FindStatusCondition(build.Status.Conditions, ConditionBuildQueued)
	if condition == nil || condition.Status != metav1.ConditionTrue {
		return ""
	}
	return condition.Message
}
