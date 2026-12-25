package controller

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/predicate"

	geassv1alpha1 "github.com/degoke/geass/api/v1alpha1"
	"github.com/degoke/geass/pkg/platform"
)

const (
	// nodeReserveJobLabel, on a Job, names the server it turns the memory reserve on on.
	nodeReserveJobLabel = "geass.dev/memory-reserve"
	// nodeReserveImage is the image K3s itself uses for its volume helper, so most servers have it.
	nodeReserveImage = "rancher/mirrored-library-busybox:1.37.0"

	nodeReserveJobDeadline = 5 * time.Minute
	// nodeReserveSettle is how long the server has, after the Job, to be back and offer less memory. The script takes up
	// to about four minutes when it has to undo the change.
	nodeReserveSettle = 6 * time.Minute
	// nodeReserveRetry is how long a server that could not take the reserve now is left alone.
	nodeReserveRetry = time.Hour

	nodeReserveRecheck = 15 * time.Second
	nodeReserveWait    = 2 * time.Minute
	nodeReserveIdle    = 30 * time.Minute
)

// GeassNodeReserveReconciler turns the memory reserve (platform.NodeReserveFor) on on workers that joined without it. The
// setting is in a file on the server and is read when K3s starts, and a server that a customer connected with a command
// can be reached only through its own cluster. So a short privileged Job writes the file and has systemd restart the agent.
//
// It is as careful as a K3s upgrade: one server at a time, and none while a server is not ready or a replicated volume lacks
// a copy. A server whose pods would not fit in what is left is not touched, because its kubelet would refuse some of them;
// the reason goes on the node, for the dashboard. Control plane servers are left to the installer.
type GeassNodeReserveReconciler struct {
	client.Client
	// now is the clock; tests replace it.
	now func() time.Time
}

// +kubebuilder:rbac:groups="",resources=nodes,verbs=get;list;watch;patch
// +kubebuilder:rbac:groups="",resources=pods,verbs=get;list;watch
// +kubebuilder:rbac:groups=batch,resources=jobs,verbs=get;list;watch;create;delete

func (r *GeassNodeReserveReconciler) clock() time.Time {
	if r.now != nil {
		return r.now()
	}
	return time.Now()
}

func (r *GeassNodeReserveReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	var cluster geassv1alpha1.GeassCluster
	if err := r.Get(ctx, req.NamespacedName, &cluster); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if !cluster.DeletionTimestamp.IsZero() {
		return ctrl.Result{}, nil
	}
	var nodeList corev1.NodeList
	if err := r.List(ctx, &nodeList); err != nil {
		return ctrl.Result{}, err
	}
	nodes := nodeList.Items
	slices.SortFunc(nodes, func(a, b corev1.Node) int { return strings.Compare(a.Name, b.Name) })

	resting, busy, err := r.followJobs(ctx, nodes)
	if err != nil {
		return ctrl.Result{}, err
	}
	if busy {
		return ctrl.Result{RequeueAfter: nodeReserveRecheck}, nil
	}

	var pods corev1.PodList
	if err := r.List(ctx, &pods); err != nil {
		return ctrl.Result{}, err
	}
	var next *corev1.Node
	for i := range nodes {
		node := &nodes[i]
		if platform.HasNodeReserve(node) {
			if err := r.annotate(ctx, node, "", false); err != nil {
				return ctrl.Result{}, err
			}
			continue
		}
		if !reservableNode(node) || resting[node.Name] || node.Annotations[platform.AnnotationNodeReserveTried] == platform.NodeReserveVersion {
			continue
		}
		if reason := platform.NodeReserveShortfall(node, pods.Items); reason != "" {
			if err := r.annotate(ctx, node, reason, false); err != nil {
				return ctrl.Result{}, err
			}
			continue
		}
		if next == nil {
			next = node
		}
	}
	if next == nil {
		return ctrl.Result{RequeueAfter: nodeReserveIdle}, nil
	}

	if upgrade := cluster.Status.K3s.Upgrade; upgrade != nil && upgrade.CurrentNode != "" {
		return ctrl.Result{RequeueAfter: nodeReserveWait}, nil
	}
	for i := range nodes {
		if !nodeReady(&nodes[i]) {
			return ctrl.Result{RequeueAfter: nodeReserveWait}, nil
		}
	}
	degraded, err := (&GeassK3sUpgradeReconciler{Client: r.Client}).degradedVolumes(ctx)
	if err != nil {
		return ctrl.Result{}, err
	}
	if len(degraded) > 0 {
		return ctrl.Result{RequeueAfter: nodeReserveWait}, nil
	}

	if err := r.Create(ctx, nodeReserveJob(next.Name)); err != nil && !apierrors.IsAlreadyExists(err) {
		return ctrl.Result{}, err
	}
	logf.FromContext(ctx).Info("Started turning on the memory reserve", "node", next.Name)
	return ctrl.Result{RequeueAfter: nodeReserveRecheck}, nil
}

