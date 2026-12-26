package platform

import (
	"context"
	"net/url"
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/yaml"

	geassv1alpha1 "github.com/degoke/geass/api/v1alpha1"
)

func runnerNamed(name string, kind geassv1alpha1.GeassBuildRunnerType, mutate ...func(*geassv1alpha1.GeassBuildRunner)) *geassv1alpha1.GeassBuildRunner {
	runner := &geassv1alpha1.GeassBuildRunner{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: SystemNamespace}, Spec: geassv1alpha1.GeassBuildRunnerSpec{Type: kind}}
	for _, m := range mutate {
		m(runner)
	}
	return runner
}

func runnerClient(t *testing.T, objects ...client.Object) client.Client {
	t.Helper()
	scheme := runtime.NewScheme()
	require.NoError(t, geassv1alpha1.AddToScheme(scheme))
	require.NoError(t, corev1.AddToScheme(scheme))
	return fake.NewClientBuilder().WithScheme(scheme).WithObjects(objects...).Build()
}

func TestTheNearestSettingSelectsTheRunner(t *testing.T) {
	depot := geassv1alpha1.BuildRunnerDepot
	meta := func(name string) metav1.ObjectMeta { return metav1.ObjectMeta{Name: name, Namespace: SystemNamespace} }
	for name, tt := range map[string]struct {
		app, project, org, platform string
		want, source                string
	}{
		"nothing set":                  {"", "", "", "", BuiltInBuildRunner, BuildRunnerFromPlatform},
		"the platform":                 {"", "", "", "four", "four", BuildRunnerFromPlatform},
		"the organization":             {"", "", "three", "four", "three", BuildRunnerFromOrg},
		"the project":                  {"", "two", "three", "four", "two", BuildRunnerFromProject},
		"the service":                  {"one", "two", "three", "four", "one", BuildRunnerFromApp},
		"the built-in one, by name":    {"geass", "two", "three", "four", BuiltInBuildRunner, BuildRunnerFromApp},
		"the project's built-in again": {"", "geass", "three", "four", BuiltInBuildRunner, BuildRunnerFromProject},
	} {
		t.Run(name, func(t *testing.T) {
			c := runnerClient(t, runnerNamed("one", depot), runnerNamed("two", depot), runnerNamed("three", depot), runnerNamed("four", depot),
				&geassv1alpha1.GeassOrganization{ObjectMeta: meta("acme"), Spec: geassv1alpha1.GeassOrganizationSpec{BuildRunner: tt.org}},
				&geassv1alpha1.GeassProject{ObjectMeta: meta("shop"), Spec: geassv1alpha1.GeassProjectSpec{Org: "acme", BuildRunner: tt.project}},
				&geassv1alpha1.GeassPlatformConfig{ObjectMeta: meta(HAReadinessName), Spec: geassv1alpha1.GeassPlatformConfigSpec{BuildRunner: tt.platform}})
			got, err := ResolveBuildRunner(context.Background(), c, "shop", tt.app)
			require.NoError(t, err)
			require.Equal(t, tt.want, got.Name)
			require.Equal(t, tt.source, got.Source)
			require.Equal(t, tt.want == BuiltInBuildRunner, got.Runner == nil)
		})
	}
}

func TestARunnerThatIsGoneStopsTheBuild(t *testing.T) {
	c := runnerClient(t)
	_, err := ResolveBuildRunner(context.Background(), c, "shop", "gone")
	require.True(t, IsBuildRunnerProblem(err))
	require.EqualError(t, err, "The build runner gone does not exist")
}

func TestCheckBuildRunner(t *testing.T) {
	forProject := func(r *geassv1alpha1.GeassBuildRunner) { r.Spec.Project = "shop" }
	forOrg := func(r *geassv1alpha1.GeassBuildRunner) { r.Spec.Org = "acme" }
	allowed := func(r *geassv1alpha1.GeassBuildRunner) { r.Spec.AllowRequiredTags = true }
	depot, servers := geassv1alpha1.BuildRunnerDepot, geassv1alpha1.BuildRunnerServers
	for name, tt := range map[string]struct {
		runner       *geassv1alpha1.GeassBuildRunner
		project, org string
		tags         []string
		ok           bool
	}{
		"the platform's":                    {runnerNamed("r", depot), "any", "", nil, true},
		"its own":                           {runnerNamed("r", depot, forProject), "shop", "", nil, true},
		"another project's":                 {runnerNamed("r", depot, forProject), "other", "", nil, false},
		"its organization's":                {runnerNamed("r", depot, forOrg), "shop", "acme", nil, true},
		"another organization's":            {runnerNamed("r", depot, forOrg), "shop", "globex", nil, false},
		"an organization's, without one":    {runnerNamed("r", depot, forOrg), "shop", "", nil, false},
		"required tags":                     {runnerNamed("r", depot), "shop", "", []string{"pci"}, false},
		"required tags, allowed":            {runnerNamed("r", depot, allowed), "shop", "", []string{"pci"}, true},
		"required tags, on servers of ours": {runnerNamed("r", servers), "shop", "", []string{"pci"}, true},
	} {
		t.Run(name, func(t *testing.T) {
			err := CheckBuildRunner(tt.runner, tt.project, tt.org, tt.tags)
			require.Equal(t, tt.ok, err == nil, "%v", err)
			require.Equal(t, !tt.ok, IsBuildRunnerProblem(err))
		})
	}
}

