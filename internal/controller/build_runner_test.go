package controller

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	fakeclient "sigs.k8s.io/controller-runtime/pkg/client/fake"

	geassv1alpha1 "github.com/degoke/geass/api/v1alpha1"
	"github.com/degoke/geass/pkg/platform"
)

func buildRunner(name string, spec geassv1alpha1.GeassBuildRunnerSpec) *geassv1alpha1.GeassBuildRunner {
	return &geassv1alpha1.GeassBuildRunner{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: platform.SystemNamespace, Generation: 1}, Spec: spec}
}

func depotRunner(name string) *geassv1alpha1.GeassBuildRunner {
	return buildRunner(name, geassv1alpha1.GeassBuildRunnerSpec{Type: geassv1alpha1.BuildRunnerDepot, MaxConcurrent: 1, TimeoutMinutes: 10,
		Depot: &geassv1alpha1.GeassDepotRunner{ProjectID: "p1", SecretRef: corev1.LocalObjectReference{Name: name + "-build-runner"}}})
}

func buildKitRunner(name string) *geassv1alpha1.GeassBuildRunner {
	return buildRunner(name, geassv1alpha1.GeassBuildRunnerSpec{Type: geassv1alpha1.BuildRunnerBuildKit,
		BuildKit: &geassv1alpha1.GeassBuildKitRunner{Address: "tcp://build.example.com:1234", SecretRef: corev1.LocalObjectReference{Name: name + "-build-runner"}}})
}

func serversRunner(name string) *geassv1alpha1.GeassBuildRunner {
	return buildRunner(name, geassv1alpha1.GeassBuildRunnerSpec{Type: geassv1alpha1.BuildRunnerServers,
		Servers: &geassv1alpha1.GeassServersRunner{Tags: []string{"builds"}}})
}

func projectOn(runner string) *geassv1alpha1.GeassProject {
	return &geassv1alpha1.GeassProject{ObjectMeta: metav1.ObjectMeta{Name: "shop", Namespace: platform.SystemNamespace}, Spec: geassv1alpha1.GeassProjectSpec{BuildRunner: runner}}
}

func buildWorker(name string) *corev1.Node {
	node := worker(name)
	if node.Labels == nil {
		node.Labels = map[string]string{}
	}
	node.Labels[platform.TagKeyPrefix+"builds"] = "true"
	node.Spec.Taints = []corev1.Taint{{Key: platform.TagKeyPrefix + "builds", Value: "true", Effect: corev1.TaintEffectNoSchedule}}
	return node
}

func TestABuildOnDedicatedServers(t *testing.T) {
	r, c, _ := buildTestReconciler(t, projectOn("fast"), serversRunner("fast"), newBuild("one"), newBuild("two"), worker("a"), buildWorker("b"))
	reconcileBuild(t, r, "one")

	job := buildJob(t, c, "one")
	pod := job.Spec.Template.Spec
	require.Equal(t, "true", pod.NodeSelector[platform.TagKeyPrefix+"builds"])
	require.Equal(t, pod.Containers[0].Resources.Limits, pod.Containers[0].Resources.Requests)
	require.Equal(t, int64(3600), *job.Spec.ActiveDeadlineSeconds)
	require.Equal(t, kanikoContainerName, pod.Containers[0].Name)
	build := storedBuild(t, c, "one")
	require.Equal(t, &geassv1alpha1.GeassBuildRunRunner{Name: "fast", Type: geassv1alpha1.BuildRunnerServers}, build.Status.Runner)

	reconcileBuild(t, r, "two")
	require.False(t, jobExists(t, c, "two-kaniko"), "one build for each server")
	waiting := storedBuild(t, c, "two")
	require.Equal(t, "Waits for another build on fast", platform.BuildWaitsFor(&waiting))
}

func TestABuildWaitsForAServerThatIsNotThere(t *testing.T) {
	r, c, _ := buildTestReconciler(t, projectOn("fast"), serversRunner("fast"), newBuild("one"), worker("a"))
	require.Equal(t, buildQueueRecheck, reconcileBuild(t, r, "one").RequeueAfter)
	require.False(t, jobExists(t, c, "one-kaniko"), "it does not go to an ordinary server")
	waiting := storedBuild(t, c, "one")
	require.Equal(t, "Waits for a server with the tag builds", platform.BuildWaitsFor(&waiting))
}

