import { createServer as createHTTPServer } from "node:http";
import { createServer as createHTTPSServer } from "node:https";
import { createHmac, timingSafeEqual } from "node:crypto";
import pg from "pg";
import { toNodeHandler } from "better-auth/node";
import { getMigrations } from "better-auth/db/migration";
import { DEVICE_CODE_GRANT_TYPE } from "@better-auth/oauth-provider";
import { makeAuth, socialFrom, BASE_PATH, KEY_CONFIGS } from "./auth.js";
import { makeMailer } from "./mail.js";
import { accountOf, assumeRole, awsFrom, enableRegion, externalIdFor, isOptInRegion, isRoleARN, launchURL, regionStatus, roleTemplate } from "./aws.js";
import { auditRoutes, makeAudit, recordAuth, recordPage } from "./audit.js";
import { appJS, assets, fonts, page, pageCSP, pageNames } from "./pages.js";

function required(name) {
  const value = process.env[name];
  if (!value) throw new Error(`geass-auth: set ${name}`);
  return value;
}

/** makeServer is geass-auth's HTTP server: Better Auth, its pages, and the internal API the console calls. */
export async function makeServer(env = process.env, { mailer: given, audit: auditOptions } = {}) {
  const baseURL = required("BASE_URL").replace(/\/$/, "");
  const internalToken = required("INTERNAL_TOKEN");
  const pool = new pg.Pool({ connectionString: required("DATABASE_URL") });
  // People sign in with a code by email, so geass-auth does not start without a way to send it. Tests pass their own.
  const mailer = given ?? makeMailer(env);
  if (!mailer) throw new Error("geass-auth: set SMTP_HOST and MAIL_FROM. People sign in with a code by email");
  const social = socialFrom(env);
  const aws = awsFrom(env);
  const auth = makeAuth({ baseURL, secret: required("BETTER_AUTH_SECRET"), pool, mailer, social });
  const { runMigrations } = await getMigrations(auth.options);
  await runMigrations();
  const handleAuth = toNodeHandler(auth);
  const audit = await makeAudit(pool, auditOptions);
  const pruning = audit.keepPruned();

  // TLS_CERT and TLS_KEY, which the installer makes, keep cookies and the internal token off the pod network.
  const tls = env.TLS_CERT && env.TLS_KEY ? { cert: env.TLS_CERT, key: env.TLS_KEY } : null;
  const createServer = tls ? (handler) => createHTTPSServer(tls, handler) : createHTTPServer;
  const server = createServer(async (req, res) => {
    const url = new URL(req.url, "http://geass-auth");
    try {
      if (url.pathname === "/healthz") return send(res, 200, "text/plain", "ok");
      if (url.pathname.startsWith(BASE_PATH + "/")) return await recordAuth({ audit, auth, pool, basePath: BASE_PATH }, req, res, handleAuth);
      // A path with encoded dots or backslashes is refused, so that no public path normalizes into the internal API.
      if (/%2e|%5c|\\/i.test(req.url)) return send(res, 400, "text/plain", "Bad request");
      if (req.url.startsWith("/internal/") && req.method === "POST") {
        // The console's proxy removes this header from every request it forwards from the internet.
        if (req.headers["x-geass-internal"] !== "1") return send(res, 404, "text/plain", "Not found");
        if (req.url === "/internal/cli-client") return await cliClient(req, res, auth, pool, internalToken, new URL(baseURL).origin);
        if (req.url === "/internal/members/role") return await memberRole(req, res, auth, pool, internalToken);
        if (req.url === "/internal/api-keys/organization") return await keyOrganization(req, res, auth, pool, internalToken);
        if (req.url === "/internal/customers") return await customers(req, res, pool, internalToken);
        if (req.url === "/internal/organizations/slug") return await organizationSlug(req, res, pool, internalToken);
        if (req.url === "/internal/organizations/delete") return await deleteOrganization(req, res, auth, pool, internalToken);
        if (req.url === "/internal/aws/assume-role") return await awsAssumeRole(req, res, aws, internalToken);
        const audits = auditRoutes[req.url];
        if (audits) {
          const organizationId = keyCaller(req, internalToken);
          if (!organizationId) return send(res, 401, "text/plain", "Unauthorized");
          const [status, answer] = await audits(audit, organizationId, await readJSON(req, 1024 * 1024));
          return send(res, status, "application/json", JSON.stringify(answer));
        }
        const keys = keyRoutes[req.url];
        if (keys) return await keys(req, res, auth, pool, internalToken);
        return send(res, 404, "text/plain", "Not found");
      }
      if (url.pathname === "/auth/aws/setup" && req.method === "GET") return await awsSetup(req, res, auth, pool, aws, internalToken);
      if (url.pathname === "/auth/aws/check" && req.method === "POST") {
        return await recordPage({ audit, auth }, "organization.aws.check", req, res, () => awsCheck(req, res, auth, pool, aws, internalToken, baseURL));
      }
      if (url.pathname === "/auth/aws/geass-role.yaml") return send(res, 200, "text/yaml; charset=utf-8", roleTemplate);
      if (url.pathname === "/auth/assets/app.js") return send(res, 200, "text/javascript; charset=utf-8", appJS);
      if (Object.hasOwn(assets, url.pathname)) return send(res, 200, "text/javascript; charset=utf-8", assets[url.pathname]);
      if (Object.hasOwn(fonts, url.pathname)) {
        res.setHeader("Cache-Control", "public, max-age=604800");
        return send(res, 200, "font/woff2", fonts[url.pathname]);
      }
      const name = url.pathname.slice("/auth/".length);
      if (url.pathname.startsWith("/auth/") && pageNames.includes(name)) {
        res.setHeader("Content-Security-Policy", pageCSP);
        res.setHeader("Cache-Control", "no-store");
        return send(res, 200, "text/html; charset=utf-8", page(name, { social: Object.keys(social) }));
      }
      send(res, 404, "text/plain", "Not found");
    } catch (error) {
      console.error("geass-auth: request failed", url.pathname, error);
      if (!res.headersSent) send(res, 500, "text/plain", "Something went wrong");
    }
  });
  server.on("close", () => {
    clearInterval(pruning);
    pool.end();
  });
  return { server, auth, pool, audit };
}

