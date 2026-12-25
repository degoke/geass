// The audit log: who changed what in an organization. It is one table in geass-auth's PostgreSQL, which customers and
// their servers cannot reach. Dashboards and the console add records and read them with their organization's credential
// (keyCaller in server.js), and geass-auth adds its own: sign-ins, people, and roles. Nothing changes a record, and only
// prune deletes one.
import { AsyncLocalStorage } from "node:async_hooks";
import { randomBytes } from "node:crypto";
import { isIP } from "node:net";
import { createAuthMiddleware } from "better-auth/api";

export const RETENTION_DAYS = 90;
// MAX_RECORDS bounds one organization's log. The oldest records go first, and a record says how many went.
export const MAX_RECORDS = 50_000;
const PRUNE_EVERY_MS = 60 * 60 * 1000;
const PAGE = 100;
const MAX_PAGE = 1000;
const MAX_BATCH = 200;
// FAILED_SIGN_INS is how many failed sign-ins an organization's log takes one by one in an hour. Anyone who knows a
// member's email can make one, so the rest are counted in one record and cannot push older records out.
const FAILED_SIGN_INS = 10;
const FAILED_SIGN_INS_MS = 60 * 60 * 1000;

const RESULTS = ["succeeded", "failed", "refused"];
const ACTOR_TYPES = ["user", "token", "system"];

// One replica at a time makes the table. Statements that are sent together run in one transaction, which holds the lock.
const SCHEMA = `
select pg_advisory_xact_lock(hashtext('geass-audit-schema'));
create table if not exists geass_audit (
  id text primary key,
  organization_id text not null,
  at timestamptz not null,
  stored_at timestamptz not null default now(),
  actor_type text not null, actor_id text not null, actor text not null,
  channel text not null, action text not null,
  target_kind text not null, target text not null, project text not null, environment text not null,
  result text not null, status integer not null, source_ip text not null,
  fields text[] not null, detail text not null
);
create index if not exists geass_audit_newest on geass_audit (organization_id, at desc, id desc);
create index if not exists geass_audit_age on geass_audit (at);
create or replace function geass_audit_append_only() returns trigger language plpgsql as $$
begin
  if tg_op = 'DELETE' and current_setting('geass.audit_prune', true) = 'on' then return old; end if;
  raise exception 'audit records cannot be changed';
end $$;
create or replace trigger geass_audit_keep before update or delete on geass_audit for each row execute function geass_audit_append_only();
create or replace trigger geass_audit_keep_all before truncate on geass_audit for each statement execute function geass_audit_append_only();
`;

const text = (value, most) => (typeof value === "string" ? value.replace(/[\u0000-\u001f\u007f]/g, " ").slice(0, most) : "");

// clean is a record as the table keeps it, or null when it is none. Only these fields are read, so nothing else that a
// caller sends is stored.
function clean(given) {
  const at = new Date(given?.time ?? NaN);
  if (Number.isNaN(at.getTime()) || !text(given.id, 64) || !text(given.action, 100)) return null;
  if (!RESULTS.includes(given.result) || !ACTOR_TYPES.includes(given.actorType)) return null;
  // A clock that is ahead must not keep a record past its time.
  const time = at.getTime() > Date.now() + 60_000 ? new Date() : at;
  return [
    text(given.id, 64), time, given.actorType, text(given.actorId, 200), text(given.actor, 320),
    text(given.channel, 20), text(given.action, 100), text(given.targetKind, 60), text(given.target, 320), text(given.project, 200),
    text(given.environment, 100), given.result, Number.isInteger(given.status) ? given.status : 0,
    isIP(given.sourceIp ?? "") ? given.sourceIp : "",
    (Array.isArray(given.fields) ? given.fields : []).slice(0, 100).map((name) => text(name, 64)).filter(Boolean), text(given.detail, 200),
  ];
}

async function insert(db, organizationId, rows) {
  if (!rows.length) return;
  const values = [];
  const tuples = rows.map((row) => `(${[organizationId, ...row].map((value) => `$${values.push(value)}`).join(", ")})`);
  await db.query(
    `insert into geass_audit (organization_id, id, at, actor_type, actor_id, actor, channel, action, target_kind, target, project,
      environment, result, status, source_ip, fields, detail) values ${tuples.join(", ")} on conflict (id) do nothing`,
    values,
  );
}

