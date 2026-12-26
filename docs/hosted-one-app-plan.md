# Plan: one app for customers

Status: built, 2026-12-20. See "One app at `console.<domain>`" in `docs/hosted-architecture.md`.

## Problem

A hosted customer uses two web apps today:

1. The console at `console.<domain>`. It has sign-up, the organization, members, and **Show the command**.
2. The organization's dashboard at `<cp>.<dashboards domain>`. It has apps, databases, deploys, logs, and API keys.

The customer signs in to the console, then signs in again through OIDC at another address. A managed cloud has one app. This plan merges the two into one app at `console.<domain>`, the address the customer already uses.

The management dashboard is not in scope. It stays an internal admin panel, with Geass tokens and password sign-in.

## Target

| Item | Today | Target |
|---|---|---|
| Customer address | `console.<domain>` and `<cp>.<dashboards domain>` | `console.<domain>` only |
| Sign-in | Console session, then OIDC to each dashboard | One `geass-auth` session |
| Organization switch | Leave one dashboard, open another | A menu in the top bar |
| First server | Console page | A page in the app, shown when the organization has no server |
| Isolation | One dashboard process for each control plane | Unchanged |
| Certificates | Wildcard for `*.<dashboards domain>` | The existing certificate for `console.<domain>` |

## Design

### Front door

The console process stays at `console.<domain>` and becomes the front door. For each request, it does these steps:

1. It reads the `geass-auth` session and the active organization.
2. It finds the organization's control plane: `c-<sha256(orgId)[:10]>`.
3. It sends `/api/` and `/ws/` requests to the Service `<cp>-dashboard` in `geass-control-planes`.
4. It serves the dashboard UI files itself, one build for all organizations.

The front door sends a short-lived signed token to the dashboard. The token holds the person, the organization, and the role. The dashboard accepts this token in place of an OIDC session. It refuses a token for another organization.

The browser never talks to `<cp>-dashboard` directly. A person cannot reach a control plane that their session does not name.

### Pages

- Sign-up, sign-in, password reset, invitation, and device pages stay in `geass-auth`, under `console.<domain>/auth/`.
- Organization, members, and roles become dashboard pages that call the Better Auth organization plugin through `/auth/`.
- **Show the command** becomes the empty state of the servers page.
- API keys stay in the dashboard. They already use `geass-auth`.

### Command line

`geass login` uses `console.<domain>` as the issuer and the API address. The device flow stays the same. The command line sends API calls to the front door, which sends them to the control plane.

## Steps

1. Add the signed token to the front door and to the dashboard, with tests for a wrong organization, an old token, and a removed member.
2. Send `/api/` and `/ws/` from the front door to `<cp>-dashboard`. Check server-sent events, WebSocket logs, and terminal sessions.
3. Serve the dashboard UI from the front door. Add the organization menu and the servers empty state.
4. Move the organization and member pages into the dashboard UI. Remove the console pages.
5. Point `geass login` and the API keys at `console.<domain>`, for the API as well as sign-in.
6. Remove the per-control-plane Ingress, the OIDC client for each dashboard, and the wildcard certificate. Remove them at once, with no redirects. Each organization gets `<slug>.<domain>` for its GitHub webhooks.
7. Update `docs/hosted-architecture.md`, the website guides, and `CHANGELOG.md`.
8. Test on EC2: sign up, add a server, deploy an app, switch organization, and remove a member.

## Open questions

- Does the front door become a bottleneck for logs and terminals? Measure one customer with 20 open log streams on EC2.
- Redirects from the old host names: removed at once. No customers use them.