// reservableNode is a worker that runs K3s and that nobody is taking out of the cluster.
func reservableNode(node *corev1.Node) bool {
	_, controlPlane := node.Labels[controlPlaneLabel]
	return !controlPlane && node.DeletionTimestamp.IsZero() && !node.Spec.Unschedulable &&
		strings.Contains(node.Status.NodeInfo.KubeletVersion, "+k3s")
}

// followJobs looks after the Jobs that were started. busy says that one is at work, or that its server is coming back.
// resting are the servers to leave alone for now.
func (r *GeassNodeReserveReconciler) followJobs(ctx context.Context, nodes []corev1.Node) (resting map[string]bool, busy bool, err error) {
	var jobs batchv1.JobList
	if err := r.List(ctx, &jobs, client.InNamespace(platform.SystemNamespace), client.HasLabels{nodeReserveJobLabel}); err != nil {
		return nil, false, err
	}
	resting = map[string]bool{}
	for i := range jobs.Items {
		job := &jobs.Items[i]
		if !job.DeletionTimestamp.IsZero() {
			busy = true
			continue
		}
		name := job.Spec.Template.Spec.NodeName
		at := slices.IndexFunc(nodes, func(n corev1.Node) bool { return n.Name == name })
		if at < 0 {
			if err := r.deleteJob(ctx, job); err != nil {
				return nil, false, err
			}
			continue
		}
		node := &nodes[at]
		finished, failed := reserveJobFinished(job)
		switch {
		case finished.IsZero():
			busy = true
		case failed:
			resting[name] = true
			if r.clock().Sub(finished) > nodeReserveRetry {
				if err := r.deleteJob(ctx, job); err != nil {
					return nil, false, err
				}
				continue
			}
			reason, final, err := r.jobFailure(ctx, job)
			if err != nil {
				return nil, false, err
			}
			if err := r.annotate(ctx, node, reason, final); err != nil {
				return nil, false, err
			}
		case platform.HasNodeReserve(node) && nodeReady(node):
			logf.FromContext(ctx).Info("Turned on the memory reserve", "node", name)
			if err := r.deleteJob(ctx, job); err != nil {
				return nil, false, err
			}
		case r.clock().Sub(finished) < nodeReserveSettle:
			busy = true
		default:
			if err := r.annotate(ctx, node, "K3s did not start with it, so it was turned off again", true); err != nil {
				return nil, false, err
			}
			if err := r.deleteJob(ctx, job); err != nil {
				return nil, false, err
			}
		}
	}
	return resting, busy, nil
}

func reserveJobFinished(job *batchv1.Job) (at time.Time, failed bool) {
	for _, condition := range job.Status.Conditions {
		if condition.Status != corev1.ConditionTrue {
			continue
		}
		switch condition.Type {
		case batchv1.JobComplete:
			return condition.LastTransitionTime.Time, false
		case batchv1.JobFailed:
			return condition.LastTransitionTime.Time, true
		}
	}
	return time.Time{}, false
}

