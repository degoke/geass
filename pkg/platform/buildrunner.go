package platform

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	"sigs.k8s.io/controller-runtime/pkg/client"

	geassv1alpha1 "github.com/degoke/geass/api/v1alpha1"
)

const (
	// BuiltInBuildRunner is the name of the runner that is always there: it builds on the customer's ordinary servers.
	BuiltInBuildRunner = "geass"
	// BuildServerTag is the server tag the dashboard gives to servers that are kept for builds.
	BuildServerTag = "builds"
	// AnnotationTestBuildRunner asks for a test of a runner. Each new value is a new request.
	AnnotationTestBuildRunner = "geass.dev/test-build-runner"
	// LabelBuildRunner, on a build's Job, names the runner the build is on.
	LabelBuildRunner = "geass.dev/build-runner"

	// GitHubActionsLabel is the runner label a workflow runs on when none is set.
	GitHubActionsLabel = "ubuntu-latest"
	// GitHubBuildCheck is the name of the workflow's job, and so of its check on the commit. "Wait for CI" ignores it.
	GitHubBuildCheck = "geass-build"
	// GitHubBuildWorkflow is the file the workflow is in when the runner names none.
	GitHubBuildWorkflow = "geass-build.yml"

	// The keys of the Secret of a BuildKit runner.
	SecretKeyBuildKitCA   = "ca.pem"
	SecretKeyBuildKitCert = "cert.pem"
	SecretKeyBuildKitKey  = "key.pem"

	defaultRunnerTimeoutMinutes = 60
	defaultRunnerConcurrency    = 5

	// ArchAMD64 is the processor type built for when no server says what it has.
	ArchAMD64 = "amd64"
)

// BuildContainerName is the container of a build's pod that builds, which has the build's log.
func BuildContainerName(build *geassv1alpha1.GeassBuild) string {
	if build.Status.Runner != nil {
		switch build.Status.Runner.Type {
		case geassv1alpha1.BuildRunnerBuildKit:
			return "buildkit"
		case geassv1alpha1.BuildRunnerDepot:
			return "depot"
		}
	}
	return "kaniko"
}

// BuildRunnerSecretName is the Secret that holds the credentials of a runner made in the dashboard.
func BuildRunnerSecretName(runner string) string { return runner + "-build-runner" }

// BuildRunnerTimeoutMinutes is how long a build may take on the runner.
func BuildRunnerTimeoutMinutes(runner *geassv1alpha1.GeassBuildRunner) int32 {
	if runner.Spec.TimeoutMinutes > 0 {
		return runner.Spec.TimeoutMinutes
	}
	return defaultRunnerTimeoutMinutes
}

// BuildRunnerConcurrency is how many builds a runner that is not on dedicated servers runs at once.
func BuildRunnerConcurrency(runner *geassv1alpha1.GeassBuildRunner) int {
	if runner.Spec.MaxConcurrent > 0 {
		return int(runner.Spec.MaxConcurrent)
	}
	return defaultRunnerConcurrency
}

// GitHubWorkflowFile is the name of the workflow file the runner starts.
func GitHubWorkflowFile(runner *geassv1alpha1.GeassBuildRunner) string {
	if g := runner.Spec.GitHubActions; g != nil && g.Workflow != "" {
		return g.Workflow
	}
	return GitHubBuildWorkflow
}

// GitHubRunsOn are the labels of the GitHub runner that the workflow asks for.
func GitHubRunsOn(runner *geassv1alpha1.GeassBuildRunner) []string {
	if g := runner.Spec.GitHubActions; g != nil && len(g.RunsOn) > 0 {
		return g.RunsOn
	}
	return []string{GitHubActionsLabel}
}

