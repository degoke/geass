# Move the management server to a new machine

This page is for the operators of hosted Geass. It has the runbook for a planned move of a management server to a new
machine, which can be at another cloud. It also has the design and the test results. For the management server itself,
see [hosted-architecture.md](hosted-architecture.md).

During a move, the console, deploys, and customers' control planes are away. Customers' apps keep running on the
customers' own servers. Customers change nothing.

## What a move needs

Do not start a move if one of these conditions is not true. `geass move export` checks the first five.

- The management server has one node.
- The console has a domain of its own, from `geass install --management --domain <domain>`. A console at an `sslip.io`
  name cannot move, because the name contains the IP address.
- Each GeassControlPlane has `spec.apiHost`. Without it, the customer's servers joined at the IP address.
- All volumes are in `/var/lib/rancher/k3s/storage` or on the customers' disk, `/var/lib/geass/customers`. The disk is
  mounted, and each datastore on it has a limit.
- The K3s configuration does not name an address of the machine, and the server is not on a mesh.
- The new machine has the same CPU architecture as the old one. PostgreSQL data files do not move between architectures.
- The new machine uses the same release of Geass. Update Geass before the move or after it, not during it.
- You control the DNS records of the domain.

If the provider can move the public IP address to the new machine, move the address and do not change DNS. The other
steps are the same.

## Move the server

### Prepare, one day before

1. Set the time to live (TTL) of the DNS records for `console.<domain>` and `*.<domain>` to 60 seconds. Then wait for
   the old TTL to pass.
2. Create the new machine with Ubuntu 24.04. Give it at least the memory and the disk of the old one. The import
   reserves half of the free space for the customers' disk, and needs 8 GiB of free space for it.
3. Open ports 80 and 443 to everyone, and port 22 to the operators only.
4. Copy the installer of the same release to the new machine.
5. Make sure that both machines have free disk space for the state. To see its size, run this command on the old server:

   ```bash
   du -shc /var/lib/rancher/k3s/server /var/lib/rancher/k3s/storage /var/lib/geass/customers
   ```

6. On the old server, make sure that each control plane is ready and that the snapshots are current:

   ```bash
   k3s kubectl get geasscontrolplanes -A
   geass etcd-snapshots status
   ```

### Move

1. On the old server, export the state:

   ```bash
   geass move export /root/geass-move.tar.gz
   ```

   The command takes a last snapshot, stops the server, and packs its state. Before it packs, it lets each customer's
   datastore send its last changes to the bucket. The server stays off, also after a reboot. The pause starts here.

2. Copy the archive to the new machine over SSH:

   ```bash
   scp /root/geass-move.tar.gz root@<new-ip>:/root/
   ```

   The archive contains every key of the server and of its customers. Do not put it in a bucket or on a laptop.

3. Change the DNS records to the new IP address. Do this step before you start the new server. "Why DNS changes first"
   below gives the reason.

4. On the new machine, import the state:

   ```bash
   geass move import /root/geass-move.tar.gz --address <new-ip>
   ```

   The command ends when each customer's control plane is ready. The pause ends here.

### Check

1. Make sure that each customer's control plane is ready: `k3s kubectl get geasscontrolplanes -A`.
2. Make sure that the servers of at least one customer are `Ready` in that customer's dashboard.
3. Sign in to the console, and deploy an app in an organization of your own.
4. Make sure that new copies arrive in the bucket: `geass etcd-snapshots status`.
5. Make sure that the backups of the sign-up database continue. The condition `ContinuousArchiving` is `True`:

   ```bash
   k3s kubectl -n geass-production describe clusters.postgresql.cnpg.io geass-auth-db
   ```

6. Delete the archive from both machines.
7. Set the TTL of the DNS records back.
8. Keep the old machine turned off for some days. Then delete it and its disk.

Do not start K3s on the old machine again. It would write to the same bucket paths as the new server.

## Go back

### Before a customer's control plane has started on the new server

Nothing is lost. The old server has the last state.

1. If you started the import, make sure that no customer's control plane runs on the new machine. If one runs, use the
   next section:

   ```bash
   k3s kubectl -n geass-customers get pods
   ```

2. If K3s is on the new machine, turn it off: `systemctl disable --now k3s && k3s-killall.sh`.
3. Change the DNS records back to the old IP address.
4. On the old server, run `systemctl enable --now k3s`.

### After customers' servers have connected to the new server

Do not start the old state. It does not have what customers did after the move. The customers' servers have also seen
newer versions of their objects than the old state has.