func TestBuildsOnDedicatedServersDoNotHoldUpTheOthers(t *testing.T) {
	builtIn := newBuild("two")
	builtIn.Spec.Project = "blog"
	r, c, _ := buildTestReconciler(t, projectOn("fast"), serversRunner("fast"), newBuild("one"), builtIn, worker("a"), buildWorker("b"))
	reconcileBuild(t, r, "one")
	reconcileBuild(t, r, "two")
	require.True(t, jobExists(t, c, "two-kaniko"))
}

func TestABuildOnBuildKit(t *testing.T) {
	build := newBuild("one")
	build.Spec.CredentialRef = &corev1.LocalObjectReference{Name: "registry-login"}
	build.Spec.Context, build.Spec.Dockerfile = "api", "docker/Dockerfile"
	r, c, _ := buildTestReconciler(t, projectOn("bk"), buildKitRunner("bk"), build, worker("a"))
	reconcileBuild(t, r, "one")

	pod := buildJob(t, c, "one").Spec.Template.Spec
	container := pod.Containers[0]
	require.Equal(t, "buildkit", container.Name)
	require.Equal(t, buildKitImage, container.Image)
	command := strings.Join(container.Command[4:], " ")
	require.Contains(t, command, "buildctl --addr tcp://build.example.com:1234 --tlscacert /tls/ca.pem")
	require.Contains(t, command, "--output type=image,name=registry/api:1,push=true")
	require.Contains(t, command, "filename=Dockerfile")
	mounts := map[string]string{}
	for _, mount := range container.VolumeMounts {
		mounts[mount.Name] = mount.MountPath
	}
	require.Equal(t, "/tls", mounts["runner-auth"])
	require.Equal(t, "/registry-auth", mounts["registry-auth"])
	require.Equal(t, "1Gi", container.Resources.Limits.Memory().String())
	stored := storedBuild(t, c, "one")
	require.Equal(t, "pod-log://one-kaniko/buildkit", stored.Status.LogRef)
}

func TestARunnerTakesAsManyBuildsAsItIsSetTo(t *testing.T) {
	r, c, _ := buildTestReconciler(t, projectOn("depot"), depotRunner("depot"), newBuild("one"), newBuild("two"), worker("a"))
	reconcileBuild(t, r, "one")
	reconcileBuild(t, r, "two")

	job := buildJob(t, c, "one")
	container := job.Spec.Template.Spec.Containers[0]
	require.Equal(t, "depot", container.Name)
	require.Equal(t, "depot-build-runner", container.Env[len(container.Env)-1].ValueFrom.SecretKeyRef.Name)
	require.NotContains(t, strings.Join(container.Command, " "), "DEPOT_TOKEN", "the token is not on the command line")
	require.Equal(t, int64(600), *job.Spec.ActiveDeadlineSeconds)
	require.False(t, jobExists(t, c, "two-kaniko"))
}

func TestABuildOnARunnerThatDoesNotExistFails(t *testing.T) {
	r, c, _ := buildTestReconciler(t, projectOn("gone"), newBuild("one"), worker("a"))
	reconcileBuild(t, r, "one")
	require.False(t, jobExists(t, c, "one-kaniko"), "it does not build somewhere nobody chose")
	require.Contains(t, storedBuild(t, c, "one").Status.FailureReason, "The build runner gone does not exist")
}

