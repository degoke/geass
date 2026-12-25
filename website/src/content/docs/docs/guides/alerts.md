---
title: "Alerts"
description: "Get a Slack message or an email when a deploy or a backup fails, a service is down, storage or memory fills, or a server stops."
---

Geass can tell you when something goes wrong, so that you do not have to watch the dashboard. You set up one or more **channels**. A channel is a Slack channel or a list of email addresses. You select which alerts each channel gets. Geass then sends a message when a problem starts, and another message when the problem ends.

Alerts are under **Settings** → **Alerts**. Only a signed-in admin can see or change them. Geass sends the alerts itself, and you install nothing for them on your servers. Two checks of disks need the **Metrics** add-on. See [Checks that need the Metrics add-on](#checks-that-need-the-metrics-add-on).

## What you are told about

| Alert | Sent when | Waits |
| --- | --- | --- |
| **Build failed** | A build of the current settings of a service fails. A new failed build is a new alert. | None |
| **Deploy failed** | Geass gave up on a deploy of a service, function, database, or bucket. That is, it failed five times in a row, failed for three minutes, or failed for a reason that a retry cannot fix. The alert ends when the deploy succeeds. | None |
| **Service down** | A deployed service has no replica that is ready. A sleeping service does not count. A service that already has a **Deploy failed** alert does not count. | 5 minutes |
| **Backups failing** | The backups of a database fail, so you might not be able to recover its recent changes. Or the storage for its backups stopped working. See [Backups and restore](/docs/guides/backups-and-restore/). | 5 minutes |
| **No backup storage** | A database has backups on, but no storage is selected for them. Geass does not back up the database until you select storage. | 1 hour |
| **Node not ready** | A server does not answer, or Geass could not set it up. A server that Geass is upgrading does not count. | 5 minutes |
| **Low memory** | A server has less than 10% of its memory free. If the memory runs out, the services that use more than they reserve restart first. | 10 minutes |
| **Crash loop** | A service keeps crashing and restarting. | 15 minutes |
| **Storage filling** | A volume of a project is more than 85% full (warning, after 10 minutes) or 95% full (critical, after 5 minutes). Or a volume of Geass is more than 90% full (10 minutes). Or the disk of a server is more than 90% full (15 minutes). | As listed |
| **Storage failing** | The disk of a server became read-only (critical, after 2 minutes). Or a replicated volume lost a copy of its data (warning, after 30 minutes), or every copy (critical, after 5 minutes). See [Disk failures](/docs/operations/disaster-recovery/#disk-failures). | As listed |
| **Cluster problem** | An upgrade of your servers stopped. Or certificates cannot be issued. Or Geass is not ready, for example because an add-on is unhealthy. Or the network does not enforce [network isolation](/docs/guides/network-isolation/). | 10 minutes |

Geass checks every 30 seconds. So an alert arrives about one minute after its wait ends. Alerts that start within 30 seconds of each other come in one message. When a server goes down, you get one message for the server, and one message for the services of each project.

A message is **critical** for these problems:

- A failed deploy or a down service in a production environment.
- Failed backups, or backup storage that stopped working.
- A server that is not ready.
- A project volume that is almost full.
- A disk that became read-only, or a volume that lost every copy.
- An upgrade of your servers that stopped, or Geass that is not ready.

All other messages are **warning**. The severity sets the color of the message. It does not decide which channel gets the message.

### When a problem ends

A **resolved** message arrives 5 to 10 minutes after the problem ends. This delay stops a false "resolved" message when a problem comes back. A problem that continues is sent again every 12 hours.

### Checks that need the Metrics add-on

Geass gets most alerts from your servers without an add-on. Only these checks need the **Metrics** add-on:

- The disk of a server became read-only.
- A disk of a server is almost full, and it is not the system disk or the disk that holds images.

To turn on the add-on, see [Change the add-ons](/docs/guides/observability/#change-the-add-ons).

### What is left out

- **Pull request environments.** A failure there is normal, and the pull request already shows it. See [GitHub and builds](/docs/guides/github-and-builds/).
- **Drafts** that are not deployed, and anything that is being deleted.

### When you add the first channel

Every problem that exists at that moment goes to the new channel within one minute. So you also learn about problems that started before you added the channel. **Firing now** on the page lists them.

## Set up a Slack channel

1. In Slack, create an incoming webhook for the channel. Use *Incoming Webhooks* in the Slack app directory.
2. Copy the URL of the webhook. It starts with `https://hooks.slack.com/services/`.
3. In Geass, open **Settings** → **Alerts**, and click **Slack channel**.
4. Enter a name for the channel, and paste the URL.
5. Select the alerts, the projects, and the environments for the channel.
6. Click **Add channel**.
7. In the menu of the channel, select **Send test**. The test message arrives, or the page tells you why not.

Keep the URL secret. Anyone who has the URL can post to the channel. Geass never shows the URL again. The page shows only the host. Any service that accepts Slack incoming webhooks works, for example Mattermost or Rocket.Chat.

After you change a Slack URL, Geass uses the new URL for the next message.

## Set up email

Email goes through your own mail server, for example Amazon SES, Postmark, Mailgun, SendGrid, or the mail server of your company.

1. Open **Settings** → **Alerts**, and click **Set up mail server**.
2. Enter these values:

   | Field | Value |
   | --- | --- |
   | Server and port | The SMTP host and port of your provider, for example `email-smtp.eu-north-1.amazonaws.com` and `587`. |
   | Security | **STARTTLS** with port 587, or **TLS from the start** with port 465. **None** has no encryption and cannot send a password. Select **None** only for a server that asks for no password. |
   | Username and password | The SMTP credentials of the provider. If the server asks for no username, leave it empty. Geass never shows the password again. |
   | From | The sender address, for example `alerts@example.com` or `Geass <alerts@example.com>`. Most providers accept only an address or domain that you verified with them. |

3. Click **Test connection**. Geass connects and signs in, but sends nothing. If it fails, the result shows the answer of the server.
4. Click **Email**.
5. Enter a name for the channel and up to 20 addresses. Separate the addresses with commas, spaces, or new lines.
6. In the menu of the channel, select **Send test**.

A message has a plain text part and an HTML part. Its header stops out-of-office replies. The certificate of the mail server must be valid. You cannot skip this check.

## Choose what a channel gets

Each channel has these filters:

| Filter | Meaning |
| --- | --- |
| **Alerts** | The alert types that the channel gets. If you select all types, the channel also gets types that Geass adds later. |
| **Projects** | Only these projects. Leave all clear for every project. |
| **Environments** | Only these environments, for example `production`. Leave all clear for every environment. |
| **Also tell me when a problem is resolved** | On by default. Turn it off for a channel that pages a person. |
| **Paused** | Keeps the channel, but sends nothing. |

Some alerts belong to your organization, not to a project. Examples are alerts about servers, certificates, upgrades, and Geass itself. Only channels that are **not limited to projects** get these alerts. The environment filter does not stop them. So a channel for production still learns that a server went down.

A typical setup has two channels:

- A Slack channel that gets everything.
- An email channel for the person on call. It gets only the **production** environment, and not **Build failed**.

## What a message looks like

A Slack message has these parts:

- A colored bar: red for critical, amber for warning, and green for resolved.
- A title, for example *Deploy failed*, with a count when there are several alerts.
- One line for each item, for example `web (Morning Beach / production)`.
- What the alert means, and what to do.
- A link to the dashboard, when the dashboard has a public address.

An email has the same content. Its subject is like `[Geass] Deploy failed (2 alerts)`.

A message says what is wrong and where. The dashboard says why. For example, the log of a build tells why it failed. A message never contains the output of a service. Geass makes names safe first, so a service named `<!channel>` does not notify the whole Slack workspace.

## See what is happening

The **Alerts** page shows these items:

- **On** or **Off**: whether a channel can get alerts.
- **Firing now**: the alerts that are active. Each alert shows its project, how long it has been active, and what it is.
- **Last alert not sent** under a channel, with the reason, when a message failed. Geass tries again after 30 seconds, and then less often, up to every 5 minutes.

**Send test** sends a test alert the same way as a real alert. So the test shows that Slack or your mail server accepts messages from Geass. The page shows the result, which takes a few seconds, or up to 45 seconds with a slow mail server. You can send another test immediately. A test goes only to the channel that you selected, also when the channel is paused.

You cannot silence an alert for a time yet.

## Limits and safety

- Your organization can have up to 20 channels.
- An email channel can have up to 20 addresses.
- A filter can name up to 100 projects or environments.
- Only a signed-in admin can change alerts. An API token cannot, not even an admin token. A token that can change where alerts go can also silence them.
- A Slack address must use `https`.
- Geass refuses a host that is a loopback, link-local, or private address.
- Geass refuses an address that contains braces.
- Each organization has its own alert sender. The sender can read only the channels and the problems of that organization.

## Troubleshooting

| Message | What to do |
| --- | --- |
| `... refused the webhook URL (HTTP 404): it is wrong, or it was removed` | Create a new incoming webhook in Slack. Then edit the channel, and paste the new URL. |
| `... answered HTTP 500`, or another number | Slack has a problem, or it refused the message. Geass tries a real alert again. Send another test after a few minutes. |
| `could not reach ...` | Geass cannot connect to the host of the webhook. Check the URL. |
| `the mail server refused the sender ...` | Most providers accept only a From address or domain that you verified with them. |
| `the mail server refused the recipient ...` | Correct the address in the channel. |
| `Could not read which alerts are firing.` | Geass cannot read your organization's data now. Load the page again after one minute. |
| `No Slack webhook URL is saved for this channel.` | Edit the channel, and paste the URL again. |
| `Set up the mail server first.` | Click **Set up mail server** before you add an email channel. |
| `port 465 is encrypted from the first byte` or `TLS from the start is only used on port 465` | Use **STARTTLS** on port 587, or **TLS from the start** on port 465. |
| `a password cannot be sent over a connection that is not encrypted` | Select **STARTTLS** or **TLS from the start**, or remove the username. |
| `... is a private network address, which cannot be used` | The host is on a private network. See [Limits and safety](#limits-and-safety). |
| `could not connect to host:port: connect: connection refused` or `i/o timeout` | The host or the port is wrong, or a firewall blocks outbound mail. |
| `does not offer STARTTLS` | Use **TLS from the start** with port 465, or the port that the provider gives. |
| `could not set up TLS ... certificate ...` | The certificate of the server is not trusted, or it is for a different host name. |
| `the mail server refused the username and password` | The SMTP credentials are wrong. Many providers use SMTP credentials that are not the account password. |
| Nothing arrives, and **Firing now** is empty | Nothing is wrong, or the problem is newer than the wait of its alert. |
| Something fires, and nothing arrives | The filters of the channel leave out the alert, or the channel is paused, or the message failed. If the message failed, the channel shows **Last alert not sent**. |

## Related

- [Logs, metrics and terminal](/docs/guides/observability/#metrics-for-geass-itself): the add-ons, and the charts of Geass itself.
- [GitHub and builds](/docs/guides/github-and-builds/): what Geass reports to GitHub, and outgoing webhooks.