function send(res, status, type, body) {
  res.writeHead(status, { "Content-Type": type, "X-Content-Type-Options": "nosniff" });
  res.end(body);
}

function authorized(req, token) {
  const given = Buffer.from(req.headers.authorization ?? "");
  const want = Buffer.from("Bearer " + token);
  return given.length === want.length && timingSafeEqual(given, want);
}

async function readJSON(req, most = 64 * 1024) {
  let body = "";
  for await (const chunk of req) {
    body += chunk;
    if (body.length > most) throw new Error("body too large");
  }
  return JSON.parse(body || "{}");
}

// customers lists every organization with its owner, for the Customers page of the management server's dashboard.
async function customers(req, res, pool, token) {
  if (!authorized(req, token)) return send(res, 401, "text/plain", "Unauthorized");
  const { rows } = await pool.query(`
    select o.id, o.name, o."createdAt", owner.name as "ownerName", owner.email as "ownerEmail",
      (select count(*)::int from "member" m where m."organizationId" = o.id) as people
    from "organization" o
    left join lateral (
      select u.name, u.email from "member" m join "user" u on u.id = m."userId"
      where m."organizationId" = o.id and 'owner' = any(string_to_array(m.role, ','))
      order by m."createdAt" limit 1
    ) owner on true
    order by o."createdAt"`);
  send(res, 200, "application/json", JSON.stringify({ customers: rows }));
}

