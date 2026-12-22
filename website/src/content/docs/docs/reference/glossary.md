---
title: "Glossary"
description: "Short definitions of the terms in Geass, from admin and API token to environment, region, site, and shared database server, each with a link."
---

Each entry is a short definition and a link to the page that explains it.

## A

**ACME email.** The contact address for the Let's Encrypt account of the cluster. The dashboard calls it the **Certificate email**. It is optional. See [Check the certificate issuer](/docs/getting-started/connect-domain/#1-check-the-certificate-issuer).

**Add-on.** A platform component that Geass installs on your servers. Examples are cert-manager, monitoring, Longhorn, logging, and the serverless add-on. You turn add-ons on and off in **Settings** → **Add-ons**. See [Versions Geass pins](/docs/reference/configuration/#versions-geass-pins).

**Admin.** A dashboard user, or a workspace token, that can change everything. The other roles are viewer and, for tokens only, observer. See [People and API tokens](/docs/guides/users-and-tokens/#roles).

**Alert channel.** A Slack channel or a list of email addresses that gets a message from Alertmanager. Alertmanager sends the message when a build or deploy fails, a service is down, backups fail, a service keeps crashing, storage fills, or a node stops responding. The channel has filters for the alerts, projects, and environments that it hears. See [Alerts](/docs/guides/alerts/).

**API token.** A credential for scripts, CI, the command line, and agents, sent as a Bearer token. An API token is either a workspace token (`gsw_`) or a project token (`gsp_`). See [People and API tokens](/docs/guides/users-and-tokens/#api-tokens).

**API v1.** The versioned HTTP API under `/api/v1` that the command line, the MCP server, and scripts use. An OpenAPI document describes this API. See [REST API](/docs/reference/rest-api/).

**App.** Another word for a service. The command line uses it, as in `geass apps`. See [Apps](/docs/guides/apps/).

## B

**Backup archive.** The record of the backups of one database. The record outlives the database for 7 days, so the database can still be restored. See [Backups and restore](/docs/guides/backups-and-restore/).

**Backup storage.** The AWS bucket where the databases of a project keep their backups. Geass reaches this bucket through an AWS connection. See [Backups and restore](/docs/guides/backups-and-restore/).

**Base environment.** The environment that Geass copies for each pull request. See [Pull request environments](/docs/guides/pull-request-environments/).

**Bucket.** S3-compatible storage for a project. A bucket is either on the object storage server of the cluster (SeaweedFS or Garage) or in AWS S3. See [Object storage](/docs/guides/object-storage/).

**Build.** A repository build of a service, made with Kaniko. See [GitHub and builds](/docs/guides/github-and-builds/).

## C

**Capacity gate.** The check that refuses a deploy when the cluster does not have the CPU and memory that the change asks for. See [Usage and capacity](/docs/guides/usage-and-capacity/).

**Catalog.** The self-hosted software that ships with Geass, such as Gatus and Infisical, as templates that you can deploy in one step. See [Templates](/docs/guides/templates/#the-catalog).

**CLI.** The `geass` command line, which deploys and runs services from a terminal by calling the `/api/v1` API. See [Command line](/docs/guides/command-line/) and the [CLI reference](/docs/reference/cli/).

**Cloud connection.** Credentials for a cloud. A cloud connection is either the AWS or PlanetScale connection of a project, or a connection for machines. A connection for machines has the purpose `Compute` and belongs to the cluster. See [Cloud connectors](/docs/guides/connectors/).

**Cloudflare Tunnel.** An optional way to publish the dashboard and services through Cloudflare. The tunnel runs `cloudflared` instead of open ports. See [Connect Cloudflare](/docs/guides/connectors/cloudflare/).

**Cluster.** The K3s cluster that Geass runs and manages: your servers and the control plane that Geass runs for them. See [How it works](/docs/overview/how-it-works/).

**Cluster object storage.** The single S3 server, SeaweedFS or Garage, that holds in-cluster buckets. Every project shares this server. An admin selects one of the two servers when they set it up. See [Object storage](/docs/guides/object-storage/).

**Cluster size.** The PlanetScale size that a database is created with. The size cannot change after the database exists. See [Connect PlanetScale](/docs/guides/connectors/planetscale/#choosing-a-size).

**Can use up to.** The most CPU or memory that a service can use when its server has room. You set it beside what the service reserves. By default, it is the same as what is reserved. See [Apps](/docs/guides/apps/#scale).

**Compliance tag.** A node tag, such as `hipaa`, that is always reserved and that a project can require. When a project requires the tag, everything the project runs stays on those nodes. See [Compliance tags](/docs/guides/compliance-tags/).

**Connection for machines.** A cloud connection with the purpose `Compute`. Geass uses its credentials to create and delete servers at a cloud or through a webhook. The clouds are Amazon EC2, DigitalOcean, and Hetzner. The connection belongs to the cluster, never to a project. Only an admin can use it. It is experimental. See [Cloud connections for machines](/docs/guides/connectors/clouds/).

**Connector.** A card in **Settings** → **Connectors** (GitHub, Cloudflare, AWS, or PlanetScale). Connector is the word that the dashboard uses for a connection. See [Cloud connectors](/docs/guides/connectors/).

**Console session.** The audit record of a terminal opened in a service. See [Security](/docs/operations/security/#auditing).

**Control plane.** The K3s server, the operator, and the dashboard of your cluster. Geass runs it on its own machines, not on your servers. See [How it works](/docs/overview/how-it-works/).

## D

**Dashboard.** The web interface of your cluster, in the Geass console. You sign in with your Geass account. See [Introduction](/docs/overview/introduction/).

**Dashboard URL.** The public HTTPS address of the dashboard, `https://<subdomain>.<root domain>`, set in **Settings** → **Domain**. See [Domains and TLS](/docs/guides/domains-and-tls/).

**Default region.** The region that projects use when they do not select one. See [Scaling and placement](/docs/guides/scaling-and-placement/).

**Deploy.** The step that applies a draft or pending change to the running cluster. You do this step with **Deploy changes** or with the API. See [Projects and environments](/docs/guides/projects-and-environments/).

**Deployment record.** The record of one deploy of a service. Geass uses it for history and rollback. See [Apps](/docs/guides/apps/).

**Device code.** The short code, such as `BCDF-GHJK`, that `geass login` shows. An admin approves the code on the `/device` page of the dashboard, and the command line then gets an API token. See [People and API tokens](/docs/guides/users-and-tokens/#sign-in-the-command-line).

**Display name.** The label that the dashboard shows for a resource. The API and the command line identify the resource by its name, not by its display name. See [REST API](/docs/reference/rest-api/).

**Draft.** A resource that is created and saved but not deployed yet. See [Projects and environments](/docs/guides/projects-and-environments/).

## E

**Environment.** An isolated copy of the resources of a project, such as `production` or `staging`. See [Projects and environments](/docs/guides/projects-and-environments/).

**Environment quota.** An optional cap on the CPU, memory, disk, and pods that each environment of a project can ask for. A **project quota** caps the project as a whole, added up over its environments. Either quota keeps one project from using all the room in the cluster. See [Project limits](/docs/guides/project-limits/).

**Environment variable.** A named value given to a service, as plain config, a secret, or a shared variable. See [Environment variables](/docs/guides/environment-variables/).

**Ephemeral node.** A node that keeps data off itself. It is usually a node of a pool whose **Data on these nodes** is `None`. Services run there, but databases, buckets, and volumes never do, so the node can be removed at any time. The **Usage** page marks it **Ephemeral**. See [Node pools](/docs/guides/node-pools/#what-runs-on-a-pools-nodes).

**Event function.** A function in event mode. You export a handler that gets an event for each request or schedule, and Geass serves HTTP for it. See [Functions](/docs/guides/functions/).

## F

**Function.** A service whose source is a single file that runs on a managed language runtime (Bun, Node, or Python). A function runs either as a server or as an event handler. See [Functions](/docs/guides/functions/).

## G

**Garage.** One of the two servers that Geass can run as the object storage of the cluster. Garage is a small server that suits low-memory nodes and plain uploads. See [Choosing SeaweedFS or Garage](/docs/guides/object-storage/#choosing-seaweedfs-or-garage).

**GitHub App.** The one app, registered in GitHub, that Geass uses to read repositories, receive pushes, and build. Geass also uses it to report builds, deploys, and pull request environments back to GitHub. See [Connect GitHub](/docs/guides/connectors/github/).

## H

**High availability.** A database topology with three instances. Geass allows it only when enough healthy nodes exist. See [High availability](/docs/operations/high-availability/).

**HA readiness.** The check that reports whether the cluster has the nodes and storage for high availability. See [High availability](/docs/operations/high-availability/).

## I

**Inventory pool.** A node pool that draws on a list of servers that you own, instead of a cloud. Geass joins one of the servers when the pool needs room. Geass removes K3s from the server when the pool does not need it. See [Node pools](/docs/guides/node-pools/#pools-of-servers-you-own).

## J

**Join token.** The K3s secret that a new server uses to join the cluster. See [Connect a server](/docs/getting-started/add-servers/).

## L

**Live setting.** A setting that takes effect when you save it, without a deploy. An example is the replica count of a service. See [Configuration](/docs/reference/configuration/#live-settings-and-settings-that-need-a-deploy).

**Logical database.** A database of its own on a shared database server, with a login that reaches nothing else. See [Shared database servers](/docs/guides/shared-database-servers/).

**Longhorn.** The storage engine that keeps database and object storage volumes on several nodes. With Longhorn, these volumes can grow. See [Storage](/docs/guides/storage/).

## M

**MCP server.** The `geass mcp` command, a Model Context Protocol server. With it, an AI agent can see and run services with the tools that its token allows. See [MCP server](/docs/guides/mcp-server/) and [MCP tools](/docs/reference/mcp-tools/).

## N

**Network isolation.** The default rule that only that project, the platform, and the public internet can reach the services of a project. See [Network isolation](/docs/guides/network-isolation/).

**Node.** A server in the cluster, joined over SSH or created by Geass at a cloud. See [Connect a server](/docs/getting-started/add-servers/).

## O

**Observer.** A workspace token role that reads everything a viewer can, plus logs and variable names. An observer changes nothing. See [People and API tokens](/docs/guides/users-and-tokens/#roles).

**Operator.** The program that Geass runs beside the control plane of your cluster. It makes your servers match the settings of your projects. See [How it works](/docs/overview/how-it-works/).

**Organization address.** The address of your organization under the Geass domain, for example `acme.<domain>`. It comes from the name of the organization when the first server joins, and does not change after that. GitHub sends webhooks to it. See [GitHub](/docs/guides/connectors/github/).

**Orphan machine.** A machine at a cloud that belongs to a pool but to no node, so it might still be billing you. A pool reports the machine. The pool deletes it only if **Machines no node owns** is **Delete**. See [Node pools](/docs/guides/node-pools/#machines-no-node-owns).

## P

**Pending change.** A saved edit that is not applied until you deploy it. See [Projects and environments](/docs/guides/projects-and-environments/).

**Placement.** Where a workload runs. Placement is the region of the project, plus the node tags that the workload asks for and the tags that its project requires. See [Scaling and placement](/docs/guides/scaling-and-placement/).

**Platform configuration.** The domain, Cloudflare, GitHub, and other cluster-wide settings, in **Settings**. See [Configuration](/docs/reference/configuration/#quick-reference).

**Platform domain.** The apex domain that you give Geass. After Cloudflare is connected, Geass serves default service hostnames under it. See [Domains and TLS](/docs/guides/domains-and-tls/).

**Pool.** A group of nodes that Geass adds and removes for you. Geass makes the nodes at a cloud or from servers that you list. A pool has a maximum number of nodes, which it never goes above. A pool keeps a fixed number of nodes, or grows and shrinks with the load. See [Node pools and autoscaling](/docs/guides/node-pools/).

**Project.** The top-level container for the services, databases, and buckets of a team, with its own environments, region, and network rules. See [Projects and environments](/docs/guides/projects-and-environments/).

**Project token.** An API token (`gsp_`) limited to one environment of one project and a fixed list of actions. See [People and API tokens](/docs/guides/users-and-tokens/#what-a-project-token-can-do).

**Pull request environment.** A temporary copy of an environment created for an open pull request. See [Pull request environments](/docs/guides/pull-request-environments/).

## R

**Region.** A group of nearby nodes. A project pinned to a region runs only on the nodes in that region. See [Scaling and placement](/docs/guides/scaling-and-placement/).

**Replica.** One running copy of a service. See [Scaling and placement](/docs/guides/scaling-and-placement/).

**Replicated storage.** Storage, kept by Longhorn, that holds one, two, or three copies of a database or object storage disk on different servers. The other kind is local storage, with one copy on one server. See [Storage](/docs/guides/storage/).

**Required tag.** A node tag that a project requires. The workloads of the project run only on nodes that carry the tag. See [Compliance tags](/docs/guides/compliance-tags/).

**Reserved.** The CPU and memory that a service sets aside for itself. The capacity check and the scheduler count these amounts. See [Usage and capacity](/docs/guides/usage-and-capacity/).

**Reserved tag.** A node tag that keeps off the node every workload that does not ask for the tag. A compliance tag is always reserved. See [Scaling and placement](/docs/guides/scaling-and-placement/).

**Resource.** An object that Geass manages, such as a project, service, database, or bucket. The dashboard, the command line, and the API show and change resources. See [REST API](/docs/reference/rest-api/).

**Restore point.** A base backup, or any moment inside the recovery window, that a database can be restored to. See [Backups and restore](/docs/guides/backups-and-restore/).

**Role.** What a dashboard user or workspace token is allowed to do: `admin`, `viewer`, or, for tokens only, `observer`. See [People and API tokens](/docs/guides/users-and-tokens/#roles).

**Runtime.** The language environment (Bun, Node, or Python) that runs a function. See [Functions](/docs/guides/functions/).

## S

**Scale to zero.** The other name for sleep when idle, made possible by the serverless add-on. See [Scale to zero](/docs/guides/scale-to-zero/).

**SeaweedFS.** One of the two servers that Geass can run as the object storage of the cluster. SeaweedFS covers more of the S3 API than Garage. See [Choosing SeaweedFS or Garage](/docs/guides/object-storage/#choosing-seaweedfs-or-garage).

**Serverless add-on.** The add-on that installs KEDA and its HTTP add-on so that services can sleep when idle. See [Turn on the add-on](/docs/guides/scale-to-zero/#turn-on-the-add-on).

**Service.** What the dashboard calls a deployed app: an image, a repository build, or a function. See [Apps](/docs/guides/apps/).

**Shared database server.** One Postgres or MySQL server, shared by many projects, where each project takes logical databases. See [Shared database servers](/docs/guides/shared-database-servers/).

**Shared variable.** A variable defined once for a project environment and selected by its services. See [Environment variables](/docs/guides/environment-variables/).

**Site.** The provider or location inside a region where a node runs. The command line calls it the zone (`--zone`). Geass does not use the site to place workloads itself. See [Scaling and placement](/docs/guides/scaling-and-placement/).

**Sleep when idle.** A service setting that stops the service after a period without requests and starts it again on the next request. See [Scale to zero](/docs/guides/scale-to-zero/).

## T

**Tag.** A free-form label on a node, such as `storage` or `gpu`, that workloads can ask for and a project can require. See [Scaling and placement](/docs/guides/scaling-and-placement/).

**Template.** A named set of resources that you can deploy into an environment in one step. The catalog is made of templates, and you can save your own. See [Templates](/docs/guides/templates/).

**Trigger.** A cron schedule, in UTC, that calls a function. See [Functions](/docs/guides/functions/).

## U

**Usage.** What each project reserves and uses of the CPU, memory, and storage of the cluster. See [Usage and capacity](/docs/guides/usage-and-capacity/).

## V

**Viewer.** The read-only role. A viewer sees a redacted overview, and cannot change anything or read logs. See [People and API tokens](/docs/guides/users-and-tokens/#roles).

## W

**Webhook.** An outbound, signed notification about deployments in a project, sent to a URL that you set. See [GitHub and builds](/docs/guides/github-and-builds/#outgoing-webhooks).

**Workspace token.** An API token (`gsw_`) that acts like a dashboard user across every project, as admin, observer, or viewer. See [People and API tokens](/docs/guides/users-and-tokens/#api-tokens).

## Related

- [Concepts](/docs/overview/concepts/)
- [REST API](/docs/reference/rest-api/)
- [CLI reference](/docs/reference/cli/) and [MCP tools](/docs/reference/mcp-tools/)
