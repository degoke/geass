---
title: "Build runners"
description: "Select where Geass builds images: servers that you keep for builds, GitHub Actions, your own BuildKit server, or Depot."
---

A build runner is the place where Geass builds the image of a service from a repository. The built-in runner builds on
the same servers that run your services. To move builds to another place, add a runner and select it.

| Runner | Where the build runs | What you need |
| --- | --- | --- |
| **Built-in** | The servers that run your services | Nothing |
| **Build servers** | Servers that you keep for builds | A free server, or a [server pool](/docs/guides/node-pools/) |
| **GitHub Actions** | A workflow in the repository of the service | One workflow file in each repository |
| **BuildKit** | Your own BuildKit server | A BuildKit server that uses TLS client certificates |
| **Depot** | Your project at Depot | A Depot account |

All runners push the image to [your registry](/docs/guides/github-and-builds/#set-the-registry). Geass then deploys the
image as usual.

## Before you start

- You need an admin login. Only a platform admin can add **Build servers**.
- Set a registry. A runner outside your servers gets the login of the registry that your organization set. Geass never
  sends the registry login of the platform to the BuildKit or Depot runner of an organization.
- Decide who can see your source code. A BuildKit server and Depot get the source code of each build, and the registry
  login.

## Add a runner

1. Open **Settings** → **Connectors** → **Build runners**.
2. Click **Configure** on the card of the runner.
3. Enter the settings, and save them. Geass tests the runner. The list shows **Ready**, or the problem.
4. In **Build on**, select the runner.

To add a runner for one project only, open the **Settings** → **Builds** of the project. Other projects cannot use this
runner. You cannot add **Build servers** there.

With the command line, use `geass runners add`. See the [reference](/docs/reference/cli/#geass-runners).

## Select where a service builds

You can select a runner at each of these levels. Geass uses the first selection that it finds:

1. The service: **Settings** → **Build** → **Build on**.
2. The project: **Settings** → **Builds** → **Build on**.
3. Your organization: **Settings** → **Connectors** → **Build runners** → **Build on**.
4. The platform.

Without a selection, Geass uses the built-in runner. To use the built-in runner for one service or project, select
**Built-in**.

A new selection applies from the next build. It does not start a build. To build now, run `geass build <service>`.

Geass never changes to another runner by itself. If the selected runner does not work, the build fails and shows the
reason.

## Build servers

Builds use much memory and CPU. When builds run on their own servers, they do not slow down your services.

1. Add a **Build servers** runner.
2. In **Servers to keep for builds**, select the servers.
3. Save the runner, and select it in **Build on**.

Geass gives each server the tag `builds`, and reserves the server for work with that tag. A service that already runs
on the server stays there until its next deploy. Select a new or empty server when you can. Geass refuses the selection
if no server is left for your services.

- Each server runs one build at a time.
- A build can use up to 80% of the server. To use less, set **Memory limit per build** and **CPU limit per build**.
- To use a [server pool](/docs/guides/node-pools/), add `builds` to the reserved tags of the pool. The pool adds a server
  when a build waits, and removes it when it is idle. The pool can have a minimum of zero servers.
- A project that [requires tags](/docs/guides/compliance-tags/) builds only on build servers that also have those tags.

When you remove the runner, the servers keep the tag. To use a server for services again, remove its `builds` tag.

## GitHub Actions

Geass starts a workflow in the repository of the service. The workflow builds the image and pushes it. Then Geass
deploys the image.

1. Add a **GitHub Actions** runner. In **Runner labels**, enter the labels of the GitHub runner, for example
   `ubuntu-latest`.
2. Give the GitHub App the **Actions: Read and write** permission. See
   [Allow Geass to start workflows](#allow-geass-to-start-workflows).
3. Select the runner in **Build on**.
4. The runner shows each repository that has no workflow file. Click **Add the workflow file**. GitHub opens an editor
   with the file.
5. Commit the file to the default branch.
6. In Geass, click **Test**.

The file is `.github/workflows/geass-build.yml`. It is the same for each repository, and it needs no changes. Geass does
not write to your repository, so you must commit the file yourself.

### Give the workflow access to your registry

For a repository on `ghcr.io`, the workflow uses the token of GitHub Actions. The package must give the repository
write access.

For all other registries, add these secrets to the repository, or to the organization on GitHub:

| Secret | Value |
| --- | --- |
| `GEASS_REGISTRY_USERNAME` | The user name for the registry |
| `GEASS_REGISTRY_PASSWORD` | The password or token |

Geass never sends its registry login to GitHub.

### Allow Geass to start workflows

A GitHub App that Geass registers now asks for the **Actions** permission. For an app that you registered earlier, do
these steps:

1. On GitHub, open the **Permissions & events** page of the app.
2. Set **Actions** to **Read and write**, and save the page.
3. Accept the new permission on the installation. GitHub sends an email to the owner.

You need this permission only for this runner.

### Read the result

The **Build Logs** tab links to the run with **Open in GitHub**. The log shows in Geass after the run ends. If you cancel
the build in Geass, Geass cancels the run.

[**Wait for CI**](/docs/guides/github-and-builds/#wait-for-ci) ignores the check of the Geass workflow. So builds do not
wait for each other.

:::caution
Do not use a self-hosted GitHub runner with a public repository. A pull request from another person can run code on the
machine of the runner.
:::

## BuildKit

Geass sends the source code to your BuildKit server. The server builds the image and pushes it.

Your server must require TLS client certificates. For example:

```bash title="Start BuildKit with certificates"
docker run -d --name buildkitd --privileged -p 1234:1234 \
  -v "$PWD/certs:/certs:ro" moby/buildkit:v0.35.2 \
  --addr tcp://0.0.0.0:1234 \
  --tlscacert /certs/ca.pem --tlscert /certs/server.pem --tlskey /certs/server-key.pem
```

:::danger
Do not open a BuildKit port without client certificates. Each person who can connect to it can run code on the server.
:::

Add a **BuildKit** runner with these settings:

| Setting | Value |
| --- | --- |
| **Address** | `tcp://build.example.com:1234`. The runner of an organization needs a public address. |
| **Name in the server's certificate** | Only if the certificate has a different name from the address. |
| **CA certificate** | The certificate that signed the server certificate, in PEM format. |
| **Client certificate**, **Client key** | The certificate and key that Geass uses to connect, in PEM format. |

Projects that use the same BuildKit server share its build cache. To keep a project separate, give it its own server.

## Depot

1. In Depot, create a project and a project token.
2. In Geass, add a **Depot** runner. Enter the **Project ID** and the **Project token**.

Projects that use the same Depot project share its build cache. To keep a project separate, give it its own Depot
project.

## Limits

| Setting | Default | Range |
| --- | --- | --- |
| **Builds at the same time** | 5 | 1 to 50. **Build servers** run one build on each server, up to 10 in total. |
| **Time limit in minutes** | 60 | 1 to 360 |

A build on a runner that you add gets one attempt. Geass asks an external runner for the processor type of your servers,
such as `linux/arm64`. For a type that the runner does not have, the build can be slow.

## Projects that require server tags

A project that [requires tags](/docs/guides/compliance-tags/), for example `hipaa`, cannot use GitHub Actions, BuildKit,
or Depot. These runners take the source code away from the servers that the project requires. To permit this for a
runner, a platform admin turns on **Allow projects that require server tags**.

## Test, change, or remove a runner

- **Test** checks the runner again.
- **Edit** changes the settings. To keep a stored credential, leave its field empty.
- **Remove** deletes the runner and its stored credentials. First, select another runner where this one is selected.

## Troubleshooting

| Message | Fix |
| --- | --- |
| `Waits for a server with the tag builds` | No build server is ready. Add a server, or add the missing tag to a server. |
| `Waits for another build on <runner>` | The runner is full. Wait, or increase **Builds at the same time**. |
| `add .github/workflows/geass-build.yml to the default branch of <repository>` | Commit the workflow file to the default branch. |
| `approve the Actions permission for the Geass GitHub App` | See [Allow Geass to start workflows](#allow-geass-to-start-workflows). |
| `replace .github/workflows/geass-build.yml in <repository> with the file that Geass shows` | The file was changed. Delete it on GitHub and click **Test**. Then click **Add the workflow file**, and commit the new file. |
| `the workflow ended, but did not push <image>` | Open the run in GitHub, and read the push step. |
| `The build runner <name> does not exist` | Someone removed the runner. Select another one in **Build on**. |
| `The project requires servers with the tags …` | See [Projects that require server tags](#projects-that-require-server-tags). |
| `Set a registry for the organization …` | Set a registry of your own under **Settings** → **Registry**. |

## Related

- [GitHub and builds](/docs/guides/github-and-builds/)
- [Server pools and autoscaling](/docs/guides/node-pools/)
- [Connect GitHub](/docs/guides/connectors/github/)
- [Compliance tags](/docs/guides/compliance-tags/)
