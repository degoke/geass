# Strategy

Who Geass is for, what we say to them, and what must be true before we say it. The work is in [todo.md](todo.md).

Last updated: 2026-12-26.

## The main message

> **Your servers, your data. We run the platform.**

This is true today for cloud servers and for on-prem servers. Apps, databases, and logs stay on the customer's servers,
and visitors' traffic does not pass through Geass.

Do not say "nothing leaves your servers". Geass keeps the customer's settings, usage metrics, and database passwords,
and it can run commands in the customer's apps.

## Who it is for

### 1. Us

The first launch is internal. We run our own products on Geass before other people do.

### 2. Companies that must control their servers

Healthcare, financial services, and others who want their data on servers that they own.

- **Why they choose Geass:** the ease of a managed platform, on their own servers. A project can be limited to approved
  servers.
- **Start with:** smaller clinics and fintech startups. Hospitals and banks come later.
- **Ready:** audit records, for 90 days. These customers often need years.
- **Not ready:** an outside security audit, and data-protection agreements.

### 3. Startups with cloud credits

Startups that have free credits at AWS, Google Cloud, DigitalOcean, and others, and do not know how to use them all.

- **Message A: connect all your clouds, and we run them as one.** The private network between servers is built. Needs a
  test between two different clouds.
- **Message B, possibly stronger: when your credits end, move to another cloud.** Credits always end, so every one of
  these startups has this problem. Needs a tested way to move apps and databases between clouds.

### 4. On-prem

Many healthcare institutions have servers in their own building. Geass can run them: a server only connects out to
Geass, so the customer opens no port for us.

- **Limits today:** Linux only, and the site needs internet.
- **Later, for strict customers:** a dedicated Geass server in their building. This changes our decision to have no
  self-hosted Geass, so decide it on purpose.

## Principles

- **One private network for each organization.** All the servers of an organization talk to each other privately,
  wherever they are: EC2, Google Cloud, a DigitalOcean droplet, or on-prem.
- **The customer chooses where backups go.** Any S3-compatible storage: AWS, Cloudflare R2, Google Cloud, or their own.
  AWS is the default, not the rule.
- **We do not hold customers' data.** If we ever offer to store backups, the customer must opt in.
- **Only promise what we have tested.** AWS is the only cloud where Geass has created servers for real.
