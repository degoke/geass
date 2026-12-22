---
title: "Shared database servers"
description: "Run one Postgres or MySQL server for many projects. Give each project its own database and login, and compare the tradeoffs with dedicated databases."
---

A shared database server is one PostgreSQL or MySQL server that many projects use. Each project takes a logical database on the server. The project gets a login that reaches its own database and no other. Use a shared server when you have many small projects or environments that each need a database. You then pay the CPU and memory of one server, not of one server for each project.

An admin sets up a server. You can set up more than one server, for example one for each engine or region. Project members then add a database on the server from the same **+ Add resource** dialog that they use for other databases.

## Shared or dedicated

| | Dedicated database | Shared server |
| --- | --- | --- |
| What a project gets | Its own server (PostgreSQL, MySQL, MariaDB, Redis, or SQLite) | A database and a login on a server that others use |
| CPU and memory | Reserved for each database, 0.25 CPU and 512 MB by default | One reservation for the whole server |
| Isolation | Its own server and disk | A shared server and disk. A login reaches only its own database |
| Backups and restore | Yes, for PostgreSQL, MySQL, MariaDB, and SQLite | None |
| Engines | PostgreSQL, MySQL, MariaDB, Redis, and SQLite | PostgreSQL and MySQL |
| High availability | Through the API for PostgreSQL, MySQL, and MariaDB | A switch when you set the server up |
| Removal | Delete the database | Blocked while a project has a database on it |

Use a dedicated database in these cases:

- The data needs backups and point-in-time restore.
- One project needs its own size or version.
- The load of one project must not affect other projects.

See [Databases](/docs/guides/databases/).

## Before you start