func TestThePlatformsRegistryLoginIsNotSentToAnOrganizationsRunner(t *testing.T) {
	r, c := isolationFixture(t, isolatedOrg, false)
	runner := buildKitRunner("bk")
	runner.Spec.Org = isolatedOrg
	require.NoError(t, c.Create(context.Background(), runner))
	require.NoError(t, c.Create(context.Background(), &geassv1alpha1.GeassPlatformConfig{
		ObjectMeta: metav1.ObjectMeta{Name: platform.HAReadinessName, Namespace: platform.SystemNamespace},
		Spec:       geassv1alpha1.GeassPlatformConfigSpec{BuildRunner: "bk", Registry: geassv1alpha1.GeassPlatformRegistrySpec{CredentialRef: &corev1.LocalObjectReference{Name: "platform-registry"}}}}))
	reconcileBuild(t, r, "api-build-1")
	require.Empty(t, jobsIn(t, c, platform.OrgBuildNamespace(isolatedOrg)))
	require.Contains(t, storedBuild(t, c, "api-build-1").Status.FailureReason, "Set a registry for the organization")
}

func TestAnOrganizationsBuildGetsACopyOfTheRunnersCredentials(t *testing.T) {
	r, c := isolationFixture(t, isolatedOrg, true)
	runner := depotRunner("depot")
	runner.Spec.Org = isolatedOrg
	require.NoError(t, c.Create(context.Background(), runner))
	require.NoError(t, c.Create(context.Background(), &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "depot-build-runner", Namespace: platform.SystemNamespace},
		Data: map[string][]byte{"token": []byte("dpt"), "extra": []byte("never copied")}}))
	org := &geassv1alpha1.GeassOrganization{}
	require.NoError(t, c.Get(context.Background(), client.ObjectKey{Name: isolatedOrg, Namespace: platform.SystemNamespace}, org))
	org.Spec.BuildRunner = "depot"
	require.NoError(t, c.Update(context.Background(), org))
	reconcileBuild(t, r, "api-build-1")

	namespace := platform.OrgBuildNamespace(isolatedOrg)
	jobs := jobsIn(t, c, namespace)
	require.Len(t, jobs, 1)
	container := jobs[0].Spec.Template.Spec.Containers[0]
	require.Equal(t, "api-build-1-runner", container.Env[len(container.Env)-1].ValueFrom.SecretKeyRef.Name)
	require.Equal(t, map[string][]byte{"token": []byte("dpt")}, secretsIn(t, c, namespace)["api-build-1-runner"].Data)

	build := storedBuild(t, c, "api-build-1")
	build.Status.CancelRequested = true
	require.NoError(t, c.Status().Update(context.Background(), &build))
	reconcileBuild(t, r, "api-build-1")
	require.NotContains(t, secretsIn(t, c, namespace), "api-build-1-runner")
}

func TestTheRemoteBuildScriptReturnsTheDigest(t *testing.T) {
	digest := "sha256:" + strings.Repeat("a", 64)
	out := filepath.Join(t.TempDir(), "log")
	metadata := filepath.Join(t.TempDir(), "metadata.json")
	script := strings.NewReplacer(kanikoDigestFile, out, remoteMetadata, metadata, "/tmp/docker", t.TempDir()).Replace(remoteBuildScript)
	run := func(args ...string) error {
		return exec.Command("sh", append([]string{"-c", script, "sh"}, args...)...).Run()
	}
	written := `{
  "containerimage.config.digest": "sha256:` + strings.Repeat("b", 64) + `",
  "containerimage.digest": "` + digest + `",
  "image.name": "registry/api:1; touch /tmp/x"
}`
	require.NoError(t, run("sh", "-c", `printf %s "$1" > "$2"`, "sh", written, metadata))
	got, err := exec.Command("cat", out).Output()
	require.NoError(t, err)
	require.Equal(t, digest, strings.TrimSpace(string(got)))
	require.Error(t, run("false"), "a build that fails does not look like one that worked")
}

func TestConnectionFailure(t *testing.T) {
	require.Contains(t, connectionFailure("#1 [internal] load\nerror: failed to dial: connection refused"), "connection refused")
	require.Empty(t, connectionFailure("#5 0.3 error: connection refused\nerror: failed to solve: process did not complete: connection refused"),
		"a build step that could not reach something is not about the runner")
}

