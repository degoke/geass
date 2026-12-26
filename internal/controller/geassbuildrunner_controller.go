/*
Copyright 2026 Adegoke Adewoye. All rights reserved.
*/

package controller

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	geassv1alpha1 "github.com/degoke/geass/api/v1alpha1"
	"github.com/degoke/geass/pkg/githubapp"
	"github.com/degoke/geass/pkg/platform"
)

const (
	// labelRunnerTest, on a Job, names the runner that the Job tests.
	labelRunnerTest = "geass.dev/build-runner-test"
	// annotationRunnerTest says which test the Job is for, so that one of an older configuration is not read.
	annotationRunnerTest = "geass.dev/build-runner-test"
	// runnerTestMinutes is how long the test of a remote runner may take, the pull of its image included.
	runnerTestMinutes = 3
	// buildRunnerCheck is how often Geass looks again at what can change without the runner: its servers, and the
	// repositories that build on it.
	buildRunnerCheck = 5 * time.Minute

	reasonRunnerTestPassed = "TestPassed"
	reasonRunnerTestFailed = "TestFailed"
	reasonRunnerNotUsed    = "NotUsed"
)

// GeassBuildRunnerReconciler tests build runners: when one is made or changed, and when a person asks.
type GeassBuildRunnerReconciler struct {
	client.Client
	Scheme *runtime.Scheme
	Kube   kubernetes.Interface
	// HTTPClient reaches GitHub; nil uses a client of its own.
	HTTPClient *http.Client
}

// +kubebuilder:rbac:groups=geass.geass.dev,resources=geassbuildrunners,verbs=get;list;watch
// +kubebuilder:rbac:groups=geass.geass.dev,resources=geassbuildrunners/status,verbs=get;update;patch

// Reconcile tests the runner when there is a reason to, and records what the test found.
func (r *GeassBuildRunnerReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	runner := &geassv1alpha1.GeassBuildRunner{}
	if err := r.Get(ctx, req.NamespacedName, runner); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if !runner.DeletionTimestamp.IsZero() {
		return ctrl.Result{}, nil
	}
	switch runner.Spec.Type {
	case geassv1alpha1.BuildRunnerServers:
		return r.testServers(ctx, runner)
	case geassv1alpha1.BuildRunnerGitHubActions:
		return r.testRepositories(ctx, runner)
	default:
		return r.testRemote(ctx, runner)
	}
}

func testRequestOf(runner *geassv1alpha1.GeassBuildRunner) string {
	return runner.Annotations[platform.AnnotationTestBuildRunner]
}

func testIsDue(runner *geassv1alpha1.GeassBuildRunner) bool {
	return runner.Status.ObservedGeneration != runner.Generation || runner.Status.TestRequest != testRequestOf(runner)
}

// record writes the result of a test.
func (r *GeassBuildRunnerReconciler) record(ctx context.Context, runner *geassv1alpha1.GeassBuildRunner, status metav1.ConditionStatus, reason, message string, repositories []geassv1alpha1.GeassBuildRunnerRepository) error {
	latest := &geassv1alpha1.GeassBuildRunner{}
	if err := r.Get(ctx, client.ObjectKeyFromObject(runner), latest); err != nil {
		return client.IgnoreNotFound(err)
	}
	_, err := platform.PatchStatus(ctx, r.Client, latest, func() {
		latest.Status.Conditions = platform.SetCondition(latest.Status.Conditions, geassv1alpha1.ConditionBuildRunnerReady, status, reason, truncate(message, 1000))
		if testIsDue(runner) || latest.Status.TestedAt == nil {
			latest.Status.TestedAt = ptr(metav1.Now())
		}
		latest.Status.ObservedGeneration = runner.Generation
		latest.Status.TestRequest = testRequestOf(runner)
		latest.Status.Repositories = repositories
	})
	return err
}

// testServers looks for servers that carry the tags. The project's region and required tags are not known here: they
// narrow the servers further when a build starts, and the build says so.
func (r *GeassBuildRunnerReconciler) testServers(ctx context.Context, runner *geassv1alpha1.GeassBuildRunner) (ctrl.Result, error) {
	var nodes corev1.NodeList
	if err := r.List(ctx, &nodes); err != nil {
		return ctrl.Result{}, err
	}
	var pools geassv1alpha1.GeassNodePoolList
	if err := r.List(ctx, &pools, client.InNamespace(platform.SystemNamespace)); err != nil {
		return ctrl.Result{}, err
	}
	placement := platform.NewPlacement("", runner.Spec.Servers.Tags)
	placement.Ephemeral = true
	servers := platform.BuildOnServers(nodes.Items, pools.Items, runner.Spec.Servers, placement, nil)
	status, reason, message := metav1.ConditionTrue, reasonRunnerTestPassed, fmt.Sprintf("Runs up to %d builds at the same time", min(servers.AtOnce, platform.MaxBuildsAtOnce))
	if servers.AtOnce == 0 {
		status, reason, message = metav1.ConditionFalse, reasonRunnerTestFailed, "No server that is ready has the tags "+strings.Join(runner.Spec.Servers.Tags, ", ")
	}
	return ctrl.Result{RequeueAfter: buildRunnerCheck}, r.record(ctx, runner, status, reason, message, nil)
}

