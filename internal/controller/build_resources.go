package controller

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	geassv1alpha1 "github.com/degoke/geass/api/v1alpha1"
	"github.com/degoke/geass/pkg/platform"
)

const (
	// buildOutOfMemory begins the failure reason of a build that was stopped for the memory it used.
	buildOutOfMemory = "The build ran out of memory"
	// buildQueueRecheck is how often a build that waits for others looks again.
	buildQueueRecheck = 10 * time.Second
	// buildCreatedMemory is how long a Job that was made is counted before the cache shows it.
	buildCreatedMemory = 30 * time.Second
	// exitCodeKilled is how a container ends that the kernel stopped for memory.
	exitCodeKilled = 137
)

// buildsStarted remembers the build Jobs made a moment ago, which the cache may not show yet.
type buildsStarted struct {
	mu   sync.Mutex
	jobs map[client.ObjectKey]startedBuild
}

type startedBuild struct {
	at  time.Time
	job *batchv1.Job
}

func (b *buildsStarted) add(job *batchv1.Job) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.jobs == nil {
		b.jobs = map[client.ObjectKey]startedBuild{}
	}
	b.jobs[client.ObjectKeyFromObject(job)] = startedBuild{at: time.Now(), job: job}
}

// unseen are the Jobs that are not among the listed ones.
func (b *buildsStarted) unseen(listed map[client.ObjectKey]bool) []*batchv1.Job {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []*batchv1.Job
	for key, started := range b.jobs {
		if listed[key] || time.Since(started.at) > buildCreatedMemory {
			delete(b.jobs, key)
			continue
		}
		out = append(out, started.job)
	}
	return out
}

// setBuildResources gives the containers of a build's Job what they may use.
func setBuildResources(job *batchv1.Job, resources corev1.ResourceRequirements) {
	pod := &job.Spec.Template.Spec
	for i := range pod.InitContainers {
		pod.InitContainers[i].Resources = *resources.DeepCopy()
	}
	for i := range pod.Containers {
		pod.Containers[i].Resources = *resources.DeepCopy()
	}
	// A build that needs more memory than it may use needs it on every try.
	job.Spec.PodFailurePolicy = &batchv1.PodFailurePolicy{Rules: []batchv1.PodFailurePolicyRule{{
		Action:      batchv1.PodFailurePolicyActionFailJob,
		OnExitCodes: &batchv1.PodFailurePolicyOnExitCodesRequirement{Operator: batchv1.PodFailurePolicyOnExitCodesOpIn, Values: []int32{exitCodeKilled}},
	}}}
}

// runningBuildJobs are the Jobs of all builds that have not ended, those that were made a moment ago included.
func (r *GeassBuildReconciler) runningBuildJobs(ctx context.Context) ([]*batchv1.Job, error) {
	var jobs batchv1.JobList
	if err := r.List(ctx, &jobs); err != nil {
		return nil, err
	}
	listed := map[client.ObjectKey]bool{}
	var running []*batchv1.Job
	for i := range jobs.Items {
		listed[client.ObjectKeyFromObject(&jobs.Items[i])] = true
		if isRunningBuild(&jobs.Items[i]) {
			running = append(running, &jobs.Items[i])
		}
	}
	return append(running, r.started.unseen(listed)...), nil
}

// limitBuild gives a build on the built-in runner what it may use, and says whether it has to wait: for the builds of the
// servers it may run on, or for those of the whole cluster.
func (r *GeassBuildReconciler) limitBuild(ctx context.Context, job *batchv1.Job, placement platform.Placement) (wait bool, err error) {
	var nodes corev1.NodeList
	if err := r.List(ctx, &nodes); err != nil {
		return false, err
	}
	resources, atOnce := platform.BuildResources(nodes.Items, placement)
	setBuildResources(job, resources)
	running, err := r.runningBuildJobs(ctx)
	if err != nil {
		return false, err
	}
	here, builtIn, onServers := 0, 0, 0
	for _, other := range running {
		if other.Spec.Template.Spec.Containers[0].Name != kanikoContainerName {
			continue
		}
		onServers++
		if other.Labels[platform.LabelBuildRunner] != "" {
			continue
		}
		builtIn++
		if samePlacement(&other.Spec.Template.Spec, &job.Spec.Template.Spec) {
			here++
		}
	}
	_, everywhere := platform.BuildResources(nodes.Items, platform.Placement{})
	return here >= atOnce || builtIn >= max(everywhere, atOnce) || onServers >= platform.MaxBuildsAtOnce, nil
}

