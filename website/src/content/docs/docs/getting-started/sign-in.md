---
title: "Sign up and sign in"
description: "Create your Geass account, open the console, manage the people of your organization, and sign in the command line."
---

You use Geass from the cloud, in one app: the Geass console. You create a Geass account, and you sign in to the console
with that account. Geass has no passwords. You sign in with a code by email, Google, GitHub, or a passkey.

## Create your account

1. Go to [rungeass.com](https://rungeass.com).
2. Click **Sign up**.
3. Complete the steps to create your account and your organization.

An organization holds your servers, your projects, and the people who work on them. Everyone in the organization uses
the same console, at the same address. Keep that address. The command line and your scripts use it.

To create the account with your email:

1. Enter your name and your email.
2. Click **Email me a code**.
3. Enter the 6-digit code from the email, and click **Create account**.

To create the account with the email of your Google or GitHub account, click **Continue with Google** or **Continue
with GitHub**.

## Open the console

1. Open the address of the console, for example `https://console.example.com`.
2. If the console asks, sign in with your Geass account.

### Ways to sign in

- **Code by email.** Enter your email, and click **Email me a code**. Enter the 6-digit code from the email, and click
  **Sign in**. The code works for 5 minutes. On the sign-in page, Geass sends a code only to an email that has an
  account.
- **Google or GitHub.** Click **Continue with Google** or **Continue with GitHub**.
- **Passkey.** Click **Sign in with a passkey**. To add a passkey, see [Add a passkey](#add-a-passkey).

If you turn on two-factor sign-in, sign in with a code by email or a passkey. Google and GitHub do not ask for the code
from your authenticator app, so Geass does not accept them for your account.

Before your organization has a server, the console shows **Add your first server**. To connect it, see
[Connect a server](/docs/getting-started/add-servers/).

## Roles

Your role in the organization decides what you can do in the console:

| Role in your Geass organization | Role in the console | What you can do |
| --- | --- | --- |
| Owner or admin | `admin` | Everything: create, change, deploy, and delete, change settings, add servers, and create API tokens. |
| Member | `viewer` | Read only. A viewer cannot see logs, terminals, variable values, API tokens, connection details, or hostnames. |

API tokens have one more role, **Read only, with logs**. See [People and API tokens](/docs/guides/users-and-tokens/).

A change of role applies within 15 seconds.

## Add and remove people

Owners and admins can invite people, change roles, and remove people. Members can only see who is in the organization.

To open the list of people, open the organization menu at the top left, and select **People**.

### Invite a person

1. Under **Invite a person**, enter the person's email address.
2. Select a role.
3. Click **Invite**.

Geass emails the person a link. To give the link yourself, click **Copy link**. The link works for 48 hours. The person
signs in, or creates an account with that address, and clicks **Accept**. The invitation stays in the list until then.
To withdraw it, click **Cancel**.

### Change a role or remove a person

- To change a role, select the new role next to the person.
- To remove a person, click **Remove** next to the person.

Only an owner can change an owner's role or make someone an owner. An organization always keeps at least one owner. A
change of role or a removal applies within 15 seconds. A removed person cannot open the organization again.

When a person leaves or is removed, Geass revokes the API tokens that the person made.

### More than one organization

You own at most one organization, and you can be a member of others. To work in another organization, open the
organization menu at the top left, and select the organization. To leave an organization, open **People**, and click
**Leave the organization**.

### Delete your organization

Only an owner can delete the organization.

:::danger
Back up your data first. When you delete the organization, Geass deletes its apps, databases, and buckets, its API
tokens, and its invitations. You cannot undo the deletion.
:::

1. Open the organization menu at the top left, and select **People**.
2. Under **Delete the organization**, enter the name of the organization.
3. Click **Delete organization**.

Geass then shows a command. Run it on each of your servers to remove Geass from them.

## Protect your account

To change how you sign in, open the account menu at the top right, and select **Sign-in security**.

### Turn on two-factor sign-in

With two-factor sign-in, Geass asks for a code from an authenticator app after the code by email.

1. Under **Two-factor sign-in**, click **Turn on**.
2. Scan the QR code with your authenticator app. Or, enter the key under the QR code in the app.
3. Enter the code that the app shows, and click **Verify**.
4. Save the backup codes in a safe place. Each backup code signs you in one time, without the app.

To sign in, enter the code from the email, and then the code from the app. To sign in without the app, click **Use a
backup code**. To skip the code from the app on your own computer for 30 days, select **Trust this device for 30
days**.

To turn off two-factor sign-in, click **Turn off** under **Two-factor sign-in**.

To turn two-factor sign-in on or off, you must have signed in during the last 10 minutes. If Geass asks you to sign in
again, sign out, and sign in.

### Add a passkey

A passkey signs you in with your fingerprint, your face, a device PIN, or a security key.

1. Under **Passkeys**, enter a name for the passkey, such as `Work laptop`.
2. Click **Add a passkey**, and follow the steps of your browser.

To sign in with a passkey, click **Sign in with a passkey** on the sign-in page. To remove a passkey, click **Remove**
next to it.

## Sign out

To sign out, open the account menu at the top right, and select **Sign out**.

## Sign in from the command line

The `geass` command line signs in with a code that you approve in the console. To install the
command line, see [Command line](/docs/guides/command-line/#install).

1. Run `geass login` with the address of the console:

   ```bash
   geass login --url https://console.example.com
   ```

2. The command prints a code and opens the page **Sign in the command line** in your browser. To stop the browser from
   opening, add `--no-browser`.
3. If the page asks, sign in with your Geass account.
4. Make sure that the code is the code in your terminal. Approve only a code that you started.
5. Click **Approve**.

The command line acts with your role, in your first organization. To work in another organization, add
`--org ORGANIZATION_ID`. The command line renews its sign-in by itself. For scripts and CI, create a token under
**Settings** → **Tokens**, and set `GEASS_URL` and `GEASS_TOKEN`. See
[Command line](/docs/guides/command-line/#sign-in) and [People and API tokens](/docs/guides/users-and-tokens/).

## Troubleshooting

**The code does not arrive.** On the sign-in page, Geass sends a code only to an email that has an account. To create
an account, click **Create an account**. Look in your spam folder. To get a new code, click **Send a new code**.

**The console shows Choose an organization.** You are not a member of an organization now. Select one of your
organizations, or click **New organization**. If someone removed you, ask an owner to invite you again.

**You sign in and return to the sign-in page.** The browser rejected the sign-in cookie. Allow cookies for the address
of the console.

**`geass login` says `sign in at https://... once, then run geass login again`.** Nobody has signed in to the console yet.
Open the console, sign in, and run `geass login` again.

**`geass login` says `the sign-in was not approved in time`.** The code expired. Run `geass login` again.

**A command says `choose an organization`.** You are not a member of the organization that the command line uses. Run
`geass login` again, with `--org` if you belong to more than one organization.

**An old dashboard address does not open.** Each organization used to have a dashboard at its own address. Use the
address of the console, and update your bookmarks and scripts.

## Related

- [Connect a server](/docs/getting-started/add-servers/)
- [Deploy your first app](/docs/getting-started/first-app/)
- [Command line](/docs/guides/command-line/)
- [People and API tokens](/docs/guides/users-and-tokens/)
- [Security](/docs/operations/security/)