// cliClient is the command line's public client, one for all organizations, with access tokens for the console. Better
// Auth makes a client only for a session, so the console forwards the cookie of whoever is signed in. A client already
// made is used as it is.
async function cliClient(req, res, auth, pool, token, origin) {
  if (!authorized(req, token)) return send(res, 401, "text/plain", "Unauthorized");
  const found = await pool.query(`select "clientId" from "oauthClient" where metadata::jsonb ->> 'purpose' = 'cli' order by "createdAt" limit 1`);
  if (found.rows[0]) return send(res, 200, "application/json", JSON.stringify({ clientId: found.rows[0].clientId, resource: origin }));
  const headers = new Headers({ cookie: req.headers["x-session-cookie"] ?? "" });
  const session = await auth.api.getSession({ headers });
  if (!session) return send(res, 401, "text/plain", "Not signed in");
  const resources = await pool.query('select 1 from "oauthResource" where identifier = $1', [origin]);
  if (!resources.rows[0]) await auth.api.adminCreateOAuthResource({ headers, body: { identifier: origin, name: "Geass" } });
  const cli = await auth.api.adminCreateOAuthClient({
    headers,
    body: {
      client_name: "Geass command line",
      token_endpoint_auth_method: "none",
      grant_types: [DEVICE_CODE_GRANT_TYPE, "refresh_token"],
      scope: "openid email profile offline_access",
      skip_consent: true,
      resources: [origin],
      metadata: { purpose: "cli" },
    },
  });
  send(res, 200, "application/json", JSON.stringify({ clientId: cli.client_id, resource: origin }));
}

// memberRole is a person's role in an organization, or in their first one when none is named, for the console to
// check a command line's request.
async function memberRole(req, res, auth, pool, token) {
  if (!authorized(req, token)) return send(res, 401, "text/plain", "Unauthorized");
  const { userId, organizationId } = await readJSON(req);
  const { rows } = await pool.query(
    'select "organizationId", role from "member" where "userId" = $1 and ($2::text = \'\' or "organizationId" = $2) order by "createdAt" limit 1',
    [String(userId ?? ""), String(organizationId ?? "")],
  );
  if (!rows[0]) return send(res, 404, "text/plain", "Not a member");
  send(res, 200, "application/json", JSON.stringify({ organizationId: rows[0].organizationId, role: rows[0].role }));
}

// keyOrganization is the organization of a valid API key, for the console to send the request to its cluster.
async function keyOrganization(req, res, auth, pool, token) {
  if (!authorized(req, token)) return send(res, 401, "text/plain", "Unauthorized");
  const { key } = await readJSON(req);
  const configId = typeof key === "string" ? KEY_CONFIGS[key.slice(0, 4)] : undefined;
  if (!configId) return send(res, 404, "text/plain", "Not found");
  const result = await auth.api.verifyApiKey({ body: { key, configId } });
  if (!result.valid || !result.key?.referenceId) return send(res, 404, "text/plain", "Not found");
  send(res, 200, "application/json", JSON.stringify({ organizationId: result.key.referenceId }));
}

async function organizationSlug(req, res, pool, token) {
  if (!authorized(req, token)) return send(res, 401, "text/plain", "Unauthorized");
  const { organizationId } = await readJSON(req);
  const { rows } = await pool.query("select slug from organization where id = $1", [String(organizationId ?? "")]);
  if (!rows.length) return send(res, 404, "text/plain", "Not found");
  send(res, 200, "application/json", JSON.stringify({ slug: rows[0].slug }));
}

// deleteOrganization deletes an organization, as its owner, after the console deleted its cluster: its dashboard's
// clients and resource, its API keys, and then the organization, its members, and invitations through Better Auth.
// The owner confirms with the organization's name.
async function deleteOrganization(req, res, auth, pool, token) {
  if (!authorized(req, token)) return send(res, 401, "text/plain", "Unauthorized");
  const { organizationId, confirmName } = await readJSON(req);
  const headers = new Headers({ cookie: req.headers["x-session-cookie"] ?? "" });
  const session = await auth.api.getSession({ headers });
  if (!session) return send(res, 401, "text/plain", "Not signed in");
  const { rows } = await pool.query(
    'select m.role, o.name from "member" m join "organization" o on o.id = m."organizationId" where m."userId" = $1 and m."organizationId" = $2',
    [session.user.id, organizationId],
  );
  if (rows[0]?.role !== "owner") return send(res, 403, "text/plain", "Only an owner deletes the organization");
  if (typeof confirmName !== "string" || confirmName.trim() !== rows[0].name) {
    return send(res, 400, "application/json", JSON.stringify({ message: "Type the organization's name to confirm" }));
  }
  const client = await pool.connect();
  try {
    await client.query("begin");
    for (const table of ['"oauthClient"', '"oauthResource"']) {
      await client.query(`delete from ${table} where coalesce(metadata, '{}')::jsonb ->> 'organizationId' = $1`, [organizationId]);
    }
    await client.query('delete from "apikey" where "referenceId" = $1', [organizationId]);
    await client.query("commit");
  } catch (error) {
    await client.query("rollback");
    throw error;
  } finally {
    client.release();
  }
  await auth.api.deleteOrganization({ headers, body: { organizationId } });
  send(res, 200, "application/json", JSON.stringify({ deleted: true }));
}

