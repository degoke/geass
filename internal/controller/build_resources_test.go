package controller

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
	"sigs.k8s.io/controller-runtime/pkg/client"

	geassv1alpha1 "github.com/degoke/geass/api/v1alpha1"
	"github.com/degoke/geass/pkg/platform"
)

func newBuild(name string) *geassv1alpha1.GeassBuild {
	return finishedBuild(name, geassv1alpha1.GeassBuildPending, func(b *geassv1alpha1.GeassBuild) {
		b.Spec.Repository, b.Spec.WaitForCI = "", false
		b.Status = geassv1alpha1.GeassBuildStatus{Phase: geassv1alpha1.GeassBuildPending}
	})
}

func buildJob(t *testing.T, c client.Client, name string) *batchv1.Job {
	t.Helper()
	var job batchv1.Job
	require.NoError(t, c.Get(context.Background(), client.ObjectKey{Namespace: platform.SystemNamespace, Name: name + "-kaniko"}, &job))
	return &job
}

func TestABuildIsLimitedToHalfOfItsServer(t *testing.T) {
	r, c, _ := buildTestReconciler(t, newBuild("one"), worker("a"))
	reconcileBuild(t, r, "one")

	job := buildJob(t, c, "one")
	pod := job.Spec.Template.Spec
	for _, container := range append(pod.InitContainers, pod.Containers...) {
		require.Equal(t, "2Gi", container.Resources.Limits.Memory().String(), container.Name)
		require.Equal(t, "1", container.Resources.Limits.Cpu().String(), container.Name)
		require.Equal(t, "128Mi", container.Resources.Requests.Memory().String(), container.Name)
	}
	require.Equal(t, batchv1.PodFailurePolicyActionFailJob, job.Spec.PodFailurePolicy.Rules[0].Action)
	require.Equal(t, corev1.RestartPolicyNever, pod.RestartPolicy, "which a failure policy needs")
}

func TestABuildWaitsForTheOneThatRuns(t *testing.T) {
	r, c, _ := buildTestReconciler(t, newBuild("one"), newBuild("two"), worker("a"))
	reconcileBuild(t, r, "one")

	require.Equal(t, buildQueueRecheck, reconcileBuild(t, r, "two").RequeueAfter)
	require.False(t, jobExists(t, c, "two-kaniko"))
	waiting := storedBuild(t, c, "two")
	require.Equal(t, geassv1alpha1.GeassBuildPending, waiting.Status.Phase)
	require.Empty(t, waiting.Status.FailureReason)
	require.Equal(t, platform.BuildQueuedMessage, platform.BuildWaitsFor(&waiting))

	first := buildJob(t, c, "one")
	first.Status.Conditions = []batchv1.JobCondition{{Type: batchv1.JobComplete, Status: corev1.ConditionTrue}}
	require.NoError(t, c.Status().Update(context.Background(), first))
	reconcileBuild(t, r, "two")
	require.True(t, jobExists(t, c, "two-kaniko"))
	started := storedBuild(t, c, "two")
	require.Empty(t, platform.BuildWaitsFor(&started))
}

func TestEachServerRunsABuild(t *testing.T) {
	r, c, _ := buildTestReconciler(t, newBuild("one"), newBuild("two"), newBuild("three"), worker("a"), worker("b"))
	for _, name := range []string{"one", "two", "three"} {
		reconcileBuild(t, r, name)
	}
	require.True(t, jobExists(t, c, "two-kaniko"))
	require.False(t, jobExists(t, c, "three-kaniko"))
}

func TestAJobTheCacheDoesNotShowYetIsCounted(t *testing.T) {
	var started buildsStarted
	job := buildJobNamed("one-kaniko", "")
	started.add(job)
	require.Len(t, started.unseen(nil), 1)
	require.Empty(t, started.unseen(map[client.ObjectKey]bool{client.ObjectKeyFromObject(job): true}))

	started.add(job)
	started.jobs[client.ObjectKeyFromObject(job)] = startedBuild{at: time.Now().Add(-time.Hour), job: job}
	require.Empty(t, started.unseen(nil))
}

func TestABuildThatRanOutOfMemorySaysSo(t *testing.T) {
	killed := func(change func(*corev1.Pod)) *corev1.Pod {
		pod := kanikoPod("p", "one-kaniko", "", corev1.PodFailed, 137, "")
		pod.Spec.Containers = []corev1.Container{{Name: kanikoContainerName, Resources: corev1.ResourceRequirements{
			Limits: corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("2Gi")}}}}
		change(&pod)
		return &pod
	}
	for name, tt := range map[string]struct {
		pod  *corev1.Pod
		want string
	}{
		"killed for its limit": {killed(func(p *corev1.Pod) { p.Status.ContainerStatuses[0].State.Terminated.Reason = "OOMKilled" }),
			"The build ran out of memory: it may use up to 2 GiB here. Make the build use less memory, or add a larger server"},
		"evicted": {killed(func(p *corev1.Pod) {
			p.Status.ContainerStatuses, p.Status.Reason, p.Status.Message = nil, "Evicted", "The node was low on resource: memory."
		}), "The build ran out of memory: its server had too little free memory. Build again later, or add a larger server"},
		"evicted for the disk": {killed(func(p *corev1.Pod) {
			p.Status.ContainerStatuses, p.Status.Reason, p.Status.Message = nil, "Evicted", "The node was low on resource: ephemeral-storage."
		}), kanikoJobFailedReason},
		"a Dockerfile that fails": {killed(func(p *corev1.Pod) { p.Status.ContainerStatuses[0].State.Terminated.ExitCode = 1 }), kanikoJobFailedReason},
	} {
		t.Run(name, func(t *testing.T) {
			r, c, _ := buildTestReconciler(t, newBuild("one"), worker("a"))
			reconcileBuild(t, r, "one")
			job := buildJob(t, c, "one")
			tt.pod.OwnerReferences = []metav1.OwnerReference{{Kind: "Job", Name: job.Name, UID: job.UID, Controller: new(true)}}
			r.Kube = fake.NewClientset(tt.pod)
			job.Status.Failed = 1
			require.NoError(t, c.Status().Update(context.Background(), job))
			reconcileBuild(t, r, "one")

			build := storedBuild(t, c, "one")
			require.Equal(t, geassv1alpha1.GeassBuildFailed, build.Status.Phase)
			require.Equal(t, tt.want, build.Status.FailureReason)
			build.Spec.Repository, build.Status.SourceRevision = "acme/api", "abc"
			state, _, _ := buildCommitStatus(&build)
			require.Equal(t, "failure", state, "GitHub is told that the code did not build, not that Geass failed")
		})
	}
}
