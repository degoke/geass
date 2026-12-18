---
title: "Domains and TLS"
description: "Publish your services on your domain, use Cloudflare for DNS and default hostnames, and get HTTPS certificates from Let's Encrypt."
---

Geass hosts your dashboard at its own address. This page is about the services that you deploy. It tells you how to give
a service a domain, use Cloudflare for DNS, and get HTTPS certificates. DNS points straight at your servers, so app
traffic does not pass through Geass machines.

:::caution
Give the cluster a contact email for Let's Encrypt. Without it, Geass gets no HTTPS certificates for your domains, and
the **HTTPS** switch of a service gives a certificate warning. A Cloudflare Tunnel does not need the email. See
[HTTPS and certificates](#https-and-certificates).
:::

## Ways to publish

| Setup | DNS | HTTPS | What you do yourself |
| --- | --- | --- | --- |
| **Manual DNS** | You create an `A` record at your DNS provider. | Your server, with a Let's Encrypt certificate. | Create the DNS record. Open ports 80 and 443. Give the cluster a Let's Encrypt email. |
| **Cloudflare DNS** | You create the records in your Cloudflare zone, proxied or not. | Cloudflare for visitors when the record is proxied. Your server also has a Let's Encrypt certificate. | Connect Cloudflare. Open ports 80 and 443. Give the cluster a Let's Encrypt email. Create the records for service hostnames. |
| **Cloudflare Tunnel** | Geass creates proxied `CNAME` records for every service hostname. | Cloudflare. The cluster connects out to Cloudflare. | Connect Cloudflare. No open ports and no email. |

Geass does not open ports 80 or 443 on your servers or in the firewall of your provider. Let's Encrypt checks a
hostname over port 80, and visitors use 443. See
[Ports and firewall](/docs/getting-started/requirements/#ports-and-firewall).

## Before you start

- A domain that you control, and an admin login to the dashboard.
- The public IP address of a server that serves web traffic. This page uses `203.0.113.10`.
- For **Manual DNS** or **Cloudflare DNS**:
  - Ports 80 and 443 open on that server.
  - A real email address for Let's Encrypt. See [HTTPS and certificates](#https-and-certificates).
- For Cloudflare: a connection. See [Connect Cloudflare](/docs/guides/connectors/cloudflare/).

## HTTPS and certificates

Geass gets certificates from Let's Encrypt for each service with **HTTPS** on. Geass needs a
contact email to do this. Let's Encrypt keeps the email as the contact of your account. It refuses placeholder domains
such as `example.com`.

To set or change the email, open **Settings** → **Domain**, enter the address in **Certificate email**, and click
**Save email**.

After the cluster has an email, Geass starts to issue certificates within seconds. You must still do these things
yourself:

- **DNS.** Let's Encrypt checks a hostname over HTTP, so the name must already point to your server. Create the record
  before you turn on **HTTPS**. Let's Encrypt limits repeated failed checks.
- **Ports.** Open 80 and 443 to the server, in the firewall of your provider and on the server.

Behavior to know:

- With **HTTPS** off, a domain serves HTTP only. With **HTTPS** on, it serves HTTPS only. Geass adds no redirect. So
  `http://` to a service with HTTPS on does not answer.
- Until the certificate exists, the browser shows a warning.
- With a **Cloudflare Tunnel**, Cloudflare presents the certificate. The email and the **HTTPS** switch do not matter.
- With a proxied Cloudflare record, Cloudflare presents its certificate to visitors. Your server presents its own
  certificate to Cloudflare. Geass does not change the SSL/TLS mode of your zone.

Your own certificate issuer, for example a wildcard issuer, is not available yet.

## Cloudflare-managed DNS

When you connect Cloudflare, Geass manages DNS in one zone. Without a tunnel, Geass creates no records for services.
With a Cloudflare Tunnel, Geass creates a tunnel named `geass`, its routes, and a proxied `CNAME` for each service host
in the zone.

The token needs **Zone** → **Zone** → **Read** and **Zone** → **DNS** → **Edit**. For a tunnel, it also needs
**Account** → **Cloudflare Tunnel** → **Edit**. To connect, rotate, and disconnect, see
[Connect Cloudflare](/docs/guides/connectors/cloudflare/).

**Zones.** If the token can read one zone, Geass selects it. If it can read several, you select one. Save a root domain
that is in that zone, because Geass writes only there. Set the root domain under **Settings** → **Domain**. **Refresh zones** on the Cloudflare card reads the list again.

**Tunnel updates.** In tunnel mode, Geass updates the routes and records when a service gets, changes, or loses a host.
Every 5 minutes, Geass also repairs a route or record that someone deleted in Cloudflare. The route of a sleeping
service wakes it.

Without a tunnel, Geass does not create records for services. It does not change SSL/TLS modes. It does not
delete records or the tunnel when you disconnect.

## Default hostnames

When Cloudflare is connected, Geass gives each service without a hostname a default hostname under the root domain of
the cluster:

```text
<service ID>-<project ID>.<root domain>
<service ID>-<project ID>-<environment>.<root domain>     (environments other than production)
```

For example, `amber-fern-proj-1a2b3c4d.example.com` and `amber-fern-proj-1a2b3c4d-staging.example.com`. Geass saves the
hostname as the **Custom domain** of the service, with **HTTPS** off. So the address shows `http://`, even when
Cloudflare serves it over HTTPS. If you clear the field, Geass fills it in again.

Without Cloudflare, services get no default hostname. A default hostname lets a service
[sleep when idle](/docs/guides/scale-to-zero/).

In tunnel mode, Geass creates the DNS record for the default hostname. Without a tunnel, it does not. Create a record
yourself, for example a wildcard `*.example.com` that points to the server.

## Give a service a domain

1. Create the DNS record: an `A` record from `shop.example.com` to `203.0.113.10`. In tunnel mode, Geass creates the
   record.
2. Open the service, and then **Settings** → **Networking**.
3. In **Custom domain**, enter the hostname only, in lowercase, with no `https://` and no path.
4. Click **Save changes**. The change applies immediately.
5. Open `http://shop.example.com/`.
6. Make sure that the cluster has a Let's Encrypt email. See [HTTPS and certificates](#https-and-certificates).
7. Turn on **HTTPS**, and click **Save changes**.
8. After the certificate is issued, open `https://shop.example.com/`.

A draft shows a domain but serves nothing until you deploy. Under the fields, **Public networking** shows the address.

**Verify DNS.** With this setting on, Geass checks that the hostname resolves, and shows the result under the address.
If the hostname does not resolve, the line reads "DNS hostname is required". The check accepts any answer, so it does
not prove that the name points to your cluster. The check does not change the status of the service.

**More hosts and paths.** The dashboard takes one host and serves it at `/`. Several hosts or paths on one service are
not available yet.

**Sleeping services.** A service that [sleeps when idle](/docs/guides/scale-to-zero/) needs a domain, because a
request to the domain wakes it.

## Troubleshooting

**The Cloudflare token sees more than one zone.** Select one under **Settings** → **Domain**.

**The browser warns about the certificate, or shows "TRAEFIK DEFAULT CERT".** No certificate is issued. Usually the
cluster has no email, the DNS record did not point to the server, or port 80 was closed. Fix the cause. Geass tries
again.

**A service domain returns `404 page not found`.** No route exists for that name. The service is not deployed yet,
**Custom domain** has more than the hostname, or the name reaches another server.

**`502` or `503` on a service domain.** The route exists, but no copy of the service answers. See
[Apps](/docs/guides/apps/#troubleshooting).

**A default hostname does not resolve.** Without a tunnel, Geass creates no records for services. Add a record or a
wildcard, or use a **Cloudflare Tunnel**.

**Cloudflare shows a 5xx error page for a service.** Set the SSL/TLS mode of the zone so that Cloudflare reaches your
server over HTTPS, or use the tunnel.

## Related

- [Connect a domain](/docs/getting-started/connect-domain/): a short walkthrough.
- [Connect Cloudflare](/docs/guides/connectors/cloudflare/)
- [Apps](/docs/guides/apps/)
- [GitHub and builds](/docs/guides/github-and-builds/)
- [Security](/docs/operations/security/)
- [Troubleshooting](/docs/operations/troubleshooting/)
