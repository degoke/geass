---
title: "Connect Cloudflare"
description: "Connect a domain that is on Cloudflare to Geass, and publish your services with DNS records or with a Cloudflare Tunnel."
sidebar:
  label: Cloudflare
---

Connect Cloudflare, and Geass publishes your services on a domain that you have there. Geass gives each service a
hostname, and creates the DNS record for it. The address of your Geass dashboard does not change.

You can also use a domain on Cloudflare without the connector. See
[Create a record yourself](#create-a-record-yourself).

## Select how to publish services

| | DNS records | Cloudflare Tunnel |
| --- | --- | --- |
| How visitors reach a service | They connect to your server. | They connect to Cloudflare, which sends the traffic through a tunnel to your server. |
| Your server needs | A public IP address, with ports 80 and 443 open | No public IP address and no open port |
| HTTPS | A certificate from Let's Encrypt, on your server | The certificate of Cloudflare |

With DNS records, every record points to one server. If you have more servers, that server sends the traffic to the server
that runs the service.

## Before you start

- A domain that is active on Cloudflare.
- An admin login to the dashboard.
- For DNS records, ports 80 and 443 open on the server. See
  [Ports and firewall](/docs/getting-started/requirements/#ports-and-firewall).

## Connect Cloudflare

:::caution
Make sure that all your services can be public before you connect Cloudflare. Geass gives a public hostname to each
service that has no domain, also to a service that only your other services use.
:::

1. In Cloudflare, create an API token with these permissions. Do not use the Global API Key.

   | Permission | Access |
   | --- | --- |
   | Account → Cloudflare Tunnel | Edit |
   | Zone → DNS | Edit |
   | Zone → Zone | Read |

2. In Geass, open **Settings** → **Connectors**.
3. On the **Cloudflare** card, click **Configure**.
4. Paste the token into **API token**.
5. In **Publish services with**, select **DNS records** or **Cloudflare Tunnel**.
6. For DNS records, enter the public IP address of a server in **Server IP address**. If the field shows the address of
   your server in gray, you can leave the field empty.
7. Click **Connect**. If your token can read more than one zone, select the **DNS zone**, and click **Connect** again.

The card shows **Connected** when the records are ready. A service without a domain gets the hostname
`<service>-<project>.<your domain>`. Outside the `production` environment, the hostname is
`<service>-<project>-<environment>.<your domain>`. A service that has a domain in the zone keeps it, and gets a DNS record.

If you leave **Server IP address** empty, the records follow the address of your server when the address changes.

## Change the connection

1. On the **Cloudflare** card, click **Manage**.
2. Click **Change**.
3. Select another zone, or another way to publish services. Leave **API token** empty to keep the token.
4. Click **Save changes**.

A service keeps the hostname that it has when you change the zone. To change the hostname, open the **Networking**
settings of the service.

## What Geass changes in Cloudflare

- Geass creates one DNS record for each hostname of a service in the zone. The records have a comment that names Geass.
- Geass does not change a DNS record that it did not make. The **Cloudflare** card then names the hostname.
- With a tunnel, Geass creates one tunnel in your account for your organization.
- Geass does not change the SSL/TLS mode or other settings of the zone.
- Geass does not delete the DNS record when you delete a service. Delete the record in Cloudflare.

## Disconnect Cloudflare

1. Open **Settings** → **Connectors**.
2. On the **Cloudflare** card, click **Manage**.
3. Under **Disconnect Cloudflare**, enter `remove-cloudflare` in **Confirmation**.
4. Click **Disconnect**.

Geass deletes the token and stops the tunnel. The DNS records and the tunnel stay in Cloudflare. With DNS records, your
services continue to answer. With a tunnel, they stop answering on their hostnames. To end the token itself, revoke it in
Cloudflare.

## Create a record yourself

1. In Cloudflare, open the zone, and add an `A` record. The name is the hostname of your service, for example `shop`. The
   address is the public IP address of your server.
2. Set **Proxy status** to **DNS only**.
3. Add the domain to the service, and turn on **HTTPS**. See
   [Give a service a domain](/docs/guides/domains-and-tls/#give-a-service-a-domain).

After the certificate is ready, you can set **Proxy status** to **Proxied**. Visitors then get the certificate of
Cloudflare, and Cloudflare connects to your server. In Cloudflare, set the SSL/TLS mode to **Full (strict)**, because a
service with **HTTPS** on does not answer on `http://`.

## Troubleshooting

**The card shows "Enter the public IP address of a server".** Geass does not know a public address of your servers. This
is usual for a server behind the network of a cloud. Click **Change**, and enter the address in **Server IP address**.

**The card shows "Cloudflare already has a DNS record that Geass did not make".** Something else uses the hostname. Delete
the record in Cloudflare, or give the service another domain. Geass checks again within a few minutes.

**The card shows "Choose how to publish services, and save".** You connected Cloudflare before Geass could publish services
with it. Click **Change**, select how to publish services, and click **Save changes**.

**The browser warns about the certificate.** See
[Troubleshooting for domains](/docs/guides/domains-and-tls/#troubleshooting).

## Related

- [Domains and TLS](/docs/guides/domains-and-tls/)
- [Connect a domain](/docs/getting-started/connect-domain/)
- [Cloud connectors](/docs/guides/connectors/)
