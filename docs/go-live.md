# Go live with hosted Geass

This page is for the operators of hosted Geass. It takes you from this repository to a platform that people can sign up
for. It was written on 2026-12-23, before the first release. For the design, see
[hosted-architecture.md](hosted-architecture.md).

The examples use the domain `rungeass.com`. The console is then at `https://console.rungeass.com`.

## Three stages

| Stage | Who uses it | What must be done |
| --- | --- | --- |
| 1. Your own products | You | Steps 1 to 8 |
| 2. People you invite | A few people you know | Stage 1, a week without problems, and "Before you invite people" |
| 3. Open sign-up | Everyone | Stage 2, and "Before you open to everyone" |

Sign-up is open to everyone from the moment the console is live. There is no invitation list yet. In stages 1 and 2, do
these things:

- Do not set `CONSOLE_URL` on the website, so that no public page links to the console.
- Set a low limit on organizations, as step 6 shows. A stranger can then make an account, but cannot connect a server.

## Step 1: decide if the repository is private

The repository `degoke/geass` is public today, but [LICENSE](../LICENSE) says that the code is confidential. Decide this
first, because the first release publishes from it.

To make it private: on GitHub, **Settings** > **General** > **Danger Zone** > **Change visibility**. Then these things
change:

- The **Support** link in the dashboard and the form in [SECURITY.md](../SECURITY.md) point at the GitHub issues of this
  repository. Customers cannot open them. Use a support email address instead.
- The release has no signed build records, because GitHub has them only for public repositories, or with GitHub
  Enterprise Cloud. The release workflow skips that step. `SHA256SUMS` stays.
- GitHub Actions minutes count against the limit of your plan.

A copy that somebody made while the repository was public stays with them.

## Step 2: merge and set up the repository

1. Merge the open pull request, and wait until CI and the end-to-end tests pass on `main`.
2. Make a bucket for the command line downloads that the public can read, for example Cloudflare R2 with a public domain.
   Set the repository variables `CLI_BUCKET` and `CLI_BUCKET_ENDPOINT`, and the secrets `CLI_BUCKET_ACCESS_KEY_ID` and
   `CLI_BUCKET_SECRET_ACCESS_KEY`.
3. Do the other items of "One-time repository setup" in [releasing.md](releasing.md).

## Step 3: publish the first release

1. Rehearse: on GitHub, **Actions** > **Release** > **Run workflow**, with the version `v0.0.0-dryrun`.
2. Follow "Cutting a release" in [releasing.md](releasing.md) with `v0.1.0`.
3. On GitHub, open the package `geass-secrets`, and change its visibility to **Public**. Every customer server downloads
   it. If it is private, apps with secrets do not start.
4. Make sure that anyone can download it:

   ```bash
   docker logout ghcr.io; docker pull ghcr.io/degoke/geass-secrets:v0.1.0
   ```

5. Download the installer from the release run:

   ```bash
   gh run download <run-id> --repo degoke/geass --name geass-installer
   ```

## Step 4: make the accounts

| Account | What to do | What you get |
| --- | --- | --- |
| Email (ZeptoMail) | Verify `rungeass.com`, and add the SPF, DKIM, and DMARC records that it gives you | An SMTP token. Nobody can sign in without email |
| AWS | Make a bucket and an IAM user for backups | A bucket name, a region, and an access key |
| Google and GitHub sign-in (optional) | Make an OAuth app at each one | A client ID and a client secret for each |
| Slack | Make an incoming webhook for your alerts channel | A webhook URL |
| Support email | Make an address such as `support@rungeass.com` that you read | An address for the website and the dashboard |

The callback addresses are `https://console.rungeass.com/auth/api/callback/google` and
`https://console.rungeass.com/auth/api/callback/github`.

For the IAM user, use the policy in [Connect AWS](../website/src/content/docs/docs/guides/connectors/aws.md), with your
account number. Then add this statement, so that Geass can write and read its own copies:

```json
{
  "Sid": "GeassSnapshots",
  "Effect": "Allow",
  "Action": ["s3:PutObject", "s3:GetObject", "s3:ListBucket", "s3:DeleteObject"],
  "Resource": ["arn:aws:s3:::<bucket>", "arn:aws:s3:::<bucket>/*"]
}
```

## Step 5: make the server and the DNS records

1. Make one server with Ubuntu 24.04 and an `amd64` processor. Use only this server for Geass. Do not run your products on
   it.

   | Memory | Room for |
   | --- | --- |
   | 8 GB | Your own products, and about 5 customers |
   | 32 GB | About 30 customers |

   These numbers are estimates from one measurement: about 1.9 GB with one idle customer, and about 840 MB for a customer
   with every feature on.

2. Open ports 80 and 443 to everyone, and port 22 only to your own address.
3. Make these DNS records in Cloudflare. Set both to **DNS only**, not **Proxied**. A proxied record stops customers'
   servers from connecting.

   | Type | Name | Value |
   | --- | --- | --- |
   | `A` | `console` | The IP address of the server |
   | `A` | `*` | The IP address of the server |

   The website stays at `rungeass.com` and `www`, because those records are more exact than `*`.

4. Check the records:

   ```bash
   dig +short console.rungeass.com test.rungeass.com
   ```

## Step 6: install Geass