type runnerRepository struct {
	name       string
	connection corev1.LocalObjectReference
	namespace  string
}

// repositoriesOn are the repositories of the services that build on the runner.
func (r *GeassBuildRunnerReconciler) repositoriesOn(ctx context.Context, runner string) ([]runnerRepository, error) {
	var apps geassv1alpha1.GeassAppList
	if err := r.List(ctx, &apps, client.InNamespace(platform.SystemNamespace)); err != nil {
		return nil, err
	}
	var out []runnerRepository
	for i := range apps.Items {
		app := &apps.Items[i]
		if app.Spec.Source.Git == nil {
			continue
		}
		repository := githubapp.NormalizeRepository(app.Spec.Source.Git.Repository)
		if repository == "" || slices.ContainsFunc(out, func(known runnerRepository) bool { return known.name == repository }) {
			continue
		}
		selected, err := platform.ResolveBuildRunner(ctx, r.Client, app.Spec.Project, app.Spec.Build.Runner)
		if err != nil {
			if platform.IsBuildRunnerProblem(err) {
				continue
			}
			return nil, err
		}
		if selected.Name == runner {
			out = append(out, runnerRepository{repository, app.Spec.Source.Git.ConnectionRef, app.Namespace})
		}
	}
	slices.SortFunc(out, func(a, b runnerRepository) int { return strings.Compare(a.name, b.name) })
	return out[:min(len(out), 50)], nil
}

// testRepositories checks that each repository that builds on the runner has the workflow file and allows Geass to start
// it. It asks GitHub again only when a person asks, when the repositories changed, or for one that was not ready.
func (r *GeassBuildRunnerReconciler) testRepositories(ctx context.Context, runner *geassv1alpha1.GeassBuildRunner) (ctrl.Result, error) {
	repositories, err := r.repositoriesOn(ctx, runner.Name)
	if err != nil {
		return ctrl.Result{}, err
	}
	again := ctrl.Result{RequeueAfter: buildRunnerCheck}
	known := map[string]geassv1alpha1.GeassBuildRunnerRepository{}
	if !testIsDue(runner) {
		for _, repository := range runner.Status.Repositories {
			known[repository.Repository] = repository
		}
	}
	if len(repositories) == 0 {
		return again, r.record(ctx, runner, metav1.ConditionUnknown, reasonRunnerNotUsed, "No service builds on this runner yet", nil)
	}
	found := make([]geassv1alpha1.GeassBuildRunnerRepository, 0, len(repositories))
	var problems []string
	for _, repository := range repositories {
		result, ok := known[repository.name]
		if !ok || !result.Ready {
			result = r.testRepository(ctx, runner, repository)
		}
		if !result.Ready {
			problems = append(problems, repository.name+": "+result.Message)
		}
		found = append(found, result)
	}
	if len(problems) > 0 {
		return again, r.record(ctx, runner, metav1.ConditionFalse, reasonRunnerTestFailed, strings.Join(problems, ". "), found)
	}
	message := "1 repository is ready"
	if len(found) != 1 {
		message = fmt.Sprintf("%d repositories are ready", len(found))
	}
	return again, r.record(ctx, runner, metav1.ConditionTrue, reasonRunnerTestPassed, message, found)
}

func (r *GeassBuildRunnerReconciler) testRepository(ctx context.Context, runner *geassv1alpha1.GeassBuildRunner, repository runnerRepository) geassv1alpha1.GeassBuildRunnerRepository {
	result := geassv1alpha1.GeassBuildRunnerRepository{Repository: repository.name}
	refuse := func(err error) geassv1alpha1.GeassBuildRunnerRepository {
		result.Message = truncate(err.Error(), 300)
		return result
	}
	tokens := &githubapp.TokenResolver{Client: r.Client, HTTP: r.HTTPClient, Namespace: platform.SystemNamespace}
	actions, err := githubActionsFor(ctx, r.Client, tokens, r.HTTPClient, repository.connection, repository.namespace, repository.name)
	if err != nil {
		return refuse(err)
	}
	file := platform.GitHubWorkflowFile(runner)
	if result.DefaultBranch, err = actions.DefaultBranch(ctx); err != nil {
		return refuse(err)
	}
	exists, err := actions.HasFile(ctx, result.DefaultBranch, ".github/workflows/"+file)
	if err != nil {
		return refuse(err)
	}
	if !exists {
		result.MissingWorkflow = true
		return refuse(fmt.Errorf("add .github/workflows/%s to the branch %s", file, result.DefaultBranch))
	}
	if err := actions.MayStart(ctx, file); err != nil {
		return refuse(workflowProblem(err, repository.name, file))
	}
	result.Ready = true
	return result
}