const view = (row) => ({
  id: row.id, time: row.at.toISOString(), actorType: row.actor_type, actorId: row.actor_id, actor: row.actor, channel: row.channel,
  action: row.action, targetKind: row.target_kind, target: row.target, project: row.project, environment: row.environment,
  result: row.result, status: row.status, sourceIp: row.source_ip, fields: row.fields, detail: row.detail,
});

const cursorOf = (row) => Buffer.from(JSON.stringify([row.precise, row.id])).toString("base64url");

/** readCursor is the place a page starts after, or null when the text is no cursor. */
function readCursor(cursor) {
  try {
    const [at, id] = JSON.parse(Buffer.from(cursor, "base64url").toString());
    if (typeof at === "string" && /^[\d :.+-]{10,40}$/.test(at) && typeof id === "string" && id.length <= 64) return [at, id];
  } catch { /* not a cursor */ }
  return null;
}

const like = (value) => `%${value.replace(/[\\%_]/g, "\\$&")}%`;

/** makeAudit is the audit log in the database of pool. */
export async function makeAudit(pool, { retentionDays = RETENTION_DAYS, maxRecords = MAX_RECORDS, failedSignInsMs = FAILED_SIGN_INS_MS } = {}) {
  await pool.query(SCHEMA);
  const failedSignIns = new Map();
  const audit = {
    // tooManyFailedSignIns counts a failed sign-in, and says whether it is one that only the count keeps.
    tooManyFailedSignIns(organizationId) {
      let seen = failedSignIns.get(organizationId);
      if (!seen) {
        failedSignIns.set(organizationId, (seen = { count: 0 }));
        setTimeout(() => {
          failedSignIns.delete(organizationId);
          const more = seen.count - FAILED_SIGN_INS;
          if (more <= 0) return;
          store(audit, {
            organizationId, actorType: "system", actor: "Geass", channel: "", action: "auth.sign-in.failures-repeated", status: 400,
            detail: `${more} more failed sign-ins in one hour`,
          });
        }, failedSignInsMs).unref();
      }
      return ++seen.count > FAILED_SIGN_INS;
    },

    async append(organizationId, records) {
      const rows = records.map(clean);
      if (rows.includes(null)) return false;
      await insert(pool, organizationId, rows);
      return true;
    },

    // list is a page of an organization's records, newest first. cursor is null after the last.
    async list(organizationId, { from, to, actor, action, project, result, cursor, limit } = {}) {
      const values = [organizationId];
      const where = ["organization_id = $1"];
      const add = (condition, ...given) => where.push(condition.replace(/\?/g, () => `$${values.push(given.shift())}`));
      for (const [value, condition] of [[from, "at >= ?"], [to, "at < ?"]]) {
        if (!value) continue;
        const at = new Date(value);
        if (Number.isNaN(at.getTime())) return null;
        add(condition, at);
      }
      if (actor) add("(actor ilike ? or actor_id = ?)", like(String(actor)), String(actor));
      if (action) add("(action = ? or starts_with(action, ?))", String(action), `${action}.`);
      if (project) add("project = ?", String(project));
      if (result) add("result = ?", String(result));
      if (cursor) {
        const after = readCursor(String(cursor));
        if (!after) return null;
        add("(at, id) < (?::timestamptz, ?)", ...after);
      }
      const most = Math.min(Math.max(Number.isInteger(limit) ? limit : PAGE, 1), MAX_PAGE);
      const { rows } = await pool.query(
        `select *, at::text as precise from geass_audit where ${where.join(" and ")} order by at desc, id desc limit ${most + 1}`, values,
      );
      const more = rows.length > most;
      const page = rows.slice(0, most);
      return { records: page.map(view), cursor: more ? cursorOf(page.at(-1)) : null };
    },

    // prune deletes what is past its time, and what is over an organization's limit. One replica does it at a time.
    async prune() {
      const client = await pool.connect();
      try {
        await client.query("begin");
        const { rows: [lock] } = await client.query("select pg_try_advisory_xact_lock(hashtext('geass-audit-prune')) as mine");
        if (lock.mine) {
          await client.query("set local geass.audit_prune = 'on'");
          const old = await client.query("delete from geass_audit where at < now() - make_interval(days => $1)", [retentionDays]);
          if (old.rowCount) console.log(`geass-auth: deleted ${old.rowCount} audit records older than ${retentionDays} days`);
          const { rows: over } = await client.query("select organization_id as id, count(*)::int as n from geass_audit group by 1 having count(*) > $1", [maxRecords]);
          for (const { id, n } of over) {
            const { rowCount } = await client.query(
              "delete from geass_audit where id in (select id from geass_audit where organization_id = $1 order by at, id limit $2)", [id, n - maxRecords + 1],
            );
            await insert(client, id, [clean({
              id: randomBytes(16).toString("hex"), time: new Date().toISOString(), actorType: "system", actor: "Geass", action: "audit.trimmed",
              result: "succeeded", detail: `${rowCount} oldest records were deleted: the log was over ${maxRecords} records`,
            })]);
            console.error(`geass-auth: the audit log of ${id} was over ${maxRecords} records. Deleted the oldest ${rowCount}`);
          }
        }
        await client.query("commit");
      } catch (error) {
        await client.query("rollback").catch(() => {});
        throw error;
      } finally {
        client.release();
      }
    },

    // keepPruned prunes now and then every hour, until the timer is cleared.
    keepPruned() {
      const run = () => audit.prune().catch((error) => console.error("geass-auth: could not delete old audit records", error));
      run();
      return setInterval(run, PRUNE_EVERY_MS).unref();
    },
  };
  return audit;
}

