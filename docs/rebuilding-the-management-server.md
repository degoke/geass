# Rebuild a lost management server

This page is for the operators of hosted Geass. It has the runbook to use when the machine of the management server and
its disk are gone. It also has the design and the test results. For the management server itself, see
[hosted-architecture.md](hosted-architecture.md).

If the old machine still works, or if you can start it again, do not use this page. A rebuild loses data, and a move
does not. See [moving-the-management-server.md](moving-the-management-server.md).

While the management server is away, customers' apps keep running on the customers' own servers. Nobody can sign in or
deploy. Customers change nothing during a rebuild, with the exceptions in "Customers that do not come back".

## What can be lost

| Data | Copy in the bucket | What you can lose |
|---|---|---|
| The state of the management cluster, which includes the list of control planes and their keys | A snapshot each hour, kept for 3 days | Up to 1 hour |
| The cluster of each customer, which includes their projects, deploys, and Secrets | Each minute | About 1 minute |
| The sign-up database, which has the accounts, the organizations, and the sessions | Its log, at least each 5 minutes | About 5 minutes |
| The metrics of 30 days, and the logs of the management server | None | All |
| Limits on datastores that an operator raised by hand | None | All. Each datastore gets the limit of its volume |
| Changes that an operator made in the K3s configuration files | None | All |

The first row is the most important one. The keys of a control plane are only in the snapshot. A customer who joined
after the last snapshot does not come back.

If snapshots stop, you can lose more. Geass reports this when the newest copy is more than 3 hours old, and raises a
**Cluster problem** alert. To look yourself, run `geass etcd-snapshots status`.

A management server from before hourly snapshots takes one each 12 hours, so Geass reports old copies there each day. To
change the schedule, run the current installer on the server. K3s restarts, and customers' apps keep running:

```bash
geass etcd-snapshots enable
```

## Prepare before you need it

Do this section on the day that you install the management server. Without these items, you cannot rebuild the server:

- **The server token.** Copy the contents of `/var/lib/rancher/k3s/server/token` to your password manager. The token
  decrypts the snapshot. The bucket does not have it, and Geass cannot make it again.
- **The bucket.** Record its name, its region, and its folder. The default folder is `geass`. For storage that is not
  AWS S3, record the endpoint too.
- **The key of the bucket.** Record the access key and the secret key.
- **The installer.** Record the release of Geass that the server runs. Update this record after each update.
- **The DNS records.** Make sure that you can change them when the management server is away.

After the install, wait for the first scheduled snapshot, or take one:

```bash
k3s etcd-snapshot save
```

The copy that the installer takes is from before the sign-up database exists. You cannot rebuild a server from it.

## Rebuild the server

### Prepare the new machine

1. Make sure that the old machine is off and cannot start again. Delete it at the provider, or remove its disk. Two
   servers with the same state write over each other's copies in the bucket.
2. Create a new machine with Ubuntu 24.04. Give it the CPU architecture, and at least the memory and the disk, of the
   old one.
3. Open ports 80 and 443 to everyone, and port 22 to the operators only.
4. Copy the installer of the release that the old server ran to `/usr/local/bin/geass`.
5. Put the server token in a file that only root can read:

   ```bash
   install -m 600 /dev/null /root/server-token
   ```

   ```bash
   nano /root/server-token
   ```

### Rebuild

1. Change the DNS records for `console.<domain>` and `*.<domain>` to the new IP address. Do this step first. "Why DNS
   changes first" in [moving-the-management-server.md](moving-the-management-server.md) gives the reason.

2. On the new machine, give the bucket and its key to the shell. `read -rs` keeps the secret key out of the history:

   ```bash
   export GEASS_ETCD_SNAPSHOTS_BUCKET=<bucket> GEASS_ETCD_SNAPSHOTS_REGION=<region>
   export GEASS_ETCD_SNAPSHOTS_ACCESS_KEY=<access key> GEASS_SERVER_TOKEN_FILE=/root/server-token
   read -rs GEASS_ETCD_SNAPSHOTS_SECRET_KEY && export GEASS_ETCD_SNAPSHOTS_SECRET_KEY
   ```

   If the folder is not `geass`, also set `GEASS_ETCD_SNAPSHOTS_FOLDER`. For storage that is not AWS S3, also set
   `GEASS_ETCD_SNAPSHOTS_ENDPOINT`.

