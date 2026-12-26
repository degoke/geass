# Design: build runners

Status: built, 2026-12-26. The user documentation is
[Build runners](../website/src/content/docs/docs/guides/build-runners.md).

The code is in `internal/controller/build_runner.go`, `build_github.go`, and `geassbuildrunner_controller.go`, with the
shared rules in `pkg/platform/buildrunner.go` and the API in `internal/dashboard/build_runners.go`.

These parts are still to be tried by hand: a build with a real GitHub repository, a build with a real Depot project, and
a build for arm64 servers. BuildKit was tried with a real server and TLS client certificates.

## Problem

Geass builds a repository on the customer's own servers, next to the customer's services. The customer cannot change
where a build runs. A build can use at most 4 GiB of memory and 4 CPUs, and it takes capacity from the services.

## Goal

A customer connects a **build runner** under **Settings** > **Connectors**, as they connect AWS or Cloudflare. Then
they select the runner for all services, for a project, or for one service.

| Runner | Where the build runs | What the customer gives | Who can add it |
| --- | --- | --- | --- |
| **Geass** (built in) | On any of the customer's servers, as today | Nothing | Always there |
| **Dedicated servers** | On connected servers or a pool that Geass keeps for builds | The servers or the pool | Platform admin |
| **BuildKit** | On the customer's own BuildKit server | An address and TLS certificates | Admin of the scope |
| **Depot** | On Depot | A project ID and a token | Admin of the scope |
| **GitHub Actions** | On GitHub's runners or the customer's self-hosted runners | A workflow file in the repository | Admin of the scope |

The default does not change. An installation that adds no runner builds as it does today.

These items are not in scope: a Geass agent for any machine, GitLab and other CI systems, and builds without a
Dockerfile. A customer who has a spare machine can add it as a dedicated server, or run BuildKit on it.

## Select a runner

Geass uses the first runner that is set, in this order:

1. The service.
2. The project.
3. The organization.
4. The platform.
5. The built-in runner, `geass`.

A service or a project can select `geass` by name. This is how it opts out of a default that is set above it.

These rules apply:

- **No silent fallback.** If the selected runner does not work, the build fails or waits, and says why. A build that
  moved by itself could put source code in a place that the customer did not select.
- **A new runner does not start a build.** The change applies from the next build, without a deploy.
- **A build keeps its runner.** Geass records the runner when the build starts. A later change does not affect that
  build.
- **A runner in use cannot be deleted.** The refusal lists the services, projects, and organizations that select it.

## API

### New kind: `GeassBuildRunner`

Create it with `kubebuilder create api`. It is not a new provider of `GeassCloudConnection`, because that kind
requires a secret, and two of the runners have none.

```go
type GeassBuildRunnerSpec struct {
	// +kubebuilder:validation:Enum=Servers;BuildKit;Depot;GitHubActions
	Type    BuildRunnerType `json:"type"`
	Project string          `json:"project,omitempty"` // Scope, with the same meaning as on GeassCloudConnection.
	Org     string          `json:"org,omitempty"`

	// The one that matches Type is set. An XValidation rule checks this.
	Servers       *ServersRunner       `json:"servers,omitempty"`       // tags, maxMemory, maxCPU
	BuildKit      *BuildKitRunner      `json:"buildKit,omitempty"`      // address, serverName, secretRef
	Depot         *DepotRunner         `json:"depot,omitempty"`         // projectID, secretRef
	GitHubActions *GitHubActionsRunner `json:"githubActions,omitempty"` // runsOn, workflow

	MaxConcurrent  int32 `json:"maxConcurrent,omitempty"`  // Not for Servers, which counts by server.
	TimeoutMinutes int32 `json:"timeoutMinutes,omitempty"` // Default 60.

	// AllowRequiredTags lets projects with required tags use a runner outside their servers. See Security.
	AllowRequiredTags bool `json:"allowRequiredTags,omitempty"`
}
```