// ---- what geass-auth records itself ----

// ACTIONS are Better Auth's routes that change something, and what a record calls each. sign-in is recorded once the
// person has a session, which with two-factor sign-in is after the second code.
export const ACTIONS = {
  "/callback/:id": "auth.sign-in",
  "/sign-in/email-otp": "auth.sign-in",
  "/passkey/verify-authentication": "auth.sign-in",
  "/two-factor/verify-totp": "auth.sign-in",
  "/two-factor/verify-otp": "auth.sign-in",
  "/two-factor/verify-backup-code": "auth.sign-in",
  "/sign-out": "auth.sign-out",
  "/revoke-session": "auth.sessions.revoke",
  "/revoke-sessions": "auth.sessions.revoke",
  "/revoke-other-sessions": "auth.sessions.revoke",
  "/device/approve": "auth.device.approve",
  "/device/deny": "auth.device.deny",
  "/two-factor/enable": "account.two-factor.enable",
  "/two-factor/disable": "account.two-factor.disable",
  "/two-factor/generate-backup-codes": "account.two-factor.backup-codes",
  "/two-factor/get-totp-uri": "account.two-factor.reveal",
  "/passkey/verify-registration": "account.passkeys.create",
  "/passkey/update-passkey": "account.passkeys.update",
  "/passkey/delete-passkey": "account.passkeys.delete",
  "/update-user": "account.update",
  "/update-session": "account.session.update",
  "/change-email": "account.email.update",
  "/delete-user": "account.delete",
  "/link-social": "account.links.create",
  "/unlink-account": "account.links.delete",
  "/get-access-token": "account.links.reveal",
  "/refresh-token": "account.links.reveal",
  "/organization/create": "organization.create",
  "/organization/update": "organization.update",
  "/organization/set-active": "organization.open",
  "/organization/invite-member": "members.invite",
  "/organization/cancel-invitation": "members.invitations.cancel",
  "/organization/accept-invitation": "members.invitations.accept",
  "/organization/reject-invitation": "members.invitations.reject",
  "/organization/remove-member": "members.remove",
  "/organization/update-member-role": "members.role",
  "/organization/leave": "members.leave",
  "/api-key/create": "tokens.create",
  "/api-key/update": "tokens.update",
  "/api-key/delete": "tokens.revoke",
  "/oauth2/consent": "auth.consent",
  "/oauth2/update-consent": "auth.consent",
  "/oauth2/delete-consent": "auth.consent",
  "/oauth2/revoke": "auth.tokens.revoke",
  "/oauth2/end-session": "auth.sign-out",
  "/oauth2/end-session/confirm": "auth.sign-out",
};