// awsAssumeRole gives a customer's operator credentials for its organization's role, with the organization's external
// ID. The operator cannot name another organization's external ID, so it cannot use another customer's role.
async function awsAssumeRole(req, res, aws, token) {
  const organizationId = keyCaller(req, token);
  if (!organizationId) return send(res, 401, "text/plain", "Unauthorized");
  const fail = (status, message) => send(res, status, "application/json", JSON.stringify({ message }));
  if (!aws) return fail(503, "Geass cannot connect AWS accounts yet");
  const { roleArn } = await readJSON(req);
  if (!isRoleARN(roleArn)) return fail(400, "That is not a role ARN, such as arn:aws:iam::123456789012:role/geass-GeassRole-ABC");
  try {
    const creds = await assumeRole(aws, {
      roleArn, externalId: externalIdFor(token, organizationId), sessionName: "geass-" + organizationId.replace(/[^\w+=,.@-]/g, "").slice(0, 50),
    });
    send(res, 200, "application/json", JSON.stringify(creds));
  } catch (error) {
    if (error.code === "AccessDenied") {
      return fail(403, "Geass could not assume the role. Make the role with the Geass stack in your AWS account, and paste the role ARN from its outputs");
    }
    console.error("geass-auth: could not assume an AWS role", error.code, error.message);
    fail(502, "AWS did not answer. Try again in a minute");
  }
}

// awsAdmin is the active organization of a signed-in owner or admin, or null after it answered the request.
async function awsAdmin(req, res, auth, pool) {
  const session = await auth.api.getSession({ headers: new Headers({ cookie: req.headers.cookie ?? "" }) });
  const organizationId = session?.session?.activeOrganizationId;
  if (!organizationId) {
    send(res, 401, "application/json", JSON.stringify({ message: "Sign in first" }));
    return null;
  }
  const { rows } = await pool.query('select role from "member" where "organizationId" = $1 and "userId" = $2', [organizationId, session.user.id]);
  if (!["owner", "admin"].includes(rows[0]?.role)) {
    send(res, 403, "application/json", JSON.stringify({ message: "An owner or admin connects AWS" }));
    return null;
  }
  return organizationId;
}

const REGIONS_PAGE = "https://console.aws.amazon.com/billing/home#/account";

// awsCheck tries the role an owner or admin pasted, before Geass starts their cluster.
async function awsCheck(req, res, auth, pool, aws, token, baseURL) {
  if (req.headers.origin !== new URL(baseURL).origin) return send(res, 403, "text/plain", "Forbidden");
  const organizationId = await awsAdmin(req, res, auth, pool);
  if (!organizationId) return;
  const fail = (status, message) => send(res, status, "application/json", JSON.stringify({ message }));
  if (!aws) return fail(503, "Geass cannot connect AWS accounts yet");
  const { roleArn, region } = await readJSON(req);
  if (!isRoleARN(roleArn)) return fail(400, "That is not a role ARN, such as arn:aws:iam::123456789012:role/geass-GeassRole-ABC");
  if (region !== undefined && !/^[a-z]{2}(-[a-z]+)+-\d$/.test(region)) return fail(400, "That is not an AWS Region");
  const ok = (body) => send(res, 200, "application/json", JSON.stringify({ ok: true, ...body }));
  let credentials;
  try {
    credentials = await assumeRole(aws, { roleArn, externalId: externalIdFor(token, organizationId), sessionName: "geass-check" });
  } catch (error) {
    if (error.code === "AccessDenied") return fail(400, "Geass could not assume that role. Use the role ARN from the outputs of the Geass stack");
    console.error("geass-auth: could not check an AWS role", error.code, error.message);
    return fail(502, "AWS did not answer. Try again in a minute");
  }
  if (!isOptInRegion(region)) return ok({ region: "on" });
  try {
    let status = await regionStatus(aws, credentials, region);
    if (status === "DISABLED") {
      await enableRegion(aws, credentials, region);
      status = "ENABLING";
    }
    if (status === "DISABLING") return fail(409, `AWS is turning off ${region} in your account. Try again when it is off`);
    ok({ region: status === "ENABLING" ? "enabling" : "on" });
  } catch (error) {
    if (error.code === "AccessDeniedException") {
      return send(res, 400, "application/json", JSON.stringify({
        message: `Geass cannot turn on ${region} in your AWS account. Turn it on in AWS Regions, then try again`,
        link: REGIONS_PAGE,
      }));
    }
    if (error.code === "ConflictException") return fail(409, `AWS is turning off ${region} in your account. Try again when it is off`);
    console.error("geass-auth: could not turn on an AWS Region", region, error.code, error.message);
    fail(502, "AWS did not answer. Try again in a minute");
  }
}

