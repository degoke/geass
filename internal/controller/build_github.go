package controller

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/go-containerregistry/pkg/name"
	"github.com/google/go-containerregistry/pkg/v1/remote"
	"github.com/google/go-containerregistry/pkg/v1/remote/transport"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	geassv1alpha1 "github.com/degoke/geass/api/v1alpha1"
	"github.com/degoke/geass/pkg/githubapp"
	"github.com/degoke/geass/pkg/platform"
)

// A build on GitHub Actions is a run of a workflow in the service's own repository. Geass starts it, follows it, and
// reads the image it pushed from the registry. GitHub never connects to Geass, and never gets the registry login.

const (
	// githubRunRecheck is how often a run is looked at.
	githubRunRecheck = 15 * time.Second
	// buildRunnerRecheck is how soon a build tries again that needs a person to change something.
	buildRunnerRecheck = time.Minute
	// githubRunAppears is how long GitHub may take to list a run it accepted.
	githubRunAppears = 3 * time.Minute
	// githubRunsRemembered is how long the operator remembers a run it started, which is much longer than its cache
	// takes to show it.
	githubRunsRemembered = 10 * time.Minute
)

// githubRunsStarted remembers the runs started a moment ago. The status that records them may not be in the cache yet,
// or could not be written, and a second look must not start the workflow again.
type githubRunsStarted struct {
	mu   sync.Mutex
	runs map[string]startedRun
}

type startedRun struct {
	at  time.Time
	run githubapp.WorkflowRun
}

func (g *githubRunsStarted) add(request string, run githubapp.WorkflowRun) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.runs == nil {
		g.runs = map[string]startedRun{}
	}
	for key, started := range g.runs {
		if time.Since(started.at) > githubRunsRemembered {
			delete(g.runs, key)
		}
	}
	g.runs[request] = startedRun{at: time.Now(), run: run}
}

func (g *githubRunsStarted) get(request string) (*githubapp.WorkflowRun, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	started, ok := g.runs[request]
	return &started.run, ok
}

// onGitHub reports whether the build is a run of a GitHub Actions workflow, which has no Job.
func onGitHub(build *geassv1alpha1.GeassBuild) bool {
	return build.Status.Runner != nil && build.Status.Runner.Type == geassv1alpha1.BuildRunnerGitHubActions
}

// githubActions reaches the workflows of the build's repository, with the connection the service was made with.
func (r *GeassBuildReconciler) githubActions(ctx context.Context, build *geassv1alpha1.GeassBuild) (*githubapp.Actions, error) {
	if build.Spec.ConnectionRef == nil {
		return nil, errors.New("the service has no GitHub connection")
	}
	return githubActionsFor(ctx, r.Client, r.githubTokenResolver(), r.HTTPClient, *build.Spec.ConnectionRef, build.Namespace, build.Spec.Repository)
}

func githubActionsFor(ctx context.Context, c client.Reader, tokens *githubapp.TokenResolver, httpClient *http.Client, ref corev1.LocalObjectReference, namespace, repository string) (*githubapp.Actions, error) {
	connection := &geassv1alpha1.GeassGitHubConnection{}
	if err := c.Get(ctx, client.ObjectKey{Name: ref.Name, Namespace: namespace}, connection); err != nil {
		return nil, err
	}
	secret := &corev1.Secret{}
	if err := c.Get(ctx, client.ObjectKey{Name: connection.Spec.SecretRef.Name, Namespace: connection.Namespace}, secret); err != nil {
		return nil, err
	}
	token, err := tokens.ConnectionToken(ctx, secret)
	if err != nil {
		return nil, err
	}
	repo := githubapp.NormalizeRepository(repository)
	if repo == "" {
		return nil, fmt.Errorf("%q is not a GitHub repository", repository)
	}
	return &githubapp.Actions{HTTP: httpClient, Token: token, Repository: repo}, nil
}

// githubImage is the image a run pushes. Its tag is of the run alone, so an image that is there was pushed by the run.
func githubImage(build *geassv1alpha1.GeassBuild) string {
	return platform.ImageRepository(build.Spec.Registry) + ":geass-" + build.Status.Runner.RequestID
}

