package controller

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	"sigs.k8s.io/controller-runtime/pkg/client"

	geassv1alpha1 "github.com/degoke/geass/api/v1alpha1"
	"github.com/degoke/geass/pkg/platform"
)

// A build runs on the runner that is selected for its service (see platform.ResolveBuildRunner). The built-in runner,
// dedicated servers, BuildKit and Depot all run a Job on the customer's servers: for the last two the Job only sends the
// source and waits. GitHub Actions has no Job (see build_github.go).

const (
	buildKitImage = "moby/buildkit:v0.35.2"
	depotImage    = "ghcr.io/depot/cli:2.103.55"

	// runnerAuthVolume holds the certificates of a BuildKit runner.
	runnerAuthVolume = "runner-auth"
	runnerAuthPath   = "/tls"
	depotTokenEnv    = "DEPOT_TOKEN"
	// registryAuthPath is where the registry login is mounted. The builders write next to their login, so it is copied.
	registryAuthPath = "/registry-auth"
	remoteMetadata   = "/tmp/metadata.json"
)

// remoteBuildScript runs a builder with its arguments, and then writes the digest it reports where Geass reads it.
const remoteBuildScript = `set -e
export DOCKER_CONFIG=/tmp/docker
mkdir -p "$DOCKER_CONFIG"
if [ -f ` + registryAuthPath + `/config.json ]; then cp ` + registryAuthPath + `/config.json "$DOCKER_CONFIG/config.json"; fi
"$@"
tr -d ' \n' < ` + remoteMetadata + ` | sed -n 's/.*"containerimage\.digest":"\(sha256:[a-f0-9]*\)".*/\1/p' > ` + kanikoDigestFile + `
`

func runnerType(runner platform.BuildRunnerOf) geassv1alpha1.GeassBuildRunnerType {
	if runner.Runner == nil {
		return geassv1alpha1.BuildRunnerGeass
	}
	return runner.Runner.Spec.Type
}

// runnerForBuild finds the runner of a build that has not started, and the service it is for. The service's own setting
// is read as it is saved, not as it was deployed: it takes effect without a deploy.
func (r *GeassBuildReconciler) runnerForBuild(ctx context.Context, build *geassv1alpha1.GeassBuild) (platform.BuildRunnerOf, *geassv1alpha1.GeassApp, error) {
	app := &geassv1alpha1.GeassApp{}
	if err := r.Get(ctx, client.ObjectKey{Name: build.Spec.App, Namespace: build.Namespace}, app); client.IgnoreNotFound(err) != nil {
		return platform.BuildRunnerOf{}, nil, err
	}
	runner, err := platform.ResolveBuildRunner(ctx, r.Client, build.Spec.Project, app.Spec.Build.Runner)
	if err != nil {
		return runner, app, err
	}
	own, err := platform.UsesOwnRegistryLogin(ctx, r.Client, runner, build.Namespace, build.Spec.CredentialRef)
	if err != nil {
		return runner, app, err
	}
	if !own {
		return runner, app, &platform.BuildRunnerProblem{Message: fmt.Sprintf(
			"Set a registry for the organization. Geass does not send the platform's registry login to the build runner %s", runner.Name)}
	}
	return runner, app, nil
}

// serviceArches are the processor types of the servers the service of a build may run on.
func (r *GeassBuildReconciler) serviceArches(ctx context.Context, app *geassv1alpha1.GeassApp, project string) ([]string, error) {
	placement, err := platform.ResolvePlacement(ctx, r.Client, project, app.Spec.RunOn.Tags)
	if err != nil {
		return nil, err
	}
	placement.Ephemeral = true
	var nodes corev1.NodeList
	if err := r.List(ctx, &nodes); err != nil {
		return nil, err
	}
	return platform.ServerArches(nodes.Items, placement), nil
}