func TestABuildThatTookTooLongSaysSo(t *testing.T) {
	job := &batchv1.Job{Spec: batchv1.JobSpec{ActiveDeadlineSeconds: pointerTo(int64(600))},
		Status: batchv1.JobStatus{Conditions: []batchv1.JobCondition{{Type: batchv1.JobFailed, Status: corev1.ConditionTrue, Reason: batchv1.JobReasonDeadlineExceeded}}}}
	require.True(t, jobHasFailed(job))
	require.ErrorContains(t, (&GeassBuildReconciler{}).buildFailure(context.Background(), newBuild("one"), job), "did not finish in 10 minutes")
}

// githubFake answers for GitHub's API and for the registry.
type githubFake struct {
	refuse     int
	noDetails  bool
	noImage    bool
	title      string
	status     string
	conclusion string
	inputs     map[string]string
	starts     int
	cancels    int
}

func (g *githubFake) RoundTrip(req *http.Request) (*http.Response, error) {
	answer := func(code int, body string) (*http.Response, error) {
		return &http.Response{StatusCode: code, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
	}
	path := req.URL.Path
	switch {
	case path == "/v2/":
		return answer(http.StatusOK, "")
	case strings.HasPrefix(path, "/v2/") && g.noImage:
		return answer(http.StatusNotFound, `{"errors":[{"code":"MANIFEST_UNKNOWN"}]}`)
	case strings.HasPrefix(path, "/v2/"):
		response, err := answer(http.StatusOK, `{"schemaVersion":2}`)
		response.Header.Set("Content-Type", "application/vnd.oci.image.index.v1+json")
		return response, err
	case strings.HasSuffix(path, "/dispatches"):
		if g.refuse != 0 {
			return answer(g.refuse, `{"message":"refused"}`)
		}
		var body struct {
			Inputs map[string]string `json:"inputs"`
		}
		_ = json.NewDecoder(req.Body).Decode(&body)
		g.starts++
		g.inputs, g.status = body.Inputs, "in_progress"
		g.title = "Geass build " + body.Inputs["request"]
		if g.noDetails {
			return answer(http.StatusNoContent, "")
		}
		return answer(http.StatusOK, `{"workflow_run_id":7,"html_url":"https://github.com/acme/api/actions/runs/7"}`)
	case strings.HasSuffix(path, "/workflows/geass-build.yml/runs"):
		if g.starts == 0 {
			return answer(http.StatusOK, `{"workflow_runs":[]}`)
		}
		return answer(http.StatusOK, fmt.Sprintf(`{"workflow_runs":[{"id":7,"display_title":%q,"html_url":"https://github.com/acme/api/actions/runs/7"}]}`, g.title))
	case strings.HasSuffix(path, "/runs/7/cancel"):
		g.cancels++
		return answer(http.StatusAccepted, "{}")
	case strings.HasSuffix(path, "/runs/7"):
		return answer(http.StatusOK, fmt.Sprintf(`{"id":7,"status":%q,"conclusion":%q}`, g.status, g.conclusion))
	case path == "/repos/acme/api":
		return answer(http.StatusOK, `{"default_branch":"main"}`)
	case strings.Contains(path, "/contents/"):
		if g.refuse == http.StatusNotFound {
			return answer(http.StatusNotFound, `{}`)
		}
		return answer(http.StatusOK, `{}`)
	}
	return answer(http.StatusNotFound, `{"message":"no such path in the fake"}`)
}

func githubRunner(name string) *geassv1alpha1.GeassBuildRunner {
	return buildRunner(name, geassv1alpha1.GeassBuildRunnerSpec{Type: geassv1alpha1.BuildRunnerGitHubActions, MaxConcurrent: 1})
}

func githubObjects() []client.Object {
	return []client.Object{
		githubRunner("gh"),
		&geassv1alpha1.GeassGitHubConnection{ObjectMeta: metav1.ObjectMeta{Name: "shop-github", Namespace: platform.SystemNamespace},
			Spec: geassv1alpha1.GeassGitHubConnectionSpec{SecretRef: corev1.LocalObjectReference{Name: "shop-github"}}},
		&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "shop-github", Namespace: platform.SystemNamespace}, Data: map[string][]byte{"token": []byte("ghs")}},
	}
}

