---
title: "How Geass works"
description: "The architecture a user needs: the control plane that Geass runs, your servers, the dashboard, how Deploy changes reaches a workload, and where state lives."
---

Each customer of Geass has a cluster of their own. Geass runs the control plane of the cluster, the Geass operator,
and the dashboard on its own machines. Your servers join the cluster as nodes, and run your workloads. The dashboard
saves what you ask for in the control plane. The operator turns it into running workloads on your servers. The `geass` command line and its MCP server reach the same dashboard through an API, so they follow the same
path. This page describes the parts, how a change moves through them, and where your data lives.

## The parts

- **The control plane.** A [K3s](https://k3s.io/) server for your cluster, on Geass machines. It keeps the state of
  the cluster and runs no workloads. Each customer has a control plane of their own, with its own certificate
  authority. Customers share no network, no join token, and no credentials.
- **The operator.** The Geass operator of your cluster, on Geass machines, beside your control plane. It manages
  nodes, node pools, projects, services, builds, terminal sessions, databases, buckets, backups, connections, and the
  platform settings.
- **The dashboard.** A React application that your operator serves at the address of your dashboard. The dashboard has
  no database of its own: its HTTP API reads and writes the state in the control plane. People sign in through their Geass account.
  The dashboard also accepts API tokens for scripts. The same process serves the versioned JSON API under `/api/v1`.
  A stream of change events (`/api/events`) keeps open browser tabs current.
- **Your servers.** Each server runs the K3s agent and your workloads. The agent opens an outbound connection to the
  control plane. The control plane reaches logs, terminals, and services on your servers through that connection. Your
  servers need no inbound port for the control plane. See [Connect a server](/docs/getting-started/add-servers/).
- **Add-ons.** The operator installs add-ons on your servers. A new cluster has these add-ons on:
  - cert-manager.
  - Fluent Bit with VictoriaLogs for log history.

  A new cluster has these add-ons off:
  - A lite Prometheus stack for metrics and alerts. To turn it on, open **Settings** → **Add-ons**.
  - Longhorn for database and object storage volumes. The operator turns it on when the cluster first has two ready
    servers.

  The operator adds other add-ons when you first need them: CloudNativePG when you create a PostgreSQL database, and
  the operators for MySQL and MariaDB. When you set up object storage, the operator runs the
  server that you selected, SeaweedFS or Garage, at a pinned version.

  KEDA and its HTTP add-on are also opt-in. They let a service sleep when idle. See
  [Sleep when idle](/docs/guides/scale-to-zero/).
- **Your workloads.** What the operator runs on your servers for your services, databases, and buckets: containers,
  volumes, routes, and jobs. Each project environment is kept apart from the others.
- **Connectors.** Optional links to Cloudflare, GitHub, AWS, and PlanetScale, and to the clouds that create machines for
  the cluster. The operator calls their APIs with credentials that you saved.
- **Node pools.** A node pool adds and removes nodes. For a node whose machine Geass creates, the operator does these
  steps:
  1. It asks the cloud for the machine.
  2. It logs in to the machine over SSH with a key of its own.
  3. It installs the K3s agent.
  4. Later, it drains the node and deletes the machine.

  See [Node pools and autoscaling](/docs/guides/node-pools/).
- **The command line and the MCP server.** One program, `geass`, that you install on your own machine. The program
  calls `/api/v1` on the dashboard with an API token. You get the token when you approve a code in the dashboard
  (`geass login`). The program never talks to the control plane directly. `geass mcp` runs the same program as a Model Context
  Protocol server. See [Command line](/docs/guides/command-line/) and
  [MCP server for AI agents](/docs/guides/mcp-server/).

```text
      you: a browser, the geass command line, an AI agent (geass mcp), or scripts
                            |
                 HTTPS to the address of your dashboard
                            |
+------------------------ Geass machines ------------------------+
|  your dashboard and your Geass operator                         |
|  your control plane: a K3s server with the state of the cluster |
+-----------------------------------------------------------------+
        ^  outbound connection from the K3s agent of each server
        |
+------------------------+          +------------------------+
| your server            |  overlay | your server            |
| K3s agent, Traefik     |<-------->| K3s agent, Traefik     |
| add-ons, your workloads|  network | add-ons, your workloads|
+------------------------+          +------------------------+
        ^
        |  visitors: HTTP and HTTPS on ports 80 and 443, straight to your servers

operator --> GitHub, Cloudflare, AWS (S3, IAM), PlanetScale      (only what you connect)
operator --> a cloud's API to create and delete machines          (only if you connect one)
```

## What runs where

| Component | Runs on |
| --- | --- |
| The control plane, the operator, and the dashboard | Geass machines |
| The K3s agent, Traefik, and the other system components of K3s | Your servers |
| Services, databases, buckets, and add-ons | Any of your servers that they are allowed on. The region of the project and the node tags that you set decide. See [Scaling and placement](/docs/guides/scaling-and-placement/) |

## How a change flows

This section follows the flow of a new service, from [Deploy your first app](/docs/getting-started/first-app/).

1. **You add a service.** The dashboard saves the service as a draft, with one pending change. The operator reports that the service waits for deployment. Nothing runs for the service yet.
2. **You edit the service.** When you save settings or variables, the dashboard saves the edit as a pending change. The top bar of the project counts the pending changes.
3. **Some settings do not wait.** Some settings are live: a replica count, autoscaling, sleep when idle, the domain and HTTPS, metrics, and a few more. The operator applies these settings immediately, even while the rest waits for a deploy. The dashboard reports `Saved and applied`.
4. **You click Deploy changes.** For every pending resource in the environment, the dashboard does these steps:
   1. It checks that the cluster has room for the resource.
   2. It marks the resource as deployed.
   3. It saves a snapshot of the settings.
   4. It clears the pending changes.
   5. For a service, it records a deployment for the history.
5. **The operator applies the change.** The operator works from the snapshot, with the live settings on top. For a service, the operator starts its containers, gives it a private address, and routes its hostname to it. The operator also adds the variables of the service, and an autoscaler or metrics, when you asked for them.

   For a service that sleeps when idle, the operator also sets up KEDA to wake it. For a function with schedules, the operator sets up a scheduled run for each schedule. For a service built from a GitHub repository, the operator first runs a Kaniko build. For a database, the operator creates the database server and its volume. For a bucket, the operator creates the bucket and its credentials.
6. **Status comes back.** The operator reports the result and the URL. The dashboard shows the status as **Setting up**, then **Ready**, or **Failed**.

A deploy that fails does not retry for ever. After repeated failures, the resource stops and shows **Failed**. The resource then waits for you to click **Retry**.

### From the command line or an agent

`geass deploy web --wait` follows the same flow. The command makes one or two calls to `/api/v1`. The dashboard turns these calls into the operation behind the matching button, so the same rules apply:

- New services are drafts.
- Edits wait as pending until a deploy.
- The role of the token decides what is allowed.

With `--wait`, the command keeps reading the status of the service until the operator reports it **Ready** or **Failed**. The command then exits with a code that a script can act on. `geass mcp` offers an agent the same operations as tools. See [Command line](/docs/guides/command-line/).

Deletes go the other way. When you delete a resource, the operator removes what it created, in the cluster and outside it, for example an S3 bucket or an IAM user. Only then does the resource go away.

## Where state lives

| What | Where |
| --- | --- |
| Projects, services, databases, buckets, nodes, connections, the platform settings, and their pending changes | The control plane of your cluster, on Geass machines |
| API tokens (a hash of each secret), including the tokens that `geass login` and agents hold | The control plane |
| Command-line sign-ins that wait for approval | The memory of the operator only, for 10 minutes. A restart of the operator cancels them |
| The saved logins of the command line | `config.json` in the `geass` folder of the user configuration directory, on the machine where you ran `geass login`. The file holds a token, so its mode is `0600` |
| Service secrets, shared project secrets, and connection credentials | The control plane |
| TLS certificates | cert-manager keeps them in the control plane |
| Plain service variables | The settings of the service |
| PostgreSQL, MySQL, MariaDB, and SQLite data | Volumes on your servers. Geass turns on Longhorn when the cluster gets a second server. With Longhorn, a volume keeps one copy on each server, up to three. Without Longhorn, a volume is on one server |
| Redis data | Memory only. Geass runs Redis without persistence |
| In-cluster bucket contents | The object storage server (SeaweedFS or Garage), on one volume on your servers |
| AWS S3 buckets | Your AWS account |
| Database backups | A bucket in your AWS account that you select in **Project settings** |
| Usage metrics: the CPU, memory, network, and disk use of your services and servers | A metrics store on Geass machines, with a label for each customer. Your dashboard reads only your metrics |
| Other metrics | Prometheus on your servers, when you turn on the monitoring add-on |
| Log history | VictoriaLogs on your servers: 7 days by default |
| Container images you build | The registry that you configure |

Database backups to S3 are the only backups of the contents of your databases. See
[Backups and restore](/docs/guides/backups-and-restore/).

## Names

The name of a service is its ID, which Geass generates. The dashboard shows a display name that you can change. See [Core concepts](/docs/overview/concepts/).

## Networking

Traefik, which K3s installs on your servers, serves HTTP and HTTPS on ports 80 and 443. For each service with a hostname, the operator routes that host to the service. Inside the cluster, a service is reachable at its private address. The **Settings** page of the service shows it under **Private networking**. Nodes talk over the overlay network of K3s, which uses VXLAN.

The operator creates network policies that isolate each project environment. Unless you allow other projects, only these clients reach the services of a project:

- Services of the same project.
- Geass itself.
- Visitors through your domains.
- The platform: the components of K3s, Prometheus, the database operators, and, when the serverless add-on is on, KEDA.

See [Network isolation](/docs/guides/network-isolation/).

## What Geass connects to

Geass connects only to what the features that you use need:

- Your servers connect to the control plane of your cluster.
- Your servers download charts and container images from public hosts.
- When you connect them, the operator calls the GitHub, Cloudflare, AWS (S3 and IAM), and PlanetScale APIs.
- For a connection for machines, the operator calls the API of that cloud.
- cert-manager on your servers talks to Let's Encrypt (`acme-v02.api.letsencrypt.org`).
- Geass posts to the webhook URLs that you add to a project.
- The `geass` command line talks only to the Geass address that you give it.

App traffic does not pass through Geass machines. Visitors connect straight to your servers.

## Look at it yourself

The API gives the same facts as the dashboard. For example, `geass status -p proj-1a2b3c4d -e production` lists the
services of a project with their state, and the reason that a service is not ready. For every command, see the
[CLI reference](/docs/reference/cli/).

## Related

- [Core concepts](/docs/overview/concepts/)
- [Connect a server](/docs/getting-started/add-servers/)
- [Command line](/docs/guides/command-line/)
- [Projects and environments](/docs/guides/projects-and-environments/)
- [Security](/docs/operations/security/)
- [Troubleshooting](/docs/operations/troubleshooting/)
