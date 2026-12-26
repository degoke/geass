---
title: "Connect a server"
description: "Connect a server that you have with one command, or have Geass create one in your AWS account. Then watch it join, give it a region, and remove it."
---

Your apps, databases, and buckets run on your own servers. You can add a server in two ways:

- **Run a command on a server that you have.** The command sets up the server and connects it to your organization.
- **Create the server in your AWS account.** Geass creates the machine for you. AWS bills you for it until you remove
  the server.

Your servers run only your work and the parts that it needs. The dashboard runs on Geass machines.

When you first have two servers, Geass turns on replicated storage. Databases that you create after that keep
copies on more than one server. See [Storage and volumes](/docs/guides/storage/).

For machines that come and go with the load, use a [pool](/docs/guides/node-pools/) instead. To keep your databases
running when a server is lost, see [High availability](/docs/operations/high-availability/).

## Before you start

You must be an owner or an admin of the organization. A server that you have needs these items:

- A Linux server that meets the [requirements](/docs/getting-started/requirements/).
- Access as `root`, or as a user that can run `sudo`.
- These network paths, open in the firewall of your provider and on the server. For a server that you connect with the command, open them yourself:

| From | To | Port | Why |
| --- | --- | --- | --- |
| The new server | The internet | Outbound HTTPS | The server connects to Geass, and downloads the software and the container images. |
| The internet | The new server | 80/tcp and 443/tcp | Web traffic to your services. |
| Every server | Every other server | 51820/udp | The [private network](#the-private-network-between-your-servers) between servers. |
| Every server | Every other server | 10250/tcp | Metrics of the services on each server. |

The server needs no inbound port for Geass itself. It opens an outbound connection to Geass. You need the last two paths
only when you have more than one server.

## The private network between your servers

All servers of your organization share one private network. Your services and databases use it to talk to each other.
WireGuard encrypts the traffic. The servers can be at different clouds, or in your own building.

Open 51820/udp to the internet on each server that has a public address. WireGuard does not answer a sender that it does
not know. A server behind a router needs no open port, if it can reach one of your servers that has a public address.

Geass tries the addresses of each server until one works:

- Servers behind the same router use their private addresses.
- Servers at different sites use their public addresses.
- For two servers behind different routers, Geass uses the address that another of your servers sees. Some routers do not
  permit this. Then forward 51820/udp on one of the two routers to its server.

If two servers cannot reach each other for three minutes, the page of your servers shows their names.

:::note
Geass tested this network with servers at separate sites on AWS, and not yet with two different cloud providers. Test your
own mix of clouds before you put important services on it.
:::

## Connect your first server

Before your organization has a server, the console shows **Add your first server**.

### Run a command on a server that you have

1. Open the console.
2. Click **Run a command**, and then click **Show the command**.
3. Click **Copy**. The command works one time, for one hour.
4. On the server, run the command as root.
5. Wait until the console shows your projects. The first server takes a few minutes, because Geass also
   prepares your organization.

Geass names the server after its host name and adds a short ID, for example `ubuntu-6c806c46`. So servers can have the same
host name. A server keeps its name when you run a new command on it.

To add more servers, open **Settings** → **Usage**, and click **Add server** under **Servers**. Then click **Show the
command**, and do steps 3 and 4 again. Each server needs a new command.

### Create the server in your AWS account

Geass creates an EC2 instance in your account, through a role that you make with a CloudFormation stack. Geass keeps no
key of your account. The role lets Geass launch, tag, and terminate only instances tagged `geass-managed=true`. The
instance is billed to your AWS account until you remove the server.

1. Open the console.
2. Click **Create on AWS**.
3. Click **Launch stack**. The AWS console opens in a new tab, with the Geass template and your external ID.
4. In the AWS console, select **I acknowledge that AWS CloudFormation might create IAM resources**, and click
   **Create stack**.
5. When the stack shows `CREATE_COMPLETE`, open its **Outputs** tab, and copy the value of **RoleArn**.
6. In the Geass console, paste the value into **Role ARN**.
7. Select the **Region** and the **Size** of the server.
8. Click **Create server**. Geass checks the role, prepares your organization, and then creates the server.

The default in step 7 is **Africa (Lagos), Local Zone**. Lagos sells fewer sizes than a region, at higher prices. To put
the server in a different place, select another region. If the Africa (Cape Town) Region is off in your AWS account,
Geass turns it on first. This can take a few minutes. See [Local Zones](/docs/guides/connectors/clouds/#local-zones).

The connection is named `aws` in **Settings** → **Connectors**. To add more servers to the same account,
use it from the command line. See [Create a cloud machine](#create-a-cloud-machine). To stop Geass from using your account, remove your servers, and then delete the `geass` stack.

## Add a server from the command line

The `geass` command line can also add a server, for example from a script. Geass then connects to the server over SSH and
sets it up. Use this way when you want Geass to set up the server again by itself after a problem.

### Connect a server over SSH

The server needs these items, and also the items in [Before you start](#before-you-start):

- The SSH port, open to Geass.
- A user that is `root`, or a user that can run `sudo` without a password.
- An SSH private key without a passphrase. Put its public key in `authorized_keys` of that user on the server. Use a
  key that you make only for Geass:

  ```bash
  ssh-keygen -t ed25519 -N "" -C geass-worker -f ./geass-worker
  ```

Then add the server:

```bash
geass servers add edge-1 --address 198.51.100.7 --ssh-user root \
  --ssh-key-file ./geass-worker --known-hosts-file ./known_hosts --tag edge
```

To keep databases, buckets, and volumes off the server, add `--storage none`. The first server with `--storage none`
restarts every service one time. See [`geass servers`](/docs/reference/cli/) for every flag.

### Create a cloud machine

A cloud machine needs a [connection for machines](/docs/guides/connectors/clouds/). List the sizes and prices first:

```bash
geass sizes --connection hetzner --region fsn1 --min-vcpus 2 --min-memory 4 --limit 10
geass servers add --connection hetzner --region fsn1 --size cx23
```

:::caution
A cloud machine is billed to your account at the cloud until you remove the server. The creation of machines is
experimental. See [Cloud connections for machines](/docs/guides/connectors/clouds/#how-far-to-trust-it).
:::

### Pin the server's host key (recommended)

Without host keys, Geass does not check which machine answers at the address. Geass then sends the join secret to any
machine that answers. To pin the server, give Geass its host keys:

1. Get the host key of the server:

   ```bash
   ssh-keyscan -t ed25519 203.0.113.20 > known_hosts            # SSH on port 22
   ssh-keyscan -t ed25519 -p 2222 203.0.113.20 > known_hosts    # SSH on another port
   ```

2. Show the fingerprint:

   ```bash
   ssh-keygen -lf known_hosts
   ```

3. Compare the fingerprint with the one on the server itself or in the console of your provider.
4. Give the file with `--known-hosts-file`.

With host keys, Geass refuses a machine that shows a different key. It refuses before it sends anything. These rules
apply:

- Use plain lines from `ssh-keyscan`. Geass refuses hashed names (`ssh-keyscan -H`), and `@cert-authority` or
  `@revoked` lines.
- The port is part of the address. Use `ssh-keyscan -p` for a port that is not 22.
- A rebuilt machine has a new host key. Update the host keys before Geass connects to it again. See
  [Update the host keys of a server](#update-the-host-keys-of-a-server).

## Watch the server join

A server takes a few minutes to join. It appears in the **Servers** table in **Settings** → **Usage** as soon as you add it.
The **Status** column shows where the server is:

| Status | Meaning |
| --- | --- |
| **Waiting** | Geass has not started to join the server. |
| **Creating machine** | The cloud starts the machine. Only cloud machines have this status. |
| **Joining** | Geass installs its software on the server, or waits for the server to connect. |
| **Ready** | The server joined, and it can run your work. |
| **Failed** | The server did not join. The **Status** column shows the error. |

The footer of the left rail shows one bar for each server that joined, and the number of servers. From a terminal,
run `geass servers list`. It prints the same statuses and the error of each server that failed. `geass nodes list`
also lists a server that has not joined.

While a new server starts, Geass can briefly report that it is not ready. Do not deploy during that time.

If the server does not reach **Ready** after 10 minutes, see [Troubleshooting](#troubleshooting).

## Fix a server that did not join

This section is about servers that Geass added over SSH or created at a cloud. When one fails, Geass stops and waits for
you. It does not try again by itself.

If the command failed on a server that you have, read its output, fix the cause, and run a new command.

1. Open **Settings**, and then **Usage**.
2. In **Servers**, find the server. Read the error in the **Status** column.
3. Fix the cause. See [Troubleshooting](#troubleshooting) for the usual errors.
4. Click **Retry**. Geass starts again from the first step.

From a terminal, run `geass servers list` to read the error. After you fix the cause, run `geass servers retry NAME`.

You can retry only a server that failed. A server that is **Waiting**, **Creating machine**, or **Joining** is still in
progress. If you cannot fix the cause, remove the server, and add it again. See [Remove a server](#remove-a-server).

### Update the host keys of a server

A server that Geass added over SSH shows **Update host keys** in its menu. Use it when you rebuilt the machine, or when the
error says `is not the key recorded in known_hosts`. A cloud machine does not have this action, because Geass records
its host key itself.

1. Get the new host key, and compare its fingerprint with the one on the server. See
   [Pin the server's host key](#pin-the-servers-host-key-recommended).
2. In **Servers**, click the menu of the server, and select **Update host keys**.
3. Paste the lines that `ssh-keyscan` prints, and click **Save host keys**.
4. If the server failed, click **Retry**.

From a terminal, run this command. It reads the host keys from standard input:

```bash
ssh-keyscan -t ed25519 203.0.113.20 | geass servers update edge-1 --known-hosts-file -
```

Only the lines for the address of this server change. Geass keeps the lines for other servers. Geass refuses
host keys that list no key for the address of the server.

## Set a server's region, site, and tags

:::caution
Experimental. This feature has not yet run across two cloud providers.
:::

Placement groups servers, so that you can keep a project on some of your servers. A server has these placement values:

- An optional **Region**.
- An optional **Site**: the provider or the location in the region, for example `aws-eu-north-1`.
- Up to 16 **Tags**, for example `storage` or `gpu`.

1. Open **Settings**, and then **Usage**.
2. In **Servers**, find the server, and click **Edit**.
3. Enter the **Region**, the **Site**, and the **Tags**. Separate the tags with a comma.
4. To keep all other work off the server, turn on **Reserve this node for `<tag>`**. A reserved server runs only work
   that asks for that tag.
5. To make a tag a compliance tag, turn on **`<tag>` is a compliance tag** under **Compliance tags**. See
   [Compliance tags](/docs/guides/compliance-tags/).
6. Click **Save**.

Values contain lowercase letters, numbers, and hyphens, with at most 40 characters. They cannot start or end with a
hyphen. The change does not move running services. A service that restarts goes only to a server that matches. You can
edit every server.

From a terminal, `geass nodes tag worker-1 --region eu --tags storage --reserved storage` does the same. This command
replaces all of the placement of the server, so name every tag that the server must keep.

For how projects use placement, see [Scaling and placement](/docs/guides/scaling-and-placement/).

## Remove a server

How you remove a server depends on how you added it.

### A server that you added with the command

:::danger
Back up the data on the server first. The command in step 5 deletes the volumes that are on the server.
:::

1. Open **Settings**, and then **Usage**.
2. In **Servers**, open the menu of the server, and select **Remove**.
3. Read the list of data that is only on this server. Then enter the name of the server, and click **Remove server**.
4. Wait until the server is gone from the **Servers** table. Geass moves the services to your other servers for up to five
   minutes. Until then, the **Status** column shows **Removing**.
5. On the server, run the command that the dashboard shows. It stops everything that Geass runs on the server, and
   removes the software:

   ```bash
   sudo /usr/local/bin/k3s-agent-uninstall.sh
   ```

If you do not do step 5, the server can join again when it restarts.

From a terminal, run `geass servers remove NAME`. It prints the same command.

**A server that is gone or broken.** You can also remove a server that shows **Not ready**. Geass removes it immediately,
and starts its services on your other servers. If the machine starts again later, run the command in step 5 on it.

**Your only server.** Your services stop, because they have no other server to run on. Before you remove the server, save
the recovery key in **Settings** → **Secrets key**. Without the key, a new server cannot open the secrets of your apps.

### A server that Geass added over SSH or created at a cloud

Open the menu of the server in the **Servers** table, and select **Remove**. Enter the name of the
server to confirm. From a terminal, run `geass servers remove NAME`. You can also remove a server that failed to join.
To remove a server of a pool, change the pool.

:::caution
Read the list in the **Remove server** dialog before you confirm. Data whose only copy is on the server is lost when you
remove a server that you have.
:::

The **Remove server** dialog lists the data that is on the server and nowhere else:

- A database whose only copy is on the server.
- A replica of a database that has other copies. Geass builds a new replica on another server a few minutes later. See
  [High availability](/docs/operations/high-availability/#what-geass-does-after-fifteen-minutes).
- A volume with a single copy.

For a server that you have, Geass connects over SSH, removes its software from the server, and takes the server out of
your organization. Geass does not move services off the server first. They stop, and then start on other servers. Geass does
not delete anything else on the server.

For a cloud machine, Geass moves the services off for up to five minutes. Then Geass deletes the machine at the cloud,
with the data on its disk.

If the server was unreachable during the removal, its software stays on it, and the server can join again. To clean up such
a server, run `sudo /usr/local/bin/k3s-agent-uninstall.sh` on it.

## Troubleshooting

The **Status** column of the **Servers** table shows the error of a server that failed. `geass servers list` prints the
same error. An error has the form `step <name> failed: <error>`, with the output of the command. These are the usual errors:

| Error contains | Fix |
| --- | --- |
| `i/o timeout` or `connection refused` after `ssh dial` | Geass cannot reach the SSH port. Check the firewalls, the address, and the SSH port. |
| `unable to authenticate` | The user or the key is wrong, or the public key is not in `authorized_keys` of that user. |
| `this private key is passphrase protected` | Make a key without a passphrase. |
| `sudo: a password is required` | Give the user passwordless `sudo`, or use `root`. |
| `check-cluster-reachable failed` | The new server cannot reach Geass. Allow outbound TCP connections from the server. |
| `is not the key recorded in known_hosts` or `is not listed in known_hosts` | The machine is not the one that you pinned, the machine was rebuilt, or the entry is for another address or port. Check the fingerprint on the machine, and update the host keys. |
| `known_hosts uses the @revoked marker`, `has hashed host names`, or `has no host keys in it` | Replace the host keys with plain lines from `ssh-keyscan`. |
| `step check-curl failed` | The server has no `curl` and no `apt-get`. Install `curl`. |

If the server does not become ready, the Geass software is installed but did not connect. Usually outbound traffic from the server is
blocked, or a server with that name already exists. To read the log of that software, run `sudo journalctl -u k3s-agent` on
the server.

After you fix the cause, click **Retry**, or run `geass servers retry NAME`. See
[Fix a server that did not join](#fix-a-server-that-did-not-join).

## What Geass does on the server

The command and Geass do the same work on a new server. Over SSH, Geass shows the name of each step in its errors, and uses
`sudo -n` unless the user is `root`:

1. `check-curl`: installs `curl` with `apt-get` if it is missing.
2. `install-iscsi`: installs the iSCSI initiator for replicated volumes. A failure does not stop the join.
3. `check-cluster-reachable`: checks that the server reaches Geass.
4. `write-k3s-config`: writes `/etc/rancher/k3s/config.yaml` with the placement of the server.
5. `reserve-memory`: keeps some memory for the operating system. A failure does not stop the join. See
   [Memory and disk](/docs/getting-started/requirements/#memory-and-disk).
6. `install-k3s` and `enable-k3s`: install and start the software that connects the server, with the join token of your
   organization.

The join token is on the command line of the install, so local users of the new server can see it while the install
runs.

Geass sets up a server that it added over SSH again when the server disappears, or stays not ready for more than five
minutes. This needs the SSH key and SSH access to still work. Geass cannot do this for a server that you added with the
command.

## Related

- [Server requirements](/docs/getting-started/requirements/)
- [Server pools and autoscaling](/docs/guides/node-pools/)
- [Scaling and placement](/docs/guides/scaling-and-placement/)
- [High availability](/docs/operations/high-availability/)
- [Storage](/docs/guides/storage/)