// workflowProblem says what a person has to do when GitHub refuses a request about a workflow, or returns err.
func workflowProblem(err error, repository, file string) error {
	switch {
	case githubapp.ActionsRefused(err, http.StatusForbidden):
		return errors.New("approve the Actions permission for the Geass GitHub App: " + err.Error())
	case githubapp.ActionsRefused(err, http.StatusNotFound):
		return fmt.Errorf("add .github/workflows/%s to the default branch of %s", file, repository)
	case githubapp.ActionsRefused(err, http.StatusUnprocessableEntity):
		return fmt.Errorf("replace .github/workflows/%s in %s with the file that Geass shows: %w", file, repository, err)
	}
	return err
}

// startGitHubRun starts the workflow for a build. The ID of the request is on the build before the run is started, and
// in the run's title, so a restart in between finds the run and does not start another.
func (r *GeassBuildReconciler) startGitHubRun(ctx context.Context, build *geassv1alpha1.GeassBuild, runner platform.BuildRunnerOf, arches []string) (ctrl.Result, error) {
	fail := func(err error) (ctrl.Result, error) {
		return ctrl.Result{RequeueAfter: buildRunnerRecheck}, r.updateStatus(ctx, build, geassv1alpha1.GeassBuildFailed, nil, err)
	}
	full, err := r.githubRunnerIsFull(ctx, build, runner)
	if err != nil {
		return ctrl.Result{}, err
	}
	wait := buildWait{}
	if full {
		wait = waitForRunner(runner.Name)
	}
	if err := r.recordBuildQueued(ctx, build, wait); err != nil {
		return ctrl.Result{}, err
	}
	if full {
		return ctrl.Result{RequeueAfter: buildQueueRecheck}, r.updateStatus(ctx, build, geassv1alpha1.GeassBuildPending, nil, nil)
	}
	run := build.Status.Runner
	if run.RequestID == "" {
		id := make([]byte, 8)
		if _, err := rand.Read(id); err != nil {
			return ctrl.Result{}, err
		}
		run.RequestID = hex.EncodeToString(id)
		if err := r.updateStatus(ctx, build, geassv1alpha1.GeassBuildPending, nil, nil); err != nil {
			return ctrl.Result{}, err
		}
	}
	started, known := r.runs.get(run.RequestID)
	if !known {
		if started, err = r.startOrFindRun(ctx, build, runner.Runner, arches); err != nil {
			return fail(err)
		}
	}
	if started.ID != 0 {
		run.ExternalID = strconv.FormatInt(started.ID, 10)
	}
	run.URL = started.URL
	now := metav1.Now()
	return ctrl.Result{RequeueAfter: githubRunRecheck}, r.updateStatus(ctx, build, geassv1alpha1.GeassBuildRunning, &now, nil)
}

func (r *GeassBuildReconciler) startOrFindRun(ctx context.Context, build *geassv1alpha1.GeassBuild, runner *geassv1alpha1.GeassBuildRunner, arches []string) (*githubapp.WorkflowRun, error) {
	actions, err := r.githubActions(ctx, build)
	if err != nil {
		return nil, err
	}
	file := platform.GitHubWorkflowFile(runner)
	found, err := actions.FindRun(ctx, file, build.Status.Runner.RequestID)
	if err != nil {
		return nil, workflowProblem(err, actions.Repository, file)
	}
	if found != nil {
		return found, nil
	}
	branch, err := actions.DefaultBranch(ctx)
	if err != nil {
		return nil, err
	}
	inputs, err := workflowInputs(build, runner, arches)
	if err != nil {
		return nil, err
	}
	run, err := actions.Start(ctx, file, branch, inputs)
	if err != nil {
		return nil, workflowProblem(err, actions.Repository, file)
	}
	r.runs.add(build.Status.Runner.RequestID, run)
	return &run, nil
}

