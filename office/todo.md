# To do

Work that the [strategy](strategy.md) needs. The steps to go live are in [docs/go-live.md](../docs/go-live.md).

Last updated: 2026-12-24.

## Built, not merged yet

- [ ] **Private network between an organization's servers.** Built on the branch `degoke/private-network`.
  - WireGuard encrypts it. On 2026-12-24, five real AWS servers at four separate sites all reached each other, two of them
    behind one office router.
  - Merge it before real customers join. An organization that exists already keeps the old network until its servers
    join again.
  - Not tested yet: two different cloud providers, for example AWS and DigitalOcean, and a real office router.
  - Two servers with the same host name, for example `ubuntu`, can now join one organization.
- [ ] **Audit records.** Built on the branch `degoke/audit-records`, for the dashboard, the API, the command line, and AI
  agents. Admins see them in **Settings** > **Audit log**, and can export them.
  - Records stay for 90 days, up to 50,000 for each organization. Regulated customers often need years. Decide this
    before we sell to them.
  - Failed sign-ins with Google, GitHub, or an authenticator code are not recorded yet.
  - Update the sign-in service (`geass-auth`) before the other parts.

## Next

- [ ] **Backups to any S3-compatible storage.** Today, backups are optional, but AWS is the only place they can go.
  - The customer gives an address, a bucket, and a key.
  - Test with Cloudflare R2, Google Cloud Storage, and one on-prem store.
  - Back up MySQL, MariaDB, and SQLite each hour. Today it is each day.

## Before we sell to regulated customers

Not needed for the internal launch.

- [ ] An outside security audit.
- [ ] Find out which certification customers ask for first, for example SOC 2 or ISO 27001.
- [ ] Data-protection agreements that we can sign. Ask a lawyer, for each country and industry that we sell to.
- [ ] Terms of service and a privacy policy.

## Look into

- [ ] **"Move to another cloud when your credits end."** Test a move of an app and its database from one cloud to
  another. Measure how long it is down and what is lost.
- [ ] **More clouds that Geass can create servers at.** Test DigitalOcean and Hetzner with real accounts, then add Google
  Cloud. Until then, a server at any cloud can join with the command.

## On-prem

- [ ] Test one real on-prem server, from joining to a restored backup.
- [ ] Test that apps keep running when the site loses its internet connection.
- [ ] Let customers use their own HTTPS certificates, for apps that are only on their internal network.
- [ ] Decide if we offer a dedicated Geass server in the customer's building.
- [ ] Windows servers: not planned.
