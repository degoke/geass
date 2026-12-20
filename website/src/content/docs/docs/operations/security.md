---
title: "Security"
description: "How Geass signs in people, tokens, the CLI, and agents, keeps secrets, isolates projects, and what it exposes, with a hardening checklist."
---

This page describes how Geass protects what it manages, based on what the code does today. It also lists what you must
still do yourself. Geass runs the control plane of your cluster and your dashboard on its own machines. Your workloads
run on servers that you own, so part of the attack surface is yours:

- The operating system of your servers.
- The network in front of your servers.
- The accounts that you connect.

Geass holds no security certification, and no independent party has audited it. Do not read anything on this page as a
certification or an audit.

## The model in one table

| Surface | Protected by |
| --- | --- |
| Dashboard and REST API | Sign-in through your Geass account (OpenID Connect), a signed session cookie, or an API token. People are `admin` or `viewer`. Tokens can also be `observer` |
| One customer and another | A control plane for each customer, with its own certificate authority. Customers share no network, no join token, and no credentials |
| A deploy hook URL | A 160-bit secret in the path. The URL deploys one service and does nothing else. Geass refuses it as an API credential |
| Writes from a browser | Same-origin check on every mutation. The `Origin` or `Referer` of the request must match the dashboard host |
| Writes from scripts | API tokens sent in a header, stored only as hashes |
| Command line and agents | A device code that a signed-in admin approves in the dashboard, then an ordinary API token. The MCP server acts as that token |
| Project to project traffic | A network policy for each project environment (on by default) |
| Where the data of a project runs | Compliance tags: everything that the project runs goes to the tagged nodes, and an admission policy is the backstop |
| Cloud metadata service | A network policy that blocks `169.254.0.0/16` from every project environment |
| The machines of the cluster | A network policy that blocks every node address, with the API of the control plane left open. On for projects created in the dashboard or the API. Optional for older projects |
| One project that uses all the room | Optional for each project: a quota on the CPU, memory, disk, and pods of the project, of each environment, or both |
| Metrics and log stores | Network policies that admit only the platform |
| Object storage server | A network policy. It opens the S3 port to every project, opens the Garage admin port only to the platform, and closes every other port |
| HTTPS certificates | cert-manager and Let's Encrypt, after you give Geass a contact email |
| Secrets | Kept in the control plane of your cluster, on Geass machines |
| Outbound webhooks | Signed with a secret for each webhook. Private and loopback addresses refused |
| GitHub webhooks into Geass | HMAC-SHA256 signature check |
| Geass reporting to GitHub | The short-lived installation token of the GitHub App, with write access only to commit statuses, deployments, and pull requests. One switch for each project turns it off |
| Machines Geass creates at a cloud | A connection that belongs to the cluster and that only an admin can use. Credentials limited to a separate project or account. A cap on the nodes of each pool. An SSH key and a host key that Geass makes. Geass checks the host key before it sends the join token, and a node waits if Geass cannot check the key. A firewall that Geass makes at the cloud, which Geass never opens wider when the addresses of the control plane are unknown. The connection, region, and pool of a node cannot be edited after Geass makes the node |
| Servers you bring | Your OS, your firewall, SSH keys that you supply |

## Authentication

### Dashboard sign-in

People sign in to the dashboard only through their Geass account, with OpenID Connect. The dashboard has no passwords of
its own. Only the people of your organization can sign in. See [Sign up and sign in](/docs/getting-started/sign-in/).
These measures protect the sign-in:

- **The sign-in is bound to the browser that began it.** Geass starts with a random state, a nonce, and a PKCE verifier
  (S256). Geass keeps them in a short-lived (ten minutes), signed `__Host-` cookie. Geass checks them when the browser
  comes back. Geass refuses a callback without that cookie, with the cookie of a different sign-in, or with a state that
  already came back. After the sign-in, the page that a person goes to is always a path on the dashboard.