// jobFailure says why the Job changed nothing on its server, and whether another try is pointless.
func (r *GeassNodeReserveReconciler) jobFailure(ctx context.Context, job *batchv1.Job) (reason string, final bool, err error) {
	var pods corev1.PodList
	if err := r.List(ctx, &pods, client.InNamespace(job.Namespace), client.MatchingLabels{batchv1.JobNameLabel: job.Name}); err != nil {
		return "", false, err
	}
	for i := range pods.Items {
		for _, status := range pods.Items[i].Status.ContainerStatuses {
			ended := status.State.Terminated
			if ended == nil || ended.ExitCode == 0 {
				continue
			}
			message := strings.TrimSpace(ended.Message)
			if message == "" {
				message = fmt.Sprintf("the change stopped with code %d", ended.ExitCode)
			}
			return message, ended.ExitCode != platform.NodeReserveExitBusy, nil
		}
	}
	return "the change could not run on this server", false, nil
}

// annotate records on the node why it has no reserve, or with an empty reason that it has one.
func (r *GeassNodeReserveReconciler) annotate(ctx context.Context, node *corev1.Node, reason string, final bool) error {
	tried := ""
	if final {
		tried = platform.NodeReserveVersion
	}
	if node.Annotations[platform.AnnotationNodeReserveOff] == reason && node.Annotations[platform.AnnotationNodeReserveTried] == tried {
		return nil
	}
	base := node.DeepCopy()
	if node.Annotations == nil {
		node.Annotations = map[string]string{}
	}
	for key, value := range map[string]string{platform.AnnotationNodeReserveOff: reason, platform.AnnotationNodeReserveTried: tried} {
		if value == "" {
			delete(node.Annotations, key)
		} else {
			node.Annotations[key] = value
		}
	}
	return client.IgnoreNotFound(r.Patch(ctx, node, client.MergeFrom(base)))
}

func (r *GeassNodeReserveReconciler) deleteJob(ctx context.Context, job *batchv1.Job) error {
	return client.IgnoreNotFound(r.Delete(ctx, job, client.PropagationPolicy(metav1.DeletePropagationBackground)))
}

// nodeReserveJobName is short whatever the server is called: a Job's name goes into a label of its pods.
func nodeReserveJobName(node string) string {
	sum := sha256.Sum256([]byte(node))
	return "geass-memory-reserve-" + hex.EncodeToString(sum[:5])
}

func nodeReserveJob(node string) *batchv1.Job {
	labels := map[string]string{nodeReserveJobLabel: valueTrue, "app.kubernetes.io/managed-by": "geass"}
	return &batchv1.Job{
		ObjectMeta: metav1.ObjectMeta{Name: nodeReserveJobName(node), Namespace: platform.SystemNamespace, Labels: labels},
		Spec: batchv1.JobSpec{
			BackoffLimit:          ptrInt32(0),
			ActiveDeadlineSeconds: pointerTo(int64(nodeReserveJobDeadline.Seconds())),
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: labels},
				Spec: corev1.PodSpec{
					NodeName:                     node,
					HostPID:                      true,
					RestartPolicy:                corev1.RestartPolicyNever,
					AutomountServiceAccountToken: pointerTo(false),
					Tolerations:                  []corev1.Toleration{{Operator: corev1.TolerationOpExists}},
					Containers: []corev1.Container{{
						Name:  "reserve",
						Image: nodeReserveImage,
						Command: []string{"nsenter", "-t", "1", "-m", "-u", "-i", "-n", "-p", "--",
							"sh", "-c", platform.ApplyNodeReserveScript("k3s-agent", true)},
						SecurityContext:          &corev1.SecurityContext{Privileged: pointerTo(true)},
						TerminationMessagePolicy: corev1.TerminationMessageFallbackToLogsOnError,
						Resources: corev1.ResourceRequirements{
							Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("10m"), corev1.ResourceMemory: resource.MustParse("16Mi")},
							Limits:   corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("64Mi")},
						},
					}},
				},
			},
		},
	}
}

func (r *GeassNodeReserveReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&geassv1alpha1.GeassCluster{}, builder.WithPredicates(predicate.GenerationChangedPredicate{})).
		Named("geassnodereserve").
		Complete(r)
}
