---
title: "Server requirements"
description: "What each server that you connect to Geass needs: CPU, operating system, memory, disk, SSH access, open ports, and the optional accounts."
---

Your servers run your apps, databases, and buckets. Geass runs the control plane of your cluster on its own machines.
So your servers need room only for your work and for a few parts that Geass adds. This page tells you what each server
needs.

You do not need a domain or any outside account to connect a server and deploy your first app.

## Summary

| Requirement | Minimum |
| --- | --- |
| CPU architecture | `amd64` (x86_64) or `arm64` (aarch64) |
| Operating system | Linux. Any common distribution that [K3s](https://k3s.io/) supports works. |
| Memory | 2 GB. Use 4 GB or more for more than two small databases. |
| Disk | 10 GiB free on `/` |
| Access | SSH, as `root` or as a user that can run `sudo` without a password |
| Network | Outbound HTTPS to the internet, and inbound ports 80 and 443 |

## Memory and disk

Geass adds some parts to each server: the agent that connects the server to your cluster, the web entry point, and log
collection. These parts use about 600 MB of memory before you deploy anything. When you turn on metrics, Geass also
runs them on your servers.

On a server with 2 GB of memory, these parts and two small Postgres servers use about 800 MB. The server is then full
for new services, because each database reserves 512 MB. To run more databases, use a server with 4 GB or more.

By default, a new service reserves 0.1 CPU and 128 MB of memory. A new database reserves 0.25 CPU and 512 MB. If a new
service does not fit on your servers, Geass does not start it. The service shows a message that tells you to add
capacity. To see the free capacity, open **Usage** in the left rail. See
[Usage and capacity](/docs/guides/usage-and-capacity/).

## Ports and firewall

Open these ports in the firewall or security group of your provider:

| Port | From | Purpose |
| --- | --- | --- |
| 22/tcp, or your SSH port | Geass | Geass connects the server over SSH. |
| 80/tcp and 443/tcp | The internet | Web traffic to your services. Let's Encrypt also uses port 80 to issue certificates. |
| 8472/udp and 10250/tcp | Your other servers only | Traffic between your servers. You need these ports only when you have more than one server. |

Your servers do not need an inbound port for the control plane. Each server opens an outbound connection to the control
plane on Geass machines. Your app traffic goes straight to your servers. It does not pass through Geass machines.

:::caution
Allow 10250/tcp only from your other servers. This port gives access to the inside of the cluster.
:::

## DNS

You do not need a domain to connect a server or to run a service. You need a domain for these tasks:

- To give your services a public hostname with HTTPS.
- To use some features of GitHub and Cloudflare.

For HTTPS on a domain, you also need a real email address for Let's Encrypt. See
[Connect a domain](/docs/getting-started/connect-domain/).

## Optional accounts

| Account | What it gives you | What Geass needs |
| --- | --- | --- |
| [GitHub](/docs/guides/connectors/github/) | Deploys from a repository, deploy on push, and pull request environments | A GitHub account or organization |
| [Cloudflare](/docs/guides/connectors/cloudflare/) | Automatic DNS records and hostnames. A Cloudflare Tunnel, which publishes services without open ports. | An API token for your domain |
| [AWS](/docs/guides/connectors/aws/) | S3 buckets and database backups | An access key |
| [PlanetScale](/docs/guides/connectors/planetscale/) | PlanetScale databases | A service token and the organization name |
| [A cloud that creates servers](/docs/guides/connectors/clouds/) | Servers that Geass creates and removes for you. Experimental. | Credentials that can create and delete machines |
| Let's Encrypt (no account) | HTTPS certificates for your domains | A real contact email address |

## Your own machine

To use the dashboard, you need a browser. The `geass` command line is optional. It runs on Linux, macOS, and Windows.
See [Command line](/docs/guides/command-line/).

## Check your server

To check the tools and the access, run these commands on the server before you connect it:

```bash
uname -m                      # x86_64 or aarch64
df -h /                       # at least 10 GiB free
sudo -n true && echo "sudo ok"
```

## Operating system details

- Replicated database volumes need the iSCSI initiator on every server. Geass installs it with `apt-get`, `dnf`,
  `yum`, or `zypper` when it connects the server. If it cannot, it continues. Then install `open-iscsi` (Debian,
  Ubuntu) or `iscsi-initiator-utils` (Red Hat family) yourself.
- Geass installs `curl` with `apt-get` when the server has no `curl`. On other distributions, install `curl` yourself.

## Outbound network access

If you limit outbound traffic from your servers, allow HTTPS to these hosts:

| Host | Used for |
| --- | --- |
| Your control plane on Geass machines | The connection of the server to your cluster |
| `github.com` and the hosts that it redirects to, and `get.k3s.io` | The agent that connects the server |
| `charts.jetstack.io`, `victoriametrics.github.io`, `fluent.github.io`, `prometheus-community.github.io`, `charts.longhorn.io`, `cloudnative-pg.github.io`, `cybozu-go.github.io`, `kedacore.github.io` | The parts that Geass adds. Some of them install only when you use the feature. |
| `acme-v02.api.letsencrypt.org` | HTTPS certificates |
| Docker Hub, `ghcr.io`, and the registries of your own images | Container images |
| `api.github.com`, `api.cloudflare.com`, AWS, and `api.planetscale.com` | Only for the connectors that you set up |

## Related

- [Connect a server](/docs/getting-started/add-servers/)
- [Usage and capacity](/docs/guides/usage-and-capacity/)
- [Node pools and autoscaling](/docs/guides/node-pools/)