func githubBuild(name string) *geassv1alpha1.GeassBuild {
	build := newBuild(name)
	build.Spec.Repository, build.Spec.Registry = "acme/api", "registry.example/acme/api:1"
	build.Spec.Revision = strings.Repeat("c", 40)
	build.Spec.ConnectionRef = &corev1.LocalObjectReference{Name: "shop-github"}
	return build
}

func githubReconciler(t *testing.T, fake *githubFake, builds ...client.Object) (*GeassBuildReconciler, client.Client) {
	t.Helper()
	r, c, _ := buildTestReconciler(t, append(append(githubObjects(), projectOn("gh")), builds...)...)
	r.HTTPClient = &http.Client{Transport: fake}
	return r, c
}

func TestABuildOnGitHubActions(t *testing.T) {
	fake := &githubFake{}
	r, c := githubReconciler(t, fake, githubBuild("one"), githubBuild("two"))
	require.Equal(t, githubRunRecheck, reconcileBuild(t, r, "one").RequeueAfter)

	running := storedBuild(t, c, "one")
	require.Equal(t, geassv1alpha1.GeassBuildRunning, running.Status.Phase, running.Status.FailureReason)
	require.Equal(t, "7", running.Status.Runner.ExternalID)
	require.Equal(t, "https://github.com/acme/api/actions/runs/7", running.Status.Runner.URL)
	require.False(t, jobExists(t, c, "one-kaniko"))
	require.Empty(t, running.Status.JobRef)
	require.Equal(t, map[string]string{
		"request": running.Status.Runner.RequestID, "revision": strings.Repeat("c", 40), "context": ".", "dockerfile": "Dockerfile",
		"image": "registry.example/acme/api:geass-" + running.Status.Runner.RequestID, "registry": "registry.example",
		"platforms": "linux/amd64", "runner": `["ubuntu-latest"]`,
	}, fake.inputs)

	reconcileBuild(t, r, "two")
	waiting := storedBuild(t, c, "two")
	require.Equal(t, "Waits for another build on gh", platform.BuildWaitsFor(&waiting))

	require.Equal(t, githubRunRecheck, reconcileBuild(t, r, "one").RequeueAfter)
	fake.status, fake.conclusion = "completed", "success"
	reconcileBuild(t, r, "one")
	done := storedBuild(t, c, "one")
	require.Equal(t, geassv1alpha1.GeassBuildSucceeded, done.Status.Phase, done.Status.FailureReason)
	require.True(t, platform.ValidImageDigest(done.Status.ImageDigest))
	require.Equal(t, 1, fake.starts)

	reconcileBuild(t, r, "one")
	require.Equal(t, done.Status, storedBuild(t, c, "one").Status, "a build that is done is left alone")
}

func TestTheRunIsFoundWhenGitHubDoesNotNameIt(t *testing.T) {
	fake := &githubFake{noDetails: true}
	r, c := githubReconciler(t, fake, githubBuild("one"))
	reconcileBuild(t, r, "one")
	require.Empty(t, storedBuild(t, c, "one").Status.Runner.ExternalID)
	reconcileBuild(t, r, "one")
	require.Equal(t, "7", storedBuild(t, c, "one").Status.Runner.ExternalID)
	require.Equal(t, 1, fake.starts)
}

func TestARestartDoesNotStartTheWorkflowAgain(t *testing.T) {
	fake := &githubFake{starts: 1, title: "Geass build abc", status: "in_progress"}
	build := githubBuild("one")
	build.Status.Runner = &geassv1alpha1.GeassBuildRunRunner{Name: "gh", Type: geassv1alpha1.BuildRunnerGitHubActions, RequestID: "abc"}
	r, c := githubReconciler(t, fake, build)
	reconcileBuild(t, r, "one")
	require.Equal(t, 1, fake.starts)
	require.Equal(t, "7", storedBuild(t, c, "one").Status.Runner.ExternalID)
}

