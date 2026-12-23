---
title: "Domains and TLS"
description: "Publish your services on your own domain, turn on HTTPS with a certificate from Let's Encrypt, and fix a domain that does not work."
---

Geass hosts your dashboard at its own address. This page is about the services that you deploy. It tells you how to give
a service a domain and turn on HTTPS. DNS points straight at your servers, so app
traffic does not pass through Geass machines.

You create one DNS record at your DNS provider. Geass gets the certificate and renews it. If your domain is on Cloudflare,
[connect Cloudflare](/docs/guides/connectors/cloudflare/), and Geass creates the record too.

Geass does not open ports 80 or 443 on your servers or in the firewall of your provider. Let's Encrypt checks a
hostname over port 80, and visitors use 443. See
[Ports and firewall](/docs/getting-started/requirements/#ports-and-firewall).

## Before you start

- A domain that you control, and an admin login to the dashboard.
- The public IP address of a server that serves web traffic. This page uses `203.0.113.10`.
- Ports 80 and 443 open on that server.

## HTTPS and certificates

Geass gets a certificate from Let's Encrypt for each service with **HTTPS** on. You do not need an account or an email
address. You must do these things yourself:

- **DNS.** Let's Encrypt checks a hostname over HTTP, so the name must already point to your server. Create the record
  before you turn on **HTTPS**. Let's Encrypt limits repeated failed checks. If you connected Cloudflare, Geass creates the
  record for a domain in the zone.
- **Ports.** Open 80 and 443 to the server, in the firewall of your provider and on the server.

Behavior to know:

- With **HTTPS** off, a domain serves HTTP only. With **HTTPS** on, it serves HTTPS only. Geass adds no redirect. So
  `http://` to a service with HTTPS on does not answer.
- Until the certificate exists, the browser shows a warning.
- With a proxied Cloudflare record, Cloudflare presents its certificate to visitors. Your server presents its own
  certificate to Cloudflare. Geass does not change the SSL/TLS mode of your zone.
- With a Cloudflare Tunnel, visitors get HTTPS from Cloudflare. Leave **HTTPS** off for the service.

Your own certificate issuer, for example a wildcard issuer, is not available yet.

## Give a service a domain

1. Create the DNS record: an `A` record from `shop.example.com` to `203.0.113.10`.
2. Open the service, and then **Settings** → **Networking**.
3. In **Custom domain**, enter the hostname only, in lowercase, with no `https://` and no path.
4. Click **Save changes**. The change applies immediately.
5. Open `http://shop.example.com/`.
6. Turn on **HTTPS**, and click **Save changes**.
7. After the certificate is issued, open `https://shop.example.com/`.

A draft shows a domain but serves nothing until you deploy. Under the fields, **Public networking** shows the address.

**Verify DNS.** With this setting on, Geass checks that the hostname resolves, and shows the result under the address.
If the hostname does not resolve, the line reads "DNS hostname is required". The check accepts any answer, so it does
not prove that the name points to your servers. The check does not change the status of the service.

**More hosts and paths.** The dashboard takes one host and serves it at `/`. Several hosts or paths on one service are
not available yet.

**Sleeping services.** A service that [sleeps when idle](/docs/guides/scale-to-zero/) needs a domain, because a
request to the domain wakes it.

## Default hostnames

If you [connect Cloudflare](/docs/guides/connectors/cloudflare/), Geass gives a hostname to each service that has no
domain. The hostname is `<service>-<project>.<your domain>` in the `production` environment, and
`<service>-<project>-<environment>.<your domain>` in the others. Geass creates the DNS record too. To use another
hostname, change **Custom domain**.

## Troubleshooting

**The browser warns about the certificate, or shows "TRAEFIK DEFAULT CERT".** No certificate is issued. Usually the DNS record did not point to the server, or port 80 was closed. Fix the cause. Geass tries
again.

**A service domain returns `404 page not found`.** No route exists for that name. The service is not deployed yet,
**Custom domain** has more than the hostname, or the name reaches another server.

**`502` or `503` on a service domain.** The route exists, but no copy of the service answers. See
[Apps](/docs/guides/apps/#troubleshooting).

## Related

- [Connect a domain](/docs/getting-started/connect-domain/): a short walkthrough.
- [Connect Cloudflare](/docs/guides/connectors/cloudflare/)
- [Apps](/docs/guides/apps/)
- [GitHub and builds](/docs/guides/github-and-builds/)
- [Security](/docs/operations/security/)
- [Troubleshooting](/docs/operations/troubleshooting/)