3. Rebuild the server:

   ```bash
   geass rebuild --address <new-ip>
   ```

   The command restores the newest snapshot, and prints its age. To use another one, add `--snapshot <name>`. The
   command ends when the control planes are ready and the sign-up database is restored.

4. Read the end of the output. It names each control plane that is not back. For these customers, use "Customers that
   do not come back".

### Check

1. Make sure that each customer's control plane is ready: `k3s kubectl get geasscontrolplanes -A`.
2. Make sure that the servers of at least one customer are `Ready` in that customer's dashboard.
3. Sign in to the console, and deploy an app in an organization of your own.
4. Make sure that new copies arrive in the bucket: `geass etcd-snapshots status`.
5. Make sure that the backups of the sign-up database continue. The condition `ContinuousArchiving` is `True`:

   ```bash
   k3s kubectl -n geass-production describe clusters.postgresql.cnpg.io geass-auth-db
   ```

6. Delete the file with the token: `rm /root/server-token`. The token of the server did not change.
7. If you raised the limit of a datastore on the old server, raise it again. See "Limits on each control plane" in
   [hosted-architecture.md](hosted-architecture.md).

## If the command fails

Correct the cause, and run the same command again. The command knows how far it came:

- **Before the server has started**, it removes the state that it restored, and starts again from the bucket.
- **After the server has started**, it continues with the state on the machine. Customers' servers can already use that
  state, so do not delete it.

| Message | What to do |
|---|---|
| `... has no server token` | Copy the full contents of the token file, from `K10` to the end |
| `the token in ... is not the token of the lost server` | Find the correct token. Without it, nobody can read the snapshot |
| `the old server still answers at ...` | Turn off the old machine for good, or move it |
| `the lost server ran Geass ...` | Use the installer of that release. Update after the rebuild |
| `the lost server ran K3s ...` | Add the option `--k3s-version` with the version in the message |
| `the copy has no console` or `the copy has no backup of the sign-up database` | Use a newer snapshot |
| `the bucket has no copy of the datastore of ...` | Use an older snapshot, from before that control plane |

## Customers that do not come back

The end of the output names two groups of control planes.

**`was made after the restored copy, and is not back`**: the customer joined after the snapshot. Their account and their
organization are in the sign-up database, but the keys of their control plane are lost. Their apps keep running until a
server joins again. At that moment the server stops all its old apps, because the new cluster does not know them.

Tell the customer to do these steps:

1. Copy the data that they need out of the apps' volumes. The files stay on the server, but the new cluster does not
   use them.
