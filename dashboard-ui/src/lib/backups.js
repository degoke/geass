import { list, resourceName } from "@/lib/api";
import { formatRelativeTime } from "@/lib/services";

export const BACKUP_RETENTION_CHOICES = [7, 14, 30, 90];
export const DEFAULT_BACKUP_RETENTION_DAYS = 7;

const BACKED_UP_ENGINES = ["Postgres", "MySQL", "MariaDB", "SQLite"];
const SNAPSHOT_ENGINES = ["MySQL", "SQLite"];

/** Postgres, MySQL, MariaDB and SQLite databases that run inside Geass have backups; caches and external databases do not. */
export function supportsBackups(item) {
  if (!item?.spec) return false;
  if (item.spec.placement === "External") return false;
  return !item.spec.engine || BACKED_UP_ENGINES.includes(item.spec.engine);
}

/** What to say about data that Geass runs and does not back up, or "" when it is backed up or runs elsewhere. */
export function notBackedUpNote(kind, item) {
  if (item?.spec?.placement === "External") return "";
  if (kind === "databases" && item?.spec?.engine === "Redis") return "Redis is not backed up.";
  if (kind === "object-stores" && item?.spec?.engine !== "S3") return "This bucket is not backed up.";
  return "";
}

/**
 * MySQL and SQLite are backed up by a full copy every hour, so they can only be restored to when a copy was taken, and
 * so is a MariaDB database that runs as one server. Postgres archives every change, and so does a MariaDB database with
 * high availability, so those can be restored to any moment.
 */
export function isSnapshotEngine(engine, highAvailability = false) {
  if (engine === "MariaDB") return !highAvailability;
  return SNAPSHOT_ENGINES.includes(engine);
}

/** A database asks for high availability with the switch or with three or more instances. */
export function wantsHighAvailability(spec) {
  return Boolean(spec?.highAvailability) || Number(spec?.instances) >= 3;
}

export function isSnapshotDatabase(item) {
  return isSnapshotEngine(item?.spec?.engine, wantsHighAvailability(item?.spec));
}

/** Backups made before other engines had them record no engine and are Postgres. */
export function isSnapshotArchive(archive) {
  return isSnapshotEngine(archive?.spec?.source?.engine, Boolean(archive?.spec?.source?.highAvailability));
}

export function backupSpec(item) {
  const spec = item?.spec?.backup;
  return {
    enabled: Boolean(spec?.enabled),
    retentionDays: Number(spec?.retentionDays) || DEFAULT_BACKUP_RETENTION_DAYS,
  };
}

/** Retention choices, plus the current value when it is not one of the usual ones. */
export function retentionOptions(current) {
  const days = Number(current);
  if (days > 0 && !BACKUP_RETENTION_CHOICES.includes(days)) {
    return [...BACKUP_RETENTION_CHOICES, days].sort((a, b) => a - b);
  }
  return BACKUP_RETENTION_CHOICES;
}

export function retentionLabel(days) {
  return `${days} ${days === 1 ? "day" : "days"}`;
}

/** A short warning for a Postgres database that is not protected, or "" when there is nothing to say. */
export function backupWarning(item) {
  if (!supportsBackups(item)) return "";
  if (!backupSpec(item).enabled) return "Not backed up";
  const state = item.status?.backup?.state;
  if (state === "NeedsStorage") return "Not backed up";
  if (state === "AtRisk") return "Backups at risk";
  return "";
}

/** Badge text and tone for a database's backup state. */
export function backupStateBadge(state) {
  switch (state) {
    case "Protected":
      return { label: "Protected", tone: "success" };
    case "AtRisk":
      return { label: "At risk", tone: "warning" };
    case "NeedsStorage":
      return { label: "Needs storage", tone: "warning" };
    case "Starting":
      return { label: "Starting", tone: "neutral" };
    default:
      return { label: "Unknown", tone: "neutral" };
  }
}

const GB = 1024 ** 3;
const R2_HOST = /\.r2\.cloudflarestorage\.com(:\d+)?$/;

/** List price of a GB for a month, in US dollars, where it is known: standard storage on AWS and on Cloudflare R2. */
function storagePrice(storage) {
  if (!storage) return null;
  if (!storage.endpoint) return 0.023;
  return R2_HOST.test(storage.endpoint) ? 0.015 : null;
}

/** "About $1.20 a month", or "" when the size or the price is not known. */
export function backupCost(archive, storage = archive?.spec?.storage) {
  const size = archive?.status?.sizeBytes;
  const price = storagePrice(storage);
  if (size == null || price == null || !storage.bucket) return "";
  const cost = (Number(size) / GB) * price;
  return cost < 0.01 ? "Less than $0.01 a month" : `About $${cost.toFixed(2)} a month`;
}