// GitHubWorkflow is the workflow file a repository needs. It is the same for every repository: what differs is sent when
// the workflow is started. Its job must keep the name GitHubBuildCheck.
const GitHubWorkflow = `name: Geass build
run-name: Geass build ${{ inputs.request }}
on:
  workflow_dispatch:
    inputs:
      request: { required: true }
      revision: { required: true }
      context: { required: true }
      dockerfile: { required: true }
      image: { required: true }
      registry: { required: true }
      platforms: { required: true }
      runner: { required: true }
permissions:
  contents: read
  packages: write
jobs:
  geass-build:
    runs-on: ${{ fromJSON(inputs.runner) }}
    steps:
      - uses: actions/checkout@v7
        with:
          ref: ${{ inputs.revision }}
          persist-credentials: false
      - uses: docker/setup-qemu-action@v4
      - uses: docker/setup-buildx-action@v4
      - uses: docker/login-action@v4
        with:
          registry: ${{ inputs.registry }}
          username: ${{ inputs.registry == 'ghcr.io' && github.actor || secrets.GEASS_REGISTRY_USERNAME }}
          password: ${{ inputs.registry == 'ghcr.io' && secrets.GITHUB_TOKEN || secrets.GEASS_REGISTRY_PASSWORD }}
      - uses: docker/build-push-action@v7
        with:
          context: ${{ inputs.context }}
          file: ${{ inputs.dockerfile }}
          platforms: ${{ inputs.platforms }}
          tags: ${{ inputs.image }}
          push: true
          cache-from: type=gha
          cache-to: type=gha,mode=max
`

// NewGitHubWorkflowURL opens GitHub's editor with the workflow file filled in, for a person to commit.
func NewGitHubWorkflowURL(repository, branch, file string) string {
	return "https://github.com/" + repository + "/new/" + url.PathEscape(branch) + "?" +
		url.Values{"filename": {".github/workflows/" + file}, "value": {GitHubWorkflow}}.Encode()
}

// BuildRunnerOf is the runner of a build and what is known of the project it is for.
type BuildRunnerOf struct {
	// Runner is nil for the built-in runner.
	Runner *geassv1alpha1.GeassBuildRunner
	// Name is the runner's name, and Source what named it.
	Name   string
	Source string
	// Org is the organization of the project, or empty.
	Org string
}

// What names a runner, from the nearest to the service.
const (
	BuildRunnerFromApp      = "service"
	BuildRunnerFromProject  = "project"
	BuildRunnerFromOrg      = "organization"
	BuildRunnerFromPlatform = "platform"
)

// BuildRunnerProblem is why a project cannot build on the runner that is selected for it. Building somewhere else could
// put source code where nobody chose to put it, so the build stops and says this.
type BuildRunnerProblem struct{ Message string }

func (e *BuildRunnerProblem) Error() string { return e.Message }

func runnerProblem(format string, args ...any) error {
	return &BuildRunnerProblem{Message: fmt.Sprintf(format, args...)}
}

// IsBuildRunnerProblem reports whether err is about the runner that is selected, and not about reading it.
func IsBuildRunnerProblem(err error) bool {
	var problem *BuildRunnerProblem
	return errors.As(err, &problem)
}

// ResolveBuildRunner finds the runner that builds a service of the project: the one the service names, or else its
// project, its organization or the platform, or else the built-in one. appRunner is what the service names.
func ResolveBuildRunner(ctx context.Context, c client.Reader, project, appRunner string) (BuildRunnerOf, error) {
	var p geassv1alpha1.GeassProject
	if err := c.Get(ctx, client.ObjectKey{Name: project, Namespace: SystemNamespace}, &p); err != nil && !apierrors.IsNotFound(err) {
		return BuildRunnerOf{}, err
	}
	org, err := OrganizationOf(ctx, c, &p)
	if err != nil {
		return BuildRunnerOf{}, err
	}
	out := BuildRunnerOf{Org: p.Spec.Org}
	switch {
	case appRunner != "":
		out.Name, out.Source = appRunner, BuildRunnerFromApp
	case p.Spec.BuildRunner != "":
		out.Name, out.Source = p.Spec.BuildRunner, BuildRunnerFromProject
	case org != nil && org.Spec.BuildRunner != "":
		out.Name, out.Source = org.Spec.BuildRunner, BuildRunnerFromOrg
	default:
		var config geassv1alpha1.GeassPlatformConfig
		if err := c.Get(ctx, client.ObjectKey{Name: HAReadinessName, Namespace: SystemNamespace}, &config); err != nil && !apierrors.IsNotFound(err) {
			return BuildRunnerOf{}, err
		}
		out.Name, out.Source = config.Spec.BuildRunner, BuildRunnerFromPlatform
	}
	if out.Name == "" || out.Name == BuiltInBuildRunner {
		out.Name = BuiltInBuildRunner
		return out, nil
	}
	runner := &geassv1alpha1.GeassBuildRunner{}
	if err := c.Get(ctx, client.ObjectKey{Name: out.Name, Namespace: SystemNamespace}, runner); err != nil {
		if apierrors.IsNotFound(err) {
			return out, runnerProblem("The build runner %s does not exist", out.Name)
		}
		return out, err
	}
	out.Runner = runner
	return out, CheckBuildRunner(runner, project, p.Spec.Org, EffectiveRequiredTags(&p, org))
}