// NOT_RECORDED are the other routes that take a POST, which change nothing that an organization has, or which the end of
// a flow above records.
export const NOT_RECORDED = new Set([
  "/sign-in/social", "/get-session", "/email-otp/send-verification-otp", "/two-factor/send-otp", "/verify-password",
  "/organization/check-slug", "/organization/has-permission", "/device/code", "/device/token", "/oauth2/authorize", "/oauth2/continue",
  "/oauth2/token", "/oauth2/introspect", "/oauth2/userinfo", "/oauth2/public-client-prelogin", "/delete-user/callback",
]);

const running = new AsyncLocalStorage();

/** auditPlugin notes what a request did, for recordAuth. It comes last, after the plugins that may take a session back. */
export const auditPlugin = () => ({
  id: "geass-audit",
  hooks: {
    after: [{
      matcher: () => running.getStore() !== undefined,
      handler: createAuthMiddleware(async (ctx) => {
        const noted = running.getStore();
        const { newSession, returned } = ctx.context;
        noted.path = ctx.path;
        noted.newSession = newSession ?? null;
        noted.body = ctx.body ?? {};
        noted.returned = returned && typeof returned === "object" && !(returned instanceof Error) ? returned : {};
      }),
    }],
  },
});

const actionOf = (path) => ACTIONS[path] ?? (path.startsWith("/callback/") ? ACTIONS["/callback/:id"] : undefined);

const memberEmail = `select u.id, u.email from "member" m join "user" u on u.id = m."userId" where m."organizationId" = $1 and (m.id = $2 or lower(u.email) = lower($2))`;

/**
 * recordAuth handles a request to Better Auth and records it when it changes something. The record is written after the
 * answer, and a failure to write it goes to the log and not to the person.
 */
export async function recordAuth({ audit, auth, pool, basePath }, req, res, handle) {
  const path = new URL(req.url, "http://geass-auth").pathname.slice(basePath.length).replace(/\/+$/, "");
  let action = actionOf(path);
  // Better Auth answers an address it does not know with 404. A route that ACTIONS and NOT_RECORDED both miss is recorded.
  if (!action && req.method !== "GET" && !NOT_RECORDED.has(path)) action = "auth.other";
  if (!action || (req.method === "GET" && !path.startsWith("/callback/"))) return handle(req, res);
  const time = new Date();
  const headers = new Headers({ cookie: req.headers.cookie ?? "" });
  // The session is read first, because signing out deletes it.
  const before = await auth.api.getSession({ headers }).catch(() => null);
  const noted = {};
  await running.run(noted, () => handle(req, res));
  if (res.statusCode === 404 && !noted.path) return;
  try {
    const record = await describe({ pool, action, before, noted, status: res.statusCode });
    if (!record) return;
    record.time = time;
    record.sourceIp = visitor(req);
    if (record.action === "auth.sign-in" && record.status >= 400 && audit.tooManyFailedSignIns(record.organizationId)) {
      return console.error("geass-auth: too many failed sign-ins to record one by one", JSON.stringify(record));
    }
    await store(audit, record);
  } catch (error) {
    console.error("geass-auth: could not make an audit record", action, error.message);
  }
}

/** recordPage handles a request of a signed-in person to one of geass-auth's own routes, and records it. */
export async function recordPage({ audit, auth }, action, req, res, handle) {
  const session = await auth.api.getSession({ headers: new Headers({ cookie: req.headers.cookie ?? "" }) }).catch(() => null);
  await handle();
  const organizationId = session?.session?.activeOrganizationId;
  if (organizationId) await store(audit, { organizationId, ...actorOf(session.user), action, status: res.statusCode, sourceIp: visitor(req) });
}

// store writes one record of geass-auth's own, or puts it in the log.
async function store(audit, { organizationId, time = new Date(), ...record }) {
  const full = {
    id: randomBytes(16).toString("hex"), time: time.toISOString(), actorType: "user", channel: "dashboard", ...record,
    result: record.status === 403 ? "refused" : record.status >= 400 ? "failed" : "succeeded",
  };
  try {
    if (!(await audit.append(organizationId, [full]))) throw new Error("the record is not valid");
  } catch (error) {
    console.error("geass-auth: could not store an audit record", error.message, JSON.stringify({ organizationId, ...full }));
  }
}

