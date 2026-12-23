---
title: "Security"
description: "How Geass signs in people, tokens, the CLI, and agents, keeps secrets, isolates projects, and what it exposes, with a hardening checklist."
---

This page describes how Geass protects what it manages, based on what the product does today. It also lists what you must
still do yourself. Geass runs your dashboard, and keeps your settings, on its own machines. Your services and their data
are on servers that you own, so part of the attack surface is yours:

- The operating system of your servers.
- The network in front of your servers.
- The accounts that you connect.

Geass holds no security certification, and no independent party has audited it. Do not read anything on this page as a
certification or an audit.

## The model in one table

| Surface | Protected by |
| --- | --- |
| Console and REST API | Your Geass account session, the command line's access token, or an API token. People are `admin` or `viewer`. Tokens can also be `observer` |
| One customer and another | A separate part of Geass for each customer, with its own certificate authority. Customers share no network, no join token, and no credentials |
| A deploy hook URL | A 160-bit secret in the path. The URL deploys one service and does nothing else. Geass refuses it as an API credential |
| Writes from a browser | Same-origin check on every mutation. The `Origin` or `Referer` of the request must match the console host |
| Writes from scripts | API tokens sent in a header, stored only as hashes |
| Command line and agents | A device code that the person approves in the console, then an access token that acts as that person. The MCP server acts as that token |
| Project to project traffic | Network rules for each project environment (on by default) |
| Where the data of a project runs | Compliance tags: everything that the project runs goes to the tagged servers, and a second check refuses anything else |
| Cloud metadata service | A network rule that blocks `169.254.0.0/16` from every project environment |
| Your servers | A network rule that blocks the address of every server, with the Geass API left open. On for projects created in the dashboard or the API. Optional for older projects |
| One project that uses all the room | Optional for each project: a quota on the CPU, memory, disk, and number of containers of the project, of each environment, or both |
| Metrics and log stores | Network rules that admit only Geass |
| Object storage server | Network rules. They open the S3 port to every project, open the Garage admin port only to Geass, and close every other port |
| HTTPS certificates | Let's Encrypt |
| Secrets | Kept on Geass machines, apart from the secrets of other customers |
| Outbound webhooks | Signed with a secret for each webhook. Private and loopback addresses refused |
| GitHub webhooks into Geass | HMAC-SHA256 signature check |
| Geass reporting to GitHub | The short-lived installation token of the GitHub App, with write access only to commit statuses, deployments, and pull requests. One switch for each project turns it off |
| Machines Geass creates at a cloud | A connection that belongs to your organization and that only an admin can use. Credentials limited to a separate project or account. A cap on the servers of each pool. An SSH key and a host key that Geass makes. Geass checks the host key before it sends the join token, and a server waits if Geass cannot check the key. A firewall that Geass makes at the cloud, which lets in SSH and the traffic between your servers. See [Ports on your servers](#ports-on-your-servers). The connection, region, and pool of a server cannot be edited after Geass makes the server |
| Servers you bring | Your OS, your firewall, SSH keys that you supply |

## Authentication

### Console sign-in

People sign in to the console only with their Geass account. The console has no passwords of its own. See
[Sign up and sign in](/docs/getting-started/sign-in/). These measures protect the sign-in:

- **One front door.** The browser talks only to the console. The console reads your session, finds your active
  organization, and sends the request on to the dashboard of that organization. You cannot reach an organization that
  your session does not name.
- **A short-lived signed token for each request.** With each request, the console gives the dashboard a token
  that names the person, the organization, and the role. The token is valid for one minute. Each organization has its
  own key. A dashboard refuses a token for another organization, an old token, or a token with a wrong signature.
- **A role is the role in your organization.** An owner or an admin of your organization is an admin. A member is a
  viewer. The console checks the role and the membership again at least every 15 seconds. Thus, a change of role or a
  removal applies within 15 seconds.
- **The session cookie stays with the console.** The console does not send your session cookie to the dashboard.
- **Leaving.** When a person leaves or is removed, Geass revokes the API tokens that the person made.
- **Two-factor sign-in and passkeys.** Each person can turn on a code from an authenticator app, and add
  passkeys. See [Protect your account](/docs/getting-started/sign-in/#protect-your-account).

Geass checks open streams and terminals again about every 15 seconds. A person who signed out, or a token that was
revoked, loses what they had open within about 20 seconds. A terminal says `Your session ended` before it closes.

### API tokens

A token has these parts:

- A prefix: `gsw_` for a workspace token, `gsp_` for a project token, `gsh_` for a deploy hook.
- A public identifier.
- A 160-bit random secret.

Geass stores only a SHA-256 hash of the secret. It compares in constant time, and it shows the
token only one time. Workspace tokens are `admin`, `observer`, or `viewer`. A project token can act on one environment of
one project, through a fixed list of endpoints. A project token cannot create resources, open terminals, or change
settings. Tokens can expire (up to ten years, or never). You can revoke a token immediately. Only a signed-in admin can
create, list, or revoke tokens.

When a person leaves your organization or is removed, Geass deletes the tokens that the person made. Before you remove a
person, replace the tokens that your scripts use.

The secret of a deploy hook is in a URL, where proxies and logs can see it. For this reason, a deploy hook does little:

- It deploys one service.
- Geass refuses it as a Bearer token everywhere.
- It answers only `POST`.
- When it is wrong, revoked, or expired, it looks the same as a missing hook.

Anyone who has the URL can deploy that service. Thus, treat the URL like a token, and delete the hook if it might have
leaked. A hook answers one time every 30 seconds. Thus, a leaked URL in a loop cannot stop builds from finishing. The request
log of Geass redacts the path, but a reverse proxy in front of Geass might not.

### Roles

A viewer sees a redacted copy of what you run. A viewer does not see these items:

- Variable values.
- The hostnames of services.
- Repository names.
- Backup storage.
- Project webhooks.
- Database host details.
- Logs, terminals, or secrets.

The one exception is the clouds that create machines. A viewer sees the name and cloud of each connection, and if the
connection works. A viewer also sees the pools and their servers. But a viewer does not see the cloud account or what the
cloud said (an admin reads that), and never sees a credential. A viewer cannot change anything.

An observer is a role that only a token can have. An observer sees the same redacted copy. It also reads logs, replicas, deploy
logs, and variable names, and it changes nothing. Everything else needs an admin. For the details, see
[People and API tokens](/docs/guides/users-and-tokens/#roles).

Know these two limits of the observer role:

- It reads the values of the plain configuration of a service. Geass withholds only secret values. Thus, keep sensitive
  values in secrets.
- The logs that it reads are whatever your apps print.

The WebSocket of the terminal checks that the console session exists and is active, and that the origin of the request is
allowed. It does not check the role of the caller again, and the access check lets observer tokens through to it. An
observer cannot create a session. Thus, it has nothing to connect to, unless it knows the name of a session that an admin
opened in the last five minutes.

## The command line and AI agents

The [`geass` command line](/docs/guides/command-line/) and the [MCP server](/docs/guides/mcp-server/) are clients of the
[`/api/v1` API](/docs/reference/rest-api/). They add no new way to act on your servers. Each one does what its token can do,
through the same checks as any other API call.

### Signing in with a device code

`geass login` shows you a code and opens the page `/auth/device` of the console. You sign in to your Geass account, check
the code, and click **Approve**. The command line then acts as you, with your role in the organization. It renews its
access by itself. It stops working when you leave the organization or someone removes you.

The code is valid for 30 minutes. Only a signed-in person can approve it. A token cannot approve a code, so a leaked token
cannot make a different token that outlives it.

These measures do not protect against a person who approves a code that they did not start. The holder of the code gets
access as that person. Approve a code only when it matches the code on your own terminal. For a program that must only
read, use a read-only token. See [API tokens](#api-tokens).

### Where the command line keeps its token

The command line stores logins in `config.json` in the `geass` folder of your user configuration directory (for example
`~/.config/geass/config.json` on Linux), or at the path in `GEASS_CONFIG`. It creates the folder with mode `0700` and the
file with mode `0600`. It writes the token in plain text, so protect the file as you protect an SSH key.

- `geass logout` removes the saved sign-in or token from the file. An API token stays valid until it expires or you revoke
  it in **Settings** → **Tokens**.
- `geass config get-contexts --json` shows saved logins without their tokens.
- A `GEASS_TOKEN` environment variable or `--token` flag overrides the saved token. Then the command line does not use the
  file.
- In CI, keep the token in your secret store.

### The MCP server

With `geass mcp`, an AI agent can see and run your services. The server acts as the token that you are signed in with. It
offers an agent only the tools that the token can use. A read-only token cannot even see a tool that deploys. `--read-only`
removes every tool that changes something, whatever the token could do. The tool that deletes resources exists only with
`--allow-delete`. No tool returns secret values or database passwords. But the logs and plain configuration that an agent
can read might contain sensitive text.

- **Standard input and output (the default).** The agent starts `geass mcp` as a child process. Nothing listens on a network
  port.
- **HTTP (`--listen`).** The server holds no credentials. Each agent sends its own Geass token as
  `Authorization: Bearer ...`. Without a token, the server answers `401`. With a token, the server builds the tool list from
  that token. The server speaks plain HTTP. It prints a warning when the address is not a loopback address, because the
  token travels with every request. Bind the server to `127.0.0.1`, or put it behind TLS and a firewall. Geass checks the
  token on every tool call, so a revoked token stops working immediately. The server caches the list of tools built for a
  token for up to 5 minutes.
- **Which token to give an agent.** Give an `observer` token to an agent that must only watch. Give a project token to an
  agent that deploys a single environment. Give an `admin` token only when you accept that the agent can create services
  and change anything that the tools expose. Deletion needs `--allow-delete`.

Nothing records which agent called which tool. The Geass log shows the method, path, and status of each API request,
not the caller. Geass updates the `Last used` time of the token in **Settings** → **Tokens** at most one time every 10
minutes. Give each agent its own token, so that you can revoke one token without the others.

An agent with an admin token can also run [server pools](/docs/guides/node-pools/). The agent can do these things:

- Read the pools and the connections of the clouds.
- List the sizes of a cloud.
- Create, change, and resume a pool, and delete a pool with `--allow-delete`.

A pool creates machines that cost money. Thus, the tools stop before the two decisions that a person keeps:

- No tool takes a credential, or makes, changes, verifies, or removes a connection.
- No tool adds or removes a single server.

Also, a pool cannot be made without `max_nodes`, its cap. The tools also have their own ceilings:

- An agent can set `max_nodes` to at most 10.
- An agent can set `min_nodes` (made immediately) and `spare_nodes` to at most 3.
- A person can set up to 200 in the dashboard or with `geass pools`.

Nobody can give an agent a secret that it could leak, and the agent cannot select which of your accounts to spend. But the
agent can still spend up to the cap of every pool that it makes, on a connection that already exists. Thus, give an agent
an admin token only when you accept that cost. See [MCP tools](/docs/reference/mcp-tools/#server-pools-and-clouds).

### Cross-site requests and headers

A write that carries a cookie must also carry an `Origin` or `Referer` header whose host matches the host of the dashboard.
This rule stops a different site from using the session of a visitor. The terminal WebSocket applies the same rule. Calls
with a Bearer token skip this check, because browsers never attach one.

A browser cannot set `Authorization` on a WebSocket. Some pages work with an API token, for example the dashboard shown
inside a different app. Such a page
offers the token as the subprotocol `geass.bearer.<token>`, next to `geass.v1`. The server answers with `geass.v1` only. The
server reads a token from the subprotocol only for the upgrade of the WebSocket of a terminal. It applies the same rules as
for the header:

- The server refuses the token of a viewer or of a project.
- An open socket ends when its token is revoked.

Every response carries `X-Content-Type-Options: nosniff`, `X-Frame-Options: DENY`, `Referrer-Policy: same-origin`, and a
content security policy. This policy does these things:

- It takes scripts, fonts, and connections only from the address of the dashboard. Inline styles and `data:` images are
  also allowed.
- It refuses to be framed.
- It limits form posts to the dashboard and `github.com`.

## What Geass exposes

### The dashboard and API

Geass serves the console and its API over HTTPS at the address of the console, from Geass machines.

These paths work without a sign-in:

| Path | Why |
| --- | --- |
| `/auth/*` | Sign up, sign in, and accept an invitation |
| `POST /api/v1/auth/device` | Tell the command line where it signs in |
| `/join/*` | The script that a new server runs. Each one works one time, for one hour |
| `/webhooks/github` on the organization address | GitHub cannot sign in. Every request needs a valid HMAC signature. This is the only path on that address |
| `/geass-probe` | A small JSON answer, used to verify the public address |
| `/assets/*` | The static files of the console. They hold no data |

All other paths under `/api/` need a session or a token.

For every service with **HTTPS** on, Geass asks Let's Encrypt for a certificate.

### Ports on your servers

| Port | Used for | Who should reach it |
| --- | --- | --- |
| 80/tcp, 443/tcp | Your services. Let's Encrypt validates hostnames on 80 | The internet, if you publish services |
| 22/tcp | SSH, used to connect servers and for your own access | You, and Geass |
| 10250/tcp | The Geass agent on the server | Your other servers |
| 8472/udp | The network between your servers (VXLAN) | Your other servers |

Geass manages your services without an inbound port on your servers. The Geass agent on each server opens an outbound
connection to Geass. Logs, terminals, and metrics reach your servers through that connection.

For a machine that Geass creates at a cloud, Geass also makes a firewall at the cloud. This firewall lets in SSH and
port 10250/tcp only from the addresses that Geass and your servers need. When Geass knows no such address, the firewall
lets in SSH from anywhere. The machine accepts only the SSH key of your organization. When your servers are at more than
one site, the AWS firewall also lets in port 8472/udp from anywhere. To limit it, use a security group of your own. See
[Cloud connections for machines](/docs/guides/connectors/clouds/#what-geass-makes-at-the-cloud).

## Secrets

### Where they live

Geass keeps these secrets on its own machines, apart from the secrets of other customers:

- The session key of the dashboard.
- API token hashes.
- Cloud connection keys.
- The Cloudflare token.
- The GitHub App key.
- App secrets and shared secrets.
- Function schedule tokens.
- Database passwords.
- SSH keys.
- The credentials of the clouds that create machines.
- The key and host keys of those machines.

- **Sealed app secrets.** The dashboard and the command line seal each app secret and shared secret with the public
  key of your servers, before they send it. Geass stores only the sealed value. Only your servers can open it.
- **At rest.** Geass encrypts every secret that it stores with a key for your organization. The key is not in
  the store and not in its backups, so a copy of the store does not show a secret.
- **While Geass runs.** Geass manages your databases, connections, and domains. Thus, Geass reads the secrets that
  this work needs, such as database passwords, on Geass machines. It stores no key that opens a sealed app secret. But an
  opened secret is in the container of your app, and Geass can run commands in your containers. Thus, sealed secrets
  protect the stored copy. They do not protect against Geass itself.
- **In the API.** Geass never returns secret values. The dashboard sends the names of secret keys, never their values,
  and viewers do not even get the names. Plain configuration is not a secret: admins, observers, and project tokens read
  its values.
- **In your apps.** Your servers open the sealed secrets when a container starts. The container gets them as
  environment variables, and as files in `/secrets`. Anything that runs in your app can read them, as with any
  environment variable.
- **Function schedules.** A function that is a handler, or that has schedules, gets a random token in the environment
  variable `GEASS_TRIGGER_TOKEN`. Each scheduled run sends the token in the `x-geass-trigger-token` header. The function
  compares the token in constant time to tell a scheduled call from a visitor. Anyone who can read that token can forge a
  scheduled call. The token travels between your servers as plain HTTP, like all traffic between services.
- **In transit.** Geass serves your dashboard over HTTPS.

:::caution
Do not turn off isolation for a project that has databases. The password of a database that Geass creates on your servers is
random, and the MySQL root password is the same value. But a database made by an earlier release keeps the password that it
started with. Geass derived that password from the name of the database. Anyone who knows the name of such a database and can
reach its port has its password. [Network isolation](/docs/guides/network-isolation/), and ports that you do not publish,
protect these databases.
:::

### Who can read them

An admin cannot read secret values through the dashboard. But an admin can open a terminal in a running service and read
its environment. Root on one of your servers can read the secrets of the services on that server. Geass has
access to all the secrets that it keeps for your organization (see the next section).

## What Geass can do on your servers

Geass manages your servers from Geass machines. The part of Geass that does this works for your organization only. It
has admin access to everything that Geass runs on your servers, and no access to the servers of another customer. It can
read and write every secret, and run commands in every container on your servers.

Geass also installs its own software on your servers: HTTPS certificates, monitoring, replicated storage, logs, sleep
when idle, and some database engines. Thus, review the add-ons that you turn on. Geass also refuses work that breaks the
rules of a compliance tag (see [Keep a project's data on chosen servers](#keep-a-projects-data-on-chosen-servers)). These
rules apply only to the projects that Geass manages.

Services that you deploy get no special access to Geass. Their containers hold the default credential of their
environment, and Geass gives that credential no extra rights. Functions hold no credential. Geass does not change the user
that a container runs as. Thus, a container runs as the user that its image specifies, including root.

## Network isolation

Without network rules, every service on your servers can reach every other service. Geass applies these rules
automatically:

- **Project isolation.** Every project environment gets a rule. Only these can reach its services:
  - The environments of the project itself.
  - The projects that you list.
  - Geass itself, which includes the software for databases, monitoring, and sleep when idle.

  This is the default. A project with **Keep this project's services private** off is open to every service on your
  servers. For the details, see [Network isolation](/docs/guides/network-isolation/).
- **Cloud metadata.** Every project environment gets a rule that lets services reach everything except
  `169.254.0.0/16`. Thus, a service cannot read the instance credentials of the machine that it runs on. The rule
  applies whether the project is isolated or not.
- **Your servers.** A project can turn on **Keep this project's services away from the cluster's
  servers**. This setting also blocks the address of every server. Thus, a service cannot open a connection to the Geass
  agent of a server or to the metrics of the host. The Geass API stays open, because Postgres databases use it. The setting
  is on for new projects, and off for projects that existed before it. Geass updates the rule when your servers change. See
  [Network isolation](/docs/guides/network-isolation/#keep-services-away-from-your-servers).
- **Project limits.** A project can cap what it asks for as a whole, and what each of its environments asks for. The
  limits are off by default. See [Project limits](/docs/guides/project-limits/).
- **A check that the rules work.** All of this depends on a network that enforces the rules. Geass tests the network, and
  **Settings** → **Usage** says **Not enforced** when the network does not enforce them. See
  [Network isolation](/docs/guides/network-isolation/#check-that-your-servers-enforce-isolation).
- **Metrics and logs.** The metrics store and the log store have no login, and they hold the data of all your projects.
  Thus, Geass limits them to itself with network rules.
- **Object storage.** The object storage server gets network rules:
  - Its S3 port (8333 for SeaweedFS, 3900 for Garage) is open to every project, because apps reach their buckets through
    it. The login of each project limits the project to its own bucket.
  - The Garage admin port, 3903, is open only to Geass, which uses it to make buckets and keys.
  - Every other port is closed.

  The object storage server also closes those ports itself, so the rules are a second lock. When you remove the object
  storage server, Geass removes the rules.

These rules help only if the network of your servers enforces them. The network that Geass installs by default enforces them.

## Keep a project's data on chosen servers

Network isolation limits who can talk to a project. Compliance tags limit which servers the project runs on. You mark a
tag, such as `hipaa`, as a **compliance tag** on the servers that qualify. A compliance tag is always reserved, so the
work of other projects does not go to those servers. Then you set the tag as a required tag on the project. After that, these
rules apply:

- Geass sends everything that the project runs to the tagged servers: services, databases, buckets, builds, and the
  jobs that back them up and restore them. The schedules of its functions also run there.
- A second check refuses new work of the project that does not ask for the tagged servers, or that names its own server.
  This check is the backstop for work that Geass did not create.
- Geass adds the tags to work that the database software creates itself, for example the copies of a MariaDB database.
  Thus, this work also goes to the tagged servers.
- With replicated storage, Geass keeps the copies of the database volumes of a project on the tagged servers. Geass keeps
  the volume copies of other projects off compliance servers. The same rule applies to the volume of the object storage server itself. That volume keeps its copies
  on the servers that have the tags that the object storage server was set up with.
- Geass does not ship the logs of the project to the shared log store. Thus, Geass does not keep their history, and the
  logs stay on the servers. Live logs still work.
- A project with databases cannot take a tag that its databases are not on. Geass refuses for the project a shared database
  server, or the object storage server, that does not run on tagged servers.

Compliance tags do not do these things:

- Move data that is already in a different location.
- Protect against a compromised server.
- Cover data outside your servers: buckets in AWS S3, PlanetScale databases, and the backups that a project writes to S3.
  The backup jobs run on the tagged servers, but they write to your bucket.

See [Compliance tags](/docs/guides/compliance-tags/).

:::caution
Build only repositories that you trust. The isolation rules treat a build as part of Geass. A Dockerfile can run any
command. A build runs as root.
:::

## Outbound webhooks

Project webhooks sign each delivery with a secret for each webhook (`whsec_...`). Geass sends the signature as
`X-Geass-Signature: t=<time>,v1=<HMAC>` over `<time>.<body>`. Geass keeps the signing secrets apart from
the settings of the project.

Deliveries always refuse loopback and link-local addresses. Deliveries also refuse private ranges (RFC 1918 and shared
address space). Geass checks the address when
it makes the connection, which stops DNS tricks. Deliveries use no proxy and follow no redirects.

[Alert](/docs/guides/alerts/) channels are different. A separate alert sender connects to Slack and to the mail
loopback, link-local, or private address. Private addresses are refused unless they are allowed. Geass cannot see a name
that resolves to a different address later. Geass keeps the secrets of the channels (the Slack URLs and the mail password)
as secrets. Only a signed-in admin, never a token, can see or change the
settings.

## Credentials your connections hold

| Connection | What the credential can do | How to limit it |
| --- | --- | --- |
| AWS | Create and delete S3 buckets, and create and delete IAM users named `geass-*` | Use the policy in [Connect AWS](/docs/guides/connectors/aws/#permissions-the-aws-key-needs). Restrict S3 resources to a name prefix |
| PlanetScale | Create databases, branch passwords, and Postgres roles in the organization, delete the logins that Geass made, and read cluster sizes | Use a token limited to what Geass needs |
| Cloudflare | Edit DNS in the zone, edit tunnels in the account | Scope the token to one zone |
| A cloud for machines | Create, list, and delete machines in the project, resource group, compartment, or account that it is limited to, with the disks, addresses, and firewalls that they need. Thus, spend whatever those machines cost. The permissions of each cloud are on its page | Give it a separate project or account, exactly the permissions on [its page](/docs/guides/connectors/clouds/), and a budget alert at the cloud. **Most nodes** of a pool caps how many machines Geass makes. It does not cap what your account can be charged otherwise |
| GitHub App | Read contents, metadata, and checks of the repositories where it is installed. Write commit statuses, deployments, and pull requests (comments) there. It cannot push code or merge a pull request, because these actions need Contents write | Install it only on the repositories that you deploy. For a project that Geass must not write to, turn off **Report to GitHub** |

**What Geass writes to GitHub.** Geass reports each build as a commit status (`geass/build/<service>`). Geass reports each
deploy as a GitHub Deployment, and each pull request environment as one comment on the pull request. Geass writes these items:

- A state.
- A short reason, for example why a build failed.
- The public address of a service.
- A link to the dashboard.

Everyone who can see the repository can see these items. Thus, the address of a service built from a private repository
is shown to the readers of that repository, and to nobody else. Geass needs the write permissions for this and for nothing
else.

**Pull requests** write is the narrowest permission that GitHub offers for comments. It also allows edits to the title,
body, and reviews of a pull request. Thus, the installation token of Geass can do that too, although Geass does not.

The permissions are all or nothing for each app. An app registered before Geass reported to GitHub does not have them,
and the owner must approve them in GitHub. Until the owner approves them, the reports are refused and dropped.
**Test GitHub App** on the GitHub connector lists the missing permissions. See
[Reporting back to GitHub](/docs/guides/github-and-builds/#reporting-back-to-github). The setting is **Report to GitHub**
on the project, and viewers do not see it.

AWS and PlanetScale connections belong to one project, and only that project can use them. The Cloudflare and GitHub
credentials belong to your whole organization. A connection for machines also belongs to your organization, but a project can never
use it. Geass refuses a pool or a server that names a connection scoped to a project. Only an admin can make, change, or
use a connection for machines. An AWS connection that holds buckets never creates machines, because it does not have the
purpose Compute. Make a separate connection with its own key. The AWS keys for each bucket that Geass gives to apps reach
only their own bucket.

## Machines Geass creates

For a machine that it creates, Geass does not depend on a key that you made, or on trust in an address:

- **One SSH key for your organization.** Geass makes it the first time that it needs one, and keeps it on Geass
  machines. Only the **public** half goes onto a machine, in its cloud-init. Anyone who can read the secrets that Geass
  keeps for you can read the private half and log in to every machine that a pool made.
- **A host key for each machine.** Geass makes it, puts it on the machine in the same cloud-init, and keeps it.
  Before Geass sends anything, it checks the host key of the machine against this key. Thus, the
  join token can reach only that machine. For a server that you bring, this pinning is optional. Here, Geass does it for
  you. The host key identifies one machine, so its private half in the user data of the machine is not a secret of your organization.
- **No join token in user data.** The user data of a machine can be read from inside the machine and from the API of the
  cloud. Geass puts only the public key, the host key, and the hostname there. Geass sends the join token over SSH when it
  installs its software. As for any server, the token is in the install command. Local users on the new machine can see it while the
  command runs.
- **A login of its own.** The cloud-init creates the user `geass` with passwordless `sudo`, and turns off password login.
- **Deletion is limited to what Geass can name.** Geass deletes a machine only by the ID that the cloud gave it and that
  Geass recorded for a server. Geass lists machines only by labels that carry the identity of your organization. Thus, Geass never
  touches the machines of another organization in the same account. The deletion of a machine that belongs to no server is **opt-in**. A pool
  does it only when you select **Delete** in **Machines no node owns**, and then only for a machine that nothing has owned for 20 minutes. The
  default is to report the machine.
- **The pool and you cap the money.** A pool cannot be made without **Most nodes**. When three machines in sequence fail to
  join, Geass pauses the pool. These rules limit how much Geass can spend through a connection. They do not limit what
  someone who has the credentials of the connection could use them for. The project or account boundary is for that.

## SSH and joining servers

When you run the command from the console on a server, Geass does not connect to the server over SSH. The command works
one time, for one hour.

When you add a server from the command line, Geass joins it over SSH, as root or a sudoer, with a private key that you
give it. Geass does not verify the SSH host key of the server unless you pin it. Thus, by default, Geass cannot tell if the address now points at a
different machine.

To pin the key, give Geass the host key of the machine (see
[Connect a server](/docs/getting-started/add-servers/#pin-the-servers-host-key-recommended)). Then Geass refuses any other
machine before it sends a command or the join token. Without a pinned key, join only servers whose network path you trust.
Use a key made for this purpose, and prefer a private network.

The join token of your organization lets a machine join your servers. Geass keeps it, and gives it only to the servers that it
connects. The command from the console also gives the token to your server. A machine that Geass creates is different. See [Machines Geass creates](#machines-geass-creates).

## Auditing

Geass keeps its log on Geass machines. You cannot read it in the dashboard yet. It holds these records:

- **Terminals.** When someone opens a terminal in a service, Geass creates a console session record. It records who
  opened the terminal (`token:<name>` for a token), which replica of the service and container, the command, and a timeout of five minutes. The
  Geass log also records when each terminal opens and closes. Nothing records what was typed.
- **SQL console.** An admin can run a statement in a database from the dashboard (`POST /api/databases/{db}/query`). Geass
  runs the statement inside the database. Geass keeps no record of the statement, and the Geass log holds only the request
  path. Thus, nothing records the statements.
- **Tokens.** When someone creates or revokes a token, Geass writes a line to the Geass log. Geass also writes a line
  when an admin approves a command-line sign-in (`Approved a command-line sign-in`, with the token ID, role, client name,
  and approver). Geass does not log a refusal.
- **Revealed connection details.** `GET /api/v1/databases/{name}/connection?reveal=true` returns the password and
  connection string of a database to a workspace admin. It writes `Connection details revealed` with the kind, name, and
  caller.
- **Agents and the command line.** Nothing records which command or MCP tool was used. The name and `Last used` time of
  the token are the only record of who called. Thus, give each person, script, and agent its own token.
- **Requests.** Geass logs every dashboard request (method, path, status, duration), but not the caller or the
  body. The logged path is the path that the client sent, so `/api/v1/...` calls appear with that path. Geass does not
  keep a general audit trail of changes.

## Hardening checklist

1. Protect your Geass account, because it signs you in to the dashboard. Make people members, not admins, of your organization, unless
   they must change things. Remove people who leave. See
   [People and API tokens](/docs/guides/users-and-tokens/).
2. Turn on **HTTPS** for every service that has a domain.
3. Use project tokens in CI. Give every token an expiration, store it in the secret store of your CI, and revoke tokens
   that you no longer use. Do not put an admin workspace token in CI. Give monitoring scripts and AI agents an `observer`
   token, one for each. Never give an agent an admin token, unless the agent must change things.
4. Limit the credentials of your connections:
   - Give AWS a dedicated IAM user with the policy from
     [Connect AWS](/docs/guides/connectors/aws/#permissions-the-aws-key-needs), and rotate the key.
   - Scope the Cloudflare token to one zone.
   - Install the GitHub App only on the repositories that you deploy.
   - Give a cloud that creates machines a separate project or account, exactly the permissions on its page in
     [Cloud connections for machines](/docs/guides/connectors/clouds/), and a budget alert at the cloud.
   - Set **Most nodes** of a pool to a number that you can pay for.
   - Keep **Machines no node owns** on **Report** until you have checked what it would delete.
5. In the firewall of your provider, restrict 10250/tcp and 8472/udp to your server addresses. Open 80 and 443 to
   the internet only if you publish services (certificates need 80). Limit 22 to the addresses that you and Geass use.
6. Keep project network isolation on (the default). Open a project only on purpose.
7. Encrypt the disks of your servers.
8. Build only repositories that you trust, and join only servers that you trust.
9. Set up database backups (see [Backups and restore](/docs/guides/backups-and-restore/)), and test a restore.
10. Approve a device code only when it matches the code on your own terminal. Protect `~/.config/geass/config.json` on every machine where someone ran `geass login`.
11. Run `geass mcp --listen` only on `127.0.0.1`, or behind TLS and a firewall.
12. Put sensitive values in secrets, not in plain configuration, because observer tokens and agents can read plain
    configuration.
13. Watch the logs of your servers and your services.

## What stays your responsibility

Geass does not do these things for you:

- **Operating system.** Patches, kernel updates, SSH configuration, disk encryption, and time sync on every server.
- **Network.** Provider firewalls and security groups, DNS, and DDoS protection.
- **TLS.** A real contact address for the Let's Encrypt account, port 80 reachable for validation, and the domain that you
  point at your servers. Geass gets certificates from Let's Encrypt with that address, and renews them.
- **Your accounts.** Two-factor sign-in, key hygiene, and audit logs on AWS, Cloudflare, PlanetScale, and GitHub. The same
  applies to every cloud that you let Geass create machines at, including its bill. Geass caps the machines of a pool, but
  it cannot see what else your account is charged.
- **Your apps.** The images that you run, their dependencies, and their own authentication.
- **Detection and response.** Monitoring, alerts, and incident handling. Geass gives you these tools:
  - With the monitoring add-on on, Geass has alerts on its own health. They tell you when Geass is down, is slow, fails
    to apply changes, or has a backlog, and when its API is slow or fails.
  - An admin can set up [alerts](/docs/guides/alerts/) to Slack or email. These alerts cover
    failed builds and deploys, services that are down, failing backups, and crashing services. They also cover filling storage,
    servers that are not ready, and the alerts on Geass itself.

  Geass does not watch the traffic to your services, or what they log or return.

## Related

- [People and API tokens](/docs/guides/users-and-tokens/)
- [Command line](/docs/guides/command-line/) and [MCP server](/docs/guides/mcp-server/)
- [REST API](/docs/reference/rest-api/)
- [Cloud connectors](/docs/guides/connectors/)
- [Cloud connections for machines](/docs/guides/connectors/clouds/) and [Server pools](/docs/guides/node-pools/)
- [Network isolation](/docs/guides/network-isolation/)
- [Compliance tags](/docs/guides/compliance-tags/)
- [Domains and TLS](/docs/guides/domains-and-tls/)
- [Troubleshooting](/docs/operations/troubleshooting/)