func buildServer(name, arch, memory string, labels ...string) corev1.Node {
	node := corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: name, Labels: map[string]string{corev1.LabelArchStable: arch}}}
	for _, label := range labels {
		node.Labels[TagKeyPrefix+label] = "true"
	}
	node.Status.Allocatable = corev1.ResourceList{corev1.ResourceMemory: resource.MustParse(memory), corev1.ResourceCPU: resource.MustParse("4")}
	node.Status.Conditions = []corev1.NodeCondition{{Type: corev1.NodeReady, Status: corev1.ConditionTrue}}
	return node
}

func TestBuildOnServers(t *testing.T) {
	placement := NewPlacement("", []string{"builds"})
	placement.Ephemeral = true
	nodes := []corev1.Node{buildServer("a", "amd64", "10Gi", "builds"), buildServer("b", "amd64", "20Gi", "builds"), buildServer("c", "arm64", "20Gi", "builds"), buildServer("d", "amd64", "64Gi")}

	got := BuildOnServers(nodes, nil, &geassv1alpha1.GeassServersRunner{}, placement, nil)
	require.Equal(t, 3, got.AtOnce, "one build for each server with the tag")
	require.Equal(t, int64(8)<<30, got.Resources.Limits.Memory().Value(), "most of the smallest one")
	require.Equal(t, got.Resources.Limits, got.Resources.Requests)
	require.Empty(t, got.Arch)

	got = BuildOnServers(nodes, nil, &geassv1alpha1.GeassServersRunner{}, placement, []string{"amd64"})
	require.Equal(t, 2, got.AtOnce, "a server of another type cannot make the image")
	require.Equal(t, "amd64", got.Arch)

	limit := resource.MustParse("2Gi")
	got = BuildOnServers(nodes, nil, &geassv1alpha1.GeassServersRunner{MaxMemory: &limit}, placement, nil)
	require.Equal(t, int64(2)<<30, got.Resources.Limits.Memory().Value())

	require.Zero(t, BuildOnServers(nodes[3:], nil, &geassv1alpha1.GeassServersRunner{}, placement, nil).AtOnce)
}

func TestImagePlatforms(t *testing.T) {
	require.Equal(t, "linux/amd64", ImagePlatforms(nil))
	require.Equal(t, "linux/amd64,linux/arm64", ImagePlatforms([]string{"amd64", "arm64"}))
}

func TestTheWorkflowIsValidAndTakesEveryInput(t *testing.T) {
	var workflow struct {
		RunName string `json:"run-name"`
		Jobs    map[string]struct {
			RunsOn string `json:"runs-on"`
		} `json:"jobs"`
	}
	require.NoError(t, yaml.Unmarshal([]byte(GitHubWorkflow), &workflow))
	require.Contains(t, workflow.RunName, "inputs.request", "a run is found by its title")
	require.Contains(t, workflow.Jobs, GitHubBuildCheck)

	link, err := url.Parse(NewGitHubWorkflowURL("acme/api", "release/1", GitHubBuildWorkflow))
	require.NoError(t, err)
	require.Equal(t, "/acme/api/new/release%2F1", link.EscapedPath())
	require.Equal(t, GitHubWorkflow, link.Query().Get("value"))
}

func TestARepeatedBuildForgetsItsRequest(t *testing.T) {
	build := &geassv1alpha1.GeassBuild{Status: geassv1alpha1.GeassBuildStatus{Runner: &geassv1alpha1.GeassBuildRunRunner{
		Name: "gh", Type: geassv1alpha1.BuildRunnerGitHubActions, RequestID: "abc", ExternalID: "7"}}}
	ResetBuildStatus(&build.Status)
	require.Empty(t, build.Status.Runner.RequestID, "or the run of the last build would be found again")
	require.Equal(t, "7", build.Status.Runner.ExternalID, "so that a run that still goes is cancelled")
}