// jobOnRunner turns the Job of the built-in runner into the one for the runner.
func jobOnRunner(build *geassv1alpha1.GeassBuild, job *batchv1.Job, runner platform.BuildRunnerOf, arches []string) error {
	if runner.Runner == nil {
		return nil
	}
	job.Labels[platform.LabelBuildRunner] = runner.Name
	job.Spec.BackoffLimit = ptrInt32(0)
	job.Spec.ActiveDeadlineSeconds = pointerTo(int64(platform.BuildRunnerTimeoutMinutes(runner.Runner)) * 60)
	spec := &runner.Runner.Spec
	if spec.Type == geassv1alpha1.BuildRunnerServers {
		return nil
	}
	image, contextDir, dockerfile, err := buildTarget(build)
	if err != nil {
		return err
	}
	pod := &job.Spec.Template.Spec
	container := &pod.Containers[0]
	container.Name = platform.BuildContainerName(build)
	container.TerminationMessagePolicy = corev1.TerminationMessageFallbackToLogsOnError
	for i := range container.VolumeMounts {
		if container.VolumeMounts[i].Name == registryAuthVolume {
			container.VolumeMounts[i].MountPath = registryAuthPath
		}
	}
	platforms := platform.ImagePlatforms(arches)
	var args []string
	switch spec.Type {
	case geassv1alpha1.BuildRunnerBuildKit:
		container.Image = buildKitImage
		dir, file := splitPath(dockerfile)
		args = append(buildctlArgs(spec.BuildKit), "build", "--progress=plain", "--frontend", "dockerfile.v0",
			"--local", "context="+contextDir, "--local", "dockerfile="+dir, "--opt", "filename="+file,
			"--opt", "platform="+platforms, "--output", "type=image,name="+image+",push=true", "--metadata-file", remoteMetadata)
		mountBuildKitCertificates(pod, spec.BuildKit.SecretRef.Name)
	case geassv1alpha1.BuildRunnerDepot:
		container.Image = depotImage
		args = []string{"depot", "build", "--project", spec.Depot.ProjectID, "--platform", platforms, "--push", "--progress", "plain",
			"--metadata-file", remoteMetadata, "--tag", image, "--file", dockerfile, contextDir}
		container.Env = append(container.Env, depotToken(spec.Depot.SecretRef.Name))
	}
	container.Command = append([]string{"sh", "-c", remoteBuildScript, "sh"}, args...)
	container.Args = nil
	// The Job only sends the source and waits for the runner.
	limits := corev1.ResourceRequirements{
		Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("100m"), corev1.ResourceMemory: resource.MustParse("128Mi")},
		Limits:   corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("1"), corev1.ResourceMemory: resource.MustParse("1Gi")},
	}
	for i := range pod.InitContainers {
		pod.InitContainers[i].Resources = *limits.DeepCopy()
	}
	container.Resources = limits
	return nil
}

func splitPath(path string) (dir, file string) {
	at := strings.LastIndex(path, "/")
	return path[:max(at, 1)], path[at+1:]
}

// buildctlArgs is buildctl with the address and the certificates of a runner, which every call needs.
func buildctlArgs(spec *geassv1alpha1.GeassBuildKitRunner) []string {
	args := []string{"buildctl", "--addr", spec.Address,
		"--tlscacert", runnerAuthPath + "/" + platform.SecretKeyBuildKitCA,
		"--tlscert", runnerAuthPath + "/" + platform.SecretKeyBuildKitCert,
		"--tlskey", runnerAuthPath + "/" + platform.SecretKeyBuildKitKey}
	if spec.ServerName != "" {
		args = append(args, "--tlsservername", spec.ServerName)
	}
	return args
}

// mountBuildKitCertificates gives the first container the certificates of a runner.
func mountBuildKitCertificates(pod *corev1.PodSpec, secret string) {
	pod.Volumes = append(pod.Volumes, corev1.Volume{Name: runnerAuthVolume, VolumeSource: corev1.VolumeSource{Secret: &corev1.SecretVolumeSource{SecretName: secret}}})
	pod.Containers[0].VolumeMounts = append(pod.Containers[0].VolumeMounts, corev1.VolumeMount{Name: runnerAuthVolume, MountPath: runnerAuthPath, ReadOnly: true})
}