Move the server again, in the other direction:

1. On the new server, run `geass move export`.
2. On the old machine, remove the old state. These commands delete all data of the old server:

   ```bash
   k3s-uninstall.sh
   ```

   ```bash
   rm -rf /var/lib/rancher /etc/rancher /var/lib/geass/customers/*
   ```

3. Copy the archive, change DNS, and run `geass move import` on the old machine, as before.

### If a command fails

- **`move export` fails.** It starts the server again. Nothing has moved.
- **`move import` fails before it unpacks the archive.** Nothing has changed on the new machine. Correct the cause, and
  run it again.
- **`move import` fails later.** Run the same command again. If K3s has started on the new machine, the command
  continues with the state there and does not unpack the archive again. Do not delete that state: customers' servers can
  already use it.
- **`move import` says that the machine has files of another cluster.** K3s has not started on this archive. Run
  the two commands of "After customers' servers have connected to the new server", step 2, on the new machine. If
  `k3s-uninstall.sh` is not there, run only the second command. Then run the import again.

## Design

A planned move is a reboot onto a new disk with a new address. A reboot of the management server was already tested on
EC2. The move copies the state on the disk and does not restore from backups. This choice has these results:

- The last write before the pause moves too. A backup can be some seconds or some hours old.
- PostgreSQL, the metrics, and the customers' datastores move in the same way, with no procedure for each one.
- The objects keep their UIDs. The Litestream path of a datastore contains the UID of its GeassControlPlane, so the
  copies continue at the same path.
- The `<name>-encryption` Secrets are in the state, so the customers' Secrets stay readable.

### What is in the archive

| Path | Contents |
|---|---|
| `/etc/rancher/k3s` | The K3s configuration, with the settings of the snapshots |
| `/etc/rancher/node` | The password that the cluster checks when the node registers |
| `/var/lib/rancher/k3s/server` | etcd, the certificates, and the token |
| `/var/lib/rancher/k3s/storage` | The sign-up database, the metrics, and the datastores of control planes that are older than the customers' disk |
| `/var/lib/geass/customers` | The files on the customers' disk, with one folder for each datastore |

The archive does not contain container images. The installer has the images of Geass, and K3s pulls the others.

### How the pods start on the new node

- **Volumes.** A local-path volume is bound to the name of its node. The import writes the old name to `node-name` in
  the K3s configuration, so each volume stays bound to the new machine.
- **Node object.** The new machine registers with the old name and password, so there is no old Node object to delete.
  The import writes the new address in the object and starts K3s again. Without this step, K3s looks for the old address
  on the new machine, does not find it, and stops a few seconds after each start.
- **etcd.** etcd records its member by IP address. `k3s server --cluster-reset` makes the new machine the only member
  and keeps the data.

### The customers' disk

New control planes keep their datastores on a disk of their own. See "Limits on each control plane" in
[hosted-architecture.md](hosted-architecture.md). The archive has the files of this disk and not its image file, so the
disk can have a different size on the new machine.

The limit of a datastore is an XFS project quota for the inode number of its folder. A copied folder has a new inode
number, so a copy loses the limit. The export writes the limit of each folder in the archive. The import makes the disk,
unpacks the folders, and sets each limit again. A limit that an operator raised by hand stays raised.

### The new address

The domain and `spec.apiHost` do not change. The import replaces the IP address in these places:

- `address` in the `console` Secret, which Geass copies to new control planes.
- `spec.address` of each GeassControlPlane. This field is mutable, and `spec.apiHost` is not.
- `spec.serverURL` of the management cluster's own GeassCluster.

### The sign-up database and the metrics

The `geass-auth` PostgreSQL database and the 30 days of metrics move with their volumes. The metrics have a gap for the
pause. The backup of the database in the bucket is not used. It is for the loss of the machine.

### One writer for the bucket

Two servers with the same state would write to the same bucket paths. Two rules prevent this:

- The export turns K3s off and stops all containers before it reads a file. K3s stays off after a reboot.
- The import stops if the old address still answers on port 443.

The export also stops the processes in a fixed order. First it stops each customer's K3s server. Then it stops
Litestream, which sends the last changes when it stops. So the bucket has the last write of each datastore, for any copy
interval. The move does not need these copies. They are for the loss of the archive during the move.

One case has no copy. Litestream opens the datastore of a new control plane after one minute. If the export stops the
server in that minute, only the archive has the datastore.

