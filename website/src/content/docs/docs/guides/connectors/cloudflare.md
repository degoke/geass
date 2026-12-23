---
title: "Connect Cloudflare"
description: "Use a domain that is on Cloudflare with Geass: create the DNS record yourself, choose proxied or DNS only, and what the connector does today."
sidebar:
  label: Cloudflare
---

You can use a domain that is on Cloudflare with Geass. You do not need to connect Cloudflare to do that. Create the DNS
record in Cloudflare, and add the domain to your service.

:::caution
The Cloudflare connector is not ready yet. It checks and saves your API token, but Geass does not create DNS records,
hostnames, or a tunnel with it.
:::

## Use a domain on Cloudflare

1. In Cloudflare, open the zone, and add an `A` record. The name is the hostname of your service, for example `shop`. The
   address is the public IP address of your server.
2. Set **Proxy status** to **DNS only**.
3. Add the domain to the service, and turn on **HTTPS**. See
   [Give a service a domain](/docs/guides/domains-and-tls/#give-a-service-a-domain).

After the certificate is ready, you can set **Proxy status** to **Proxied**. Visitors then get the certificate of
Cloudflare, and Cloudflare connects to your server. In Cloudflare, set the SSL/TLS mode to **Full (strict)**, because a
service with **HTTPS** on does not answer on `http://`.

## Remove a saved token

If you connected Cloudflare and do not want Geass to keep the token, do these steps:

1. Open **Settings** → **Connectors**.
2. On the **Cloudflare** card, click **Manage**.
3. Under **Disconnect Cloudflare**, enter `remove-cloudflare` in **Confirmation**.
4. Click **Disconnect**.

Geass deletes the token. To end the token itself, revoke it in Cloudflare.

## Related

- [Domains and TLS](/docs/guides/domains-and-tls/)
- [Connect a domain](/docs/getting-started/connect-domain/)
- [Cloud connectors](/docs/guides/connectors/)
