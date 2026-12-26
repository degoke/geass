---
title: "How Geass works"
description: "What Geass runs on its own machines, what runs on your servers, how Deploy changes puts a change live, where your data is kept, and what Geass connects to."
---

Geass has two sides. Geass runs the dashboard and the software that manages your work on its own machines. Your apps,
databases, and buckets run on your servers. This page describes what runs where, how a change goes live, and where your
data is kept.

## What runs where

| Where | What runs there |
| --- | --- |
| Geass machines | The dashboard, the API, and the software that deploys, watches, and repairs your work |
| Your servers | Your services, functions, databases, and buckets, and the parts of Geass that they need |

These facts apply:

- **Your servers call Geass.** Each server opens an outbound connection to Geass. Geass reads logs, opens terminals, and
  reaches your services through that connection. Your servers need no inbound port for it. See
  [Connect a server](/docs/getting-started/add-servers/).
- **Customers are kept apart.** Customers share no network and no credentials.
- **You decide which servers run what.** The region of the project and the tags that you set on your servers decide. See
  [Scaling and placement](/docs/guides/scaling-and-placement/).
- **Some parts are optional.** Log history is on from the start. Other add-ons are off until you turn them on in
  **Settings** → **Add-ons**. Geass turns on replicated storage when you first have two ready servers.
- **Geass can create servers for you.** A server pool adds and removes servers at a cloud. See
  [Server pools and autoscaling](/docs/guides/node-pools/).

You can work in the dashboard, with the `geass` command line, or through an AI agent with `geass mcp`. All of them use
the same Geass, so the same rules apply. See [Command line](/docs/guides/command-line/) and
[MCP server for AI agents](/docs/guides/mcp-server/).

## How a change goes live

This section follows a new service, from [Deploy your first app](/docs/getting-started/first-app/).

1. **You add a service.** The dashboard saves the service as a draft, with one pending change. Nothing runs for the
   service yet.
2. **You edit the service.** When you save settings or variables, the dashboard saves the edit as a pending change. The
   top bar of the project counts the pending changes.
3. **Some settings do not wait.** Some settings are live: a replica count, autoscaling, sleep when idle, the domain and
   HTTPS, metrics, and a few more. Geass applies these settings immediately, also when other changes wait for a deploy.
   The dashboard reports `Saved and applied`.
4. **You click Deploy changes.** Geass checks that your servers have room for each pending resource in the environment.
   Then it saves a snapshot of the settings, and clears the pending changes. For a service, it also records a
   deployment for the history.
5. **Geass applies the change on your servers.** For a service from a GitHub repository, Geass builds the repository
   first. Then Geass starts the containers, gives the service a private address, and sends the web traffic of its
   hostname to it. For a database, Geass creates the database server and its volume. For a bucket, Geass creates the
   bucket and its credentials.
6. **You see the result.** The dashboard shows the status as **Setting up**, then **Ready**, or **Failed**. It also shows
   the URL.

A deploy that fails does not retry for ever. After repeated failures, the resource stops and shows **Failed**. The
resource then waits for you to click **Retry**.

When you delete a resource, Geass removes what it created for the resource. This includes things outside your
servers, for example an S3 bucket or an IAM user. Only then does the resource go away.

### From the command line or an agent

`geass deploy web --wait` follows the same flow as the button in the dashboard:

- New services are drafts.
- Edits wait as pending until a deploy.
- The role of the token decides what is allowed.

With `--wait`, the command waits until the service is **Ready** or **Failed**. The command then exits with a code that a
script can act on. `geass mcp` offers an agent the same operations as tools. See
[Command line](/docs/guides/command-line/).

## Where your data is kept

| What | Where |
| --- | --- |
| Projects, services, databases, buckets, servers, settings, and their pending changes | Geass machines |
| Plain service variables | Geass machines, with the settings of the service |
| Service secrets, shared project secrets, and connection credentials | Geass machines |
| API tokens | Geass machines, as a hash of each secret |
| Command-line sign-ins that wait for approval | Geass machines, for 10 minutes |
| TLS certificates | Geass machines |
| The saved logins of the command line | `config.json` in the `geass` folder of the user configuration directory, on the machine where you ran `geass login`. The file holds a token, so its mode is `0600` |
| PostgreSQL, MySQL, MariaDB, and SQLite data | Volumes on your servers. With replicated storage, a volume keeps one copy on each server, up to three. Without it, a volume is on one server |
| Redis data | Memory only. Geass runs Redis without persistence |
| The contents of buckets on your servers | One volume on your servers |
| AWS S3 buckets | Your AWS account |
| Database backups | A bucket that you own, on AWS or another S3-compatible storage. You select it in **Project settings** |
| Usage metrics: the CPU, memory, network, and disk use of your services and servers | Geass machines. Your dashboard reads only your metrics |
| Other metrics | Your servers, when you turn on metrics |
| Log history | Your servers: 7 days by default |
| Container images you build | The registry that you configure |

Database backups to S3 are the only backups of the contents of your databases. See
[Backups and restore](/docs/guides/backups-and-restore/).

## How traffic reaches your apps

Visitors connect straight to your servers, on ports 80 and 443. App traffic does not pass through Geass machines. Geass
sends the web traffic of each hostname to its service.

Your services reach each other at private addresses. To find the private address of a service, open **Settings** of the
service, and go to **Private networking**.

Each project environment is isolated. Unless you allow other projects, only these clients reach the services of a
project:

- Services of the same project.
- Geass itself.
- Visitors through your domains.

See [Network isolation](/docs/guides/network-isolation/).

## What Geass connects to

Geass connects only to what the features that you use need:

- Your servers connect to Geass.
- Your servers download software and container images from public hosts. See
  [Outbound network access](/docs/getting-started/requirements/#outbound-network-access).
- Your servers get HTTPS certificates from Let's Encrypt (`acme-v02.api.letsencrypt.org`).
- When you connect them, Geass calls the GitHub, Cloudflare, AWS (S3 and IAM), and PlanetScale APIs.
- For a connection for machines, Geass calls the API of that cloud.
- Geass posts to the webhook URLs that you add to a project.
- The `geass` command line talks only to the Geass address that you give it.

## Related

- [Core concepts](/docs/overview/concepts/)
- [Connect a server](/docs/getting-started/add-servers/)
- [Command line](/docs/guides/command-line/)
- [Projects and environments](/docs/guides/projects-and-environments/)
- [Security](/docs/operations/security/)
- [Troubleshooting](/docs/operations/troubleshooting/)