func depotToken(secret string) corev1.EnvVar {
	return corev1.EnvVar{Name: depotTokenEnv, ValueFrom: &corev1.EnvVarSource{SecretKeyRef: &corev1.SecretKeySelector{
		LocalObjectReference: corev1.LocalObjectReference{Name: secret}, Key: platform.SecretKeyToken}}}
}

// runnerSecret is the Secret a runner's Job needs, and its keys.
func runnerSecret(runner *geassv1alpha1.GeassBuildRunner) (string, map[string]string) {
	switch {
	case runner == nil:
	case runner.Spec.BuildKit != nil:
		keys := map[string]string{}
		for _, key := range []string{platform.SecretKeyBuildKitCA, platform.SecretKeyBuildKitCert, platform.SecretKeyBuildKitKey} {
			keys[key] = key
		}
		return runner.Spec.BuildKit.SecretRef.Name, keys
	case runner.Spec.Depot != nil:
		return runner.Spec.Depot.SecretRef.Name, map[string]string{platform.SecretKeyToken: platform.SecretKeyToken}
	}
	return "", nil
}

// useRunnerSecret points a pod at another Secret with the runner's credentials: the copy in the namespace it runs in.
func useRunnerSecret(pod *corev1.PodSpec, name string) {
	for i := range pod.Volumes {
		if pod.Volumes[i].Name == runnerAuthVolume && pod.Volumes[i].Secret != nil {
			pod.Volumes[i].Secret.SecretName = name
		}
	}
	for i := range pod.Containers {
		for j := range pod.Containers[i].Env {
			if env := &pod.Containers[i].Env[j]; env.Name == depotTokenEnv && env.ValueFrom != nil && env.ValueFrom.SecretKeyRef != nil {
				env.ValueFrom.SecretKeyRef.Name = name
			}
		}
	}
}

// buildWait is why a build cannot start yet. The zero value says that it can.
type buildWait struct{ reason, message string }

func (w buildWait) waits() bool { return w.message != "" }

var waitForOtherBuilds = buildWait{platform.BuildQueuedReason, platform.BuildQueuedMessage}

func waitForRunner(name string) buildWait {
	return buildWait{platform.BuildQueuedReason, "Waits for another build on " + name}
}

// placeOnServers puts a build on the servers of a runner, and says whether it has to wait for one.
func (r *GeassBuildReconciler) placeOnServers(ctx context.Context, job *batchv1.Job, runner *geassv1alpha1.GeassBuildRunner, project string, arches []string) (buildWait, platform.ServersForBuild, error) {
	placement, err := platform.ResolvePlacement(ctx, r.Client, project, runner.Spec.Servers.Tags)
	if err != nil {
		return buildWait{}, platform.ServersForBuild{}, err
	}
	// A build keeps nothing on the server, so it may use one that must not hold data.
	placement.Ephemeral = true
	placement.ApplyToPodSpec(&job.Spec.Template.Spec)
	var nodes corev1.NodeList
	if err := r.List(ctx, &nodes); err != nil {
		return buildWait{}, platform.ServersForBuild{}, err
	}
	var pools geassv1alpha1.GeassNodePoolList
	if err := r.List(ctx, &pools, client.InNamespace(platform.SystemNamespace)); err != nil {
		return buildWait{}, platform.ServersForBuild{}, err
	}
	servers := platform.BuildOnServers(nodes.Items, pools.Items, runner.Spec.Servers, placement, arches)
	if servers.AtOnce == 0 {
		return buildWait{platform.BuildWaitsForServerReason, platform.DescribeBuildServers(placement, arches)}, servers, nil
	}
	if servers.Arch != "" {
		job.Spec.Template.Spec.NodeSelector[corev1.LabelArchStable] = servers.Arch
	}
	return buildWait{}, servers, nil
}