The status has a `Ready` condition, the time of the last test, and its message.

### New fields on existing kinds

All of them are optional, so `make crd-compat` passes.

| Kind | Field |
| --- | --- |
| `GeassApp` | `spec.build.runner` |
| `GeassProject`, `GeassOrganization`, `GeassPlatformConfig` | `spec.buildRunner` |
| `GeassBuild` | `status.runner`: `name`, `type`, `externalID`, `url`, `requestID` |

**Do not add the runner to `GeassBuildSpec`.** `gitBuildName` makes the name of a build from a hash of that spec. A
runner in the spec gives each service a new build when the setting changes. The build controller resolves the runner
when the build starts, and writes it to the status.

### REST API, command line, and MCP

- `GET` and `POST /api/v1/build-runners`. `GET`, `PATCH`, and `DELETE /api/v1/build-runners/{name}`.
- `POST /api/v1/build-runners/{name}/test`.
- `POST /api/v1/build-runners/default` selects the runner of a project or an organization. A service has the field
  `buildRunner`. The build in the status of a service has `runner`, `runURL`, and `waitingFor`.
- `geass runners list`, `show`, `add`, `update`, `use`, `test`, and `remove`.
- MCP tools that list, select, and test runners. No tool adds one, because a runner has credentials and gets source code.

An answer never contains a token or a key. It says only that one is saved.

## Build controller

`GeassBuildReconciler` makes the Job of the built-in runner. `jobOnRunner` changes that Job for the build servers,
BuildKit, and Depot. GitHub Actions has no Job, so `build_github.go` starts and follows the run.

These parts stay shared by all runners: the commit lookup, **Wait for CI**, the registry policy, the commit status,
the log archive, and the removal of old builds. The rollout uses only `status.image` and `status.imageDigest`, so it
does not change.

The name of each Job ends in `-kaniko`, for all runners. The name of the container is the one of the builder. Use
`platform.BuildContainerName` to get it.

### Processor type

Kaniko builds for the processor of the server that it runs on. An external runner can have a different processor.
GitHub's `ubuntu-latest` is amd64, and the customer's servers can be arm64. So Geass sends the platform to every
external runner. It takes the platform from the servers that the service can run on. If these servers have both types,
it asks for both.

## Dedicated servers

The customer selects servers or a pool. Geass adds the reserved tag `builds` to them. A reserved tag already keeps
other new work off a server. The build Job gets the matching node selector and toleration.

The placement of a build is the project's region, the project's required tags, and the tags of the runner. If no
server has all of them, the build waits and names the tags that are missing.

Five rules make this work:

1. `Placement.Jobs()` drops tags, so the tags of the runner are added after that call.
2. The builds of each runner are counted separately. A full set of ordinary servers does not stop an idle build server.
   The total for build servers is at most 10.
3. A build tolerates the `geass.dev/ephemeral` taint, because a pool can hold no data. A build keeps nothing on the
   server after it ends.
4. For a pool at zero servers, the limits come from the size of the pool.
5. For a pool, the number of builds at one time is its maximum number of servers. A build that waits has a pod only
   then, and the pool grows for that pod.

A build with the built-in runner requests only 128 MiB, so that it can start on a full server. On a dedicated server, a
build requests its full limit. The pool then adds a server for the next build, and does not put many builds on one server. The default limit
is 80% of the server, without the 4 GiB maximum. `maxMemory` and `maxCPU` lower it. Each server runs one build at a
time.

The pool does not remove a server during a build, because the build pod has an `emptyDir` volume.

The tag does not move the services that already run on the server, and the dashboard has no button that moves them. So
the form shows how many services are on each server, and recommends a new server or an empty one.

## BuildKit

The build is still a Job on the customer's servers, but it is small. It clones the commit, as today. Then `buildctl`
sends the files to the remote server, which builds and pushes the image:

```bash
buildctl --addr tcp://build.example.com:1234 \
  --tlscacert /tls/ca.pem --tlscert /tls/cert.pem --tlskey /tls/key.pem \
  build --frontend dockerfile.v0 --local context=... --local dockerfile=... \
  --opt platform=linux/amd64 \
  --output type=image,name=<image>,push=true --metadata-file /tmp/metadata.json
```

- The digest is `containerimage.digest` in the metadata file. The script of the container writes it to the termination
  message, where the controller already reads the digest.
- The log is the log of the pod. Live logs work without a change.
- **Client certificates are required.** Geass refuses an address without them. The BuildKit documentation says that
  TCP without mutual TLS is dangerous, because a `RUN` step can then call the BuildKit API.
- **Test** runs `buildctl debug workers` in a Job on the customer's servers. It does not run in the operator. On
  hosted Geass, the operator is on another network, and must not connect to an address that a customer enters.
- An organization on shared servers builds in a namespace that can reach only public addresses. Its BuildKit server
  must have a public address. The form refuses a private one.

## Depot

Depot uses the same Job as BuildKit, with the command `depot build --project <id> --push --platform --metadata-file`.
The token is in `DEPOT_TOKEN`. The form recommends one Depot project for each Geass project, because a Depot project
shares its cache.

## GitHub Actions

Geass starts a workflow in the customer's repository. The workflow builds and pushes the image. Then Geass reads the
digest from the registry, and deploys it.

### Set up

1. The customer selects **GitHub Actions** and a runner label, such as `ubuntu-latest` or `self-hosted`.
2. For each repository, Geass shows the workflow file, with a link that opens it in the GitHub editor. The customer
   commits it.
3. **Test** makes sure that the file is on the default branch, and that the App has the permission.

Geass does not commit the file. That needs write access to the code and the workflows of each repository, which is too
much for one file.

The file is `GitHubWorkflow` in `pkg/platform/buildrunner.go`. It is the same for every repository. Geass sends what
differs as inputs, which includes the host of the registry.

For a registry other than GHCR, the file reads the login from the secrets `GEASS_REGISTRY_USERNAME` and
`GEASS_REGISTRY_PASSWORD`, which the customer adds. **Geass
never sends its registry login to GitHub.** Everyone who can change the workflow could read it.

### Run

1. Geass makes a random request ID, and writes it to the build's status.
2. Geass looks for a run with that ID in its name. This prevents a second run if the operator restarted while it started the run.
3. Geass starts the workflow on the **default branch**, and sends the commit as `revision`. GitHub needs the file on
   the default branch. This also stops a pull request from changing the workflow that builds it.
4. Geass saves the run's ID and URL, and checks the run every 15 seconds.
5. The run pushes `<repository>:geass-<request ID>`. When the run succeeds, Geass reads the digest of that tag. If the
   tag does not exist, the build fails.

The tag is different for each run, so an old image is never taken for a new one. The operator already reads images
from registries in `sealed_env.go`. GitHub does not have to connect to Geass, so this also works for a dashboard
without a public address.

A cancel in Geass cancels the run. When `timeoutMinutes` ends, Geass cancels the run, and the build fails.

### Logs

While the run works, the dashboard shows its state and a link to GitHub. When it ends, Geass gets the log of the job.
The log archive then works as it does for other builds.

### Permission

The GitHub App needs one new permission, **Actions: write**. The owner of each installation must approve it.

- Add it to the manifest for new Apps.
- Do not add it to `NeededPermissions`. That list causes a warning for every customer, and most do not use this
  runner. Check it only for the GitHub Actions runner.
- Hosted Geass has one App for all customers. A new permission sends an approval request to each of them.

### Wait for CI

**Wait for CI** reads all the checks of a commit, and a Geass run is also a check. Without a change, one build can
block or fail another build of the same commit. Leave out the checks named `geass-build`.

### Self-hosted runners