- To set up or remove a server, you must be a dashboard admin.
- The cluster needs room for the server. The default is 0.25 CPU, 512 MB, and 10 GiB of storage.
- For a high-availability server, the cluster needs at least three healthy servers, and you must run the readiness check. See [Instances and high availability](/docs/guides/databases/#instances-and-high-availability).
- If your cluster uses regions, a shared server serves only projects in its own region. A project without a region uses the default region of the cluster. See [Scaling and placement](/docs/guides/scaling-and-placement/).
- A project that requires compliance node tags can use a server only when the server runs on servers with those tags. See [Projects that require node tags](#projects-that-require-node-tags).

## Set up a shared server

1. Open **Settings**, and then **Databases**.
2. Select **Set up a server**. The **Shared database server** sheet opens.
3. Complete the form.
4. Click **Set up server**. The dashboard says "Server created".

| Field | Meaning | Default |
| --- | --- | --- |
| **Engine** | **PostgreSQL** or **MySQL** | PostgreSQL |
| **Name** | Optional resource ID that projects see when they select a server. Lowercase letters, numbers, and hyphens | `cluster-postgres` or `cluster-mysql` |
| **Region** | Where the server runs. Shown only when the cluster has regions | Default region |
| **CPU**, **Memory** | For each instance. 0.1 to 2 CPU, 128 MB to 4 GB | 0.25 CPU, 512 MB |
| **Storage** | Disk for each instance, 1 to 500 GB. The dashboard cannot change it after setup | 10 GB |
| **High availability** | Three instances, so the server survives the loss of a server. Unavailable with "Needs at least three healthy nodes." until the cluster is ready | Off |

The server starts immediately. It has no draft or **Deploy** step. The table on the page lists each server with its engine, its region, its usage (for example "2 databases · 2 projects"), and its status (**Starting** or **Ready**).

A new PostgreSQL server runs version 16. The dashboard has no control yet for the version, or for the node tags of the servers that it runs on.

## Create a database on the server

1. Open the project and environment.
2. Click **+ Add resource**, and then select **Database**.
3. Select **Logical database**. When there is no server to use, the row shows "No server yet".
4. Select the server. A shared server shows "shared" next to its engine, for example **cluster-postgres**, PostgreSQL, shared. A dedicated server of the same project environment shows "this environment".

Geass creates the logical database and opens its **Settings**. The logical database starts to work immediately. It has no draft or **Deploy** step.

The row of a server is unavailable until the server is **Ready**. The dialog does not show shared servers in another region.

You can also use a dedicated PostgreSQL or MySQL database of the same project environment as the server. In that case, Geass uses the login of that server, and does not drop the database when you delete the logical database.

:::caution
Create only one logical database for each environment in the dialog. The dialog always names the database `app`. So a second logical database in the same environment uses the same database and login, and Geass resets the password. The first one then stops working. If you delete either one, Geass drops the shared database. To create more than one, use the API with different `database` names.
:::

### Create a database from the API

The API is the only way to select the database name and a connection limit:

```bash
curl -X POST https://geass.example.com/api/v1/logical-databases \
  -H "Authorization: Bearer $GEASS_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"project": "proj-1a2b3c4d", "environment": "production", "name": "orders", "server": "shared-postgres", "database": "orders", "connectionLimit": 30}'
```

The reply is `{"ok":true,"name":"orders","kind":"logical-databases"}`.

| Field | Meaning | Default |
| --- | --- | --- |
| `server` | The resource ID of the server | Required |
| `database` | The name that the app uses: letters, numbers, and underscores. It must not start with a digit | `app`, but only when you also leave out `name`. If you send `name` and no `database`, Geass refuses the request |
| `connectionLimit` | The number of connections that the login can hold, 1 to 1000. Shared servers only | 20 |
| `name` | The resource ID of the logical database | Generated |

## How apps connect

The **Add reference** action of the dashboard does not list logical databases. So you copy the connection string, and add it to the app as a secret variable.

1. Read the connection string with a workspace token that has Full access:

   ```bash
   geass api GET /logical-databases/orders/connection -q reveal=true
   ```

   The `uri` field is the connection string. Geass logs each reveal.
2. Open the **Variables** tab of the app.
3. Click **New Variable**.
4. Name the variable `DATABASE_URL`, and paste the value.
5. Turn on **Secret**.
6. Click **Add**.
7. Deploy the app.

See [Environment variables](/docs/guides/environment-variables/).

The connection string looks like this:

```text
postgresql://u_3f9a1c2b4d5e6f70:<password>@shared-postgres-rw.geass-system.svc:5432/proj_1a2b3c4d_production_app
```

On a shared server, these rules apply:

- The database name is `<project>_<environment>_<name>`, in lowercase, with an underscore in place of other characters. Geass shortens a name longer than 60 characters, and adds `d` in front of a name that starts with a digit.
- The login is `u_` and 16 hexadecimal characters. Nobody can guess it from the name of the project.
- The password is random. Geass creates it one time and keeps it.

The dashboard shows the server and the database name under **Settings**, **Logical database**. Both are read-only. The **Console** tab does not run queries on a logical database.

## Projects that require node tags

A project can require compliance node tags, for example `hipaa`. See [Compliance node tags](/docs/guides/compliance-tags/). A shared server holds data for more than one project, so the tags of one project do not move it. A project that requires tags can use a shared server only when the server runs on servers with all of those tags.

The dashboard has no control yet to set up a server on tagged servers. Geass places the server one time, and does not move it later. A server made by an earlier release, before Geass recorded placement, can run anywhere. So Geass refuses every project with required tags on that server.

The **Add resource** dialog does not warn you. It lists every **Ready** server in the region of the project. If the server does not have the tags, the logical database fails with "This database server does not run on nodes tagged hipaa, which the project requires". After three minutes of failures, it shows "Provisioning failed after repeated errors". To fix the problem, do one of these:

- Delete the logical database, and create it on a server that has the tags.
- Change the tags of the project, and click **Retry**.

These limits apply:

- A server on compliance servers is not reserved for projects that require the tag. Other projects can also use it.
- On replicated storage, the copies of the disk of a shared server stay off compliance servers, although the server runs on them. See [Storage and volumes](/docs/guides/storage/#compliance-tags-and-where-copies-are-kept).

A logical database on a dedicated server of the project needs none of this. Geass places that server with the tags of the project.

## What a project can and cannot do

- A login reaches only its own logical database. Other databases on the server, for example the `postgres` maintenance database, keep the default access of the server.
- Network isolation between projects does not cover a shared server. Any service in the cluster can connect to the address of the server. The logins keep projects apart. See [Network isolation](/docs/guides/network-isolation/).
- Geass applies `connectionLimit` only when it first creates the database. To change the limit later, change the login on the server: `ALTER ROLE ... CONNECTION LIMIT` on PostgreSQL, or `ALTER USER ... WITH MAX_USER_CONNECTIONS` on MySQL.

## Delete a logical database

1. Open the **Settings** of the logical database.
2. Click **Delete logical database**.
3. Enter the resource ID of the logical database.
4. Confirm.

On a shared server, Geass drops the database and its login, and closes open connections. If the drop does not finish in three minutes, or fails, Geass deletes the logical database anyway. The data can then stay on the server. On a dedicated server of the project, Geass leaves the database on the server.

:::danger
Do not delete a logical database on a shared server if you need its data. The delete destroys the data, and there is no backup.
:::

## Remove a server

1. Open **Settings**, and then **Databases**.
2. Click **Remove** on the row of the server.
3. Enter the resource ID of the server.
4. Click **Remove server**.

The button is unavailable while a project has a database on the server. The dialog shows "Projects still have databases on it, so delete those first". When you remove the server, Geass deletes everything on it.

## Command line and AI agents

The `geass` command line and the MCP server can read servers and logical databases. They have no command to set up a server. Use the dashboard.

| To | Command | MCP tool |
| --- | --- | --- |
| List servers and dedicated databases | `geass databases list` | `list_databases` |
| Create a logical database | `geass api POST /logical-databases -d '{"project": "proj-1a2b3c4d", "environment": "production", "name": "orders", "server": "shared-postgres", "database": "orders"}'` | None |
| List logical databases | `geass api GET /logical-databases` | None |
| Read how to reach one | `geass api GET /logical-databases/orders/connection` | None |
| Delete one, or a server | `geass api DELETE /logical-databases/orders -q confirmName=orders` | `delete_resource` with `kind` set to `logical-databases` (for a server, `databases`), only with `--allow-delete` |

The connection call needs a workspace token with Full access. It shows the host, the port, the database, and the login. It shows the password and the connection string only with `-q reveal=true`. The MCP server cannot reveal them. A project token cannot use the call. See [Command line and AI agents](/docs/guides/databases/#command-line-and-ai-agents).

## Limits and tradeoffs

- **One server, shared fate.** All projects share the CPU, memory, disk, and connections of the server. A busy project can slow the others. [Project limits](/docs/guides/project-limits/) do not apply to a shared server. The only limit for each project is the connection limit of its login.
- **One disk.** One project can fill the disk of the server. The dashboard cannot make the disk larger after setup.
- **No backups.** Geass does not back up shared servers. To keep copies, make them yourself with `pg_dump` or `mysqldump`.
- **Only PostgreSQL and MySQL.** You cannot share Redis, MariaDB, or SQLite.
- **High availability is set at setup.** The dashboard has the switch only when you create the server.
- **Regions.** When a server and a project both have a region, the regions must match.
- **No move tool.** To move data between a dedicated database and a shared one, dump and load the data yourself.
- **The server's own login.** The server also has a login named `app`, which owns no logical database. Treat the address of the server as reachable from every project.

## Troubleshooting

**The row of a server is unavailable in the Add resource dialog.**
The server is not **Ready** yet. Wait for **Ready** on **Settings**, **Databases**.

**The High availability switch is unavailable.**
The cluster is not ready for high availability. Open **Settings**, **Usage**, and run the readiness check. See [Instances and high availability](/docs/guides/databases/#instances-and-high-availability).

**The logical database stays at "Waiting for the database server's administrator login".**
This happens on a dedicated server of a project, the first time that it gets a logical database. Wait a few minutes, and check the status of the server.

**"database server is not ready" or "database server ... is unavailable".**
The server is not running. Fix the server first. Geass continues to try.

**"database creation Job failed".**
Geass could not make the database on the server. To read the reason, open the **Runs** tab of the logical database,
and click the **Create database** run. Make sure that the server is **Ready**, and then click **Retry** on the logical
database.

**"database name must contain only letters, numbers, and underscores".**
Change the `database` value. Do not start it with a digit.

**"This database server runs in the X region, but the project runs in the Y region".**
Select a server in the region of the project, or set up a server there.

**"This database server does not run on nodes tagged hipaa, which the project requires".**
Do these steps:

1. Delete the logical database.
2. Create the logical database on a dedicated server of the project. Geass places that server with the tags of the project.

**"password authentication failed" for a logical database that worked.**
A second logical database in the same environment used the same name and reset the password. See [Create a database on the server](#create-a-database-on-the-server). Read the current connection string of the newer logical database, or delete the extra one.

**"too many connections".**
The login reached its connection limit, 20 by default. Raise the limit on the server, or make the app use fewer connections.

**Removing the server is blocked.**
Projects still have databases on it. Delete those logical databases first.

## Related

- [Databases](/docs/guides/databases/)
- [Backups and restore](/docs/guides/backups-and-restore/)
- [Network isolation](/docs/guides/network-isolation/)
- [Scaling and placement](/docs/guides/scaling-and-placement/)
- [Compliance node tags](/docs/guides/compliance-tags/)
- [Command line](/docs/guides/command-line/)
- [People and API tokens](/docs/guides/users-and-tokens/)