export function projectBackupStorage(data, projectName) {
  const project = list(data, "projects").find((item) => resourceName(item) === projectName);
  return project?.spec?.backupStorage || null;
}

function archiveTime(value) {
  const stamp = value ? new Date(value).getTime() : NaN;
  return Number.isNaN(stamp) ? 0 : stamp;
}

/**
 * The backups that belong to a database. While backups are on, its status names them. After they
 * are turned off the backups are kept for a while, and are found by matching the database.
 */
export function archiveForDatabase(data, item) {
  const archives = list(data, "backupArchives");
  const named = item?.status?.backup?.archive;
  if (named) {
    const found = archives.find((entry) => resourceName(entry) === named);
    if (found) return found;
  }
  const name = resourceName(item);
  const uid = item?.metadata?.uid;
  return archives
    .filter((entry) => entry.spec?.database === name && entry.spec?.project === item?.spec?.project)
    .filter((entry) => !uid || !entry.spec?.databaseUID || entry.spec.databaseUID === uid)
    .filter((entry) => !entry.spec?.deleteAfter || archiveTime(entry.spec.deleteAfter) > Date.now())
    .sort((a, b) => archiveTime(b.status?.lastBackupTime) - archiveTime(a.status?.lastBackupTime))[0] || null;
}

/** Backups of databases that no longer exist and can still be restored. */
export function deletedDatabaseArchives(data, projectName) {
  const databases = new Set(list(data, "databases").map((item) => resourceName(item)));
  return list(data, "backupArchives")
    .filter((entry) => entry.spec?.project === projectName)
    .filter((entry) => entry.spec?.deleteAfter && archiveTime(entry.spec.deleteAfter) > Date.now())
    .filter((entry) => !databases.has(entry.spec?.database))
    .sort((a, b) => archiveTime(b.spec?.deleteAfter) - archiveTime(a.spec?.deleteAfter));
}

/** True once a project has used backups, so the empty "deleted databases" note makes sense. */
export function projectHasBackupHistory(data, projectName) {
  if (projectBackupStorage(data, projectName)) return true;
  return list(data, "backupArchives").some((entry) => entry.spec?.project === projectName);
}

export function archiveDisplayName(archive) {
  return archive?.metadata?.annotations?.["geass.dev/display-name"]?.trim() || archive?.spec?.database || resourceName(archive);
}

export function parseTime(value) {
  const date = value ? new Date(value) : null;
  return date && !Number.isNaN(date.getTime()) ? date : null;
}

export function formatDateTime(value) {
  const date = parseTime(value);
  if (!date) return "";
  return date.toLocaleString(undefined, { dateStyle: "medium", timeStyle: "short" });
}

/** "Oct 4, 2026, 3:04 PM (2 hours ago)" */
export function formatWhen(value) {
  const absolute = formatDateTime(value);
  if (!absolute) return "";
  const relative = formatRelativeTime(value);
  return relative ? `${absolute} (${relative})` : absolute;
}

/** Local "YYYY-MM-DDTHH:mm" value for a datetime-local input. */
export function toLocalInputValue(date) {
  const pad = (n) => String(n).padStart(2, "0");
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}T${pad(date.getHours())}:${pad(date.getMinutes())}`;
}

/** Earliest and latest moments a database can be restored to, or null when it has no window. */
export function recoveryWindow(archive) {
  const start = parseTime(archive?.status?.recoveryWindowStart);
  const end = parseTime(archive?.status?.recoveryWindowEnd);
  if (!start || !end || end <= start) return null;
  return { start, end };
}

export function restorePoints(archive) {
  return archive?.status?.restorePoints || [];
}

/** Whether an archive has anything to restore from. */
export function canRestoreFrom(archive) {
  return Boolean(archive) && (restorePoints(archive).length > 0 || Boolean(archive.status?.lastBackupTime));
}

/** What deleting a database does to its data, depending on whether it is backed up. */
export function deleteBackupNote(item) {
  const state = backupSpec(item).enabled ? item.status?.backup?.state : "";
  if (state === "Protected" || state === "Starting") {
    return "Geass takes a final backup first and keeps it for 7 days (Project settings → Backups).";
  }
  if (state === "AtRisk") {
    return "Backups of this database do not work now. Deleting it can permanently destroy its newest data.";
  }
  return "This database has no backups. Deleting it permanently destroys its data.";
}