func isRunningBuild(job *batchv1.Job) bool {
	containers := job.Spec.Template.Spec.Containers
	if len(containers) != 1 || !job.DeletionTimestamp.IsZero() ||
		(containers[0].Name != kanikoContainerName && job.Labels[platform.LabelBuildRunner] == "") {
		return false
	}
	for _, condition := range job.Status.Conditions {
		if condition.Status == corev1.ConditionTrue && (condition.Type == batchv1.JobComplete || condition.Type == batchv1.JobFailed) {
			return false
		}
	}
	return true
}

func samePlacement(a, b *corev1.PodSpec) bool {
	return equality.Semantic.DeepEqual(a.NodeSelector, b.NodeSelector) && equality.Semantic.DeepEqual(a.Affinity, b.Affinity)
}

// recordBuildQueued says on the build what it waits for, or stops saying it.
func (r *GeassBuildReconciler) recordBuildQueued(ctx context.Context, build *geassv1alpha1.GeassBuild, wait buildWait) error {
	if wait.message == platform.BuildWaitsFor(build) {
		return nil
	}
	latest := &geassv1alpha1.GeassBuild{}
	if err := r.Get(ctx, client.ObjectKeyFromObject(build), latest); err != nil {
		return err
	}
	if _, err := platform.PatchStatus(ctx, r.Client, latest, func() {
		if wait.waits() {
			latest.Status.Conditions = platform.SetCondition(latest.Status.Conditions, platform.ConditionBuildQueued,
				metav1.ConditionTrue, wait.reason, wait.message)
		} else {
			meta.RemoveStatusCondition(&latest.Status.Conditions, platform.ConditionBuildQueued)
		}
	}); err != nil {
		return err
	}
	build.Status.Conditions = latest.Status.Conditions
	return nil
}

func buildTimedOut(minutes int32) error {
	return fmt.Errorf("the build did not finish in %d minutes, which is the limit of its build runner", minutes)
}

// buildFailure says why a build's Job failed. Memory is the reason that the log does not show, because the build is
// stopped before it can write anything.
func (r *GeassBuildReconciler) buildFailure(ctx context.Context, build *geassv1alpha1.GeassBuild, job *batchv1.Job) error {
	generic := errors.New(kanikoJobFailedReason)
	if slices.ContainsFunc(job.Status.Conditions, func(c batchv1.JobCondition) bool {
		return c.Type == batchv1.JobFailed && c.Reason == batchv1.JobReasonDeadlineExceeded
	}) && job.Spec.ActiveDeadlineSeconds != nil {
		return buildTimedOut(int32(*job.Spec.ActiveDeadlineSeconds / 60))
	}
	if r.Kube == nil {
		return generic
	}
	pods, err := r.Kube.CoreV1().Pods(jobNamespaceOf(build)).List(ctx, metav1.ListOptions{LabelSelector: "job-name=" + job.Name})
	if err != nil {
		return generic
	}
	for i := range pods.Items {
		pod := &pods.Items[i]
		if job.UID != "" && !metav1.IsControlledBy(pod, job) {
			continue
		}
		if pod.Status.Reason == "Evicted" && strings.Contains(pod.Status.Message, string(corev1.ResourceMemory)) {
			return fmt.Errorf("%s: its server had too little free memory. Build again later, or add a larger server", buildOutOfMemory)
		}
		for _, status := range append(append([]corev1.ContainerStatus{}, pod.Status.InitContainerStatuses...), pod.Status.ContainerStatuses...) {
			if status.State.Terminated == nil {
				continue
			}
			if reason := remoteBuildFailure(build, status.State.Terminated.Message); reason != "" {
				return errors.New(reason)
			}
			if status.State.Terminated.Reason != "OOMKilled" {
				continue
			}
			limit := "its limit"
			for _, container := range append(append([]corev1.Container{}, pod.Spec.InitContainers...), pod.Spec.Containers...) {
				if memory := container.Resources.Limits.Memory(); container.Name == status.Name && !memory.IsZero() {
					limit = platform.DescribeMemory(memory.Value())
				}
			}
			return fmt.Errorf("%s: it may use up to %s here. Make the build use less memory, or add a larger server", buildOutOfMemory, limit)
		}
	}
	return generic
}