// awsSetup tells an owner or admin what their AWS account needs: Geass's account, the organization's external ID, and
// the link that makes the role.
async function awsSetup(req, res, auth, pool, aws, token) {
  const organizationId = await awsAdmin(req, res, auth, pool);
  if (!organizationId) return;
  res.setHeader("Cache-Control", "no-store");
  if (!aws) return send(res, 200, "application/json", JSON.stringify({ configured: false }));
  const externalId = externalIdFor(token, organizationId);
  let accountId;
  try {
    accountId = await accountOf(aws);
  } catch (error) {
    console.error("geass-auth: could not read Geass's AWS account", error.code, error.message);
    return send(res, 502, "application/json", JSON.stringify({ message: "AWS did not answer. Try again in a minute" }));
  }
  send(res, 200, "application/json", JSON.stringify({
    configured: true, accountId, externalId, templateURL: aws.templateURL || null, launchURL: launchURL(aws.templateURL, accountId, externalId),
  }));
}

// keyCredential is what one control plane presents to the key routes. It is made from the internal token and the
// organization, so each customer's operator can act only for its own organization.
export function keyCredential(internalToken, organizationId) {
  return createHmac("sha256", internalToken).update("api-keys:" + organizationId).digest("hex");
}

// keyCaller is the organization a key route acts for, or null when the request does not prove it.
function keyCaller(req, internalToken) {
  const organizationId = req.headers["x-geass-organization"];
  if (typeof organizationId !== "string" || !organizationId) return null;
  return authorized(req, keyCredential(internalToken, organizationId)) ? organizationId : null;
}

// userIdByEmail is the account with this email, or null. Better Auth keeps emails unique and lower case.
async function userIdByEmail(pool, email) {
  if (typeof email !== "string" || !email) return null;
  const { rows } = await pool.query('select id from "user" where email = $1', [email.trim().toLowerCase()]);
  return rows[0]?.id ?? null;
}

// keyView is what the dashboard learns of a key. The key itself is never in it.
function keyView(row) {
  let metadata = row.metadata ?? {};
  if (typeof metadata === "string") {
    try { metadata = JSON.parse(metadata); } catch { metadata = {}; }
  }
  let permissions = row.permissions ?? null;
  if (typeof permissions === "string") {
    try { permissions = JSON.parse(permissions); } catch { permissions = null; }
  }
  return {
    id: row.id, name: row.name, configId: row.configId, start: row.start ?? null, metadata, permissions,
    expiresAt: row.expiresAt ?? null, createdAt: row.createdAt ?? null, lastRequest: row.lastRequest ?? null,
  };
}

