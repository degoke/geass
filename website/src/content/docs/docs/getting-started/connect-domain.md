---
title: "Connect a domain"
description: "Put your first app on a real domain with HTTPS: check the certificate issuer, point DNS at your server, and add the domain to the app."
---

At the start of this walkthrough, your first app runs on your server. At the end, the app is on
`https://shop.example.com`. The walkthrough uses `example.com` and the server address `203.0.113.10`. Replace them with
your values. For every option, see [Domains and TLS](/docs/guides/domains-and-tls/).

## Before you start

- A domain that you control.
- A deployed app, for example from [Deploy your first app](/docs/getting-started/first-app/).
- An admin who is signed in to the dashboard. See [Sign up and sign in](/docs/getting-started/sign-in/).
- Ports 80 and 443 open to your server, in the firewall of your provider and on the server. Let's Encrypt checks a
  domain on port 80, and visitors use port 443. With a Cloudflare Tunnel, you do not need open ports.

## 1. Check the certificate issuer

1. Open **Settings** → **Domain**.
2. Look at the badge next to **Certificate email**.

The badge shows one of these states:

- **Ready**: Geass can get certificates from Let's Encrypt. Continue to part 2.
- **Waiting**: Geass is still setting up. This takes a minute or two.
- **Not working**: the message below the field tells you why. If Let's Encrypt refused the address, enter a real
  address, and click **Save email** again.

The email is optional. Let's Encrypt uses it only to contact you about your account. Do not use an `example.com` address.

## 2. Point DNS at the server

Use the option that matches where your DNS is:

- **DNS at another provider.** Create an `A` record `shop.example.com` that points at `203.0.113.10`.
- **DNS at Cloudflare.** Connect Cloudflare under **Settings** → **Connectors** → **Cloudflare**, with a token for your
  zone. See [Connect Cloudflare](/docs/guides/connectors/cloudflare/). Then create the record in Cloudflare, or let Geass
  create it with a Cloudflare Tunnel.

DNS points straight at your server. App traffic does not pass through Geass machines.

## 3. Put your app on the domain

1. Open the app, and then open **Settings** → **Networking**.
2. In **Custom domain**, enter `shop.example.com`. Do not enter `https://`.
3. Click **Save changes**.
4. To check the domain, open `http://shop.example.com/`.
5. Turn on **HTTPS**, and click **Save changes**.
6. After a few minutes, open `https://shop.example.com/`. Until the certificate is ready, the browser shows a warning.

A service with **HTTPS** turned on does not answer on `http://`. Geass does not add a redirect.

When Cloudflare is connected, a service without a domain gets a default domain over HTTP, for example
`amber-fern-proj-1a2b3c4d.example.com`. With a Cloudflare Tunnel, Geass creates its DNS record. Otherwise, you create the
record, for example a wildcard `*.example.com`. See [Default hostnames](/docs/guides/domains-and-tls/#default-hostnames).

## If something does not work

**The browser warns about the certificate.** The certificate is not ready yet. Check the badge in part 1.
If it shows **Ready**, wait a few minutes, and make sure that port 80 is open.

**`404 page not found` on an app domain.** The app is not deployed, or the name is not the same as in **Custom
domain**.

**The domain does not answer.** The DNS record is missing, or it points at another address. Ports 80 or 443 might also
be closed in the firewall of your provider.

For more problems, see [Troubleshooting on Domains and TLS](/docs/guides/domains-and-tls/#troubleshooting).

## Next

- [Domains and TLS](/docs/guides/domains-and-tls/): how HTTPS works, the Cloudflare modes, and every option.
- [GitHub and builds](/docs/guides/github-and-builds/): deploy from a repository.
- [Services](/docs/guides/apps/)
