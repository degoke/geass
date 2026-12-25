---
title: "Audit log"
description: "See who changed what in your organization, when, from where, and with what result. Filter the records and export them as CSV or JSON lines."
---

The audit log shows who changed what in your organization. It covers the dashboard, the REST API, the command line, and AI agents.

## Before you start

Only an admin or an owner of the organization can read the audit log. Members, observer tokens, viewer tokens, and project tokens cannot.

## Read the audit log

1. Open **Settings**, and then select **Audit log**.
2. To find a record, set **Time**, **Who**, **What**, **Project**, or **Result**.
3. To see older records, click **Load older**.

**What** takes the name of an action, for example `apps.deploy`. To see every action on services, enter `apps`.

## Export the audit log

To download the records that match the filters, click **Export CSV**.

You can also use the command line:

```bash
geass audit-log --since 24h
geass audit-log --action apps.deploy --result failed
geass audit-log --since 720h --export csv > audit.csv
```

For JSON lines, use `--export jsonl`. For a program, use the [REST API](/docs/reference/rest-api/#audit-records).

## What a record has

| Field | Meaning |
| --- | --- |
| Time | When the request started. |
| Who | The email of the person, or the name of the API token. A record also has the ID of the person or the token. |
| Channel | How the request came: the dashboard, the API, the command line, an AI agent, a deploy hook, or GitHub. |
| Address | The IP address that the request came from. |
| Action | What the request did, for example `apps.config.set`. |
| Target | The kind and the name of the thing, with its project and environment when Geass knows them. |
| Fields | The names of the fields that the request sent. |
| Result | `succeeded`, `failed`, or `refused`, with the HTTP status. |

The command line and the MCP server say who they are. Another program can copy that name. Thus, use the channel as a hint, and not as proof.

A field in a record was sent with the request. Its value did not necessarily change.

A record says that Geass took the request. For a deploy, the deployment history shows if the new version started.

## What Geass records

- Every request that changes something, for example a deploy, a restore, or a new setting.
- Every request that Geass refuses with the status `403`.
- A password or a connection string that someone reveals.
- A terminal that someone opens or closes.
- An SQL statement that someone runs in the dashboard. The record does not have the text of the statement.
- An export of the audit log.
- Sign-ins, sign-outs, and failed email codes.
- Changes to people, roles, invitations, and API tokens.
- A server that joins with a command.
- A build that a push to GitHub starts.

Geass records a sign-in in the organization that the person opens. It records a failed email code in the organization that the person joined first.

When one caller gets more than 30 refusals in a minute, Geass records the rest as one record with a count. Geass does the same after 10 failed sign-ins in one hour for one organization.

## What Geass does not record

- **Values.** A record never has a password, a token, the value of a variable, or the text of an SQL statement. It also does not have the name of the variable that changed.
- **Most reads.** Geass does not record who looked at a page, a list, or a log.
- **What someone types in a terminal**, or what the terminal shows.
- **Requests from someone unknown.** Examples are a request without a sign-in, a wrong API token, and an email address without an account.
- **Some failed sign-ins.** Geass does not record a wrong code from an authenticator app, a failed Google or GitHub sign-in, or a sign-in that the rate limit stops.
- **What Geass does by itself**, for example when it adds a server to a pool or replaces a container.
- **Changes on your servers** that someone makes without Geass, for example over SSH.

## How long Geass keeps the records

Geass keeps a record for 90 days. It keeps at most about 50,000 records for each organization. Above that limit, Geass deletes the oldest records and adds the record `audit.trimmed`, which says how many it deleted. To keep records longer, export them.

Geass stores the records on Geass machines, and not on your servers. The backups of that database keep a deleted record for up to 30 more days. No one can change or delete a record in the dashboard or through the API. The Geass team runs the database.

A record appears a moment after the request. If the audit log does not answer, your request still succeeds. Geass keeps the record in memory and sends it again. If Geass cannot store a record, it writes the record to its own log, alerts the Geass team, and adds the record `audit.records-lost`. If a Geass process stops suddenly, the records that it did not send yet are lost. Usually, that is less than a second of records.

After you delete the organization, no one can read its records. Geass deletes them after 90 days.

## Related

- [People and API tokens](/docs/guides/users-and-tokens/)
- [Security](/docs/operations/security/#auditing)