func TestABuildOnGitHubActionsSaysWhatToFix(t *testing.T) {
	for name, tt := range map[string]struct {
		fake *githubFake
		want string
	}{
		"no workflow":   {&githubFake{refuse: http.StatusNotFound}, "add .github/workflows/geass-build.yml to the default branch of acme/api"},
		"no permission": {&githubFake{refuse: http.StatusForbidden}, "approve the Actions permission for the Geass GitHub App"},
		"old workflow":  {&githubFake{refuse: http.StatusUnprocessableEntity}, "replace .github/workflows/geass-build.yml"},
	} {
		t.Run(name, func(t *testing.T) {
			r, c := githubReconciler(t, tt.fake, githubBuild("one"))
			reconcileBuild(t, r, "one")
			failed := storedBuild(t, c, "one")
			require.Equal(t, geassv1alpha1.GeassBuildFailed, failed.Status.Phase)
			require.Contains(t, failed.Status.FailureReason, tt.want)
			require.Zero(t, tt.fake.starts)
		})
	}
}

func TestARunThatDidNotMakeAnImageFails(t *testing.T) {
	for name, tt := range map[string]struct {
		conclusion string
		noImage    bool
		want       string
	}{
		"failed":    {"failure", false, "the GitHub workflow ended with failure"},
		"timed out": {"timed_out", false, "the GitHub workflow ended with timed out"},
		"no image":  {"success", true, "the workflow ended, but did not push registry.example/acme/api:geass-"},
	} {
		t.Run(name, func(t *testing.T) {
			fake := &githubFake{noImage: tt.noImage}
			r, c := githubReconciler(t, fake, githubBuild("one"))
			reconcileBuild(t, r, "one")
			fake.status, fake.conclusion = "completed", tt.conclusion
			reconcileBuild(t, r, "one")
			failed := storedBuild(t, c, "one")
			require.Equal(t, geassv1alpha1.GeassBuildFailed, failed.Status.Phase)
			require.Contains(t, failed.Status.FailureReason, tt.want)
		})
	}
}

func TestARunIsCancelled(t *testing.T) {
	for name, change := range map[string]func(*geassv1alpha1.GeassBuild){
		"when a person cancels the build": func(b *geassv1alpha1.GeassBuild) { b.Status.CancelRequested = true },
		"when it takes too long": func(b *geassv1alpha1.GeassBuild) {
			b.Status.StartedAt = &metav1.Time{Time: time.Now().Add(-2 * time.Hour)}
		},
		"when the build starts over": func(b *geassv1alpha1.GeassBuild) { platform.ResetBuildStatus(&b.Status) },
	} {
		t.Run(name, func(t *testing.T) {
			fake := &githubFake{}
			r, c := githubReconciler(t, fake, githubBuild("one"))
			reconcileBuild(t, r, "one")
			build := storedBuild(t, c, "one")
			first := build.Status.Runner.RequestID
			change(&build)
			require.NoError(t, c.Status().Update(context.Background(), &build))
			reconcileBuild(t, r, "one")
			require.Equal(t, 1, fake.cancels)
			if after := storedBuild(t, c, "one"); name == "when the build starts over" {
				require.Equal(t, geassv1alpha1.GeassBuildRunning, after.Status.Phase)
				require.NotEqual(t, first, after.Status.Runner.RequestID)
				require.Equal(t, 2, fake.starts)
			}
		})
	}
}

func runnerReconciler(t *testing.T, transport http.RoundTripper, objects ...client.Object) (*GeassBuildRunnerReconciler, client.Client) {
	t.Helper()
	r, _ := isolationReconciler(t)
	c := newStatusClient(t, r.Scheme, objects...)
	return &GeassBuildRunnerReconciler{Client: c, Scheme: r.Scheme, HTTPClient: &http.Client{Transport: transport}}, c
}

func testRunner(t *testing.T, r *GeassBuildRunnerReconciler, name string) *geassv1alpha1.GeassBuildRunner {
	t.Helper()
	key := client.ObjectKey{Name: name, Namespace: platform.SystemNamespace}
	_, err := r.Reconcile(context.Background(), ctrl.Request{NamespacedName: key})
	require.NoError(t, err)
	runner := &geassv1alpha1.GeassBuildRunner{}
	require.NoError(t, r.Get(context.Background(), key, runner))
	return runner
}

