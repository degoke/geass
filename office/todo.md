# To do

Work that the [strategy](strategy.md) needs. The steps to go live are in [docs/go-live.md](../docs/go-live.md).

Last updated: 2026-12-26.

## Done

Merged into `main` on 2026-12-25. No release has these yet.

- [x] **Private network between an organization's servers.** WireGuard encrypts it. On 2026-12-24, five real AWS servers at
  four separate sites all reached each other, two of them behind one office router. Two servers with the same host name,
  for example `ubuntu`, can join one organization.
- [x] **Audit records**, for the dashboard, the API, the command line, and AI agents. Admins see them in **Settings** >
  **Audit log**, and can export them.
- [x] **Backups to any S3-compatible storage.** The customer gives an address, a bucket, and a key. Tested with AWS and with
  a SeaweedFS server.
- [x] **Backups of MySQL, MariaDB, and SQLite each hour.**
- [x] **Customers page** on the management server, with pause and limits.
- [x] **API tokens with scopes, a stable REST API, and a public Go SDK.**

## Next

- [ ] **Test all of this together on real servers.** Each part was tested apart from the others.
- [ ] Update the sign-in service (`geass-auth`) before the other parts. The audit records need it.
- [ ] **Private network:** test two different cloud providers, for example AWS and DigitalOcean, and a real office router.
  An organization that exists already keeps the old network until its servers join again.
- [ ] **Backups:** test with Cloudflare R2, Google Cloud Storage, and one on-prem store.
- [ ] **Audit records:** record failed sign-ins with Google, GitHub, or an authenticator code.

## Before we sell to regulated customers

Not needed for the internal launch.

- [ ] Decide how long to keep audit records. Today it is 90 days, up to 50,000 for each organization. Regulated customers
  often need years.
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
