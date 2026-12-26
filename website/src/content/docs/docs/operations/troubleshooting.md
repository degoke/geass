---
title: "Troubleshooting"
description: "Fixes by symptom for sign-in, servers, stuck services and databases, deploys, builds, domains, certificates, backups, volumes, and full servers."
---

This page is organized by what you see. Each entry tells you where to look in the dashboard and with the
[`geass` command line](/docs/guides/command-line/), what usually causes the problem, and how to fix it. Text in
quotation marks is the exact text of a message. The dashboard changes many messages into plain language. The command
line shows the exact text.

## First, see what is wrong

Start with the dashboard, and with `geass status`.

### What the status labels mean

A service, database, or bucket shows one of these labels:

| Label | What it means | What to do |
| --- | --- | --- |
| **Draft** | The resource was created in the dashboard or through its API, and it is not deployed yet. The message is "Service is configured and waiting for deployment" (or "Resource is configured…"). | Click **Deploy changes**. |
| **Setting up** | A new resource that has no message yet, or a resource that makes progress. The messages are "Service is starting", "Postgres database is starting" (any "… database is starting"), and "Installing … chart". | Wait. If the label stays, see [A service stays "Setting up"](#a-service-stays-setting-up). |
| **Unavailable** | The resource is not ready, and it has not failed. The cause can be a real shortage, for example capacity, object storage, an AWS connection, or a project that is not ready. The cause can also be a normal wait: "Storage is starting", "Git source is waiting for a successful build", "Restoring database from backup", and "High availability requires …". The label does not show the difference between the two. | Read the message, as shown below. Fix a shortage. For a normal wait, wait. |
| **Failed** | Geass stopped trying. The reason is `ProvisionFailed` ("Provisioning failed after repeated errors. Update settings or platform configuration, then save or redeploy to try again."). | Fix the cause, and then click **Retry**. See below. |
| **Deleting** | Geass is removing the resource. | Wait. See [A database stays "Deleting"](#a-database-stays-deleting). |
| **Ready** | The resource is running. | None. |

The line under the label is also in plain language, for example "This database isn't available yet. Check Platform
settings or your configuration." The entries on this page quote the exact message. To read it, run this command:

```bash
geass status web
```

The `MESSAGE` column has the text. For more detail, run `geass apps get web` and read `status.conditions`.
For a database, run `geass databases get NAME`. For a bucket, run `geass stores get NAME`.

### How Geass gives up, and how to start again

While a resource is not ready, Geass tries again every 30 seconds, and records the reason. Most reasons count as
failures. A resource becomes **Failed** in one of these cases:

- After five failed passes in a row.
- After three minutes of failures.
- Immediately, for an error that cannot heal itself, for example an `access denied` or an unsupported engine.

If your server cannot pull the image of a database, Geass gives the database ten minutes instead. Waiting states never
count as failures. These are the waiting states:

- A draft.
- Pending changes.
- A build in progress.
- An install in progress.
- "is starting".
- A restore.
- Not enough capacity.
- "High availability requires …".
- A service that sleeps when idle and is starting after a request.

A failed resource stays paused until its settings change, or until you click **Retry** on its page. Geass then shows
"Retrying provisioning". **Retry** appears only on a resource whose reason is `ProvisionFailed`. Fix the cause first.
If you do not, the resource fails again in about two minutes.

**Deploy history** in the dashboard and the final message hide the raw error, with one exception. Geass keeps a
message that says a service "cannot start", because that message says what is wrong with the service itself. See
[A service stays "Setting up"](#a-service-stays-setting-up). To read the real cause, click **Retry**. Then read the
message during the next minutes, before Geass gives up again:

```bash
geass status web
geass apps get web
```

Run the commands again to see a new message. Use `geass databases get` or `geass stores get` for the other kinds. For
**Details**, **Build Logs**, and **Deploy Logs**, open the **Deployments** tab of the service, and then open a
deploy in it.

## The dashboard and sign-in

**The dashboard does not load.**
Make sure that you use the address of the console. Until your first server joins, the console shows **Add your first
server**. See [Connect a server](/docs/getting-started/add-servers/).

**The sign-in page shows an error.**
See [Troubleshooting](/docs/getting-started/sign-in/#troubleshooting) on the sign-in page.

**Signing in works, then the dashboard asks for a sign-in again.**
The browser dropped the session cookie. Allow cookies for the address of the console.

**"viewer role cannot access this".**
You are a member of your organization, so you are a viewer. Viewers can read, but they cannot change anything, read
logs, or open a terminal. Ask an owner of your organization to make you an admin.

**Someone who was removed from the organization can still use the dashboard.**
The session of that person lasts until it ends. Then the person cannot sign in again. To stop their scripts sooner,
revoke what they made under **Settings** → **Tokens**.

## Servers

Check your servers first, in the **Servers** table under **Settings** → **Usage**, or with these commands:

```bash
geass servers list
geass nodes list
```

A server moves through `Pending`, `Joining`, and `Ready`. If Geass creates the machine at a cloud, the server has a
`Creating` step before `Joining`. A `Failed` server has the reason in its message. For servers of a pool, and for
machines at a cloud, see [Pools and machines at a cloud](#pools-and-machines-at-a-cloud) below.

**A server is `Failed`.**

| Message | Cause and fix |
| --- | --- |
| "ssh key secret ref is required for worker nodes" | The server has no SSH key. Remove the server, and add it again with its private key. |
| "ssh key: …" or "no private key found in secret …" | Geass cannot read the private key of the server. Remove the server, and add it again with its private key. |
| "join token: …" or "cluster not found: …" | Geass cannot find the join details of your organization. [Write to Geass](#get-help). |
| "could not determine the cluster's k3s version: …" | Geass could not read which version to install on the server. Wait, and click **Retry**. |
| "ssh dial <address>: …" | Geass cannot reach the SSH port on the server (default 22). Or the user or key is wrong. |
| "ssh dial <address>: … the SSH host key of … is not the key recorded in known_hosts" (or "… is not listed in known_hosts") | The host keys that you pinned do not match the machine at the address. Another machine answers, the machine was rebuilt, or the keys are for a different address or port. Check the fingerprint on the machine. Then run `geass servers update NAME --known-hosts-file FILE`. See [Update the host keys of a server](/docs/getting-started/add-servers/#update-the-host-keys-of-a-server). Without pinned host keys, Geass does not check host keys. |
| `sudo: a password is required` in a step's output | A user other than `root` needs passwordless `sudo`. Geass runs each setup step through `sudo -n`. |
| "cannot reach the cluster API at <url> from this node: …" | The server cannot reach Geass. The rest of the message says why. "the connection was refused" and "the connection timed out" mean that outbound traffic from the server is blocked. The block is in the host firewall or in the security group of the provider. |

**A failed server does not try again after I fix the cause.**
Geass does not set up a failed server again by itself. To ask for another attempt, click **Retry** in the
**Servers** table, or run `geass servers retry NAME`. You can also remove the server and add it again. See
[Fix a server that did not join](/docs/getting-started/add-servers/#fix-a-server-that-did-not-join).

**A server stays `Joining`.**
Geass installed its software on the server, but the server did not connect. On the server, run
`journalctl -u k3s-agent -n 100`. Look for connection errors. Geass waits without a time limit.

**A server is `NotReady`, or the rail shows it as down.**
On the server, run `systemctl status k3s-agent`. If a server that Geass joined stays not ready for five minutes, Geass
sets it up again over SSH. For states such as `memory high` and `disk full`, see
[Usage and capacity](/docs/guides/usage-and-capacity/).

## Pools and machines at a cloud

Start with the pool and its servers. `geass pools show NAME` shows what the pool is doing, what it last failed at, and
the message of each server:

```bash
geass pools list
geass pools show burst
geass connections show hetzner
```

**A pool is `Paused`.** Three machines in a row failed to join, so the pool stopped adding machines for 30
minutes. To continue:

1. Read `lastFailure` (`geass pools show NAME`).
2. Fix what it says, for example a firewall that blocks the connection to Geass, a size that the account cannot use, or
   a missing permission.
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

**A server stays `Creating`.** Read its message.

| Message | Cause and fix |
| --- | --- |
| "waiting for the provider to start the machine (state ...)" | The cloud is slow, out of room, or at a limit. If a machine is not running with an address 10 minutes after the request, Geass deletes the machine, and the server becomes `Failed`. |
| A message from the cloud with the problem `Capacity` or `Quota` | The cloud has no room for this size in this place, or the account is at a limit. Geass waits between tries: 2 minutes for capacity, and 5 minutes for a limit. After 3 minutes, the pool tries its fallback size and region. Add fallbacks, ask the cloud to raise the limit, or delete machines that you do not use. |
| "waiting for the machine to accept SSH while it finishes its first boot" | The machine is up, and port 22 does not answer yet. Geass waits for up to 18 minutes after it requested the machine. If the wait continues, the firewall does not let Geass in. The firewall that Geass makes allows SSH only from the addresses of your servers and of Geass. |
| "the provider refused the credentials: ..." | The server becomes `Failed`. The reason from the cloud follows. The reason can be a wrong key, a policy of the key, or a policy of the organization of the account that denies the launch. At Amazon, that policy is a service control policy, which the message names. Only the owner of the organization can change it. Fix the cause and ask for another attempt. Three such failures in a row pause the pool. |
| "the provider no longer has the machine it accepted ..." | The cloud refused the machine after it accepted the request (no room, or a limit). Or someone deleted the machine. The server becomes `Failed`, and the pool makes another. |
| "the node's name is longer than 55 characters ..." | The name of a single server is too long. The names in a pool are shorter, because the name of a pool is at most 48 characters. |

**A server stays `Joining`, then fails after 15 minutes.** Geass installed its software, and the server never
connected. The machine cannot reach Geass. When the server fails, Geass
deletes the machine, so its log is gone. Check the firewall of the machine first.

**A copy of a virtual machine does not show up as a new server.** You copied the machine after it joined, and the copy has
the identity of the first machine. On the copy, run `sudo /usr/local/bin/k3s-agent-uninstall.sh`, delete the folder
`/etc/rancher/node`, and run a new command from the console.

**"A and B cannot reach each other."** Your services on one of these servers cannot use databases on the other. Open
51820/udp on one of the two servers, in the firewall of the provider and on the server. If both are behind routers,
forward the port on one router to its server. The message goes away when the servers connect.

**Machines are left at the cloud that belong to no server.** A pool reports these machines in
`geass pools show NAME`, on its page, and in its message. The pool deletes them only when **Machines no node owns** is
`Delete`, and only after 20 minutes. Delete them in the console of the cloud. Or, after you check the list, change the
setting. See
[Machines that belong to no server](/docs/guides/node-pools/#machines-that-no-server-owns).

**A pool does not add a server although services are waiting.** Go through the list in
[Server pools](/docs/guides/node-pools/#troubleshooting):

- **Autoscale** is on, and the pool is not suspended or paused.
- The services waited longer than **Wait before adding a node**.
- The region and tags of the pool match those of the services.
- The services are small enough for one server.
- The pool is below **Most nodes**.

**A pool does not remove an idle server.** [What keeps a server](/docs/guides/node-pools/#what-keeps-a-server) lists the
reasons:

- Work with data on the server: a volume, or a folder on the server disk.
- A part of Geass that runs on the server.
- A server younger than **Keep every node at least**.
- An upgrade of the server.

`geass pools show NAME` names the reason.

**A server does not go away when I delete it.** When you delete a server whose machine Geass created, Geass waits until
the cloud has deleted the machine. Make sure that the connection to the cloud works. If the connection is gone
permanently, you cannot remove the server yet. [Write to Geass](#get-help).

**The services restarted when I made my first pool.** This restart is expected, one time. See
[What runs on the servers of a pool](/docs/guides/node-pools/#what-runs-on-a-pools-servers).

## Services, databases and buckets that are stuck

### A service stays "Setting up"

The message is "Service is starting" and does not change. Geass waits until every replica is available, so a service
that is only slow stays in this state. A replica that cannot start does not wait forever. Geass reports "The service
cannot start: `<container>` is `<reason>`" and counts it as a failure in these cases:

- A replica is in `CrashLoopBackOff`, `ImagePullBackOff`, `ErrImagePull`, `InvalidImageName`,
  `CreateContainerConfigError`, or `CreateContainerError`.
- The service did not become ready in time.

There is one exception: a replica that waits for the connection details of a database or bucket that is still starting.
That replica shows "Waiting for database `<name>`" (or "bucket"), and Geass does not count it as a failure. The label
changes to **Unavailable**. After five failures in a row, about two minutes, the service is **Failed**. The message
stays in the record of the deploy under **Deployments**.

Read the message with `geass status web`. Read the logs with `geass logs web`, or under **Logs** in the project. Read
what happened to each replica on the **Events** tab of the service, or with `geass apps events web`.

| What you see | Cause and fix |
| --- | --- |
| `ImagePullBackOff` or `ErrImagePull` | The image name or tag is wrong, or the registry needs credentials. Check the **Source** of the service. |
| `CrashLoopBackOff` | The container starts and exits. Read its logs. Check the port: the service listens on **Port** (default 8080). |
| Readiness probe failed | The health check path returns an error. Check the **Healthcheck path** in **Settings**. |
| `Insufficient cpu` or `Insufficient memory` | Your servers are full. See [A resource says there is not enough capacity](#a-resource-says-there-is-not-enough-capacity). |
| `didn't match Pod's node affinity/selector` | No server has the region of the project, the tags that you selected, or the tags that the project requires. See [Scaling and placement](/docs/guides/scaling-and-placement/) and [Compliance tags](/docs/guides/compliance-tags/). |

### A service that sleeps when idle does not sleep, or does not wake

Run `geass status web --json`, read `scaleToZero.message`, and see
[Sleep when idle](/docs/guides/scale-to-zero/#troubleshooting). If a request wakes the service and the service cannot start, the service shows "The service was woken but its copy cannot start: …".
Or it shows "The service was woken but has not started within 10m0s".

### A resource is "Unavailable" and names a project

Geass checks the project before it creates anything in it. The message is one of these:

- `project "<name>" does not exist`
- `project "<name>" is not ready`
- `project "<name>" cluster "<cluster>" is unavailable: …`
- `project "<name>" cluster "<cluster>" is not ready`
- `project "<name>" has no <environment> environment`

Before you create resources through the API or the command line, create the project and wait until it is ready. If the
project was not ready for a short time, these messages count as failures, and the resource might be **Failed**. When the
project is ready, click **Retry**.

### Every project says "not ready"

Projects are not ready, or their resources say `project "<name>" cluster "<cluster>" is not ready`. This happens when
an add-on is installing or unhealthy. Open **Settings** → **Add-ons**, or run this command:

```bash
geass addons list
```

The details of an add-on that is not ready say what it waits for or why it failed. **Replicated storage** is ready only
when it runs on every server that can take work. So a server that joined recently, or a server without the iSCSI
initiator, holds back every project. Fix the add-on or the server, and the projects become ready by themselves. If an
add-on is `Failed`, click **Retry install**, or run `geass addons retry ADD-ON`.

### A resource says there is not enough capacity

The message begins "This service needs about …" or "There is no ready node in …". Open **Usage** to see how full your
servers are. Then add a server, lower the size, or free something. [Scaling and placement](/docs/guides/scaling-and-placement/)
gives the messages and fixes. The resource waits, and starts when there is room. A
[server pool](/docs/guides/node-pools/) can add the room itself. Geass lets a service in when an autoscaling pool could
make room, and refuses the service when the pool is at its maximum.

### A MySQL or Redis database says "Could not pull the database image …"

Your server cannot get the image of the database from Docker Hub. The message names the image and the state:

- `ErrImagePull`: a pull failed a moment ago.
- `ImagePullBackOff`: the server waits to try again.
- `InvalidImageName`.

A pull that is only slow shows "Service is starting", not this message. The database is **Unavailable** while the
server continues to try. The database is **Failed** when the image has not been pulled for 10 minutes. To fix the problem:

1. Read the message with `geass databases get NAME`.
2. Fix the route from the server to Docker Hub. Or load the image onto the servers, or use a mirror.
3. Click **Retry**.

See [Databases](/docs/guides/databases/#troubleshooting).

### A database says "High availability requires a cluster with at least three healthy nodes"

You need three ready servers that accept new work, and a readiness report that says so. See
[High availability](/docs/operations/high-availability/). That page also explains why **Run readiness check** might seem
to do nothing.

### A database sits at "Storage is starting", then "Storage is unavailable"

A new database waits for replicated storage to create its volume. If replicated storage is not ready for 15 minutes,
the database reports "Storage is unavailable". See [Volumes do not attach](#volumes-do-not-attach).

### The object storage server sits at "Storage is starting", then "Storage is unavailable"

The object storage server waits for its volume, like a new database. If replicated storage is not ready for 15 minutes,
it reports "Storage is unavailable". An object storage server placed in a region or on tags can also wait without a
limit for the storage of that region or those tags. See [Volumes do not attach](#volumes-do-not-attach) and
[Object storage](/docs/guides/object-storage/#troubleshooting).

### A database stays "Deleting"

When you delete a database that has backups, Geass first takes one last backup, so that you can restore the data for
seven days. Geass waits for that backup for at most 10 minutes. Then Geass removes the database, even if the backup has
not finished. If the database is still there after that time, [write to Geass](#get-help). You cannot see what holds the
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
The capacity check failed. The dashboard counts the whole service against free room, even on a redeploy. See
[Scaling and placement](/docs/guides/scaling-and-placement/).

**The service says "Service has pending changes and no last deployed snapshot".**
The service has pending changes, but no record of what was last deployed. Deploy the service one time from the
dashboard.

**The service is Failed after I deployed.**
Fix the cause and click **Retry**. Or change a setting and deploy again. See
[How Geass gives up](#how-geass-gives-up-and-how-to-start-again).

## Builds

A service from a Git repository builds before it runs. A build has two steps:

1. The `git` step clones the repository.
2. The `kaniko` step builds the Dockerfile and pushes the image.

A build on a [build runner](/docs/guides/build-runners/) that you added has one attempt, and its second step has the name
`buildkit` or `depot`. With GitHub Actions, both steps run at GitHub.

A build with the built-in runner has up to three attempts. To see the build of a service, run `geass status web`. The `BUILD` column shows its
phase. `geass status web --json` also shows `build.failureReason`.

In the dashboard, open the **Deployments** tab of the service, open the failed deploy, and read **Build Logs**.

An hour after a build finishes, Geass removes its live log. The log stays only when the service archives it. So read
**Build Logs** soon. Geass keeps the 10 newest finished builds of a service and deletes older ones. Geass never deletes
the build that the service runs. A finished build does not run again. To start the build over, push to the branch, or
run `geass build web`.

| Symptom | Cause and fix |
| --- | --- |
| The service stays not ready with the message "Git source is waiting for a successful build" | The build is running or queued. Check the `BUILD` column of `geass status`: `Pending`, `WaitingForCI`, `Running`, `Succeeded`, `Failed`, or `Cancelled`. |
| The build phase is `WaitingForCI` | **Wait for CI** is on, and the checks of the commit have not succeeded. Wait for the checks, or turn off **Wait for CI** in **Source**. |
| `failureReason` "GitHub API returned <status>" or "GitHub did not return a commit for branch …" | Before it builds, Geass gets the commit for the branch from GitHub. When **Wait for CI** is on, Geass also reads the checks of the commit. The branch name, the token of the GitHub connection, or its access to the repository is wrong. See [GitHub and builds](/docs/guides/github-and-builds/). |
| The `git` step fails | The branch or repository name is wrong, or the connection cannot read a private repository. |
| `failureReason` "kaniko Job failed" | The build itself failed. Read the `kaniko` log. Look for a Dockerfile error, a wrong **Dockerfile path** or root directory, or a failed push. |
| `failureReason` "The build ran out of memory …" | The build used more memory than its limit, or its server had too little free memory. Make the build use less memory, or add a larger server. See [Build limits](/docs/guides/github-and-builds/#build-limits). |
| The service shows "Waiting for another build to finish" | Your servers run as many builds as they can. The build starts when another build ends. |
| A message about a build runner, such as "Waits for a server with the tag builds" | See the [messages of build runners](/docs/guides/build-runners/#troubleshooting). |
| `failureReason` "Kaniko completed without an immutable image digest" | The build finished, but Geass found no image from it. Read the `kaniko` log for a push error. Then run the build again with a push or `geass build <service>`. |
| `failureReason` "no container registry is set for builds" | No registry is set under **Settings** → **Registry**. See below. |
| No `geass/build/<service>` status, GitHub Deployment or pull request comment on GitHub | The build and the deploy are fine. Geass reports back to GitHub on the side, and never holds up the build or the deploy for the report. The most likely cause is that the GitHub App lacks permissions. The app was registered before Geass reported to GitHub, and it lacks **Commit statuses**, **Deployments**, or **Pull requests** at read and write. **Test GitHub App** in **Settings** → **Connectors** lists them. See [Give an existing GitHub App the new permissions](/docs/guides/github-and-builds/#give-an-existing-github-app-the-new-permissions). Also make sure that **Report to GitHub** is on in **GitHub** for the project. |

:::note
Geass builds push to a registry that you configure. Geass has no registry of its own. Without a registry, the service
does not build and shows `no container registry is set for builds`. To set the platform registry, click **Settings** →
**Registry**. See [Set the registry](/docs/guides/github-and-builds/#set-the-registry). A registry for one service is not
available yet. Your servers pull the built image with a copy of the same login.
:::

## Domains and certificates

### A service's HTTPS domain does not work

1. Check DNS. The host must resolve to a server that serves ports 80 and 443. Run `dig +short app.example.com`.
2. Check the ports. Geass does not open 80 and 443 for you. Open the ports on every server that serves web traffic, and in
   the security group of the provider.
3. If the browser warns about the certificate, see [A certificate is never issued](#a-certificate-is-never-issued).

The state of the certificate of one domain is not available yet.

### A certificate is never issued

Geass gets the certificate of every HTTPS domain from Let's Encrypt. Check these items in this order:

1. **DNS.** The host must resolve to the public address of a server that serves ports 80 and 443. Let's Encrypt connects
   to that address to validate the domain.
2. **Ports 80 and 443.** Port 80 carries the validation (HTTP-01), and port 443 carries visitors. Geass does not open
   them. Open the ports on your servers and in the security group of the provider.
3. **Rate limits.** Let's Encrypt limits how often it issues certificates, and how many times a validation can fail.
   After repeated failures, Let's Encrypt refuses for a time. Fix the cause, and then wait before you try again.

You cannot see yet where the certificate of one domain is stuck.

## Backups

A database with backups on shows one of four states on its **Backups** tab:

| State | Message | Cause and fix |
| --- | --- | --- |
| **Needs storage** | "Choose where backups are stored to protect this database" | The project has no backup storage. Open **Settings** for the project, then **Backups**, and select a storage connection. |
| **At risk** | "Backup storage is not working: …" | The bucket or its credentials fail. Read the reason after the colon, and check the connection under **Settings**, and then **Connectors**. |
| **Starting** | "Taking the first backup" | The first backup has not finished. Wait. |
| **At risk** | "Recent changes are not being saved to backup storage" | Postgres is not archiving its log to the bucket. Check storage and connectivity. |
| **At risk** | "The latest backup failed" | The last scheduled backup failed. Check storage, and then wait for the next backup. |
| **Protected** | "Backups are running" | Healthy. |

To read the backup status from the command line, run `geass databases get orders`, and read `status.backup`.

Postgres backs up continuously. MySQL, SQLite, and MariaDB with one server take a copy every hour, at a minute that
depends on the database. See [Backups and restore](/docs/guides/backups-and-restore/).

## Volumes do not attach

When **Replicated storage** is on, databases and the object storage server keep their volumes on it. Replicated storage
needs the iSCSI initiator (`iscsid`) on every server. These are signs of trouble:

- A database or the object storage server at "Storage is starting" or "Storage is unavailable".
- A service that stays "Setting up" with a volume.
- Every project not ready, with the `longhorn` add-on not `Ready`.

Check **Replicated storage** under **Settings** → **Add-ons**, or the `longhorn` add-on with `geass addons list`. The
**Events** tab of the database or the service tells you when a volume cannot attach.

| Finding | Cause and fix |
| --- | --- |
| The `longhorn` add-on is not `Ready` | Replicated storage must run on every server before Geass can use it. Check each server for the iSCSI initiator, as in the next row. |
| A server does not have the iSCSI initiator | To check a server, run `systemctl status iscsid` on it. Geass tries to install the initiator when it connects the server, and it continues if it cannot. On Debian and Ubuntu, run `sudo apt-get install -y open-iscsi && sudo systemctl enable --now iscsid`. On other systems, install `iscsi-initiator-utils` (Red Hat family) or `open-iscsi` (SUSE), and then enable `iscsid`. |
| A database in a region waits for storage | Replicated storage must be ready on every server in the region. See [Scaling and placement](/docs/guides/scaling-and-placement/). |
| A database of a project that requires tags waits for storage | Replicated storage must be ready on every server that has the tags. See [Compliance tags](/docs/guides/compliance-tags/). |

For more information, see [Storage](/docs/guides/storage/).

## Get help

If this page does not fix the problem, write to [support@rungeass.com](mailto:support@rungeass.com). Include these items:

- The name of your organization, and of the project and the service.
- The exact text of the message, and the time when it appeared.

Do not send passwords, tokens, or the values of secrets.

To report a security problem, use the same address, with "Security" in the subject.

## Related

- [Usage and capacity](/docs/guides/usage-and-capacity/)
- [Scaling and placement](/docs/guides/scaling-and-placement/)
- [Sleep when idle](/docs/guides/scale-to-zero/)
- [Compliance tags](/docs/guides/compliance-tags/)
- [High availability](/docs/operations/high-availability/)
- [Server pools and autoscaling](/docs/guides/node-pools/)
- [Cloud connections for machines](/docs/guides/connectors/clouds/)
- [Logs, metrics and terminal](/docs/guides/observability/)
- [Domains and TLS](/docs/guides/domains-and-tls/)