- **Geass verifies the ID token. It does not trust it.** Geass checks the signature with the published keys of your
  Geass account. It also checks the issuer, the audience, the expiry, and the nonce. Geass accepts only public-key
  algorithms, and never an unsigned token. Geass gets the token over TLS, not from the browser.
- **A role is the role in your organization.** An owner or an admin of your organization is an admin. A member is a
  viewer. A person of another organization cannot sign in. Geass fixes the role in the signed session cookie at sign-in.
  Thus, a change of role applies when the session ends.
- **The session cookie.** A sign-in sets the cookie `__Host-geass_session`. It is HTTP only, `SameSite=Lax`, and
  `Secure`. Geass signs it with a key of your cluster. The `__Host-` prefix stops a sibling subdomain from planting a
  cookie.
- **Leaving.** When a person signs out, Geass ends every session of that person, in every browser. A token that the
  person made stays valid until it expires or someone revokes it. When a person leaves the organization or is removed,
  Geass revokes the tokens that the person made.
- **Two-factor sign-in and passkeys.** Each person can turn on a code from an authenticator app after the password, and
  add passkeys. See [Protect your account](/docs/getting-started/sign-in/#protect-your-account).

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
create, list, or revoke tokens, or approve a device code.

A token is not tied to the account of the admin who created it. Thus, when you remove a person from your organization,
the tokens of that person are not revoked. Revoke them under **Settings** → **Tokens**.

The secret of a deploy hook is in a URL, where proxies and logs can see it. For this reason, a deploy hook does little:

- It deploys one service.
- Geass refuses it as a Bearer token everywhere.
- It answers only `POST`.
- When it is wrong, revoked, or expired, it looks the same as a missing hook.

Anyone who has the URL can deploy that service. Thus, treat the URL like a token, and delete the hook if it might have
leaked. A hook answers one time every 30 seconds. Thus, a leaked URL in a loop cannot stop builds from finishing. The request
log of the operator redacts the path, but a reverse proxy in front of the operator might not.

### Roles

A viewer sees a redacted copy of the platform. A viewer does not see these items:

- Variable values.
- The hostnames of services.
- Repository names.
- Backup storage.
- Project webhooks.
- Database host details.
- Logs, terminals, or secrets.

The one exception is the clouds that create machines. A viewer sees the name and cloud of each connection, and if the
connection works. A viewer also sees the pools and their nodes. But a viewer does not see the cloud account or what the
cloud said (an admin reads that), and never sees a credential. A viewer cannot change anything.

An observer is a role that only a token can have. An observer sees the same redacted copy. It also reads logs, pods, deploy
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
[`/api/v1` API](/docs/reference/rest-api/). They add no new way to act on the cluster. Each one does what its token can do,
through the same checks as any other API call.

### Signing in with a device code

`geass login` starts a sign-in with `POST /api/v1/auth/device`, which needs no credentials. The command shows you a code.
A signed-in admin approves the code on the dashboard page `/device`. The admin selects these items:

- The access. Read only with logs is the recommended option and the default.
- A lifetime of 7, 30, or 90 days.

The command line polls the server. After the approval, the command line gets a workspace token one time. These measures
protect the sign-in:

- Only a signed-in admin session can approve. A token cannot approve, even the token of an admin. Thus, a leaked token
  cannot make a different token that outlives it.
- A request lives 10 minutes, in the memory of the operator. An admin can approve it one time.
- At most 100 requests are pending. One address can start 10 requests a minute. The operator counts the address of the
  connection and does not read `X-Forwarded-For`. Thus, behind a proxy, all clients share that count.
- The user code is eight letters with no vowels. The device code that collects the token is 32 random bytes.
- An approval writes the line `Approved a command-line sign-in` to the operator log, with the token ID, role, client name,
  and approver.

These measures do not protect against an admin who approves a code that they did not start. The holder of the device code
gets the token. The program that started the sign-in selects the name that the approval page shows. Approve a code only
when it matches the code on your own terminal. Keep the access at read only, unless the program must change things.

### Where the command line keeps its token

The command line stores logins in `config.json` in the `geass` folder of your user configuration directory (for example
`~/.config/geass/config.json` on Linux), or at the path in `GEASS_CONFIG`. It creates the folder with mode `0700` and the
file with mode `0600`. It writes the token in plain text, so protect the file as you protect an SSH key.

- `geass logout` removes the saved token only from the file. The token stays valid until it expires or you revoke it in
  **Settings** → **Tokens**.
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

Nothing records which agent called which tool. The operator log shows the method, path, and status of each API request,
not the caller. Geass updates the `Last used` time of the token in **Settings** → **Tokens** at most one time every 10
minutes. Give each agent its own token, so that you can revoke one token without the others.

An agent with an admin token can also run [node pools](/docs/guides/node-pools/). The agent can do these things:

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
an admin token only when you accept that cost. See [MCP tools](/docs/reference/mcp-tools/#node-pools-and-clouds).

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

Geass serves your dashboard and its API over HTTPS at the address of your dashboard, from Geass machines.

These paths work without a sign-in:

| Path | Why |
| --- | --- |
| `/api/logout`, `/api/session` | Sign out, and ask if you are signed in |
| `/auth/oidc/*` | Sign in through your Geass account |
| `POST /api/v1/auth/device`, `POST /api/v1/auth/token` (also under `/api/auth/`) | Start a command-line sign-in and collect its token. A start only creates a request that a signed-in admin must approve |
| `/geass-probe` | A small JSON answer, used to verify the public address |
| `/webhooks/github` | GitHub cannot sign in. Every request needs a valid HMAC signature. Geass logs the delivery ID that GitHub sends and echoes it in the answer. Geass never uses it to skip a delivery |
| `/assets/*` and other page loads | The static files of the dashboard. They hold no data |

All other paths under `/api/` need a session or a token.

For every service with **HTTPS** on, cert-manager asks Let's Encrypt for a certificate. A contact email is optional.
See [Check the certificate issuer](/docs/getting-started/connect-domain/#1-check-the-certificate-issuer). Let's Encrypt must reach your server on 80/tcp to validate a hostname.

### Ports on your servers

| Port | Used for | Who should reach it |
| --- | --- | --- |
| 80/tcp, 443/tcp | Your services through Traefik. Let's Encrypt validates hostnames on 80 | The internet, if you publish services |
| 22/tcp | SSH, used to connect servers and for your own access | You, and Geass |
| 10250/tcp | kubelet | Your other servers |
| 8472/udp | Overlay network (VXLAN) | Your other servers |

Your servers need no inbound port for the control plane. The agent on each server opens an outbound connection to the
control plane. Logs, terminals, and metrics reach your servers through that connection.

For a machine that Geass creates at a cloud, Geass also makes a firewall at the cloud. This firewall lets in SSH and the
kubelet port (10250/tcp) only from the addresses that the cluster needs. When Geass knows no such address, the firewall
lets in SSH from anywhere. This is safe only because the machine accepts nothing but the key of the cluster. See
[Cloud connections for machines](/docs/guides/connectors/clouds/#what-geass-makes-at-the-cloud).

## Secrets

### Where they live

Geass keeps everything secret in the control plane of your cluster:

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
  key of your servers, before they send it. The control plane stores only the sealed value. Only your servers can open
  it.
- **At rest.** The control plane encrypts every secret in its datastore with a key for your cluster. The key is not in
  the datastore and not in its backups, so a copy of the datastore does not show a secret.
- **While Geass runs.** Geass manages your databases, connections, and domains. Thus, the control plane and the
  operator read the secrets that this work needs, such as database passwords, on Geass machines. They cannot open a
  sealed app secret.
- **In the API.** Geass never returns secret values. The dashboard sends the names of secret keys, never their values,
  and viewers do not even get the names. Plain configuration is not a secret: admins, observers, and project tokens read
  its values.
- **In your apps.** Your servers open the sealed secrets when a container starts. The container gets them as
  environment variables, and as files in `/secrets`. Anything that runs in your app can read them, as with any
  environment variable.
- **Function schedules.** A function that is a handler, or that has schedules, gets a random token in the environment
  variable `GEASS_TRIGGER_TOKEN`. Each scheduled run sends the token in the `x-geass-trigger-token` header. The function
  compares the token in constant time to tell a scheduled call from a visitor. Anyone who can read that token can forge a
  scheduled call. The token travels inside the
  cluster as plain HTTP, like all traffic between services.
- **In transit.** Geass serves your dashboard over HTTPS.

:::caution
Do not turn off isolation for a project that has databases. The password of an in-cluster database that Geass creates is random, and the MySQL root password is the same
value. But a database made by an earlier release keeps the password that it started with. Geass derived that password from
the name of the database. Anyone who knows the name of such a database and can reach its port
has its password. [Network isolation](/docs/guides/network-isolation/), and ports that you do not publish, protect these
databases.
:::

### Who can read them

An admin cannot read secret values through the dashboard. But an admin can open a terminal in a running service and read
its environment. Root on one of your servers can read the secrets of the workloads on that server. The operator has
access to the secrets in the whole cluster (see the next section).

## What the operator can do in your cluster

Your Geass operator and your dashboard run on Geass machines, beside your control plane. The operator has admin access
to your cluster, and no access to the cluster of another customer. It can read and write every secret, and run commands
in every container of your cluster.

Geass also installs the add-ons of Geass on your servers: cert-manager, monitoring, Longhorn, logging, the scale-to-zero
add-on, and some database engines. Thus, review the add-ons that you turn on. Geass uses admission policies for
compliance tags (see [Keeping a project's data on chosen nodes](#keeping-a-projects-data-on-chosen-nodes)). These
policies apply only to the projects that Geass manages.

Services that you deploy get no special access to the cluster. Their containers hold the default credential of their
environment, and Geass gives that credential no extra rights. Functions hold no credential. Geass does not change the user
that a container runs as. Thus, a container runs as the user that its image specifies, including root.

## Network isolation

Without network policies, every service in the cluster can reach every other service. Geass applies these policies
automatically:

- **Project isolation.** Every project environment gets a policy. Only these can reach its services:
  - The environments of the project itself.
  - The projects that you list.
  - The platform, which includes the database operators, monitoring, and the scale-to-zero proxy.

  This is the default. A project with **Keep this project's services private** off is open to every service in the
  cluster. For the details, see [Network isolation](/docs/guides/network-isolation/).
- **Cloud metadata.** Every project environment gets a policy that lets services reach everything except
  `169.254.0.0/16`. Thus, a service cannot read the instance credentials of the machine that it runs on. The policy
  applies whether the project is isolated or not.
- **The machines of the cluster.** A project can turn on **Keep this project's services away from the cluster's
  servers**. This setting adds the addresses of every node to the exceptions of the cloud metadata policy. Thus, a service
  cannot open a connection to the kubelet of a node or to the metrics of the host. The API of the control plane stays
  open, because Postgres databases use it. The setting
  is on for new projects, and off for projects that existed before it. Geass keeps it in step with the nodes. See
  [Network isolation](/docs/guides/network-isolation/#keep-services-away-from-the-clusters-machines).
- **Project limits.** A project can cap what it asks for as a whole, and what each of its environments asks for. The
  limits are off by default. See [Project limits](/docs/guides/project-limits/).
- **A check that policies are enforced.** All of this depends on a network plugin that acts on policies. Geass tests the
  plugin, and the **Usage** page says **Not enforced** when the plugin does not act on them. See
  [Network isolation](/docs/guides/network-isolation/#check-that-the-cluster-enforces-policies).
- **Telemetry.** The Prometheus and log stores have no login, and they hold the data of every project. Thus, Geass limits
  them to the platform with network policies.
- **Object storage.** The object storage server of the cluster gets a network policy:
  - Its S3 port (8333 for SeaweedFS, 3900 for Garage) is open to every project, because apps reach their buckets through
    it. The login of each project limits the project to its own bucket.
  - The Garage admin port, 3903, is open only to the platform. The operator uses this port to make buckets and keys.
  - Every other port is closed.

  The server also closes those ports itself, so the policy is a second lock. SeaweedFS listens on localhost, and a
  forwarder container publishes S3. The other Garage ports are closed. When you remove the server, Geass removes the policy.

Policies help only if the network plugin enforces them. The default K3s plugin enforces them.

## Keeping a project's data on chosen nodes

Network isolation limits who can talk to a project. Compliance tags limit which machines the project runs on. You mark a
node tag, such as `hipaa`, as a **compliance tag** on the nodes that qualify. A compliance tag is always reserved, so the
work of other projects does not go to those nodes. Then you set the tag as a required tag on the project. After that, these
rules apply:

- The operator sends everything that the project runs to the tagged nodes: services, databases, buckets, builds, and the
  jobs that back them up and restore them. The schedules of its functions also run there.
- An admission policy refuses a new workload of the project that does not ask for the tagged nodes, or that names its
  own node. This policy is the backstop for workloads that Geass did not create.
- A second policy adds the tags to workloads that the database operators that Geass runs create themselves. Thus, these
  workloads go to the tagged nodes, and the first policy does not refuse them. An example is the copies of the MariaDB
  operator. This policy only narrows where a workload can go. It needs K3s 1.36 or later.
- With Longhorn, Geass keeps the copies of the database volumes of a project on the tagged nodes. Geass keeps the volume copies of other projects off
  compliance nodes. The same rule applies to the volume of the object storage server itself. That volume keeps its copies
  on the nodes that have the tags that the server was set up with.
- Geass does not ship the logs of the project to the shared log store. Thus, Geass does not keep their history, and the
  logs stay on the nodes. Live logs still work.
- A project with databases cannot take a tag that its databases are not on. Geass refuses for the project a shared database
  server, or the cluster object storage server, that does not run on tagged nodes.

Compliance tags do not do these things:

- Move data that is already in a different location.
- Protect against a compromised node.
- Cover data outside the cluster: buckets in AWS S3, PlanetScale databases, and the backups that a project writes to S3.
  The backup jobs run on the tagged nodes, but they write to your bucket.

See [Compliance tags](/docs/guides/compliance-tags/).

:::caution
Build only repositories that you trust. Repository builds run with Kaniko, and the isolation policies treat a build as
part of the platform. A Dockerfile can run any command. A build runs as root.
:::

## Outbound webhooks

Project webhooks sign each delivery with a secret for each webhook (`whsec_...`). Geass sends the signature as
`X-Geass-Signature: t=<time>,v1=<HMAC>` over `<time>.<body>`. Geass keeps the signing secrets apart from
the settings of the project.

Deliveries always refuse loopback and link-local addresses. Deliveries also refuse private ranges (RFC 1918 and shared
address space). Geass checks the address when
it makes the connection, which stops DNS tricks. Deliveries use no proxy and follow no redirects.

[Alert](/docs/guides/alerts/) channels are different. Alertmanager connects to Slack and to the mail
server, so that guard does not apply to it. When you save a channel, Geass refuses a host that is, or resolves to, a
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
credentials belong to the whole cluster. A connection for machines also belongs to the cluster, but a project can never
use it. Geass refuses a pool or a server that names a connection scoped to a project. Only an admin can make, change, or
use a connection for machines. An AWS connection that holds buckets never creates machines, because it does not have the
purpose Compute. Make a separate connection with its own key. The AWS keys for each bucket that Geass gives to apps reach
only their own bucket.

## Machines Geass creates

For a machine that it creates, Geass does not depend on a key that you made, or on trust in an address:

- **One SSH key for the cluster.** Geass makes it the first time that it needs one, and keeps it in the control
  plane. Only the **public** half goes onto a machine, in its cloud-init. Anyone who can read the secrets of the control
  plane can read the private half and log in to every machine that a pool made.
- **A host key for each machine.** Geass makes it, puts it on the machine in the same cloud-init, and keeps it.
  Before Geass sends anything, it checks the host key of the machine against this key. Thus, the
  join token can reach only that machine. For a server that you bring, this pinning is optional. Here, Geass does it for
  you. The host key identifies one machine, so its private half in the user data of the machine is not a cluster secret.
- **No join token in user data.** The user data of a machine can be read from inside the machine and from the API of the
  cloud. Geass puts only the public key, the host key, and the hostname there. Geass sends the join token over SSH when it
  installs K3s. As for any worker, the token is in the install command. Local users on the new machine can see it while the
  command runs.
- **A login of its own.** The cloud-init creates the user `geass` with passwordless `sudo`, and turns off password login.
- **Deletion is limited to what Geass can name.** Geass deletes a machine only by the ID that the cloud gave it and that
  Geass recorded for a node. Geass lists machines only by labels that carry the identity of this cluster. Thus, Geass never
  touches a second Geass cluster in the same account. The deletion of a machine that no node owns is **opt-in**. A pool
  does it only when you select **Delete** in **Machines no node owns**, and then only for a machine that nothing has owned for 20 minutes. The
  default is to report the machine.
- **The pool and you cap the money.** A pool cannot be made without **Most nodes**. When three machines in sequence fail to
  join, Geass pauses the pool. These rules limit how much Geass can spend through a connection. They do not limit what
  someone who has the credentials of the connection could use them for. The project or account boundary is for that.

## SSH and joining servers

Geass joins a server over SSH, as root or a sudoer, with a private key that you give it. Geass does not
verify the SSH host key of the server unless you pin it. Thus, by default, Geass cannot tell if the address now points at a
different machine.

To pin the key, give Geass the host key of the machine (see
[Connect a server](/docs/getting-started/add-servers/#pin-the-servers-host-key-recommended)). Then Geass refuses any other
machine before it sends a command or the join token. Without a pinned key, join only servers whose network path you trust.
Use a key made for this purpose, and prefer a private network.

The join token of your cluster lets a machine join the cluster. Geass keeps it, and gives it only to the servers that it
connects. A machine that Geass creates is different. See [Machines Geass creates](#machines-geass-creates).

## Auditing

- **Terminals.** When someone opens a terminal in a service, Geass creates a console session record. It records who
  opened the terminal (`token:<name>` for a token), which copy of the service and container, the command, and a timeout of five minutes. The
  operator log also records when each terminal opens and closes. Nothing records what was typed.
- **SQL console.** An admin can run a statement in a database from the dashboard (`POST /api/databases/{db}/query`). Geass
  runs the statement inside the database with `psql`, `mysql`, or `redis-cli`. For SQLite, Geass sends a request to
  the HTTP API of rqlite. Geass keeps no record of the statement, and the operator log holds only the request
  path. Thus, nothing records the statements.
- **Tokens.** When someone creates or revokes a token, Geass writes a line to the operator log. Geass also writes a line
  when an admin approves a command-line sign-in (`Approved a command-line sign-in`, with the token ID, role, client name,
  and approver). Geass does not log a refusal.
- **Revealed connection details.** `GET /api/v1/databases/{name}/connection?reveal=true` returns the password and
  connection string of a database to a workspace admin. It writes `Connection details revealed` with the kind, name, and
  caller.
- **Agents and the command line.** Nothing records which command or MCP tool was used. The name and `Last used` time of
  the token are the only record of who called. Thus, give each person, script, and agent its own token.
- **Requests.** The operator logs every dashboard request (method, path, status, duration), but not the caller or the
  body. The logged path is the path that the client sent, so `/api/v1/...` calls appear with that path. Geass does not
  keep a general audit trail of changes.

## Hardening checklist

1. Protect your Geass account, because it signs you in to the dashboard. Make people members, not admins, of your organization, unless
   they must change things. Remove people who leave, and revoke the tokens that they approved or created. See
   [People and API tokens](/docs/guides/users-and-tokens/).
2. Give Geass a real contact address for Let's Encrypt, so that your services get HTTPS certificates. Or use a Cloudflare
   Tunnel.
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
5. In the firewall of your provider, restrict 10250 and the overlay port to your server addresses. Open 80 and 443 to
   the internet only if you publish services (certificates need 80). Limit 22 to the addresses that you and Geass use.
6. Keep project network isolation on (the default). Open a project only on purpose. In-cluster databases made
   by an earlier release have a password that someone can guess from their name, so isolation is their main protection.
7. Encrypt the disks of your servers.
8. Build only repositories that you trust, and join only servers that you trust.
9. Set up database backups (see [Backups and restore](/docs/guides/backups-and-restore/)), and test a restore.
10. Approve a device code only when it matches the code on your own terminal. Select the shortest expiry that works.
    Protect `~/.config/geass/config.json` on every machine where someone ran `geass login`.
11. Run `geass mcp --listen` only on `127.0.0.1`, or behind TLS and a firewall.
12. Put sensitive values in secrets, not in plain configuration, because observer tokens and agents can read plain
    configuration.
13. Watch the logs of your servers and your services.

## What stays your responsibility

Geass does not do these things for you:

- **Operating system.** Patches, kernel updates, SSH configuration, disk encryption, and time sync on every server.
- **Network.** Provider firewalls and security groups, DNS, and DDoS protection.
- **TLS.** A real contact address for the Let's Encrypt account, port 80 reachable for validation, and the domain that you
  point at the cluster. Geass gets certificates from Let's Encrypt with that address, and cert-manager renews
  them.
- **Your accounts.** Two-factor sign-in, key hygiene, and audit logs on AWS, Cloudflare, PlanetScale, and GitHub. The same
  applies to every cloud that you let Geass create machines at, including its bill. Geass caps the machines of a pool, but
  it cannot see what else your account is charged.
- **Your apps.** The images that you run, their dependencies, and their own authentication.
- **Detection and response.** Monitoring, alerts, and incident handling. Geass gives you these tools:
  - With the monitoring add-on on, Geass defines Prometheus alert rules for the health of the operator. They cover an
    operator that is down, slow or failing work, a backed-up work queue, and a slow or failing control plane.
  - An admin can set up [alerts](/docs/guides/alerts/) to Slack or email, which Alertmanager sends. These alerts cover
    failed builds and deploys, services that are down, failing backups, and crashing services. They also cover filling storage,
    nodes that are not ready, and the alerts of the operator itself.

  Geass does not watch the traffic to your services, or what they log or return.

## Related

- [People and API tokens](/docs/guides/users-and-tokens/)
- [Command line](/docs/guides/command-line/) and [MCP server](/docs/guides/mcp-server/)
- [REST API](/docs/reference/rest-api/)
- [Cloud connectors](/docs/guides/connectors/)
- [Cloud connections for machines](/docs/guides/connectors/clouds/) and [Node pools](/docs/guides/node-pools/)
- [Network isolation](/docs/guides/network-isolation/)
- [Compliance tags](/docs/guides/compliance-tags/)
- [Domains and TLS](/docs/guides/domains-and-tls/)
- [Troubleshooting](/docs/operations/troubleshooting/)