GitHub warns against self-hosted runners for public repositories, because a pull request can run code on them. The
form shows this warning when the label is not a GitHub-hosted one. Geass already ignores pull requests from forks. But
other workflows in the repository can still use the runner.

## Security

| Risk | Rule |
| --- | --- |
| Source code leaves the customer's servers | Only an admin adds an external runner. The form names what the runner receives. |
| A project with required tags, such as `hipaa`, builds outside its servers | Refused, unless a platform admin sets `allowRequiredTags` on the runner. |
| A customer's Dockerfile runs without the sandbox | Dedicated servers keep the sandbox rules. External runners are not on Geass servers. |
| One organization uses the runner of another | The scope is checked when the runner is selected, and again when the build starts. |
| The platform's registry login reaches an external builder | An organization's BuildKit or Depot runner needs the organization's own registry. Geass refuses the build without it. |
| A builder keeps data between projects | A project can have a runner of its own. The docs recommend it for Depot and BuildKit. |
| A key leaks | The keys are in a Secret in `geass-system`. The copy for a build is removed when the build ends, as today. |

The owner of a BuildKit server can read the source code and use the registry login of each build. The form says so.

## Dashboard

**Settings** > **Connectors** gets a section **Build runners**, after **Server clouds**. It has a card for each type.
A card opens a drawer with the form, **Test**, and **Remove**. An organization can have more than one runner of a
type.

| Place | Control |
| --- | --- |
| **Settings** > **Connectors** > **Build runners** | The runners, and the default for the organization |
| Project settings > **Builds** | **Build on**, and the runners of the project |
| Service **Settings** > **Build** | **Build on** |
| Deployment details | The name of the runner, and **Open in GitHub** for a GitHub run |

The first option in **Build on** is **Default**, with the name of the runner that it gives now. Hide the control if
there is no runner to select.

## Failures

| Problem | What the build says |
| --- | --- |
| No server has the tags | `Waits for a server with the tags builds, hipaa` |
| The runner is full | `Waits for another build on <runner>` |
| The BuildKit server does not answer | `Could not connect to <runner>` and the error |
| The workflow file is missing | `Add .github/workflows/geass-build.yml to the default branch of <repository>` |
| The permission is missing | `Approve the Actions permission for the Geass GitHub App` |
| The run succeeded without an image | `The workflow ended, but did not push <image>` |
| The runner was deleted | `The build runner <name> does not exist` |

## Tests

- **Selection:** each level, the `geass` opt-out, a wrong scope, and a deleted runner.
- **No rebuild:** a new runner, and an update from a release without this feature, do not change the name of a build.
- **Dedicated servers:** a full set of ordinary servers does not block an idle dedicated server. A pool at zero
  servers adds one, and three builds make the pool grow to three. A build starts on a server with the ephemeral taint.
- **GitHub Actions:** a fake GitHub API, with a restart after the start of a run, a cancel, a timeout, a missing
  permission, and a run without an image.
- **BuildKit:** the command of the Job, and the digest that its script returns.
- **Tenancy:** an organization cannot read, select, or test the runner of another organization.
- **By hand, before the release:** one real GitHub repository, one Depot project, and one arm64 server.

## Related: Kaniko

Geass builds with `gcr.io/kaniko-project/executor:v1.23.2`. Google archived that project in June 2025, and Chainguard
maintains a fork. The built-in runner still uses it. The BuildKit client is now in Geass, so a later change can use
BuildKit for the built-in runner too.

## Decisions

| Question | Decision |
| --- | --- |
| Can a project admin add a runner? | Yes, for BuildKit, Depot, and GitHub Actions in that project. Only a platform admin can reserve servers. |
| Do new GitHub Apps ask for **Actions: write**? | Yes. Tell the customers of hosted Geass before its App asks for the permission. |
| Can a project with required tags build outside its servers? | No, unless a platform admin permits it. |