1. Copy the installer to the server as `geass`, and make it executable.
2. On the server, put each secret in a file that only `root` can read:

   ```bash
   install -d -m 700 /root/geass
   umask 077
   nano /root/geass/smtp       # the SMTP token
   nano /root/geass/slack      # the Slack webhook URL
   nano /root/geass/google     # the Google client secret, if you use it
   nano /root/geass/github     # the GitHub client secret, if you use it
   ```

3. Put the settings in `/root/geass/env`. Leave out the lines that you do not use:

   ```bash
   export GEASS_SMTP_PASSWORD_FILE=/root/geass/smtp
   export GEASS_MAIL_FROM='Geass <no-reply@rungeass.com>'
   export GEASS_ALERTS_SLACK_WEBHOOK_FILE=/root/geass/slack
   export GEASS_ETCD_SNAPSHOTS_BUCKET=<bucket>
   export GEASS_ETCD_SNAPSHOTS_REGION=<region>
   export GEASS_ETCD_SNAPSHOTS_ACCESS_KEY=<key>
   export GEASS_ETCD_SNAPSHOTS_SECRET_KEY=<secret>
   export GEASS_GOOGLE_CLIENT_ID=<id>
   export GEASS_GOOGLE_CLIENT_SECRET_FILE=/root/geass/google
   export GEASS_GITHUB_CLIENT_ID=<id>
   export GEASS_GITHUB_CLIENT_SECRET_FILE=/root/geass/github
   ```

4. Install:

   ```bash
   . /root/geass/env && ./geass install --management --domain rungeass.com --etcd-snapshots
   ```

5. Copy the file `/var/lib/rancher/k3s/server/token` from the server to your password manager. Without it, nobody can
   restore the copies in the bucket.
6. Make sure that the copies reach the bucket:

   ```bash
   ./geass etcd-snapshots status
   ```

7. Set how many organizations can connect servers. The limit applies immediately. This example sets 3:

   ```bash
   k3s kubectl -n geass-control-planes patch secret console --type merge -p '{"stringData":{"max-control-planes":"3"}}'
   ```

## Step 7: test it as a customer

Use a private browser window, and an email address that is not yours at Geass.

1. Open `https://console.rungeass.com`. The certificate must be valid.
2. Sign up. The email with the code must arrive in the inbox, not in spam. Try a Gmail and an Outlook address.
3. Make an organization, and run the command that it shows on a different server with Ubuntu 22.04 or later.
4. Deploy an app from a template, with a secret variable. The app must become **Ready**.
5. Put a domain on the app, and turn on **HTTPS**.
6. Make a Postgres database, turn on backups, and restore a backup.
7. Connect GitHub, deploy from a repository, and push a change.
8. Invite a second person as a member. That person must be able to look, and not to change anything.
9. Install the command line, and run `geass login`.
10. Restart the Geass server. Your app must stay up while it restarts.
11. Send a test alert to your Slack channel. For example, shut down the customer server for 30 minutes.

These items have never run against the real service: email through ZeptoMail, Google and GitHub sign-in, a push from a real
GitHub App, and the Slack alerts.

## Step 8: move your own products

Move one small product first. Wait one week. Then move the others, and keep the old copy of each one until you have
restored a backup of the new one.

## Before you invite people

- **Write and test the recovery of the Geass server.** `hack/k3s-restore-test.sh` tests that the state of a small server
  comes back from the bucket. Nobody has rebuilt a whole Geass server with customers on it, and there is no runbook for it.
  [Moving the server](moving-the-management-server.md) needs the old server to work. Customers' apps keep running without
  the Geass server, but nobody can sign in or deploy.
- **Fix the alerts of customers.** Customers can add an alert channel, but Geass sends no alerts to it. The rules read
  numbers that go only to the Geass server. Your own Slack channel gets an alert when a customer has a problem
  (`GeassFleetCustomerProblem`).
- **Fix or hide the Cloudflare connector.** It saves a token and does nothing more, because it needs the **Domain** page,
  which customers do not have.
- **Fix the removal of a server.** The dashboard cannot remove a server that joined with the command. The customer must
  run a command on the server, and the server stays in the list.
- **Change the Support link** in `dashboard-ui/src/lib/platform-nav.js` to the support address, if the repository is
  private.
- **Use plain words in the dashboard.** About 60 labels still say "cluster", "node", or "pod".

## Before you open to everyone

- **Terms and privacy.** Publish terms of service and a privacy policy, and link them from the website and the sign-up
  page. Geass has neither. Ask a lawyer.
- **Billing.** Geass has no payments and no plans. Until it has them, everyone uses it free.
- **Limits on sign-up.** By default, the server accepts 200 organizations, and 20 new ones in an hour. Each organization
  uses memory on your server. Set the limit of step 6 to what the server can hold.
- **Certificates.** Let's Encrypt gives 50 new certificates each week for one domain. Each organization uses one, so
  about 50 organizations can sign up in a week. Ask Let's Encrypt for a higher limit before a launch.
- **The website.** In the Cloudflare Pages project, set `CONSOLE_URL=https://console.rungeass.com` and
  `CLI_DOWNLOAD_URL` to the address of the download bucket. Build again. **Get started** then opens the sign-up page.
- **A status page**, on a different host, so that customers can see when Geass is down.

## Each week

- Read the Slack alerts. Look at the free memory and disk of the server.
- Make sure that the newest copy in the bucket is from today: `./geass etcd-snapshots status`.
- Update Geass with each release: copy the new installer to the server, and run it with `--upgrade`. Customers' apps keep
  running.
- When the server is more than 70% full, move to a bigger one. See
  [moving-the-management-server.md](moving-the-management-server.md).
