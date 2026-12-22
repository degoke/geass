<h1 align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="geass-brand/logos/geass-horizontal-dark.svg">
    <img alt="geass" src="geass-brand/logos/geass-horizontal-light.svg" height="56">
  </picture>
</h1>

<p align="center"><strong>Absolute command over servers you already own.</strong><br>
A cloud for your own VPS and bare-metal servers.</p>

<p align="center"><a href="https://rungeass.com"><strong>Website</strong></a> ·
<a href="https://rungeass.com/docs/"><strong>Documentation</strong></a> ·
<a href="https://rungeass.com/docs/getting-started/sign-in/"><strong>Get started</strong></a> ·
<a href="CHANGELOG.md">Changelog</a></p>

<p align="center">
  <a href="https://github.com/degoke/geass/actions/workflows/ci.yml"><img alt="CI" src="https://github.com/degoke/geass/actions/workflows/ci.yml/badge.svg?branch=main"></a>
</p>

Geass gives your own servers the workflow of a managed cloud. You sign up at [rungeass.com](https://rungeass.com), and
you connect a VPS, a bare-metal machine, or a group of both. Then you get these features:

- Projects and environments.
- Deploys from a Docker image, a GitHub repository, or a function.
- Databases with backups, and buckets for files.
- Domains with HTTPS.
- Metrics and logs.

You control Geass from a web dashboard, from a command line, or from an AI agent through an MCP server. You keep the
servers, the data, and the bill for the servers.

## How it works

Geass runs the control plane of your cluster on its own machines: the K3s server, the Geass operator, and your
dashboard. Your apps, databases, and files run only on your servers. Traffic to your apps goes straight to your
servers, not through Geass.

When you connect your first server, Geass makes your cluster. Geass connects to the server over SSH, installs the K3s
agent, and joins the server to the cluster. Geass also keeps K3s, the operator, and the control plane up to date.

The custom resources are `geass.geass.dev/v1alpha1`. You do not need to know Kubernetes to use Geass. For the details,
see [How Geass works](https://rungeass.com/docs/overview/how-it-works/).

## Why Geass

Managed clouds have many features, but they are expensive. VPS providers are cheap, but you must configure, scale, and
route traffic between the machines yourself. An application also needs databases, storage, DNS, certificates, and
backups, and each one is a different tool.

Geass gives you one control plane for all of these tasks, on servers that you control. Geass is for these users:

- Developers and small teams that use VPS or bare-metal servers.
- Teams that must keep their data and workloads on hardware that they can identify.

## Features

- **Services.** Deploy a Docker image, a GitHub repository that Geass builds in the cluster, or a
  [function](https://rungeass.com/docs/guides/functions/). A function runs on Bun, Node.js, or Python, as a server or
  as an event handler, and it can run on a cron schedule. You review your changes, and then you deploy them together.
  Geass also gives you pull request environments and signed webhooks.
- **Databases and storage.** Run PostgreSQL, MySQL, MariaDB, Redis, and SQLite. Share one database server between
  many databases. Resize Longhorn volumes. Keep files in buckets on SeaweedFS, Garage, or AWS S3. Make
  [backups and restore them](https://rungeass.com/docs/guides/backups-and-restore/) from a bucket in your own AWS
  account.
- **Domains and HTTPS.** Geass uses Cloudflare for DNS and Let's Encrypt for certificates.
- **Scaling and placement.** Set replicas and CPU autoscaling. Use regions and node tags to select where a workload
  runs. Use [compliance tags](https://rungeass.com/docs/guides/compliance-tags/) to keep a project on the machines that
  you select. Let [idle services sleep](https://rungeass.com/docs/guides/scale-to-zero/).
- **Machines at a cloud (experimental).** Connect Amazon EC2, DigitalOcean, Hetzner, or your own webhook. Geass can
  then create a server at that cloud.
  It can also run a [node pool](https://rungeass.com/docs/guides/node-pools/). A node pool adds machines when pods
  cannot start, and it removes idle machines. It never goes above the maximum that you set.
- **Isolation by default.** A project cannot connect to another project until you allow it.
- **Observability.** See metrics and live logs with history. Metrics are an add-on that you turn on. Open a
  terminal in a service. Send queries to a database.
- **Automation.** Use the [command line](https://rungeass.com/docs/guides/command-line/), the
  [MCP server](https://rungeass.com/docs/guides/mcp-server/), or the versioned
  [JSON API](https://rungeass.com/docs/reference/rest-api/). All three use the same access rules as the dashboard.

## Limits

Know these limits before you use Geass:

- You operate your servers. Geass does not patch the operating system of your servers.
- Machines that Geass creates at a cloud are experimental. They cost money until you remove them.
- The Amazon EC2 driver has run against a live account, in one region. The other cloud drivers come from the
  documentation of each provider, and only a simulation has tested them.

For all of the limits, see [What is Geass](https://rungeass.com/docs/overview/introduction/).

## Get started

You need a Linux server with an amd64 or arm64 processor, SSH access, and ports 80 and 443 open to the internet. For
all of the requirements, see [Server requirements](https://rungeass.com/docs/getting-started/requirements/).

1. [Sign up](https://rungeass.com/docs/getting-started/sign-in/) for a Geass account.
2. [Connect a server](https://rungeass.com/docs/getting-started/add-servers/). Geass makes your cluster and your
   dashboard.
3. [Deploy your first app](https://rungeass.com/docs/getting-started/first-app/).
4. [Connect your domain](https://rungeass.com/docs/getting-started/connect-domain/).

## Use the command line and AI agents

```bash
curl -sfL https://github.com/degoke/geass/releases/latest/download/install-cli.sh | sh
geass login --url https://geass.example.com      # shows a code to approve in the dashboard
geass deploy web --wait                          # if the build or the rollout fails, exits non-zero and says why
geass logs web -f --level error
claude mcp add geass -- geass mcp                # an AI agent can deploy and monitor, as your token allows
```

The command line and its MCP server are one binary. For more information, see the
[command line guide](https://rungeass.com/docs/guides/command-line/) and the
[MCP server guide](https://rungeass.com/docs/guides/mcp-server/).

## Releases and versions

All of the release files have the same version, `vMAJOR.MINOR.PATCH`. Geass is not at version 1.0 yet. For the
changes in each release, see the [changelog](CHANGELOG.md). For the release procedure, see
[docs/releasing.md](docs/releasing.md).

## Build from source and contribute

The file [docs/development.md](docs/development.md) tells you about the repository layout, the build, all of the
tests, and how to run Geass against a cluster on your machine. To propose a change, read
[CONTRIBUTING.md](CONTRIBUTING.md). To write user documentation, follow
[docs/writing-style.md](docs/writing-style.md).

```bash
make build-cli        # the command line, into bin/ (needs only Go)
make test             # unit tests against a real API server (envtest)
make help             # every target
```

To report a security problem, use the private procedure in [SECURITY.md](SECURITY.md). Follow the
[code of conduct](CODE_OF_CONDUCT.md).

## License

Copyright 2026 Adegoke Adewoye. For the terms, see [LICENSE](LICENSE).
