---
title: "Connect GitHub"
description: "Connect GitHub to Geass: register the GitHub App and its permissions, link a project, test the webhook, and rotate or remove the credentials."
sidebar:
  label: GitHub
---

Use GitHub when you deploy from a repository. With GitHub, Geass can do these tasks:

- Build on a push.
- Create pull request environments.
- Show each build and deploy on GitHub as a commit status, a deployment, and a pull request comment.

The setup has two parts: one GitHub App for the whole cluster, and one link for each project. For daily use, see
[GitHub and builds](/docs/guides/github-and-builds/) and
[Pull request environments](/docs/guides/pull-request-environments/).

## Before you start

Set a public HTTPS dashboard address in **Settings** → **Domain**. GitHub calls back to that address. Until you set the
address, the **GitHub** drawer shows **Configure domain**, not the app form. Geass refuses an app whose address is not
HTTPS, with "GitHub App public URL must use HTTPS".

## Register the GitHub App

1. Open **Settings** → **Connectors**.
2. On the **GitHub** card, click **Configure**.
3. Click **Create GitHub App on GitHub**. GitHub shows an app with the settings filled in.
4. Confirm the app in GitHub. GitHub sends you back to Geass, and the card shows **Connected**.

Geass makes the app name from the dashboard host. For example, the name for `geass.example.com` is
`Geass-example-com`.

The app is private. It receives the `push` and `pull_request` events, and has these permissions:

| Permission | Level | Used for |
| --- | --- | --- |
| **Metadata** | Read | Required of every app. |
| **Contents** | Read | Clone repositories to build them. |
| **Checks** | Read | **Wait for CI** reads the check runs of a commit. |
| **Pull requests** | Read and write | Pull request environments, and the comment that Geass keeps on each pull request. |
| **Commit statuses** | Read and write | The `geass/build/<service name>` status on each commit that Geass builds. |
| **Deployments** | Read and write | A GitHub deployment for each deploy. |

The write permissions are for reports back to GitHub. See
[Reporting back to GitHub](/docs/guides/github-and-builds/#reporting-back-to-github).

The webhook URL is `<organization address>/webhooks/github`. Your organization address is the name of your organization
under the Geass domain, for example `https://acme.<domain>`. The **GitHub** drawer shows the webhook URL. The callback
URL is `<console URL>/github/callback`. The app
also has **Request user authorization (OAuth) during installation** turned on, so that GitHub says who installed it.

### Use a GitHub App that you have

1. In the **GitHub** drawer, open **Manual credentials**.
2. Enter **App ID**, **Client ID**, **App slug**, **Client secret**, **Webhook secret**, and **Private key (PEM)**. The
   key must be an RSA private key in PEM form.
3. Click **Save GitHub App**.

Give the app the permissions and events in the table earlier on this page. Set its webhook URL and callback URL to the
addresses earlier on this page.

## Link a project

1. In the project, open **Settings** → **GitHub**.
2. Click **Connect to GitHub**. To do the same thing, you can also add a GitHub repository service.
3. In GitHub, select the account and the repositories that the app can use. GitHub then returns you to Geass.

**Disconnect** removes only the link of the project.

## Test, rotate, and remove

**Test GitHub App** compares the webhook URL of the app with `<organization address>/webhooks/github`:

- If the address is different, the test fails with `GitHub webhook URL is X, expected Y`.
- If the webhook is correct, the test also reads the permissions of the app. If a permission from the table is
  missing or too low, the test shows a warning. The warning tells what each permission is for, and how to approve it.

An app from an earlier Geass might not have the report permissions. That app builds and deploys as before, but reports
nothing to GitHub until the owner approves the permissions. See
[Give an existing GitHub App the new permissions](/docs/guides/github-and-builds/#give-an-existing-github-app-the-new-permissions).

To rotate the **Client secret**, **Webhook secret**, or **Private key (PEM)**, do these steps:

1. Make the new value in GitHub.
2. Enter it under **Manual credentials**. A field that you leave empty keeps its stored value.
3. Click **Save GitHub App**.
4. If you changed the webhook secret, also set it in GitHub. If you do not, GitHub deliveries fail.

To remove the app from Geass, enter `remove-github` in the confirmation field, and click **Remove GitHub App**. The app
and its installations stay in GitHub, so uninstall them there. Projects keep their links, but cannot get new GitHub
tokens until you register an app again.

## How webhooks are verified

GitHub sends events to `/webhooks/github`. This address needs no sign-in, because GitHub cannot sign in. Geass checks
the signature of each event with the webhook secret, and rejects a bad signature with `401`. If no webhook secret is
set, Geass answers `503`. Geass acts on `ping`, `push`, and `pull_request`, and ignores other events. See
[Webhooks](/docs/guides/github-and-builds/#from-github-to-geass).

## Troubleshooting

**"GitHub App is not configured".** Register the app first. See the earlier sections on this page.

**GitHub webhooks return 401.** The webhook secret in GitHub is different from the secret in Geass. Enter the same
value under **Manual credentials**.

**Test GitHub App warns that permissions are missing.** The app can build, but cannot report back. Follow
[Give an existing GitHub App the new permissions](/docs/guides/github-and-builds/#give-an-existing-github-app-the-new-permissions).
For an app that you entered under **Manual credentials**, set the permissions on it in GitHub.

## Related

- [Cloud connectors](/docs/guides/connectors/)
- [GitHub and builds](/docs/guides/github-and-builds/)
- [Pull request environments](/docs/guides/pull-request-environments/)
- [Domains and TLS](/docs/guides/domains-and-tls/)
- [Security](/docs/operations/security/)
