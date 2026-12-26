---
title: "Server requirements"
description: "What each server that you connect to Geass needs: CPU, operating system, memory, disk, access, open ports, and the optional accounts."
---

Your servers run your apps, databases, and buckets. They need room only for your work and for a few parts that Geass
adds. This page tells you what each server needs.

You do not need a domain or any outside account to connect a server and deploy your first app.

## Summary

| Requirement | Minimum |
| --- | --- |
| CPU architecture | `amd64` (x86_64) or `arm64` (aarch64) |
| Operating system | Ubuntu 22.04 or later is recommended. Other common Linux distributions can also work |
| Memory | 2 GB. Use 4 GB or more for more than two small databases. |
| Disk | 10 GiB free on `/` |
| Access | `root`, or a user that can run `sudo` |
| Network | Outbound HTTPS to the internet, and inbound ports 80 and 443 |

## Memory and disk

Geass adds some parts to each server. They connect the server to Geass, receive web traffic, and collect logs. These parts use about 600 MB of memory before you deploy anything.

On a server with 2 GB of memory, these parts and two small Postgres servers use about 800 MB. The server is then full
for new services, because each database reserves 512 MB. To run more databases, use a server with 4 GB or more.

Geass also keeps some memory and a small part of the CPU of each server for its operating system. Your services cannot
use this memory, so the server continues to answer when your services are busy. The amount depends on the size of the
server:

| Memory of the server | Memory that Geass keeps |
| --- | --- |
| 2 GB | About 800 MB |
| 4 GB | About 1.1 GB |
| 8 GB | About 1.6 GB |
| 16 GB | About 2.3 GB |
| 32 GB or more | About 2.9 GB |

By default, a new service reserves 0.1 CPU and 128 MB of memory. A new database reserves 0.25 CPU and 512 MB. If a new
service does not fit on your servers, Geass does not start it. The service shows a message that tells you to add
capacity. To see the free capacity, open **Usage** in the left rail. See
[Usage and capacity](/docs/guides/usage-and-capacity/).

## Ports and firewall

Open these ports in the firewall or security group of your provider:

| Port | From | Purpose |
| --- | --- | --- |
| 80/tcp and 443/tcp | The internet | Web traffic to your services. Let's Encrypt also uses port 80 to issue certificates. |
| 51820/udp | The internet | The encrypted [private network](/docs/getting-started/add-servers/#the-private-network-between-your-servers) between your servers. You need this port only when you have more than one server. |
| 10250/tcp | Your other servers only | Metrics of the services on each server. You need this port only when you have more than one server. |

If you add a server over SSH from the command line, also open its SSH port to Geass.

Your servers do not need an inbound port for Geass itself. Each server opens an outbound connection to Geass. Your app traffic goes straight to your servers. It does not pass through Geass machines.

:::caution
Allow 10250/tcp only from your other servers. This port gives access to what runs on your servers.
:::

## DNS

You do not need a domain to connect a server or to run a service. You need a domain for these tasks:

- To give your services a public hostname with HTTPS.

See [Connect a domain](/docs/getting-started/connect-domain/).

## Optional accounts

| Account | What it gives you | What Geass needs |
| --- | --- | --- |
| [GitHub](/docs/guides/connectors/github/) | Deploys from a repository, deploy on push, and pull request environments | A GitHub account or organization |
| [AWS](/docs/guides/connectors/aws/) | S3 buckets and database backups | An access key |
| [PlanetScale](/docs/guides/connectors/planetscale/) | PlanetScale databases | A service token and the organization name |
| [A cloud that creates servers](/docs/guides/connectors/clouds/) | Servers that Geass creates and removes for you. Experimental. | Credentials that can create and delete machines |
| Let's Encrypt (no account) | HTTPS certificates for your domains | Nothing |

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
| The Geass address that your servers connect to | The connection of the server to Geass |
| `github.com` and the hosts that it redirects to, and `get.k3s.io` | The software that connects the server to Geass |
| `charts.jetstack.io`, `victoriametrics.github.io`, `fluent.github.io`, `prometheus-community.github.io`, `charts.longhorn.io`, `cloudnative-pg.github.io`, `cybozu-go.github.io`, `kedacore.github.io` | The parts that Geass adds. Some of them install only when you use the feature. |
| `acme-v02.api.letsencrypt.org` | HTTPS certificates |
| Docker Hub, `ghcr.io`, and the registries of your own images | Container images |
| `api.github.com`, `api.cloudflare.com`, AWS, and `api.planetscale.com` | Only for the connectors that you set up |

## Related

- [Connect a server](/docs/getting-started/add-servers/)
- [Usage and capacity](/docs/guides/usage-and-capacity/)
- [Server pools and autoscaling](/docs/guides/node-pools/)
