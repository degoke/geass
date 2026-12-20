---
title: "Sign up and sign in"
description: "Create your Geass account, open the dashboard of your organization, sign in with your Geass account, and sign in the command line."
---

You use Geass from the cloud. You create a Geass account, and you sign in to your dashboard with that account. The
dashboard has no passwords of its own.

## Create your account

1. Go to [rungeass.com](https://rungeass.com).
2. Click **Sign up**.
3. Complete the steps to create your account and your organization.

An organization holds your servers, your projects, and the people who work on them. Everyone in the organization uses
the same dashboard.

## Open your dashboard

Each organization has its own dashboard, at its own address. Geass makes the dashboard when you connect your first
server. To connect it, see [Connect a server](/docs/getting-started/add-servers/).

1. Open your Geass account.
2. Open the dashboard of your organization.
3. On the sign-in page, click the button that signs you in with your Geass account.

If you are already signed in to your Geass account, the dashboard opens immediately. Keep the address of the dashboard.
The command line and your scripts use it.

## Roles

Your role in the organization decides your role in the dashboard:

| Role in your Geass organization | Role in the dashboard | What you can do |
| --- | --- | --- |
| Owner or admin | `admin` | Everything in the dashboard: create, change, deploy, and delete, change settings, and create API tokens. |
| Member | `viewer` | Read only. A viewer cannot see logs, terminals, variable values, API tokens, connection details, or hostnames. |

API tokens have one more role, **Read only, with logs**. See [People and API tokens](/docs/guides/users-and-tokens/).

A change of role applies within about 6 minutes. The dashboard ends your sessions, and your next sign-in gets your new role.

## Add and remove people

You manage people in your Geass account, not in the dashboard. Owners and admins can invite people, change roles, and
remove people. Members can only see who is in the organization.

To open the list of people, click **Organization** at the top of your Geass account.

### Invite a person

1. Under **Invite a person**, enter the person's email address.
2. Select a role.
3. Click **Send the invitation**.

Geass emails the person a link. The link works for 48 hours. The person signs in, or creates an account with that
address, and clicks **Accept**. The invitation stays under **Invitations** until then. To withdraw it, click **Cancel**.

### Change a role or remove a person

- To change a role, select the new role next to the person.
- To remove a person, click **Remove** next to the person.

Only an owner can change an owner's role or make someone an owner. An organization always keeps at least one owner. The
dashboard notices a change of role or a removal within about 6 minutes, and ends that person's sessions. A removed person
cannot sign in to the dashboard again.

When a person leaves or is removed, Geass revokes the API tokens that the person made.

### More than one organization

You own at most one organization, and you can be a member of others. To work in another organization, open
**Organization**, select it, and click **Switch**. To leave an organization, click **Leave the organization**.

### Delete your organization

Only an owner can delete the organization.

1. Open **Organization** in your Geass account.
2. Under **Delete the organization**, enter the name of the organization.
3. Click **Delete the organization**.

Warning: Back up your data first. Deleting the organization deletes its cluster, its apps, databases, and buckets, its
API tokens, and its invitations. You cannot undo it.

Geass then shows a command. Run it on each of your servers to remove Geass from them.

## Protect your account

To change how you sign in, click **Sign-in security** at the top of your Geass account.

### Turn on two-factor sign-in

With two-factor sign-in, Geass asks for a code from an authenticator app after your password.

1. Under **Two-factor sign-in**, enter your password, and click **Turn on**.
2. Scan the QR code with your authenticator app. Or, enter the key under the QR code in the app.
3. Enter the code that the app shows, and click **Verify**.
4. Save the backup codes in a safe place. Each backup code signs you in one time, without the app.

To sign in, enter your email and password, and then the code from the app. To sign in without the app, click **Use a
backup code**. To skip the code on your own computer for 30 days, select **Trust this device for 30 days**.

To turn off two-factor sign-in, enter your password under **Two-factor sign-in**, and click **Turn off**.

### Add a passkey

A passkey signs you in with your fingerprint, your face, a device PIN, or a security key, without a password.

1. Under **Passkeys**, enter a name for the passkey, such as `Work laptop`.
2. Click **Add a passkey**, and follow the steps of your browser.

To sign in with a passkey, click **Sign in with a passkey** on the sign-in page. To remove a passkey, click **Remove**
next to it.

## Sign out

To sign out, open the account menu at the top right, and select **Sign out**. Sign-out ends your sessions in the
dashboard, in every browser. You stay signed in to your Geass account.

## Sign in from the command line

The `geass` command line has no password. It signs in with a code that you approve in the dashboard. To install the
command line, see [Command line](/docs/guides/command-line/#install).

1. Run `geass login` with the address of your dashboard:

   ```bash
   geass login --url https://geass.example.com
   ```

2. The command prints a code, for example `BCDF-GHJK`, and opens the page `/device` of your dashboard in your browser. To
   stop the browser from opening, add `--no-browser`.
3. If the dashboard asks, sign in as an admin.
4. On the page **Sign in the command line**, make sure that the code is the code in your terminal. Approve only a code
   that you started.
5. Select an **Access** level: **Read only, including logs (recommended)**, **Read only, without logs**, or **Full
   access**.
6. Select an **Expires** period: **7 days**, **30 days**, or **90 days**. The default is **30 days**.
7. Click **Approve**.

The terminal then prints `Signed in to ... as token:CLI: geass CLI on <machine>`. The code is valid for 10 minutes. Only
an admin who signed in to the dashboard can approve a code. A viewer and an API token cannot.

The approval creates an API token named `CLI: geass CLI on <machine>` in **Settings** → **Tokens**. To end the token,
revoke it there. `geass logout` only removes the token from your computer. For scripts and CI, create a token under
**Settings** → **Tokens**, and set `GEASS_URL` and `GEASS_TOKEN`. See [Command line](/docs/guides/command-line/#sign-in)
and [People and API tokens](/docs/guides/users-and-tokens/).

## Troubleshooting

**Your account has no role here.** Your Geass account is not an owner, an admin, or a member of the organization. Ask
an owner of the organization to invite you.

**Your account is not one this installation lets in.** You signed in with an account of another organization. Sign out
of your Geass account, and sign in with the account that belongs to this organization.

**That sign-in did not start here, or it took too long.** The sign-in took more than ten minutes, or it came back to
another browser. Open the dashboard again, and sign in again.

**Geass could not complete the sign-in with the identity provider.** The dashboard could not reach your Geass account.
Wait a minute, and try again.

**You sign in and return to the sign-in page.** The browser rejected the sign-in cookie. Allow cookies for the address
of the dashboard.

**`geass login` says `the sign-in was not approved in time`, or the page says `No sign-in request has that code`.** The
code expired after 10 minutes, or Geass restarted. Run `geass login` again.

**The approval page says `Only an admin can approve this`.** You signed in as a viewer. Ask an owner of the
organization to make you an admin, or to approve the code.

## Related

- [Connect a server](/docs/getting-started/add-servers/)
- [Deploy your first app](/docs/getting-started/first-app/)
- [Command line](/docs/guides/command-line/)
- [People and API tokens](/docs/guides/users-and-tokens/)
- [Security](/docs/operations/security/)