// CheckBuildRunner says why the project may not build on the runner, or nil. The runner has to be the project's, its
// organization's or the platform's, and a project that requires server tags does not leave the servers that carry them
// unless the platform's administrators allowed it for the runner.
func CheckBuildRunner(runner *geassv1alpha1.GeassBuildRunner, project, org string, requiredTags []string) error {
	if !BuildRunnerInScope(runner, project, org) {
		return runnerProblem("The build runner %s belongs to another project or organization", runner.Name)
	}
	if runner.Spec.Type != geassv1alpha1.BuildRunnerServers && len(requiredTags) > 0 && !runner.Spec.AllowRequiredTags {
		return runnerProblem("The project requires servers with the tags %s, and the build runner %s is not on them", strings.Join(requiredTags, ", "), runner.Name)
	}
	return nil
}

// BuildRunnerInScope reports whether the runner is for the project: its own, its organization's, or the platform's.
func BuildRunnerInScope(runner *geassv1alpha1.GeassBuildRunner, project, org string) bool {
	switch {
	case runner.Spec.Project != "":
		return runner.Spec.Project == project
	case runner.Spec.Org != "":
		return runner.Spec.Org == org
	}
	return true
}

// UsesOwnRegistryLogin reports whether a build may send its registry login to a runner outside Geass's servers. A
// BuildKit server or a Depot project that an organization brings receives the login, so it must not be the platform's,
// which every organization's images are behind.
func UsesOwnRegistryLogin(ctx context.Context, c client.Reader, runner BuildRunnerOf, namespace string, credential *corev1.LocalObjectReference) (bool, error) {
	if runner.Runner == nil || runner.Org == "" || (runner.Runner.Spec.Org == "" && runner.Runner.Spec.Project == "") {
		return true, nil
	}
	if t := runner.Runner.Spec.Type; t != geassv1alpha1.BuildRunnerBuildKit && t != geassv1alpha1.BuildRunnerDepot {
		return true, nil
	}
	if credential == nil || credential.Name == "" {
		return true, nil
	}
	var config geassv1alpha1.GeassPlatformConfig
	if err := c.Get(ctx, client.ObjectKey{Name: HAReadinessName, Namespace: SystemNamespace}, &config); err != nil && !apierrors.IsNotFound(err) {
		return false, err
	}
	if credential.Name == PlatformRegistrySecretName || (config.Spec.Registry.CredentialRef != nil && config.Spec.Registry.CredentialRef.Name == credential.Name) {
		return false, nil
	}
	var secret corev1.Secret
	if err := c.Get(ctx, client.ObjectKey{Name: credential.Name, Namespace: namespace}, &secret); err != nil {
		return false, err
	}
	isolation := &RegistryIsolation{Platform: config.Spec.Registry}
	held, err := isolation.HoldsPlatformLogin(ctx, c, secret.Data[corev1.DockerConfigJsonKey])
	return !held, err
}

// ServerArches are the processor types of the servers a service may run on, sorted. A cluster whose servers do not say
// has none.
func ServerArches(nodes []corev1.Node, placement Placement) []string {
	arches := func(match func(*corev1.Node) bool) []string {
		var out []string
		for i := range nodes {
			if arch := nodeArch(&nodes[i]); arch != "" && match(&nodes[i]) && !slices.Contains(out, arch) {
				out = append(out, arch)
			}
		}
		slices.Sort(out)
		return out
	}
	if eligible := arches(placement.Eligible); len(eligible) > 0 {
		return eligible
	}
	// A server that is full or restarting still says what the service will run on.
	return arches(placement.Matches)
}

func nodeArch(node *corev1.Node) string {
	if arch := node.Labels[corev1.LabelArchStable]; arch != "" {
		return arch
	}
	return node.Status.NodeInfo.Architecture
}