const keyRoutes = {
  // verify answers whether a key works, and what it is, for a key of the caller's organization only.
  async "/internal/api-keys/verify"(req, res, auth, pool, token) {
    const organizationId = keyCaller(req, token);
    if (!organizationId) return send(res, 401, "text/plain", "Unauthorized");
    const { key } = await readJSON(req);
    const configId = typeof key === "string" ? KEY_CONFIGS[key.slice(0, 4)] : undefined;
    if (!configId) return send(res, 200, "application/json", JSON.stringify({ valid: false }));
    const result = await auth.api.verifyApiKey({ body: { key, configId } });
    if (!result.valid || result.key?.referenceId !== organizationId) return send(res, 200, "application/json", JSON.stringify({ valid: false }));
    send(res, 200, "application/json", JSON.stringify({ valid: true, key: keyView({ ...result.key, configId }) }));
  },
  async "/internal/api-keys/list"(req, res, auth, pool, token) {
    const organizationId = keyCaller(req, token);
    if (!organizationId) return send(res, 401, "text/plain", "Unauthorized");
    const { rows } = await pool.query(
      `select id, name, "configId", start, metadata, permissions, "expiresAt", "createdAt", "lastRequest" from "apikey" where "referenceId" = $1 order by "createdAt"`,
      [organizationId],
    );
    send(res, 200, "application/json", JSON.stringify({ keys: rows.map(keyView) }));
  },
  // create makes a key as the person in actorUserId, or with the email actorEmail, which is what a dashboard knows of
  // them. Better Auth checks that they may: an owner or admin of the organization.
  async "/internal/api-keys/create"(req, res, auth, pool, token) {
    const organizationId = keyCaller(req, token);
    if (!organizationId) return send(res, 401, "text/plain", "Unauthorized");
    const { configId, name, expiresInDays, metadata = {}, permissions, actorUserId: givenId, actorEmail } = await readJSON(req);
    const actorUserId = typeof givenId === "string" && givenId ? givenId : await userIdByEmail(pool, actorEmail);
    if (!Object.values(KEY_CONFIGS).includes(configId) || !actorUserId) {
      return send(res, 400, "text/plain", "configId and an actor who has an account are required");
    }
    try {
      const made = await auth.api.createApiKey({
        body: {
          configId, name, organizationId, userId: actorUserId,
          expiresIn: expiresInDays ? Math.round(expiresInDays * 86400) : null,
          metadata: { ...metadata, createdById: actorUserId },
          ...(permissions ? { permissions } : {}),
        },
      });
      send(res, 200, "application/json", JSON.stringify({ key: made.key, record: keyView({ ...made, configId }) }));
    } catch (error) {
      send(res, error?.statusCode === 403 ? 403 : 400, "application/json", JSON.stringify({ message: error?.body?.message || error?.message || "Could not make the key" }));
    }
  },
  // delete deletes the caller's organization's keys: by id, by what they belong to, or by the person who made them.
  async "/internal/api-keys/delete"(req, res, auth, pool, token) {
    const organizationId = keyCaller(req, token);
    if (!organizationId) return send(res, 401, "text/plain", "Unauthorized");
    const { ids, project, environment, createdById } = await readJSON(req);
    let result;
    if (Array.isArray(ids) && ids.length) {
      result = await pool.query(`delete from "apikey" where "referenceId" = $1 and id = any($2::text[])`, [organizationId, ids.map(String)]);
    } else if (typeof project === "string" && project) {
      result = await pool.query(
        `delete from "apikey" where "referenceId" = $1 and metadata::jsonb ->> 'project' = $2 and ($3::text is null or metadata::jsonb ->> 'environment' = $3)`,
        [organizationId, project, typeof environment === "string" && environment ? environment : null],
      );
    } else if (typeof createdById === "string" && createdById) {
      result = await pool.query(`delete from "apikey" where "referenceId" = $1 and metadata::jsonb ->> 'createdById' = $2`, [organizationId, createdById]);
    } else {
      return send(res, 400, "text/plain", "ids, project, or createdById is required");
    }
    send(res, 200, "application/json", JSON.stringify({ deleted: result.rowCount }));
  },
};

if (import.meta.url === `file://${process.argv[1]}`) {
  const { server } = await makeServer();
  const port = Number(process.env.PORT || 3000);
  server.listen(port, () => console.log(`geass-auth: listening on ${port}`));
  for (const signal of ["SIGTERM", "SIGINT"]) process.on(signal, () => server.close(() => process.exit(0)));
}