// workflowInputs is what the workflow is told of the build. Paths are from the root of the repository.
func workflowInputs(build *geassv1alpha1.GeassBuild, runner *geassv1alpha1.GeassBuildRunner, arches []string) (map[string]string, error) {
	contextDir, dockerfile, err := platform.BuildPaths("/", build.Spec.Context, build.Spec.Dockerfile)
	if err != nil {
		return nil, err
	}
	if contextDir = strings.TrimPrefix(contextDir, "/"); contextDir == "" {
		contextDir = "."
	}
	image := githubImage(build)
	ref, err := name.NewTag(image)
	if err != nil {
		return nil, err
	}
	registry := ref.RegistryStr()
	if registry == name.DefaultRegistry {
		registry = "docker.io"
	}
	return map[string]string{
		"request": build.Status.Runner.RequestID, "revision": buildRevision(build), "context": contextDir,
		"dockerfile": strings.TrimPrefix(dockerfile, "/"), "image": image, "registry": registry,
		"platforms": platform.ImagePlatforms(arches), "runner": runnerLabels(runner),
	}, nil
}

// githubRunnerIsFull reports whether the runner already has as many builds as it takes.
func (r *GeassBuildReconciler) githubRunnerIsFull(ctx context.Context, build *geassv1alpha1.GeassBuild, runner platform.BuildRunnerOf) (bool, error) {
	var builds geassv1alpha1.GeassBuildList
	if err := r.List(ctx, &builds, client.InNamespace(build.Namespace)); err != nil {
		return false, err
	}
	running := 0
	for i := range builds.Items {
		other := &builds.Items[i]
		if other.Name != build.Name && onGitHub(other) && other.Status.Runner.Name == runner.Name && other.Status.Phase == geassv1alpha1.GeassBuildRunning {
			running++
		}
	}
	return running >= platform.BuildRunnerConcurrency(runner.Runner), nil
}

// followGitHubRun looks at a run that was started, and records how it ended.
func (r *GeassBuildReconciler) followGitHubRun(ctx context.Context, build *geassv1alpha1.GeassBuild) (ctrl.Result, error) {
	log := logf.FromContext(ctx)
	again := ctrl.Result{RequeueAfter: githubRunRecheck}
	fail := func(err error) (ctrl.Result, error) {
		return ctrl.Result{}, r.updateStatus(ctx, build, geassv1alpha1.GeassBuildFailed, nil, err)
	}
	minutes, file := r.githubRunLimits(ctx, build)
	age := time.Since(build.Status.StartedAt.Time)
	timedOut := age > time.Duration(minutes)*time.Minute

	actions, err := r.githubActions(ctx, build)
	if err != nil {
		if timedOut {
			return fail(err)
		}
		log.Error(err, "Could not reach GitHub for a build", "build", build.Name)
		return again, nil
	}
	record := build.Status.Runner
	if record.ExternalID == "" {
		found, err := actions.FindRun(ctx, file, record.RequestID)
		if err != nil || found == nil {
			if age > githubRunAppears {
				return fail(errors.New("GitHub did not start the workflow"))
			}
			return again, nil
		}
		record.ExternalID, record.URL = strconv.FormatInt(found.ID, 10), found.URL
		if err := r.updateStatus(ctx, build, geassv1alpha1.GeassBuildRunning, nil, nil); err != nil {
			return ctrl.Result{}, err
		}
	}
	run, err := actions.Run(ctx, record.ExternalID)
	switch {
	case githubapp.ActionsRefused(err, http.StatusNotFound):
		return fail(errors.New("the workflow run was deleted at GitHub"))
	case err != nil && !timedOut:
		log.Error(err, "Could not read a workflow run", "build", build.Name)
		return again, nil
	case err != nil:
		return fail(err)
	case !run.Done() && timedOut:
		r.stopGitHubRun(ctx, build)
		return fail(buildTimedOut(minutes))
	case !run.Done():
		return again, nil
	}
	digest := ""
	if run.Conclusion == "success" {
		var final bool
		if digest, final, err = r.pushedDigest(ctx, build); err != nil && !final && !timedOut {
			log.Error(err, "Could not read the image of a workflow run", "build", build.Name)
			return again, nil
		}
	} else {
		err = fmt.Errorf("the GitHub workflow ended with %s", strings.ReplaceAll(run.Conclusion, "_", " "))
	}
	if build.Spec.LogStoreRef != nil {
		if data, logErr := actions.Log(ctx, record.ExternalID, platform.GitHubBuildCheck); logErr == nil {
			build.Status.LogRef = r.storeBuildLog(ctx, build, data)
		}
	}
	if err != nil {
		return fail(err)
	}
	build.Status.ImageDigest = digest
	if err := r.updateStatus(ctx, build, geassv1alpha1.GeassBuildSucceeded, nil, nil); err != nil {
		return ctrl.Result{}, err
	}
	r.pruneSupersededBuilds(ctx, build)
	return ctrl.Result{}, nil
}