2. Do not uninstall the agent. The uninstall deletes the files of the volumes.
3. Sign in to the console, and get a new join command. Geass makes a new, empty control plane.
4. Run the join command on each server. In the test, a server was ready again in less than one minute.
5. Deploy the apps again, and enter their Secrets again.
6. If the databases had backups in a bucket, restore them. See
   [Recover databases from a bucket](../website/src/content/docs/docs/guides/backups-and-restore.md#recover-databases-from-a-bucket).

The copy of their old datastore stays in the bucket, under `<folder>-control-planes/<namespace>/<name>-<UID>`. Geass
does not use it or delete it. Delete it after the customer is back.

**`has no copy of its datastore, and does not start`**: the control plane was less than some minutes old when the server
was lost. Geass does not start it with an empty datastore, because the customer's servers would then remove their pods.
Delete the control plane first, and then give the customer the same steps:

```bash
k3s kubectl -n <namespace> delete geasscontrolplane <name>
```

## Design

A rebuild has the objects of the management cluster and none of its files. The move has both. The command therefore
makes the files again, and then uses the last steps of the move.

### Two starts

The command starts K3s two times:

1. The first start has no kubelet, so no pod runs. The restored state is of the old machine, and it is not safe to use.
   The command corrects the state through the API server.
2. The second start is a usual start. From this point, customers' servers connect.

Without the first start, the operator and the customers' control planes start with the wrong address and with volumes
that have no folders. A mistake here can start a control plane with an empty datastore.

### What the command corrects

| State in the snapshot | What the command does |
|---|---|
| Volumes with no folder on the disk | Makes each folder, and sets the limit of each datastore on the customers' disk |
| A control plane that has no copy in the bucket | Makes no folder, so the control plane does not start |
| `Ready` conditions of the control planes | Removes them, because they are of the old machine |
| The Node object | Writes the new address, and deletes the Secret with the password of the old machine |
| The PostgreSQL cluster of the sign-up database | Deletes it, and sets `spec.restoreFrom` on the GeassDatabase |
| The old IP address | Replaces it in the same places as a move |

### The datastores of customers

The command does not restore these datastores itself. The pod of each control plane does it. Its init container fills
an empty volume from the bucket before K3s starts. The path in the bucket contains the UID of the GeassControlPlane, and
a snapshot keeps the UIDs.

### The sign-up database

The operator restores the database from the newest base backup, and then replays the log. PostgreSQL refuses to write its
log where a different cluster wrote. The restored database therefore gets a new folder in the bucket, and the command
retires the old one. Geass deletes the old folder after 7 days.

### The keys

The secret key and the token are never arguments of a command, because all users of a machine can read these. K3s reads
them from a file that exists only during the restore. The snapshot contains the settings and the key of the bucket, so
new snapshots continue with nothing to set up.

## Test

`make test-management-rebuild` runs the runbook on EC2, with the real installer and a customer's server. It spends
money. See the header of [`hack/management-rebuild-test.sh`](../hack/management-rebuild-test.sh). The test cuts the
power of the old machine with no shutdown, and then deletes the machine and its disk.

The run on 2026-12-23 used two t3.large management servers, one t3.small customer server, and one t3.micro client. The
names were in a private Route 53 zone. Three control planes existed: one on the customers' disk, one in K3s's own
storage, and one that was made after the snapshot. The client sent 5 requests each second to the customer's app.

The run had two parts on the same machines. The first part ended before the crash, because the test waited for a
moment that never came. This was an error in the test. The second part started at the crash, about one hour later. The
snapshot was therefore older than planned, and the customer had about 23,000 more objects. All 23 checks of the first
part and all 32 checks of the second part passed.

The crash was at the worst time for the customer, immediately before the next copy.

| What | Measured |
|---|---|
| Customer's control plane answers again | 211 s after the start of the rebuild |
| The command ends | 387 s after the start of the rebuild |
| Lost changes of the customer | The last 59 s |
| Lost changes of the sign-up database | The last 111 s |
| Lost changes of the management cluster | The 68 minutes since the snapshot |
| Customer's app during the full test | All 22,245 requests answered with 200. The pod did not restart |

An earlier run on the same day had a customer with few objects. The command ended after 267 s, and the customer lost
16 s of changes. These times do not include the time to find the loss, to create a machine, and to copy the installer.

| Check | Result |
|---|---|
| Customer's server | Connected 2 s after the control plane answered, with nothing done on the server |
| Customer's data, and encrypted Secrets | Present |
| Limit of the customer's datastore | Set again to the size of its volume |
| Control plane in K3s's own storage | Ready, with its data |
| New app, deployed as soon as the control plane answered | Answered after 3 s |
| Pod logs through the agent's tunnel | Work |
| Console session from before the crash | Still valid. A new sign-in works too |
| Person who signed up after the snapshot | Known |
| Control plane made after the snapshot | Not back, and named at the end of the output. Its copy is in the bucket |
| Datastore copies, sign-up backups and their log, snapshots, metrics | Continue on the new server. A datastore copy restored |
| Rebuild while the old server answers | Refused. No pod started |
| Rebuild with a wrong token | Refused, with the cause. The next rebuild on the same machine worked |
| Server of a customer whose control plane is lost | Joined a new control plane with the usual join command. The old app stopped at that moment. A new deploy answered after 10 s, and the files of a volume stayed |

### Problems found

| Problem | Fix |
|---|---|
| A control plane that was not ready, and gave no reason, counted as ready | The installer reads the status, and not the reason |
| A token with a wrong form gave an unclear error from K3s | The command checks the form of the token first |
| The error of a failed restore was hidden in the log lines of K3s | The command prints only the errors |

### Not tested

- Let's Encrypt and public DNS. The test names are private, so the server had self-signed certificates.
- More than one customer with servers, and a customer with more than one server.
- The hourly schedule and the report after 3 hours. They were added after the run. Unit tests cover the K3s configuration
  that the installer writes, and the limit.
- A snapshot that is many hours old. The oldest one in the test was 69 minutes old.
- A control plane that has no copy of its datastore. Only a unit test covers it.
- The restore of a customer's databases after the customer joins again.
- Storage that is not AWS S3, and a new machine at a different cloud.
- An arm64 machine, and a machine with `ufw` or `firewalld`.