func runnerTestName(runner *geassv1alpha1.GeassBuildRunner) string {
	return runner.Name + "-runner-test"
}

// testNamespace is where a runner is tested, which is where its builds run: the namespace of the organization it is for,
// so that the test reaches what a build would reach.
func (r *GeassBuildRunnerReconciler) testNamespace(ctx context.Context, runner *geassv1alpha1.GeassBuildRunner) (*geassv1alpha1.GeassOrganization, error) {
	if runner.Spec.Project == "" {
		return platform.OrganizationNamed(ctx, r.Client, runner.Spec.Org)
	}
	var project geassv1alpha1.GeassProject
	if err := r.Get(ctx, client.ObjectKey{Name: runner.Spec.Project, Namespace: platform.SystemNamespace}, &project); err != nil {
		return nil, client.IgnoreNotFound(err)
	}
	return platform.OrganizationOf(ctx, r.Client, &project)
}

// testRemote runs a Job that connects to a BuildKit server or to Depot. The operator does not connect itself: it is not
// on the network that the builds are on, and must not connect to an address that a customer gave.
func (r *GeassBuildRunnerReconciler) testRemote(ctx context.Context, runner *geassv1alpha1.GeassBuildRunner) (ctrl.Result, error) {
	org, err := r.testNamespace(ctx, runner)
	if err != nil {
		return ctrl.Result{}, err
	}
	namespace := platform.SystemNamespace
	if org != nil {
		namespace = platform.OrgBuildNamespace(org.Name)
	}
	// The copies of credentials that builds use are made and removed the same way here.
	builds := &GeassBuildReconciler{Client: r.Client, Scheme: r.Scheme, Kube: r.Kube}
	stand := &geassv1alpha1.GeassBuild{ObjectMeta: metav1.ObjectMeta{Name: runnerTestName(runner), Namespace: platform.SystemNamespace},
		Status: geassv1alpha1.GeassBuildStatus{JobNamespace: namespace}}

	want := fmt.Sprintf("%d/%s", runner.Generation, testRequestOf(runner))
	job := &batchv1.Job{}
	err = r.Get(ctx, client.ObjectKey{Name: runnerTestName(runner), Namespace: namespace}, job)
	switch {
	case err == nil && job.Annotations[annotationRunnerTest] != want:
		if err := r.Delete(ctx, job, client.PropagationPolicy(metav1.DeletePropagationBackground)); client.IgnoreNotFound(err) != nil {
			return ctrl.Result{}, err
		}
		return ctrl.Result{RequeueAfter: 2 * time.Second}, nil
	case err == nil:
		done := job.Status.Succeeded > 0 || job.Status.Failed > 0 || jobHasFailed(job)
		if !done {
			return ctrl.Result{RequeueAfter: buildQueueRecheck}, nil
		}
		status, reason, message := metav1.ConditionTrue, reasonRunnerTestPassed, "The runner answered"
		if job.Status.Succeeded == 0 {
			status, reason, message = metav1.ConditionFalse, reasonRunnerTestFailed, r.testOutput(ctx, job)
		}
		if err := r.record(ctx, runner, status, reason, message, nil); err != nil {
			return ctrl.Result{}, err
		}
		builds.removeBuildSecrets(ctx, stand)
		return ctrl.Result{}, client.IgnoreNotFound(r.Delete(ctx, job, client.PropagationPolicy(metav1.DeletePropagationBackground)))
	case !apierrors.IsNotFound(err):
		return ctrl.Result{}, err
	case !testIsDue(runner):
		return ctrl.Result{}, nil
	}

	job = runnerTestJob(runner, namespace, want)
	secret, keys := runnerSecret(runner)
	if org != nil {
		err := platform.ValidOrgBuildNamespace(org.Name)
		if err == nil {
			err = builds.ensureOrgBuildNamespace(ctx, org)
		}
		if err == nil {
			secret, err = builds.copyBuildSecret(ctx, stand, namespace, secret, stand.Name+"-runner", keys, corev1.SecretTypeOpaque)
		}
		if err != nil {
			return ctrl.Result{RequeueAfter: buildRunnerRecheck}, r.record(ctx, runner, metav1.ConditionFalse, reasonRunnerTestFailed, err.Error(), nil)
		}
		useRunnerSecret(&job.Spec.Template.Spec, secret)
	}
	if err := r.Create(ctx, job); err != nil && !apierrors.IsAlreadyExists(err) {
		return ctrl.Result{}, err
	}
	logf.FromContext(ctx).Info("Created Job to test a build runner", "runner", runner.Name, "namespace", namespace)
	return ctrl.Result{RequeueAfter: buildQueueRecheck}, nil
}

