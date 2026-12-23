---
title: "High availability"
description: "Keep your databases and services running when one of your servers is lost: highly available databases, replicas, and the limits that remain."
---

Your work can continue after the loss of one of your servers. Geass runs your dashboard on its own machines, so the loss of one of your servers does not stop the dashboard. For your work, Geass has these features:

- **Highly available databases.** A PostgreSQL, MySQL, or MariaDB database runs as three or more instances on different servers, and continues to serve when one server is lost.
- **Replicas of services.** Geass spreads the replicas of a service over different servers.

These features do not make your domains or object storage highly available. This page says how to set up each feature, and what is still a single point of failure.

## What is and is not highly available

| Part | Highly available? | Notes |
| --- | --- | --- |
| PostgreSQL with **High availability** | Yes, with three instances | Needs at least three healthy servers. |
| MySQL with **High availability** | Yes, with three or five instances | Needs at least three healthy servers. See [MySQL](#mysql). |
| MariaDB with **High availability** | Yes, with three or five instances | Needs at least three healthy servers. See [MariaDB](#mariadb). |
| Redis | No | One instance. See [Redis](#redis). |
| Services | As far as their replicas go | Geass spreads the replicas of a service over different servers where it can. See [Services](#services). |
| Geass and the dashboard | Not on your servers | Geass runs them on its own machines. The loss of one of your servers does not stop them. |
| Single-instance databases, SQLite, and the object storage server | No | One instance each. |

## Check readiness

Geass starts a highly available database only when a readiness check says that your servers can hold one.

1. Open **Settings**, and then **Usage**.
2. Scroll to **HA readiness**. It shows "Needs at least three healthy nodes.", **Healthy nodes**, and **Ready for HA**.
3. Click **Run readiness check**. Only admins can click this button.
4. Read the table under **Ready for HA**. It has one row for each check, and its **Result** column shows **Passed** or
   **Not passed**. To fix a check that did not pass, read what it needs in the next section.

From a terminal, run `geass nodes list`. It shows the servers that are ready and the servers that take no new work.

You click the button one time for your organization. Until then, **Ready for HA** shows **No**. After that, Geass keeps the check up to date when your servers or storage change. If you click the button again, nothing changes.

**Ready for HA** shows **Yes** when all these things are true:

- At least three servers are ready and accept new work. Ephemeral servers of a [pool](/docs/guides/node-pools/#what-runs-on-a-pools-servers) do not count, because they cannot hold a database.
- Your servers have storage for databases.
- Geass is ready on your servers. This check is the **Cluster** row.
- The add-ons are ready.

## Create a highly available database

**On a shared database server.** Open **Settings** > **Databases**, and set up a server. Turn on **High availability**. The switch is available for PostgreSQL and MySQL. Until **Ready for HA** shows **Yes**, the switch is off and shows "Needs at least three healthy nodes." See [Shared database servers](/docs/guides/shared-database-servers/).

**On a project database.** The create dialog has no high availability option. Use the API:

```bash
curl -sS -X POST https://geass.example.com/api/v1/databases \
  -H "Authorization: Bearer $GEASS_TOKEN" -H "Content-Type: application/json" \
  -d '{"name": "orders", "project": "morning-beach", "environment": "production", "engine": "Postgres", "highAvailability": true}'
```

A database that you create through the API is a draft. To start it, click **Deploy changes**. You cannot change a database between one instance and high availability later.

### While Geass waits for three servers

If the readiness check does not show **Yes**, Geass waits before it creates the database. The dashboard shows the database as **Unavailable**. Geass checks again every 30 seconds, and does not mark the database as failed. To fix this, see [Troubleshooting](#troubleshooting).

Geass refuses high availability for Redis. The capacity check counts all the instances. For MySQL, it counts at least 1 GB of memory for each instance. See [Scaling and placement](/docs/guides/scaling-and-placement/).

## Where the instances run

- **Different servers.** Geass spreads the instances of a PostgreSQL, MySQL, or MariaDB database over different servers where it can. This is a preference, not a rule. A region with fewer servers than instances still runs the database on the servers that it has.
- **The project's region and tags.** The instances stay in the region of the project, and on servers with the [compliance tags](/docs/guides/compliance-tags/) that the project requires.
- **Not on ephemeral servers.** The instances never run on a server that keeps no data, for example a pool server with no data allowed.
- **One copy of each volume.** Each instance keeps its volume on its own server only, because the instances already hold three copies of the data. See [Storage](/docs/guides/storage/).
- **Not by site.** Geass does not spread the instances of a database over sites.

The readiness check counts all your servers, not the servers of one region. A region with one server passes the check, and all three instances then share that server. Before you put a highly available database in a region, give the region at least three servers. The same applies to required tags.

### MariaDB

A highly available MariaDB database has three or five servers, and one of them is the primary. A write is on a replica before the primary confirms it. The address of the database follows the primary.

When the primary stops, a replica becomes the primary. In a test, this took ten seconds, and no write was lost. When the machine of the primary stops answering, Geass waits one minute. Then it names the replica that has the most data, on a server that is ready, as the new primary. If the switch does not finish in ten minutes, Geass stops it.

This works only when the database servers are on three different machines. Backups are continuous, so you can restore to any moment. See [Backups and restore](/docs/guides/backups-and-restore/#mariadb-with-high-availability-copies-and-archived-logs) and [High availability for MariaDB](/docs/guides/databases/#high-availability-for-mariadb).

### MySQL

A highly available MySQL database has three or five servers, and one of them is the primary. The primary confirms a write only after a replica has it, so the loss of the primary loses no confirmed write. The address of the database follows the primary. Apps reconnect after a few seconds.

Geass tested this on three machines, with one MySQL server on each:

| What was lost | What happened |
| --- | --- |
| The process of the primary | A replica was the primary within seconds. Writes failed for about four seconds. |
| The whole machine of the primary | A replica was the primary after about 36 seconds. Writes failed for about 45 seconds. |
| The primary froze but did not stop | A replica was the primary after about three minutes. |

Give a highly available MySQL database three servers. In a test on two servers, two of the three MySQL servers shared one machine. When that machine was lost, no replica became the primary until it came back. See [High availability for MySQL](/docs/guides/databases/#high-availability-for-mysql).

### Redis

Redis runs as one instance. If you ask for high availability or more than one instance, Geass refuses with "High availability requires PostgreSQL, MySQL, or MariaDB: Redis runs as a single instance. Turn it off, or choose PostgreSQL, MySQL, or MariaDB". Redis keeps no data on disk, so it starts empty after a restart.

### Services

A service with more than one replica continues to serve while some of its replicas run. Geass asks for the replicas to go on different servers. When every server has a **Site**, Geass also asks for the replicas to go on different sites.

These rules apply:

- The spread is a preference. On one server, or with too few servers, all replicas still run, and two replicas can share a server.
- Geass places a replica only when it starts. Geass does not move replicas when a server comes back.
- A service with one replica has nothing to spread. While its server is lost, the service is down for at least five minutes.

## When a server is lost

| What was on the server | What happens |
| --- | --- |
| A highly available PostgreSQL instance | If it was the primary, another instance becomes the primary. The address of the database follows it. After [15 minutes](#what-geass-does-after-fifteen-minutes), Geass builds a new instance on another server. |
| A highly available MySQL or MariaDB server | If it was the primary, a replica becomes the primary. The lost replica comes back when its server comes back. Geass does not replace it. |
| A single-instance database | Unavailable until it runs again. With replicated storage, it starts on another server: MySQL and SQLite after a few minutes, PostgreSQL after [15 minutes](#what-geass-does-after-fifteen-minutes) plus up to six minutes. Without replicated storage, its data is on the lost server, so it waits for that server. See [Storage](/docs/guides/storage/). |
| A Redis database | It starts empty on another server after [15 minutes](#what-geass-does-after-fifteen-minutes). |
| A service replica | It starts on another server that matches the project's region and tags, after five minutes. |

### What Geass does after fifteen minutes

A database cannot start a second copy while its first copy might still write to the volume. So when a server stops answering, its databases wait. When a server has not been ready for **15 minutes**, Geass decides that the server is gone. Then Geass does these things:

- It starts each single-instance database from the lost server on another server, if its volume has copies there.
- It replaces each highly available PostgreSQL instance whose volume was only on the lost server. It builds the new instance from the primary. A small database is built again in about one minute.
- It does the same for an instance on a server that is up, if its volume lost its only copy and it has not started for 15 minutes. For example, the disk was replaced.
- When you remove a server, it replaces such an instance after 3 minutes. Before you confirm the removal, the **Remove server** dialog lists what is kept only on that server.

Geass replaces an instance only while the primary is up. If the primary was also on the lost server, the newest data might be there, so Geass waits for a new primary first.

:::caution
Do not shut down a server with a highly available PostgreSQL instance for longer than 15 minutes. A replacement deletes the volume of the instance. The dashboard has no setting for this limit yet.
:::

Geass cannot tell a stopped machine from a machine that is cut off from the network but still runs. It assumes that a server that does not answer for this long has stopped.

Geass also installs its software again on a server that it joined over SSH and that stays not ready for five minutes. If the machine is gone, this fails, and the server shows the error. See [Troubleshooting](/docs/operations/troubleshooting/).

## What is not highly available

- **A single server.** With one server, the loss of that server stops your services and databases until the server comes back.
- **Incoming traffic and DNS.** Geass does not move a domain from one address to another when a server is lost.
- **Object storage and monitoring.** The object storage server, metrics, and logs each run one instance. With replicated storage, the data of the object storage server has copies on other servers, but the server itself is not highly available.
- **Incoming traffic to one server.** A domain that points to one address is only as available as that server. Point the domain to more than one server, or put a load balancer in front.
- **Web traffic and private addresses.** The part of Geass that receives web traffic and the part that finds services by name each run one replica on your servers. When the server of a replica is lost, the replica moves to another server after five minutes.

## Troubleshooting

**A highly available database stays Unavailable.** Do these checks in this order:

1. Open **Settings** → **Usage**, and look at **Healthy nodes** in **HA readiness**. You need three servers that are ready and accept new work. A server that shows **Cordoned** does not count. To let new work start on it, select **Uncordon** in its menu.
2. Make sure that somebody clicked **Run readiness check**. Without the first check, Geass never creates the database.
3. Look at **Ready for HA**. If it shows **No**, find the row in the table under it with the result **Not passed**. For example, an add-on might still be installing.

**The High availability switch is off on the shared server form.** **Ready for HA** does not show **Yes**. Run the check, or fix what it reports.

**The check shows Yes, but the three instances are on one server.** The check counts all your servers, not the servers of the region. Add servers to the region, and create the database again. Geass places a database one time, so a later change does not move it.

**One instance does not start after a server was lost.** Its volume had its only copy on the lost server. Bring the server back, or wait for Geass to replace the instance. You can also restore the database from a backup into a new database.

## Related

- [Shared database servers](/docs/guides/shared-database-servers/)
- [Databases](/docs/guides/databases/)
- [Storage](/docs/guides/storage/)
- [Backups and restore](/docs/guides/backups-and-restore/)
- [Disaster recovery](/docs/operations/disaster-recovery/)