// waitForTurn says whether a build has to wait for the others on its runner, and on the servers as a whole.
func (r *GeassBuildReconciler) waitForTurn(ctx context.Context, job *batchv1.Job, runner platform.BuildRunnerOf, atOnce int) (buildWait, error) {
	running, err := r.runningBuildJobs(ctx)
	if err != nil {
		return buildWait{}, err
	}
	onServers, sameRunner, here := 0, 0, 0
	for _, other := range running {
		if other.Spec.Template.Spec.Containers[0].Name == kanikoContainerName {
			onServers++
		}
		if other.Labels[platform.LabelBuildRunner] == runner.Name {
			sameRunner++
		}
		if samePlacement(&other.Spec.Template.Spec, &job.Spec.Template.Spec) {
			here++
		}
	}
	if runnerType(runner) != geassv1alpha1.BuildRunnerServers {
		if sameRunner >= atOnce {
			return waitForRunner(runner.Name), nil
		}
		return buildWait{}, nil
	}
	if here >= atOnce {
		return waitForRunner(runner.Name), nil
	}
	if onServers >= platform.MaxBuildsAtOnce {
		return waitForOtherBuilds, nil
	}
	return buildWait{}, nil
}

// placeBuild puts a build's Job where its runner runs, gives it what it may use, and says whether it has to wait.
func (r *GeassBuildReconciler) placeBuild(ctx context.Context, build *geassv1alpha1.GeassBuild, job *batchv1.Job, runner platform.BuildRunnerOf, arches []string) (buildWait, error) {
	if runnerType(runner) == geassv1alpha1.BuildRunnerServers {
		wait, servers, err := r.placeOnServers(ctx, job, runner.Runner, build.Spec.Project, arches)
		if err != nil || wait.waits() {
			return wait, err
		}
		setBuildResources(job, servers.Resources)
		return r.waitForTurn(ctx, job, runner, servers.AtOnce)
	}
	// Builds run in the project's region so a project never spends another region's capacity, or pulls its source and
	// pushes its image across regions. They never need the tags a single service asked for, but they check out its source
	// and write its image layers to the node, so they stay on the nodes the project requires.
	placement, err := platform.ProjectJobPlacement(ctx, r.Client, build.Spec.Project)
	if err != nil {
		return buildWait{}, err
	}
	placement.ApplyToPodSpec(&job.Spec.Template.Spec)
	if runner.Runner != nil {
		return r.waitForTurn(ctx, job, runner, platform.BuildRunnerConcurrency(runner.Runner))
	}
	wait, err := r.limitBuild(ctx, job, placement)
	if err != nil || !wait {
		return buildWait{}, err
	}
	return waitForOtherBuilds, nil
}

// remoteBuildFailure says why the Job of a runner outside the servers failed, from the end of its log.
func remoteBuildFailure(build *geassv1alpha1.GeassBuild, output string) string {
	runner := build.Status.Runner
	if runner == nil || (runner.Type != geassv1alpha1.BuildRunnerBuildKit && runner.Type != geassv1alpha1.BuildRunnerDepot) {
		return ""
	}
	if line := connectionFailure(output); line != "" {
		return "Could not connect to " + runner.Name + ": " + line
	}
	return ""
}

// connectionFailure finds the line in a builder's output that says it did not reach its server.
func connectionFailure(output string) string {
	signs := []string{"connection error", "unavailable", "failed to dial", "no such host", "connection refused", "context deadline exceeded",
		"tls: ", "x509: ", "i/o timeout", "unauthenticated"}
	lines := strings.Split(strings.TrimSpace(output), "\n")
	for _, line := range slices.Backward(lines) {
		lower := strings.ToLower(line)
		// What a build step printed can say anything, and is not about the server.
		if !strings.HasPrefix(lower, "error:") || strings.Contains(lower, "failed to solve") {
			continue
		}
		if slices.ContainsFunc(signs, func(sign string) bool { return strings.Contains(lower, sign) }) {
			return truncate(strings.TrimSpace(line), 300)
		}
	}
	return ""
}

func runnerLabels(runner *geassv1alpha1.GeassBuildRunner) string {
	encoded, _ := json.Marshal(platform.GitHubRunsOn(runner))
	return string(encoded)
}
