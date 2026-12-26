---
title: "FAQ"
description: "Answers to the questions that newcomers ask: the account, servers, data, backups, cloud accounts, security, scaling, and where things run."
---

These answers describe what Geass does today. When a question has a longer page, the answer links to it.

## The basics

### Is Geass a managed service?

Yes. Geass is a managed cloud that runs on your servers. Geass deploys your work, keeps it running, takes the backups,
and upgrades the platform. The dashboard runs on Geass machines.

Your apps and data run on servers that you own or rent. You keep the operating system of those servers up to date. See
[What you do and what Geass does](/docs/overview/introduction/#what-you-do-and-what-geass-does).

### Can I install Geass on my own server?

No. There is no self-hosted Geass. You sign up, and you connect your servers. See
[Sign up and sign in](/docs/getting-started/sign-in/).

### Is there a command line or an MCP server?

Yes, both, in one program called `geass`. With the command line, you can deploy, scale, and roll back services, read
logs and metrics, and edit variables. `geass mcp` gives the same operations to AI agents as a Model Context Protocol
server. You install `geass` on your own computer. See [Command line](/docs/guides/command-line/) and
[MCP server for AI agents](/docs/guides/mcp-server/).

### Can I automate Geass or let an AI agent run it?

Yes. The command line, the MCP server, and scripts use the `/api/v1` API with an API token. A script or an agent has
exactly the rights of its token:

- For a script, set `GEASS_URL` and `GEASS_TOKEN`, and run commands such as `geass deploy web --wait`.
- For an agent, run `geass mcp` with a token of its own. A **Read only, with logs** token can watch but cannot change
  anything.
- A project token limits a deploy job to one environment of one project.

See [People and API tokens](/docs/guides/users-and-tokens/) and the [REST API](/docs/reference/rest-api/).

### How does the command line sign in?

Run `geass login --url https://console.example.com`. The command shows a code. You approve that code in the console.
You enter no password in the terminal. See
[Sign in from the command line](/docs/getting-started/sign-in/#sign-in-from-the-command-line).

### Does my app traffic go through Geass?

No. DNS points straight at your servers, and visitors connect to your servers. Your servers connect to Geass
machines to get their work. See [How Geass works](/docs/overview/how-it-works/).

### Which hosts do my servers connect to?

- Geass machines.
- Public hosts for the Geass software and for container images.
- The services that you connect: GitHub, Cloudflare, AWS, PlanetScale, and clouds for machines.
- Let's Encrypt, for HTTPS certificates.

The `geass` command line talks only to the address that you give it. See
[Server requirements](/docs/getting-started/requirements/#outbound-network-access).

## Servers

### Do I need one server or several?

One server is enough to start. To get more capacity, connect more servers, or let Geass create machines at a cloud. See
[Connect a server](/docs/getting-started/add-servers/) and
[Server pools and autoscaling](/docs/guides/node-pools/).

### What happens when I lose a server?

The services on it start on your other servers, if they have room. A database whose only copy was on the server waits
for the server. A PostgreSQL, MySQL, or MariaDB database can run as three copies on three servers, and it continues to
serve. See [High availability](/docs/operations/high-availability/).

### Which providers and operating systems work?

A server with a common Linux distribution, on `amd64` or `arm64`, at any provider. Geass can also create machines at Amazon
EC2, DigitalOcean, and Hetzner, or through a webhook. The creation of machines is experimental.
See [Server requirements](/docs/getting-started/requirements/) and
[Cloud connections for machines](/docs/guides/connectors/clouds/).

### How much memory does a server need?

At least 2 GB. Your servers run only your work and a few parts that Geass adds. See
[Server requirements](/docs/getting-started/requirements/#memory-and-disk).

### Can I use a server without a public IP?

You can connect it, because the server opens the connection to Geass. But visitors must reach ports 80 and 443 of a server
to open your services. See [Connect a domain](/docs/getting-started/connect-domain/).

### What happens when the server reboots?

Your services start again with the server. Data on volumes stays on the disk.

### Does it run on ARM?

Yes. Your servers can use `amd64` or `arm64`.

## Your account

### How do people sign in to the console?

With their Geass account. The console has no passwords of its own. An owner or an admin of your organization is an
admin. A member is a viewer. See [Sign up and sign in](/docs/getting-started/sign-in/).

### How do I add or remove people?

Open the organization menu in the console, and select **People**. See
[Add and remove people](/docs/getting-started/sign-in/#add-and-remove-people).

### Who updates Geass?

Geass. Geass updates the dashboard and the Geass software on your servers. You keep the operating system of
your servers up to date.

### Do I need a domain?

Not to sign in or to run a service. You need a domain to publish services on HTTPS. See
[Connect a domain](/docs/getting-started/connect-domain/).

### Is HTTPS automatic?

For a domain, yes. Turn on **HTTPS** for the service. Ports 80 and 443 must be open. See
[Domains and TLS](/docs/guides/domains-and-tls/).

### How do I know which version I run?

Run `geass version`. It shows the version of the command line and of Geass.

## Cloud accounts

### What does Geass need from my cloud accounts?

Nothing to connect a server or to deploy a service. Each account adds features:

| Account | Adds | What Geass needs |
| --- | --- | --- |
| GitHub | Deploys from a repository, push to deploy, and pull request environments | A GitHub App that Geass registers |
| AWS | S3 buckets and database backups | An access key that can manage S3 buckets and objects, and IAM users with their keys and policy |
| PlanetScale | PlanetScale databases | A service token and the organization name |
| A cloud for machines | Servers and pools that Geass creates (experimental) | Credentials that can create and delete machines. See [Cloud connections for machines](/docs/guides/connectors/clouds/) |

AWS and PlanetScale credentials belong to one project. Credentials for machines belong to your organization, and only
an admin can use them. See [Cloud connectors](/docs/guides/connectors/).

### Does Geass create servers at a cloud?

Yes, as an experimental feature. With a [connection for machines](/docs/guides/connectors/clouds/), Geass creates
servers at the clouds in the previous answer. To add one server, use **Create on AWS** or `geass servers add`. To add and
remove servers with the load, create a [pool](/docs/guides/node-pools/). Only the Amazon EC2 driver has run against a live account, so start small. You can
also connect a server from any provider with one command.

## Data and backups

### Where is my data?

| Data | Where |
| --- | --- |
| Projects, services, and settings | Geass machines |
| Secrets of your services | Geass machines |
| PostgreSQL, MySQL, MariaDB, and SQLite data | Volumes on your servers, copied to up to three servers when replicated storage is on |
| Redis data | Memory only. Redis does not save to disk |
| Buckets on your servers | A volume on your servers |
| AWS S3 buckets | Your AWS account |
| Database backups | A bucket that you own, on AWS or another S3-compatible storage |
| Logs | Volumes on your servers, for 7 days by default |
| Usage metrics | Geass machines, for 30 days, apart from the metrics of other customers |

See [How Geass works](/docs/overview/how-it-works/#where-your-data-is-kept).

### Are my databases backed up?

Only if you select a storage for backups. Backups go to a bucket that you own, on AWS or another S3-compatible storage:

- Geass backs up PostgreSQL continuously, so you can restore to a recent moment.
- Geass backs up MySQL, SQLite, and MariaDB with one server every hour.

Redis and external databases have no backups in Geass. See [Backups and restore](/docs/guides/backups-and-restore/).

### Can I restore my backups in a new organization?

Yes, if the bucket still exists. In the new organization, open **Recover databases from a bucket** in **Settings** → **Usage**.
Geass creates the projects again with their old names, and offers each database for restore. Backups from an
organization that never ran this release cannot be found this way. Before you retire such an organization, export the
databases with their own tools. See [Disaster recovery](/docs/operations/disaster-recovery/#recover-databases-from-a-bucket).

### What happens to my data when I remove a server?

The data whose only copy is on the server is lost. Before you confirm, the **Remove server** dialog lists that data.
Things outside your servers stay: S3 buckets, backups, DNS records, and the GitHub App. See
[Remove a server](/docs/getting-started/add-servers/#remove-a-server).

## Security and access

### Who can sign in?

The people in your organization, with their Geass account. Each person is an admin or a viewer. See
[Roles](/docs/getting-started/sign-in/#roles).

There are no permissions for each project. Scripts and agents use API tokens: **Full access**, **Read only, with
logs**, **Read only**, or a project token for one environment. See
[People and API tokens](/docs/guides/users-and-tokens/).

### Are my secrets safe?

The dashboard never shows secret variables after you save them. Viewers do not see any
variable values. A **Read only, with logs** token sees plain variables and every log line, so do not print secrets to
the log. A service gets its secrets on your servers, so anyone with root access to those servers can read them. Limit
that access. See [Security](/docs/operations/security/).

### Can one project reach another?

No, by default. Each project environment accepts traffic only from its own project, from Geass, and from visitors on
your domains. To allow another project, open **Settings** → **Network** of the project that receives the traffic. See
[Network isolation](/docs/guides/network-isolation/).

## Scaling and placement

### Can I scale to zero?

Yes. Turn on **Sleep when idle** for a service. After a time without requests, Geass stops the service. The next
request to its public address starts it again, and that request waits a few seconds. The service needs a public domain.
Calls from other services do not wake it. The service cannot also use CPU autoscaling. Databases and buckets do not
sleep.

The feature needs an add-on that you turn on one time, under **Settings** → **Add-ons**. See
[Sleep when idle](/docs/guides/scale-to-zero/).

### Can I keep a project on certain servers for compliance?

Yes, with compliance tags:

1. In **Settings** → **Usage**, click **Edit** on each server that qualifies. Add a tag, for example `hipaa`, and mark it as a
   compliance tag.
2. In the project, require the tag under **Settings** → **Compliance**.

Then the project runs only on those servers, its databases, buckets, and backups included. Those servers take no work
from other projects. Compliance tags do not move data that exists already, and they do not protect against a
compromised server. See [Compliance tags](/docs/guides/compliance-tags/).

### Can Geass add servers by itself when mine are full?

Yes, with an autoscaling [pool](/docs/guides/node-pools/). When services cannot start because there is no room, the
pool adds servers, up to a maximum that you set. It removes idle servers. Pools are experimental, and a cloud pool
costs money. Without a pool, services wait until you add a server.

### Can I run code on a schedule?

Yes, with a function. A function can have up to 8 schedules, each a cron expression in UTC. See
[Functions](/docs/guides/functions/). Other kinds of service have no schedules.

## Operating

### Where are the logs?

In the dashboard, open the **Logs** tab of a project, or **View logs** on the **Deployments** tab of a service. From a
terminal, run `geass logs web -f`. To read the logs, you need an admin login or a **Read only, with logs** token. See
[Observability](/docs/guides/observability/).

### Something is not working.

Start with [Troubleshooting](/docs/operations/troubleshooting/). Each getting-started page also ends with its known
problems: [Sign up and sign in](/docs/getting-started/sign-in/#troubleshooting),
[Connect a server](/docs/getting-started/add-servers/#troubleshooting), and
[Deploy your first app](/docs/getting-started/first-app/#troubleshooting).

## Related

- [What is Geass](/docs/overview/introduction/)
- [How Geass works](/docs/overview/how-it-works/)
- [Core concepts](/docs/overview/concepts/)
- [Command line](/docs/guides/command-line/)
- [Glossary](/docs/reference/glossary/)
