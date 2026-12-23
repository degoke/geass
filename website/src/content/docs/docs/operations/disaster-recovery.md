---
title: "Disaster recovery"
description: "What survives the loss of a server or a disk, how to recover your databases from their backups, and how Geass tells you that a disk fails."
---

Geass runs the control plane of your cluster on its own machines. Your projects, services, and settings are there, not
on your servers. Your servers hold your workloads and their data. This page tells you what survives the loss of a
server or a disk, and how to get your data back.

Geass protects the data on your servers in two layers:

| Layer | Protects against | On by default? |
| --- | --- | --- |
| **Copies inside the cluster**: replicated volumes and highly available databases | The loss of a server | Longhorn replicates volumes when Longhorn is on. Geass turns it on when the cluster gets a second server. Highly available databases are [your choice](/docs/operations/high-availability/) |
| **Database backups** in your S3 bucket | The loss of the data of a database, or of the servers that it ran on | On for new Postgres databases. See [Backups and restore](/docs/guides/backups-and-restore/) |

Copies inside the cluster do not help against a mistake, or against a lost disk that every copy shares.

## What a loss costs

| What is lost | What happens | What brings it back |
| --- | --- | --- |
| A server | Its services restart on other servers after five minutes, and a highly available database fails over. After [15 minutes](/docs/operations/high-availability/#what-geass-does-after-fifteen-minutes), a database with one instance starts on another server, and Geass replaces a lost instance of a highly available Postgres database. See [When a node is lost](/docs/operations/high-availability/#when-a-node-is-lost) | The server comes back, or you connect a new server. See [Connect a server](/docs/getting-started/add-servers/) |
| Every server | Your services and databases stop. Your projects, services, and settings stay in the control plane | Connect new servers. Then restore each database from its [backup](/docs/guides/backups-and-restore/) |
| The disk of a server, or the part of that disk that the volume of a database was on | Volumes with a copy on another server continue. Databases on local storage lose their data | Restore from the [backup](/docs/guides/backups-and-restore/) of the database into a new database |

## Recover databases from a bucket

You can still find the database backups in these cases:

- You move to a new cluster, and you have only the bucket that holds your database backups.
- You lost the servers that ran the databases.

The backups of each database are in a folder with the name of its project. **Beside them Geass keeps a small record of what they are copies of**: the engine, the version, the size, and the name of the database. The record holds nothing secret. An archive writes the record a few minutes after a cluster runs this release. Backups from before that time have no record until the cluster that made them runs this release.

To recover the databases, do these steps:

1. On the new cluster, open **Settings** → **Usage**, and select **Recover databases from a bucket**.
2. Enter the bucket, its region, and the AWS key that Geass used for backups. Geass uses that key to make a restricted user for the bucket, as it does for every project.

Geass then does these things:

- It finds the record of each database, and finds the restore points of the database from the contents of the bucket.
- It makes a project again for each project that this cluster does not have. The project gets the name that the backups use, and a cloud connection to the bucket.
- It makes a record of the backups of each database. That record then appears in **Settings**, **Backups** of that project, and you restore it as usual.

Geass changes nothing in the bucket and starts nothing. It lists what it left out, and why. Geass leaves out backups from before records were written, and backups whose record is from a newer release than yours.

Geass offers the records that it makes for 30 days. **When they expire, only the records go: Geass never deletes the data in a bucket it found,** because the cluster that made the data might still be alive.

## Disk failures

When a disk fails, the cluster tells you with the **Storage failing** [alert](/docs/guides/alerts/). Alerts need the monitoring add-on. The alerts are:

| Sent when | Means | After |
| --- | --- | --- |
| The disk of a node has become **read-only** | The system does this to a disk that fails, or to a filesystem that is corrupted. Everything that writes to it fails | 2 minutes |
| A volume has **lost a copy** and has not got it back | The volume still works, but one more loss loses the data | 30 minutes |
| A volume has **lost every copy** | Everything that uses the volume is down | 5 minutes |

A disk can fail without any of these signs. For example, if nothing has read a few bad sectors yet, nothing that Geass watches sees them. Replicated storage and backups protect against this failure. Detection does not.

## Limits

- Redis has no backup, and Geass does not back up the object storage server of the cluster.
- Geass replaces an instance of a highly available Postgres database when its server was lost, or when its volume has no copy left. Sometimes the volume of an instance is healthy but empty, because somebody removed its data from a disk that is still there. That instance continues to crash. Longhorn makes a new empty copy, and nothing can tell that instance from a database that is slow to start. To replace that instance, restore the database from a backup into a new database.
- Geass makes a new machine only for a server that it created at a cloud, and only in the cases that [Node pools](/docs/guides/node-pools/#safety) lists. For a server that you connected over SSH, the replacement starts when you connect the new server.

## Related

- [High availability](/docs/operations/high-availability/)
- [Backups and restore](/docs/guides/backups-and-restore/)
- [Alerts](/docs/guides/alerts/)
- [Storage and volumes](/docs/guides/storage/)