func runnerTestJob(runner *geassv1alpha1.GeassBuildRunner, namespace, want string) *batchv1.Job {
	container := corev1.Container{
		TerminationMessagePolicy: corev1.TerminationMessageFallbackToLogsOnError,
		Resources: corev1.ResourceRequirements{
			Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("50m"), corev1.ResourceMemory: resource.MustParse("64Mi")},
			Limits:   corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("500m"), corev1.ResourceMemory: resource.MustParse("256Mi")},
		},
	}
	container.Name = "test"
	pod := corev1.PodSpec{RestartPolicy: corev1.RestartPolicyNever, AutomountServiceAccountToken: pointerTo(false), Containers: []corev1.Container{container}}
	switch {
	case runner.Spec.BuildKit != nil:
		pod.Containers[0].Image = buildKitImage
		pod.Containers[0].Command = append(buildctlArgs(runner.Spec.BuildKit), "--timeout", "15", "debug", "workers")
		mountBuildKitCertificates(&pod, runner.Spec.BuildKit.SecretRef.Name)
	case runner.Spec.Depot != nil:
		pod.Containers[0].Image = depotImage
		pod.Containers[0].Command = []string{"depot", "list", "builds", "--project", runner.Spec.Depot.ProjectID, "--output", "json"}
		pod.Containers[0].Env = []corev1.EnvVar{depotToken(runner.Spec.Depot.SecretRef.Name)}
	}
	return &batchv1.Job{
		ObjectMeta: metav1.ObjectMeta{
			Name: runnerTestName(runner), Namespace: namespace,
			Labels:      map[string]string{platform.LabelManagedBy: platform.ManagedByValue, labelRunnerTest: runner.Name},
			Annotations: map[string]string{annotationRunnerTest: want},
		},
		Spec: batchv1.JobSpec{BackoffLimit: ptrInt32(0), ActiveDeadlineSeconds: pointerTo(int64(runnerTestMinutes * 60)),
			TTLSecondsAfterFinished: ptrInt32(kanikoJobTTL), Template: corev1.PodTemplateSpec{Spec: pod}},
	}
}

// testOutput is the last thing the test of a runner said.
func (r *GeassBuildRunnerReconciler) testOutput(ctx context.Context, job *batchv1.Job) string {
	const generic = "The test failed, and said nothing"
	if slices.ContainsFunc(job.Status.Conditions, func(c batchv1.JobCondition) bool { return c.Reason == batchv1.JobReasonDeadlineExceeded }) {
		return fmt.Sprintf("The test did not finish in %d minutes", runnerTestMinutes)
	}
	if r.Kube == nil {
		return generic
	}
	pods, err := r.Kube.CoreV1().Pods(job.Namespace).List(ctx, metav1.ListOptions{LabelSelector: "job-name=" + job.Name})
	if err != nil {
		return generic
	}
	for i := range pods.Items {
		for _, status := range pods.Items[i].Status.ContainerStatuses {
			if status.State.Terminated == nil || strings.TrimSpace(status.State.Terminated.Message) == "" {
				continue
			}
			lines := strings.Split(strings.TrimSpace(status.State.Terminated.Message), "\n")
			return truncate(lines[len(lines)-1], 500)
		}
	}
	return generic
}

// SetupWithManager sets up the controller with the Manager.
func (r *GeassBuildRunnerReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&geassv1alpha1.GeassBuildRunner{}).
		Watches(&batchv1.Job{}, handler.EnqueueRequestsFromMapFunc(func(_ context.Context, job client.Object) []reconcile.Request {
			name := job.GetLabels()[labelRunnerTest]
			if name == "" {
				return nil
			}
			return []reconcile.Request{{NamespacedName: client.ObjectKey{Name: name, Namespace: platform.SystemNamespace}}}
		})).
		Named("geassbuildrunner").
		Complete(r)
}