func readyOf(t *testing.T, runner *geassv1alpha1.GeassBuildRunner) metav1.Condition {
	t.Helper()
	require.Len(t, runner.Status.Conditions, 1)
	return runner.Status.Conditions[0]
}

func TestTheTestOfDedicatedServers(t *testing.T) {
	r, c := runnerReconciler(t, &githubFake{}, serversRunner("fast"), worker("a"))
	require.Equal(t, "No server that is ready has the tags builds", readyOf(t, testRunner(t, r, "fast")).Message)
	require.NoError(t, c.Create(context.Background(), buildWorker("b")))
	ready := readyOf(t, testRunner(t, r, "fast"))
	require.Equal(t, metav1.ConditionTrue, ready.Status)
}

func TestTheTestOfARemoteRunner(t *testing.T) {
	r, c := runnerReconciler(t, &githubFake{}, depotRunner("depot"))
	runner := testRunner(t, r, "depot")
	require.Empty(t, runner.Status.Conditions, "nothing is known before the Job ends")
	jobs := jobsIn(t, c, platform.SystemNamespace)
	require.Len(t, jobs, 1)
	jobs[0].Status.Succeeded = 1
	require.NoError(t, c.Status().Update(context.Background(), &jobs[0]))

	runner = testRunner(t, r, "depot")
	require.Equal(t, metav1.ConditionTrue, readyOf(t, runner).Status)
	require.NotNil(t, runner.Status.TestedAt)
	require.Empty(t, jobsIn(t, c, platform.SystemNamespace))
	testRunner(t, r, "depot")
	require.Empty(t, jobsIn(t, c, platform.SystemNamespace), "it is not tested again for no reason")

	runner.Annotations = map[string]string{platform.AnnotationTestBuildRunner: "2"}
	require.NoError(t, c.Update(context.Background(), runner))
	testRunner(t, r, "depot")
	require.Len(t, jobsIn(t, c, platform.SystemNamespace), 1)
}

func TestTheTestOfGitHubActionsNamesTheRepositoriesThatAreNotReady(t *testing.T) {
	fake := &githubFake{refuse: http.StatusNotFound}
	app := &geassv1alpha1.GeassApp{ObjectMeta: metav1.ObjectMeta{Name: "api", Namespace: platform.SystemNamespace}, Spec: geassv1alpha1.GeassAppSpec{Project: "shop"}}
	app.Spec.Source.Git = &geassv1alpha1.GeassAppGitSource{Repository: "acme/api", ConnectionRef: corev1.LocalObjectReference{Name: "shop-github"}}
	r, c := runnerReconciler(t, fake, append(githubObjects(), projectOn("geass"), app)...)
	require.Equal(t, reasonRunnerNotUsed, readyOf(t, testRunner(t, r, "gh")).Reason)

	app.Spec.Build.Runner = "gh"
	require.NoError(t, c.Update(context.Background(), app))
	runner := testRunner(t, r, "gh")
	require.Equal(t, metav1.ConditionFalse, readyOf(t, runner).Status)
	require.Equal(t, []geassv1alpha1.GeassBuildRunnerRepository{{Repository: "acme/api", DefaultBranch: "main", MissingWorkflow: true,
		Message: "add .github/workflows/geass-build.yml to the branch main"}}, runner.Status.Repositories)

	fake.refuse = http.StatusUnprocessableEntity
	runner = testRunner(t, r, "gh")
	require.Equal(t, metav1.ConditionTrue, readyOf(t, runner).Status, runner.Status.Repositories)
	require.Zero(t, fake.starts, "a test starts nothing")
}

func newStatusClient(t *testing.T, scheme *runtime.Scheme, objects ...client.Object) client.Client {
	t.Helper()
	return fakeclient.NewClientBuilder().WithScheme(scheme).WithObjects(objects...).
		WithStatusSubresource(&geassv1alpha1.GeassBuildRunner{}, &batchv1.Job{}).Build()
}
