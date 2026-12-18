---
title: "Troubleshooting"
description: "Fixes by symptom for sign-in, servers, stuck services and databases, deploys, builds, domains, certificates, backups, volumes, and full clusters."
---

This page is organized by what you see. Each entry tells you where to look in the dashboard and with the
[`geass` command line](/docs/guides/command-line/), what usually causes the problem, and how to fix it. Messages in
quotation marks are the exact text of the dashboard or of a condition. Each entry tells you which one. The dashboard
changes many condition messages into plain language. The command line shows the exact text.

## First, see what is wrong

Start with the dashboard, and with `geass status`.

### What the status labels mean

A service, database, or bucket shows one of these labels. The dashboard gets the label from the `Ready` condition of
the resource: its reason and its message.

| Label | What it means | What to do |
| --- | --- | --- |
| **Draft** | The resource was created in the dashboard or through its API, and it is not deployed yet. The condition reads "Service is configured and waiting for deployment" (or "Resource is configured…"). | Click **Deploy changes**. |
| **Setting up** | A new resource that has no condition yet, and the few messages that count as progress: "Service is starting", "Postgres database is starting" (any "… database is starting"), and "Installing … chart". | Wait. If the label stays, see [A service stays "Setting up"](#a-service-stays-setting-up). |
| **Unavailable** | The label for every other not-ready condition that is not a failure. It includes real shortages, for example capacity, object storage, an AWS connection, or a project that is not ready. It also includes plain waiting: "Storage is starting", "Git source is waiting for a successful build", "Restoring database from backup", and "High availability requires …". The label does not show the difference between the two. | Read the condition, as shown below. Fix a shortage. For a waiting message, wait. |
| **Failed** | Geass stopped trying. The reason is `ProvisionFailed` ("Provisioning failed after repeated errors. Update settings or platform configuration, then save or redeploy to try again."). | Fix the cause, and then click **Retry**. See below. |
| **Deleting** | Geass is removing the resource. | Wait. See [A database stays "Deleting"](#a-database-stays-deleting). |
| **Ready** | The resource is running. | None. |

The line under the label is also in plain language, for example "This database isn't available yet. Check Platform
settings or your configuration." The entries on this page quote the text of the condition itself. To read that text,
run this command:

```bash
geass status web
```

The `MESSAGE` column has the text. For the full conditions, run `geass apps get web` and read `status.conditions`.
For a database, run `geass databases get NAME`. For a bucket, run `geass stores get NAME`.

### How Geass gives up, and how to start again

While a resource is not ready, Geass tries again every 30 seconds. Geass records the reason in the `Ready` condition.
Most reasons count as failures. A resource becomes **Failed** in one of these cases:

- After five failed passes in a row.
- After three minutes of failures.
- Immediately, for an error that cannot heal itself, for example an `access denied` or an unsupported engine.

If the server of a database cannot pull its image, Geass gives the database ten minutes instead, because the kubelet
waits minutes between pulls. Waiting states never count as failures. These are the waiting states:

- A draft.
- Pending changes.
- A build in progress.
- An install in progress.
- "is starting".
- A restore.
- "High availability requires …".
- A service that sleeps when idle and is starting after a request.

A failed resource stays paused until its settings change, or until you click **Retry** on its page. Geass then shows
"Retrying provisioning". **Retry** appears only on a resource whose reason is `ProvisionFailed`. Fix the cause first.
If you do not, the resource fails again in about two minutes.

**Deploy history** in the dashboard and the final condition hide the raw error, with one exception. Geass keeps a
message that says a service "cannot start", because that message says what is wrong with the service itself. See
[A service stays "Setting up"](#a-service-stays-setting-up). To read the real cause, click **Retry**. Then read the
condition during the next minutes, before Geass gives up again:

```bash
geass status web
geass apps get web
```

Run the commands again to see a new message. Use `geass databases get` or `geass stores get` for the other kinds. For
**Details**, **Build Logs**, and **Deploy Logs**, open the **Deployments** tab of the service, and then open a
deployment in it.

## The dashboard and sign-in

**The dashboard does not load.**
Make sure that you use the address of your dashboard from your Geass account. Geass makes the dashboard when you connect
your first server. Until then, the dashboard does not exist. See [Connect a server](/docs/getting-started/add-servers/).

**The sign-in page shows an error.**
See [Troubleshooting](/docs/getting-started/sign-in/#troubleshooting) on the sign-in page.

**Signing in works, then the dashboard asks for a sign-in again.**
The browser dropped the session cookie. Allow cookies for the address of the dashboard.

**"viewer role cannot access this".**
You are a member of your organization, so you are a viewer. Viewers can read, but they cannot change anything, read
logs, or open a terminal. Ask an owner of your organization to make you an admin.

**Someone who was removed from the organization can still use the dashboard.**
The session of that person lasts until it ends. Then the person cannot sign in again. To stop their scripts sooner,
revoke what they made under **Settings** → **Tokens**.

## Nodes

Check your servers first, in the **Nodes** table under **Settings** → **Usage**, or with these commands:

```bash
geass servers list
geass nodes list
```

A node moves through `Pending`, `Joining`, and `Ready`. If Geass creates the machine of a node at a cloud, the node has
a `Creating` step before `Joining`. A `Failed` node has the reason in its message. For nodes of a pool, and for
machines at a cloud, see [Pools and machines at a cloud](#pools-and-machines-at-a-cloud) below.

**A server is `Failed`.**

| Message | Cause and fix |
| --- | --- |
| "ssh key secret ref is required for worker nodes" | The server has no SSH key. Remove the server, and add it again with its private key. |
| "ssh key: …" or "no private key found in secret …" | Geass cannot read the private key of the server. Remove the server, and add it again with its private key. |
| "join token: …" or "cluster not found: …" | Geass cannot find the join details of your cluster. Tell Geass about it. |
| "could not determine the cluster's k3s version: …" | The operator could not read the release of the control plane. Wait, and click **Retry**. |
| "ssh dial <address>: …" | Geass cannot reach the SSH port on the server (default 22). Or the user or key is wrong. |
| "ssh dial <address>: … the SSH host key of … is not the key recorded in known_hosts" (or "… is not listed in known_hosts") | The host keys that you pinned do not match the machine at the address. Another machine answers, the machine was rebuilt, or the keys are for a different address or port. Check the fingerprint on the machine. Then run `geass servers update NAME --known-hosts-file FILE`. See [Update the host keys of a server](/docs/getting-started/add-servers/#update-the-host-keys-of-a-server). Without pinned host keys, Geass does not check host keys. |
| `sudo: a password is required` in a step's output | A user other than `root` needs passwordless `sudo`. Geass runs each setup step through `sudo -n`. |
| "cannot reach the cluster API at <url> from this node: …" | The server cannot reach the control plane. The rest of the message says why. "the connection was refused" and "the connection timed out" mean that outbound traffic from the server is blocked. The block is in the host firewall or in the security group of the provider. |

**A failed server does not try again after I fix the cause.**
Geass does not provision a failed server again by itself. To ask for another attempt, click **Retry** in the
**Nodes** table, or run `geass servers retry NAME`. You can also remove the server and add it again. See
[Fix a server that did not join](/docs/getting-started/add-servers/#fix-a-server-that-did-not-join).

**A node stays `Joining`.**
The K3s agent installed, but the node did not register under its name. On the server, run
`journalctl -u k3s-agent -n 100`. Look for connection errors to the control plane. Geass waits without a time limit.

**A node is `NotReady`, or the rail shows it as down.**
On the server, run `systemctl status k3s-agent`. If a server that Geass joined stays not ready for five minutes, Geass
provisions it again over SSH. For pressure states such as `memory high`
and `disk full`, see [Usage and capacity](/docs/guides/usage-and-capacity/).

## Pools and machines at a cloud

Start with the pool and its nodes. `geass pools show NAME` shows what the pool is doing, what it last failed at, and
what each node says:

```bash
geass pools list
geass pools show burst
geass connections show hetzner
```

**A pool is `Paused`.** Three machines in a row failed to become nodes, so the pool stopped adding machines for 30
minutes. To continue:

1. Read `lastFailure` (`geass pools show NAME`).
2. Fix what it says, for example a firewall that blocks the connection to the control plane, a size that the account cannot use, or a
   missing permission.
3. Click **Resume** on the page of the pool, or run `geass pools resume NAME`.

Each machine that fails costs at least the time that it lived. See
[Pause and resume](/docs/guides/node-pools/#pause-and-resume).

**A pool is `Degraded`.** The message of the pool says which of these problems it has:

- The settings are not valid, for example `maxNodes` below `minNodes`, or a missing size.
- The connection does not exist, is not for Compute, or belongs to a project.
- The cloud does not accept the credentials of the connection.
- The pool sets a setting that the cloud does not read, or it does not set a setting that the cloud needs.

Fix the problem, and the pool continues. See
[Cloud connections for machines](/docs/guides/connectors/clouds/#troubleshooting).

**A connection is not accepted.** `geass connections show NAME` shows the message from the cloud. Check the
credentials against the section for that cloud in [Cloud connections for machines](/docs/guides/connectors/clouds/).
Then ask again with `geass connections verify NAME`. Credentials expire, and Geass cannot always count the days.

**A node stays `Creating`.** Read its message.

| Message | Cause and fix |
| --- | --- |
| "waiting for the provider to start the machine (state ...)" | The cloud is slow, out of room, or at a limit. If a machine is not running with an address 10 minutes after the request, the machine is deleted and the node fails. |
| A message from the cloud with the problem `Capacity` or `Quota` | The cloud has no room for this size in this place, or the account is at a limit. The node waits: 2 minutes between tries for capacity, and 5 minutes for a limit. After 3 minutes, the pool tries its fallback size and region. Add fallbacks, ask the cloud to raise the limit, or delete machines that you do not use. |
| "waiting for the machine to accept SSH while it finishes its first boot" | The machine is up, and port 22 does not answer yet. The operator waits for up to 18 minutes after the machine was requested. If the wait continues, the firewall does not let the operator in. The firewall that Geass makes allows SSH only from the addresses of your nodes and of the operator. |
| "the provider refused the credentials: ..." | The node fails. The reason from the cloud follows. The reason can be a wrong key, a policy of the key, or a policy of the organization of the account that denies the launch. At Amazon, that policy is a service control policy, which the message names. Only the owner of the organization can change it. Fix the cause and ask for another attempt. Three such failures in a row pause the pool. |
| "the provider no longer has the machine it accepted ..." | The cloud refused the machine after it accepted the request (no room, or a limit). Or someone deleted the machine. The node fails, and the pool makes another. |
| "the node's name is longer than 55 characters ..." | The name of a single server is too long. The names in a pool are shorter, because the name of a pool is at most 48 characters. |

**A node stays `Joining`, then fails after 15 minutes.** The K3s agent was installed, and the node never registered.
The machine cannot reach the control plane, or 8472/udp is closed between your servers. When the node fails, the
machine is deleted, so its log is gone. Check the firewall of the machine first.

**Machines are left at the cloud that no node owns.** These machines are orphans. A pool reports them in
`geass pools show NAME`, on its page, and in its message. The pool deletes them only when **Machines no node owns** is
`Delete`, and only after 20 minutes. Delete them in the console of the cloud. Or, after you check the list, change the
setting. See
[Machines no node owns](/docs/guides/node-pools/#machines-no-node-owns).

**A pool does not add a node although services are waiting.** Go through the list in
[Node pools](/docs/guides/node-pools/#troubleshooting):

- **Autoscale** is on, and the pool is not suspended or paused.
- The services waited longer than **Wait before adding a node**.
- The region and tags of the pool match those of the services.
- The services are small enough for one node.
- The pool is below **Most nodes**.

**A pool does not remove an idle node.** [What keeps a node](/docs/guides/node-pools/#what-keeps-a-node) lists the
reasons:

- Work with data on the server: a volume, or a folder on the server disk.
- A system component of the cluster.
- A node younger than **Keep every node at least**.
- A K3s upgrade.

`geass pools show NAME` names the reason.

**A node does not go away when I delete it.** When you delete a node whose machine Geass created, Geass waits until the
cloud has deleted the machine. Make sure that the connection to the cloud works. If the connection is gone
permanently, you cannot let the node go yet. Tell Geass about it.

**The services restarted when I made my first pool.** This restart is expected, one time. See
[What runs on a pool's nodes](/docs/guides/node-pools/#what-runs-on-a-pools-nodes).

## Services, databases and buckets that are stuck

### A service stays "Setting up"

The condition is "Service is starting" and does not change. Geass waits until every replica is available, so a service
that is only slow stays in this state. A copy that cannot start does not wait forever. Geass reports "The service cannot
start: `<container>` is `<reason>`" and counts it as a failure in these cases:

- A copy is in `CrashLoopBackOff`, `ImagePullBackOff`, `ErrImagePull`, `InvalidImageName`,
  `CreateContainerConfigError`, or `CreateContainerError`.
- The service did not become ready within its progress deadline.

There is one exception: a copy that waits for the connection details of a database or bucket that is still starting.
That copy shows "Waiting for database `<name>`" (or "bucket"), and Geass does not count it as a failure. The label
changes to **Unavailable**. After five failures in a row, about two minutes, the service is **Failed**. The message
stays in the record of the deploy under **Deployments**.

Read the message with `geass status web`. Read the logs with `geass logs web`, or under **Logs** in the project. Read
what the cluster reported about each copy on the **Events** tab of the service, or with `geass apps events web`.

| What you see | Cause and fix |
| --- | --- |
| `ImagePullBackOff` or `ErrImagePull` | The image name or tag is wrong, or the registry needs credentials. Check the **Source** of the service. |
| `CrashLoopBackOff` | The container starts and exits. Read its logs. Check the port: the service listens on **Port** (default 8080). |
| Readiness probe failed | The health check path returns an error. Check the **Healthcheck path** in **Settings**. |
| `Insufficient cpu` or `Insufficient memory` | The nodes are full. See [A resource says there is not enough capacity](#a-resource-says-there-is-not-enough-capacity). |
| `didn't match Pod's node affinity/selector` | No node has the region of the project, the tags that you selected, or the tags that the project requires. See [Scaling and placement](/docs/guides/scaling-and-placement/) and [Compliance node tags](/docs/guides/compliance-tags/). |

### A service that sleeps when idle does not sleep, or does not wake

Run `geass status web --json`, read `scaleToZero.message`, and see
[Sleep when idle](/docs/guides/scale-to-zero/#troubleshooting). If a request wakes the service and the service cannot start, the service shows "The service was woken but its copy cannot start: …".
Or it shows "The service was woken but has not started within 10m0s".

### A resource is "Unavailable" and names a project or cluster

Geass checks the project before it creates anything in it. The message is one of these:

- `project "<name>" does not exist`
- `project "<name>" is not ready`
- `project "<name>" cluster "<cluster>" is unavailable: …`
- `project "<name>" cluster "<cluster>" is not ready`
- `project "<name>" has no <environment> environment`

Before you create resources through the API or the command line, create the project and wait until it is ready. If the project or cluster
was not ready for a short time, these messages count as failures, and the resource might be **Failed**. When the project
is ready, click **Retry**.

### Everything says the cluster is not ready

You see one or more of these signs:

- A project says that the cluster is not ready.
- The resources in the project say `project "<name>" cluster "<cluster>" is not ready`.

The cluster is not ready while an add-on is installing or unhealthy. Open **Settings** → **Add-ons**, or run this
command:

```bash
geass addons list
```

The details of an add-on that is not ready say what it waits for or why it failed. Longhorn counts as ready only when
every node that can run workloads has a ready Longhorn manager. So a node that joined recently, or a node without the
iSCSI initiator, holds back the whole cluster until its manager is ready. Fix the add-on or the node, and the cluster
becomes ready by itself. If an add-on is `Failed`, click **Retry install**, or run `geass addons retry ADD-ON`.

### A resource says there is not enough capacity

The message begins "This service needs about …" or "There is no ready node in …". Open **Usage** to see how full the
nodes are. Then add a node, lower the size, or free something. [Scaling and placement](/docs/guides/scaling-and-placement/)
gives the messages and fixes. If the resource is already **Failed**, click **Retry** after the capacity exists. A
[node pool](/docs/guides/node-pools/) can add the room itself. Geass lets a service in when an autoscaling pool could
make room, and refuses the service when the pool is at its maximum.

### A MySQL or Redis database says "Could not pull the database image …"

The pod of the database server cannot get its image from Docker Hub. The message names the image and the state:

- `ErrImagePull`: a pull failed a moment ago.
- `ImagePullBackOff`: the kubelet waits to try again.
- `InvalidImageName`.

A pull that is only slow shows "Service is starting", not this message. The database is **Unavailable** while the
kubelet continues to try. The database is **Failed** when the image has not been pulled for 10 minutes. To fix the problem:

1. Read the message with `geass databases get NAME`.
2. Fix the route from the node to Docker Hub. Or load the image onto the nodes, or use a mirror.
3. Click **Retry**.

See [Databases](/docs/guides/databases/#troubleshooting).

### A database says "High availability requires a cluster with at least three healthy nodes"

You need three ready nodes that are not cordoned, and a readiness report that says so. See
[High availability](/docs/operations/high-availability/). That page also explains why **Run readiness check** might seem
to do nothing.

### A database sits at "Storage is starting", then "Storage is unavailable"

A new database waits for Longhorn to create its storage. If Longhorn is not ready for 15 minutes, the database reports
"Storage is unavailable". See [Volumes do not attach](#volumes-do-not-attach).

### The object storage server sits at "Storage is starting", then "Storage is unavailable"

The server waits for Longhorn to create its volume, like a new database. If Longhorn is not ready for 15 minutes, the
server reports "Storage is unavailable". A server placed in a region or on tags can also wait without a limit for the
storage class of that region or those tags. See [Volumes do not attach](#volumes-do-not-attach) and
[Object storage](/docs/guides/object-storage/#troubleshooting).

### A database stays "Deleting"

When you delete a database that has backups, Geass first takes one last backup, so that you can restore the data for
seven days. Geass waits for that backup for at most 10 minutes. Then Geass removes the database, even if the backup has
not finished. If the database is still there after that time, tell Geass about it. You cannot see what holds the
database yet.

## Changes that will not deploy

**I changed a setting and the top bar still says "Up to date".**
Some settings apply when you save them, and they never count as pending:

- Replicas
- Autoscaling
- **Sleep when idle**
- The domain and its HTTPS and DNS verification switches
- **Enable metrics**
- Backup settings
- The watch paths of a repository

Settings marked **Applies instantly** are these settings. Everything else waits for **Deploy changes**. That includes
source, port, variables, command, **Resources**, and **Run on**.

**There is no Deploy changes button.**
Viewers do not see the button. The button is also disabled when nothing is pending.

**When I click Deploy changes, it shows "Nothing was deployed".**
A deploy applies to the environment that is selected in the environment bar. Select the environment that holds the
pending change.

**A deploy is refused with "This service needs about … Scale up the cluster before creating it".**
The capacity check failed. The dashboard counts the whole workload against free room, even on a redeploy. See
[Scaling and placement](/docs/guides/scaling-and-placement/).

**The service says "Service has pending changes and no last deployed snapshot".**
The service has pending-change markers but no record of what was last deployed. Deploy the service one time from the
dashboard.

**The service is Failed after I deployed.**
Fix the cause and click **Retry**. Or change a setting and deploy again. See
[How Geass gives up](#how-geass-gives-up-and-how-to-start-again).

## Builds

A service from a Git repository builds before it runs. A build has two steps:

1. The `git` step clones the repository.
2. The `kaniko` step builds the Dockerfile and pushes the image.

A build has up to three attempts. To see the build of a service, run `geass status web`. The `BUILD` column shows its
phase. `geass status web --json` also shows `build.failureReason`.

In the dashboard, open the **Deployments** tab of the service, open the failed deployment, and read **Build Logs**.

An hour after a build finishes, Geass removes its live log. The log stays only when the service archives it. So read
**Build Logs** soon. Geass keeps the 10 newest finished builds of a service and deletes older ones. Geass never deletes
the build that the service runs. A finished build does not run again. To start the build over, push to the branch, or
run `geass build web`.

| Symptom | Cause and fix |
| --- | --- |
| The service stays not ready with the condition "Git source is waiting for a successful build" | The build is running or queued. Check the `BUILD` column of `geass status`: `Pending`, `WaitingForCI`, `Running`, `Succeeded`, `Failed`, or `Cancelled`. |
| The build phase is `WaitingForCI` | **Wait for CI** is on, and the checks of the commit have not succeeded. Wait for the checks, or turn off **Wait for CI** in **Source**. |
| `failureReason` "GitHub API returned <status>" or "GitHub did not return a commit for branch …" | Before it builds, Geass gets the commit for the branch from GitHub. When **Wait for CI** is on, Geass also reads the checks of the commit. The branch name, the token of the GitHub connection, or its access to the repository is wrong. See [GitHub and builds](/docs/guides/github-and-builds/). |
| The `git` step fails | The branch or repository name is wrong, or the connection cannot read a private repository. |
| `failureReason` "kaniko Job failed" | The build itself failed. Read the `kaniko` log. Look for a Dockerfile error, a wrong **Dockerfile path** or root directory, or a failed push. |
| `failureReason` "Kaniko completed without an immutable image digest" | The build finished, but Geass found no digest. The termination message of the `kaniko` container was empty, and its log has no `Pushed <repository>@sha256:…` line. Read the `kaniko` log for a push error. A build that failed this way before Geass read the termination message did push its image. Run it again with a push or `geass build <service>`. |
| `failureReason` "no container registry is set for builds" | No registry is set under **Settings** → **Registry**. See below. |
| No `geass/build/<service>` status, GitHub Deployment or pull request comment on GitHub | The build and the deploy are fine. Geass reports back to GitHub on the side, and never holds up the build or the deploy for the report. The most likely cause is that the GitHub App lacks permissions. The app was registered before Geass reported to GitHub, and it lacks **Commit statuses**, **Deployments**, or **Pull requests** at read and write. **Test GitHub App** in **Settings** → **Connectors** lists them. See [Give an existing GitHub App the new permissions](/docs/guides/github-and-builds/#give-an-existing-github-app-the-new-permissions). Also make sure that **Report to GitHub** is on in **GitHub** for the project. |

:::note
Geass builds push to a registry that you configure. Geass has no registry of its own. Without a registry, the service
does not build and shows `no container registry is set for builds`. To set the platform registry, click **Settings** →
**Registry**. See [Set the registry](/docs/guides/github-and-builds/#set-the-registry). A registry for one service is not
available yet. The nodes pull the built image with a copy of the same login.
:::

## Domains and certificates

### A service's HTTPS domain does not work

1. Check DNS. The host must resolve to a node that serves ports 80 and 443. Run `dig +short app.example.com`.
2. Check the ports. Geass does not open 80 and 443 for you. Open the ports on every server that serves web traffic, and in
   the security group of the provider.
3. Make sure that the cluster has a certificate issuer. Open **Settings** → **Domain**. **Certificate email** must show
   **Ready**. See [A certificate is never issued](#a-certificate-is-never-issued).

The state of the certificate of one domain is not available yet.

### A certificate is never issued

Geass gets the certificate of every HTTPS domain from Let's Encrypt, through cert-manager. Geass sets up the
certificate issuer itself, but only after Geass has an email address for the Let's Encrypt account.

:::caution
Set a certificate email under **Settings** → **Domain**. Without that address, Geass sets up no issuer, and the HTTPS of
every service stays unavailable. Let's Encrypt refuses placeholder domains such as `example.com`.
:::

**What Geass sets up, and when.** The operator sets up the issuer when cert-manager is ready and you set
**Certificate email** under **Settings** → **Domain**. The issuer has these properties:

- It uses the production server of Let's Encrypt (`https://acme-v02.api.letsencrypt.org/directory`).
- It solves the HTTP-01 challenge through Traefik.

When you change the address, the operator updates the issuer. While cert-manager is installing or the account is
registering, the operator looks again every 30 seconds.

To set or change the address, open **Settings** → **Domain**, and enter it in **Certificate email**. Geass sets up or
updates the issuer within seconds.

**Check what Geass says.** **Certificate email** under **Settings** → **Domain** shows the state of the issuer, with
a message when there is one. This state is separate from the state of the cluster. So a cluster can be ready with no
working issuer.

| State | Meaning | Fix |
| --- | --- | --- |
| **Not set** | No address is set, so Geass did not set up the issuer. | Set the certificate email as shown above. |
| **Waiting** | cert-manager is not ready yet, or it has not finished the registration of the ACME account. | Wait a minute. If the state stays, see [Everything says the cluster is not ready](#everything-says-the-cluster-is-not-ready). |
| **Not working** | The issuer is not ready, and the message says why. The most likely reason is an address that Let's Encrypt refuses, or no route from the cluster to Let's Encrypt. | Set a real address, and make sure that the server can reach the internet. If the message is about the operator or its permissions, tell Geass about it. |
| **Ready** | The issuer works. | If certificates still fail, see the next list. |

**If the issuer is ready and certificates still fail.** Check these items in this order:

1. **DNS.** The host must resolve to the public address of a node that serves ports 80 and 443. Let's Encrypt connects
   to that address to validate the domain.
2. **Ports 80 and 443.** Port 80 carries the HTTP-01 validation, and port 443 carries visitors. Geass does not open
   them. Open the ports on your servers and in the security group of the provider.
3. **The address.** If the address is at a domain that Let's Encrypt refuses, the account cannot register. The issuer
   then shows **Not working**.
4. **Rate limits.** Let's Encrypt limits how often it issues certificates, and how many times a validation can fail.
   After repeated failures, the order or certificate reports a rate-limit error. Fix the cause, and then wait before
   you try again.

You cannot see yet where the certificate of one domain is stuck.

## Backups

A database with backups on shows one of four states on its **Backups** tab:

| State | Message | Cause and fix |
| --- | --- | --- |
| **Needs storage** | "Choose where backups are stored to protect this database" | The project has no backup storage. Open **Settings** for the project, then **Backups**, and select an AWS connection. |
| **Needs storage** | "Backup storage is not working: …" | The bucket or its credentials fail. Read the reason after the colon, and check the connection under **Settings**, and then **Connectors**. |
| **Starting** | "Taking the first backup" | The first backup has not finished. Wait. |
| **At risk** | "Recent changes are not being saved to backup storage" | Postgres is not archiving its log to the bucket. Check storage and connectivity. |
| **At risk** | "The latest backup failed" | The last scheduled backup failed. Check storage, and then wait for the next backup. |
| **Protected** | "Backups are running" | Healthy. |

To read the backup status from the command line, run `geass databases get orders`, and read `status.backup`.

Postgres backs up continuously. MySQL and SQLite take a copy daily, between 02:00 and 02:59 UTC, at a minute that
depends on the database. See [Backups and restore](/docs/guides/backups-and-restore/).

## Volumes do not attach

When Longhorn is on, database storage and the storage of the object storage server use it. Longhorn needs the iSCSI initiator
(`iscsid`) on every node. These are signs of trouble:

- A database or the object storage server at "Storage is starting" or "Storage is unavailable".
- A service that stays "Setting up" with a volume.
- The cluster not ready, with the `longhorn` add-on not `Ready`.

Check the `longhorn` add-on under **Settings** → **Add-ons**, or with `geass addons list`. The **Events** tab of the
database or the service tells you when a volume cannot attach.

| Finding | Cause and fix |
| --- | --- |
| The `longhorn` add-on is not `Ready` | Geass creates the storage classes only after the Longhorn driver is registered and every node has a ready manager. Check each node for the iSCSI initiator, as in the next row. |
| A node does not have the iSCSI initiator | To check a node, run `systemctl status iscsid` on the server. Geass tries to install it when it connects the server, and it continues if it cannot. On Debian and Ubuntu, run `sudo apt-get install -y open-iscsi && sudo systemctl enable --now iscsid`. On other systems, install `iscsi-initiator-utils` (Red Hat family) or `open-iscsi` (SUSE), and then enable `iscsid`. |
| A database in a region waits for a regional class | Every node in the region needs a ready manager. See [Scaling and placement](/docs/guides/scaling-and-placement/). |
| A database of a project that requires node tags waits for its class | Every node that has the tags needs a ready manager. Then Geass creates `geass-tagged-<hash>`. See [Compliance node tags](/docs/guides/compliance-tags/). |

For more information, see [Storage](/docs/guides/storage/).

## Related

- [Usage and capacity](/docs/guides/usage-and-capacity/)
- [Scaling and placement](/docs/guides/scaling-and-placement/)
- [Sleep when idle](/docs/guides/scale-to-zero/)
- [Compliance node tags](/docs/guides/compliance-tags/)
- [High availability](/docs/operations/high-availability/)
- [Node pools and autoscaling](/docs/guides/node-pools/)
- [Cloud connections for machines](/docs/guides/connectors/clouds/)
- [Logs, metrics and terminal](/docs/guides/observability/)
- [Domains and TLS](/docs/guides/domains-and-tls/)