// visitor is the address the console put in X-Forwarded-For, the only one there. The console sets it on every request that
// it forwards, and the network policy lets no one else but dashboards reach geass-auth.
function visitor(req) {
  const forwarded = req.headers["x-forwarded-for"];
  if (typeof forwarded === "string" && isIP(forwarded.trim())) return forwarded.trim();
  return (req.socket.remoteAddress ?? "").replace(/^::ffff:/, "");
}

// describe says whose log a request is in, and what it did. null is a request that is in no one's log: one without a
// person or an organization, and a sign-in that still needs its second code.
async function describe({ pool, action, before, noted, status }) {
  const { body = {}, returned = {}, newSession } = noted;
  let user = before?.user ?? newSession?.user;
  let organizationId = before?.session?.activeOrganizationId;
  if (action === "auth.sign-in") {
    // The setup of two-factor sign-in checks a code too, for a person who is signed in.
    if (before && noted.path?.startsWith("/two-factor/")) return { organizationId, ...actorOf(before.user), action: "account.two-factor.verify", status };
    if (newSession) {
      user = newSession.user;
      organizationId = newSession.session.activeOrganizationId;
    } else {
      if (status < 400 || typeof body.email !== "string") return null;
      // The account that someone tried to sign in to, in the organization where the sign-in would have opened.
      const { rows } = await pool.query(
        `select u.id, u.email, m."organizationId" from "user" u join "member" m on m."userId" = u.id where u.email = $1 order by m."createdAt" limit 1`,
        [body.email.trim().toLowerCase()],
      );
      if (!rows[0]) return null;
      user = rows[0];
      organizationId = rows[0].organizationId;
    }
  }
  if (!user) return null;

  // An organization that the request names counts once the request succeeded, or when the person belongs to it, so that
  // no one writes in the log of an organization they are not in.
  const named = returned.invitation?.organizationId ?? returned.member?.organizationId ?? body.organizationId ??
    (action === "organization.create" || action === "organization.open" ? returned.id : undefined);
  if (typeof named === "string" && named && named !== organizationId) {
    const { rows } = await pool.query('select 1 from "member" where "organizationId" = $1 and "userId" = $2', [named, user.id]);
    if (rows.length || status < 400) organizationId = named;
  }
  if (!organizationId) return null;

  const record = { organizationId, ...actorOf(user), action, status };
  if (action === "members.invite") {
    Object.assign(record, { targetKind: "members", target: email(body.email), detail: roleOf(body.role) });
  } else if (action === "members.role" || action === "members.remove") {
    let target = returned.member?.user?.email ?? returned.user?.email;
    if (!target) {
      const id = String(body.memberId ?? body.memberIdOrEmail ?? "");
      const { rows } = await pool.query(memberEmail, [organizationId, id]);
      target = rows[0]?.email;
      if (!target && returned.member?.userId) {
        target = (await pool.query('select email from "user" where id = $1', [returned.member.userId])).rows[0]?.email;
      }
    }
    Object.assign(record, { targetKind: "members", target: target ?? "" });
    if (action === "members.role") record.detail = roleOf(body.role);
  } else if (action.startsWith("members.invitations.")) {
    Object.assign(record, { targetKind: "members", target: email(returned.invitation?.email ?? returned.email) });
  }
  return record;
}

const actorOf = (user) => ({ actorId: user.id, actor: user.email });
const email = (value) => (typeof value === "string" && /^[^\s@]{1,64}@[^\s@]{1,255}$/.test(value) ? value : "");
const roleOf = (role) => (["owner", "admin", "member"].includes([role].flat().join()) ? `Role: ${[role].flat().join()}` : "");

// ---- the internal routes ----

/** auditRoutes are how a dashboard and the console add to the log of their organization, and read it. */
export const auditRoutes = {
  async "/internal/audit/append"(audit, organizationId, { records }) {
    if (!Array.isArray(records) || !records.length || records.length > MAX_BATCH || !(await audit.append(organizationId, records))) {
      return [400, { message: "The records are not valid" }];
    }
    return [200, { stored: records.length }];
  },
  async "/internal/audit/list"(audit, organizationId, query) {
    const page = await audit.list(organizationId, query);
    return page ? [200, page] : [400, { message: "The filter is not valid" }];
  },
};