// ImagePlatforms is the processor types as an image builder takes them.
func ImagePlatforms(arches []string) string {
	if len(arches) == 0 {
		arches = []string{ArchAMD64}
	}
	platforms := make([]string, len(arches))
	for i, arch := range arches {
		platforms[i] = "linux/" + arch
	}
	return strings.Join(platforms, ",")
}

// ServersForBuild is what a build may use on dedicated servers, and how many may run at once.
type ServersForBuild struct {
	Resources corev1.ResourceRequirements
	// AtOnce is one build for each server that exists or that a pool may still add.
	AtOnce int
	// Arch keeps the build to servers of one processor type. It is empty when they all have the right one.
	Arch string
}

// BuildOnServers works out a build on dedicated servers. arches are the processor types the service runs on: Kaniko
// builds for the server it runs on, so a build goes only to a server of the same type.
//
// A build asks for all it may use, unlike one on ordinary servers. The servers have nothing else to do, so nothing is
// kept waiting, and an autoscaling pool sees that the next build needs another server. It may use most of the smallest
// server, so that every server can take a build.
func BuildOnServers(nodes []corev1.Node, pools []geassv1alpha1.GeassNodePool, runner *geassv1alpha1.GeassServersRunner, placement Placement, arches []string) ServersForBuild {
	var out ServersForBuild
	var cpu, memory int64
	offer := func(nodeCPU, nodeMemory int64) {
		if nodeMemory > 0 && (memory == 0 || nodeMemory < memory) {
			memory = nodeMemory
		}
		if nodeCPU > 0 && (cpu == 0 || nodeCPU < cpu) {
			cpu = nodeCPU
		}
	}
	inPool := map[string]int{}
	otherArch := false
	for i := range nodes {
		node := &nodes[i]
		if !placement.Eligible(node) {
			continue
		}
		if has := nodeArch(node); has != "" && len(arches) > 0 && !slices.Contains(arches, has) {
			otherArch = true
			continue
		}
		offer(QuantityMillis(node.Status.Allocatable[corev1.ResourceCPU]), QuantityBytes(node.Status.Allocatable[corev1.ResourceMemory]))
		out.AtOnce++
		inPool[node.Labels[LabelPool]]++
	}
	if otherArch {
		out.Arch = arches[0]
	}
	for i := range pools {
		pool := &pools[i]
		if !pool.AutoscalingEnabled() || pool.Spec.Suspend {
			continue
		}
		labels, taints := PoolNodeIdentity(pool)
		var size geassv1alpha1.GeassNodePoolSize
		if pool.Status.Size != nil {
			size = *pool.Status.Size
		}
		template := TemplateFor(labels, taints, pool.Status.NodeAllocatable, int64(size.VCPUs), size.MemoryMiB)
		node := template.Node(pool.Name)
		if !placement.Eligible(&node) {
			continue
		}
		offer(template.CPUMillis, template.MemoryBytes)
		out.AtOnce += max(int(pool.Spec.MaxNodes)-inPool[pool.Name], 0)
	}
	memory = max(memory*8/10, minBuildMemoryBytes) / mebibyte * mebibyte
	cpu = max(cpu*8/10, minBuildCPUMillis)
	if limit := runner.MaxMemory; limit != nil && !limit.IsZero() {
		memory = min(memory, limit.Value())
	}
	if limit := runner.MaxCPU; limit != nil && !limit.IsZero() {
		cpu = min(cpu, limit.MilliValue())
	}
	list := corev1.ResourceList{
		corev1.ResourceMemory: *resource.NewQuantity(memory, resource.BinarySI),
		corev1.ResourceCPU:    *resource.NewMilliQuantity(cpu, resource.DecimalSI),
	}
	out.Resources = corev1.ResourceRequirements{Requests: list, Limits: list.DeepCopy()}
	return out
}

// DescribeBuildServers names the servers a build waits for.
func DescribeBuildServers(placement Placement, arches []string) string {
	text := "Waits for a server"
	if tags := placement.AllTags(); len(tags) == 1 {
		text += " with the tag " + tags[0]
	} else if len(tags) > 1 {
		text += " with the tags " + strings.Join(tags, ", ")
	}
	if len(arches) == 1 {
		text += " and an " + arches[0] + " processor"
	}
	if placement.Region != "" {
		text += " in the " + placement.Region + " region"
	}
	return text
}