The second rule for the bucket finds a mistake, but it is not a lock. It does not find a server behind a firewall that
is closed to the new machine.

### How customers' servers reconnect

A customer's K3s agent and its `geass-apiserver-relay` connect to a DNS name on port 443. When the old server stops,
both try again until the name resolves to a server that answers. The certificates of the control plane are in its
datastore, so the agent sees the same server.

### Why DNS changes first

A control plane that runs without its servers marks their nodes `NotReady` after about 50 seconds, and marks the pods
not ready. When the servers reconnect, they get this state, and Services lose their endpoints for some seconds. In a
test, DNS changed 3 minutes after the import. The customer's app then answered 503 for 20 seconds. If the DNS name
already points at the new machine, the servers reconnect immediately and this does not occur.

## Test

`make test-management-move` runs the runbook on EC2, with the real installer and a customer's server. It spends money.
See the header of [`hack/management-move-test.sh`](../hack/management-move-test.sh). The names are in a private Route 53
zone with a TTL of 60 seconds. A client sends 5 requests each second to the customer's app during the full test.

The run on 2026-12-23 used two t3.large management servers, one t3.small customer server, and one t3.micro client. One
control plane was on the customers' disk, with a limit raised by hand. A second one was in K3s's own storage. The copy
interval of the datastores was 1 minute.

The full run passed 68 of 69 checks in 27 minutes. The failed check was an error in the test. It looked in the bucket
for the copy of a control plane that was less than one minute old. After the correction, a second run of the test up to
the canceled export passed all 27 checks. All AWS resources were deleted after each run.

| Check | Result |
|---|---|
| Customer's app during two moves and one canceled export | All 4,047 requests answered with 200. The pod did not restart |
| Pause from old to new, with the copy | 256 s, for an archive of 74 MB |
| Pause from new back to old, with the copy | 244 s, for an archive of 95 MB |
| Customer's server connected again after the import | 11 s and 10 s, with nothing done on the server |
| Last write of the customer's datastore | In the bucket after each of three exports, before a new server started |
| Limit raised by hand | The same after both moves. A file larger than the limit was refused |
| Control plane in K3s's own storage | Ready after both moves, with its data |
| Customers' disk after a reboot | Mounted, with quotas |
| Customer's data and encrypted Secrets | Present after both moves |
| Console sign-in from before the move | Still valid |
| Metrics from before the move | Present |
| Sign-up database | Its log arrived in the bucket 9 s and 4 s after the moves |
| New app after the move | Answered after 3 s |
| Copy of the datastore made by the new server | Restored, with the last write |
| Canceled export, with a reboot of the old server | K3s stayed off. The server came back with one command |
| Import while the old server runs | Refused. Nothing was unpacked |

### Problems found

| Problem | Fix |
|---|---|
| K3s started and stopped without end on the new machine. Its network policy controller looked for the old address of the Node object | The import writes the new address in the Node object and starts K3s again |
| The import went on before containerd ran, because the state said that the node was ready | The import asks containerd on the new machine |
| An import that failed after K3s started could not run again | The same command continues with the state on the machine |
| A late DNS change made the customer's app answer 503 for 20 seconds | The runbook changes DNS before the import |

### Not tested

- A move to a different cloud. Both machines were in one AWS region. An archive that crosses the internet takes longer
  to copy.
- Public DNS and resolvers that keep a record for longer than its TTL. A customer's server behind such a resolver
  reconnects late, which has the effect in "Why DNS changes first".
- Let's Encrypt. The test names are private, so the server had self-signed certificates. Certificates move with the
  state, but no certificate was renewed after a move.
- More than one customer with servers, a customer with more than one server, and a large state. The second control plane
  in the test had no server, and the state was about 400 MB.
- A new control plane that is made after the move.
- An arm64 machine, and a machine with `ufw` or `firewalld`.
- A restore of the sign-up database from its backup. The test checks only that new backups arrive.
- The loss of the old machine. There is no command that builds a management server from the bucket alone.

### Known limits

- **SSH to servers that Geass created in a customer's cloud.** The firewall of these servers allows SSH from the IP
  address of the management server. Geass updates the rule only when it creates the next server there. Until then, Geass
  cannot connect to these servers over SSH from the new address, and the rule for the old address stays.
- **Customers' own firewalls.** A customer who allows outbound traffic only to the old IP address must allow the new
  one.
- **A long pause.** If a customer's server reboots during the pause, it cannot start its pods until the control plane
  answers.