// githubRunLimits is how many minutes the build may take, and its workflow file. A runner that was deleted while the
// build ran has the usual ones.
func (r *GeassBuildReconciler) githubRunLimits(ctx context.Context, build *geassv1alpha1.GeassBuild) (int32, string) {
	runner := &geassv1alpha1.GeassBuildRunner{}
	if err := r.Get(ctx, client.ObjectKey{Name: build.Status.Runner.Name, Namespace: platform.SystemNamespace}, runner); err != nil {
		runner = &geassv1alpha1.GeassBuildRunner{}
	}
	return platform.BuildRunnerTimeoutMinutes(runner), platform.GitHubWorkflowFile(runner)
}

// pushedDigest reads from the registry the digest of the image a run pushed. final is whether asking again would get the
// same answer.
func (r *GeassBuildReconciler) pushedDigest(ctx context.Context, build *geassv1alpha1.GeassBuild) (digest string, final bool, err error) {
	var login []byte
	if ref := build.Spec.CredentialRef; ref != nil && ref.Name != "" {
		secret := &corev1.Secret{}
		if err := r.Get(ctx, client.ObjectKey{Name: ref.Name, Namespace: build.Namespace}, secret); err != nil {
			return "", false, err
		}
		login = secret.Data[corev1.DockerConfigJsonKey]
	}
	image := githubImage(build)
	ref, err := name.NewTag(image)
	if err != nil {
		return "", true, err
	}
	auth, err := registryAuth(login, ref.RegistryStr())
	if err != nil {
		return "", true, err
	}
	options := []remote.Option{remote.WithContext(ctx), remote.WithAuth(auth)}
	if r.HTTPClient != nil && r.HTTPClient.Transport != nil {
		options = append(options, remote.WithTransport(r.HTTPClient.Transport))
	}
	descriptor, err := remote.Get(ref, options...)
	if err != nil {
		var refused *transport.Error
		if !errors.As(err, &refused) || refused.StatusCode >= http.StatusInternalServerError || refused.StatusCode == http.StatusTooManyRequests {
			return "", false, fmt.Errorf("could not read %s from the registry: %w", image, err)
		}
		if refused.StatusCode == http.StatusNotFound {
			return "", true, fmt.Errorf("the workflow ended, but did not push %s", image)
		}
		return "", true, fmt.Errorf("the registry refused to show %s: %s", image, http.StatusText(refused.StatusCode))
	}
	return descriptor.Digest.String(), true, nil
}

// stopGitHubRun cancels the run of a build, if it has one. A run that cannot be cancelled only wastes minutes, so it does
// not hold up the build.
func (r *GeassBuildReconciler) stopGitHubRun(ctx context.Context, build *geassv1alpha1.GeassBuild) {
	if !onGitHub(build) || build.Status.Phase == geassv1alpha1.GeassBuildSucceeded || build.Status.Phase == geassv1alpha1.GeassBuildFailed || (build.Status.Runner.ExternalID == "" && build.Status.Runner.RequestID == "") {
		return
	}
	log := logf.FromContext(ctx)
	actions, err := r.githubActions(ctx, build)
	if err != nil {
		log.Error(err, "Could not cancel a workflow run", "build", build.Name)
		return
	}
	id := build.Status.Runner.ExternalID
	if id == "" {
		_, file := r.githubRunLimits(ctx, build)
		if found, err := actions.FindRun(ctx, file, build.Status.Runner.RequestID); err == nil && found != nil {
			id = strconv.FormatInt(found.ID, 10)
		}
	}
	if id == "" {
		return
	}
	if err := actions.Cancel(ctx, id); err != nil {
		log.Error(err, "Could not cancel a workflow run", "build", build.Name)
	}
}
