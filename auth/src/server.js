import { createServer as createHTTPServer } from "node:http";
import { createServer as createHTTPSServer } from "node:https";
import { createHmac, timingSafeEqual } from "node:crypto";
import pg from "pg";
import { toNodeHandler } from "better-auth/node";
import { getMigrations } from "better-auth/db/migration";
import { DEVICE_CODE_GRANT_TYPE } from "@better-auth/oauth-provider";
import { makeAuth, BASE_PATH, KEY_CONFIGS } from "./auth.js";
import { makeMailer } from "./mail.js";
import { appJS, assets, page, pageCSP, pageNames } from "./pages.js";

function required(name) {
  const value = process.env[name];
  if (!value) throw new Error(`geass-auth: set ${name}`);
  return value;
}

/** makeServer is geass-auth's HTTP server: Better Auth, its pages, and the internal API the console calls. */
export async function makeServer(env = process.env) {
  const baseURL = required("BASE_URL").replace(/\/$/, "");
  const internalToken = required("INTERNAL_TOKEN");
  const pool = new pg.Pool({ connectionString: required("DATABASE_URL") });
  const mailer = makeMailer(env);
  if (!mailer && env.NODE_ENV === "production" && env.SIGNUP_WITHOUT_EMAIL !== "true") {
    throw new Error("geass-auth: set SMTP_HOST, so that sign-up confirms email addresses, or SIGNUP_WITHOUT_EMAIL=true for a test");
  }
  const auth = makeAuth({ baseURL, secret: required("BETTER_AUTH_SECRET"), pool, mailer });
  const { runMigrations } = await getMigrations(auth.options);
  await runMigrations();
  const handleAuth = toNodeHandler(auth);

  // TLS_CERT and TLS_KEY, which the installer makes, keep cookies and the internal token off the pod network.
  const tls = env.TLS_CERT && env.TLS_KEY ? { cert: env.TLS_CERT, key: env.TLS_KEY } : null;
  const createServer = tls ? (handler) => createHTTPSServer(tls, handler) : createHTTPServer;
  const server = createServer(async (req, res) => {
    const url = new URL(req.url, "http://geass-auth");
    try {
      if (url.pathname === "/healthz") return send(res, 200, "text/plain", "ok");
      if (url.pathname.startsWith(BASE_PATH + "/")) return await handleAuth(req, res);
      // A path with encoded dots or backslashes is refused, so that no public path normalizes into the internal API.
      if (/%2e|%5c|\\/i.test(req.url)) return send(res, 400, "text/plain", "Bad request");
      if (req.url.startsWith("/internal/") && req.method === "POST") {
        // The console's proxy removes this header from every request it forwards from the internet.
        if (req.headers["x-geass-internal"] !== "1") return send(res, 404, "text/plain", "Not found");
        if (req.url === "/internal/cli-client") return await cliClient(req, res, auth, pool, internalToken, new URL(baseURL).origin);
        if (req.url === "/internal/members/role") return await memberRole(req, res, auth, pool, internalToken);
        if (req.url === "/internal/api-keys/organization") return await keyOrganization(req, res, auth, pool, internalToken);
        if (req.url === "/internal/organizations/slug") return await organizationSlug(req, res, pool, internalToken);
        if (req.url === "/internal/organizations/delete") return await deleteOrganization(req, res, auth, pool, internalToken);
        const keys = keyRoutes[req.url];
        if (keys) return await keys(req, res, auth, pool, internalToken);
        return send(res, 404, "text/plain", "Not found");
      }
      if (url.pathname === "/auth/assets/app.js") return send(res, 200, "text/javascript; charset=utf-8", appJS);
      if (Object.hasOwn(assets, url.pathname)) return send(res, 200, "text/javascript; charset=utf-8", assets[url.pathname]);
      const name = url.pathname.slice("/auth/".length);
      if (url.pathname.startsWith("/auth/") && pageNames.includes(name)) {
        res.setHeader("Content-Security-Policy", pageCSP);
        res.setHeader("Cache-Control", "no-store");
        return send(res, 200, "text/html; charset=utf-8", page(name, { mail: Boolean(mailer) }));
      }
      send(res, 404, "text/plain", "Not found");
    } catch (error) {
      console.error("geass-auth: request failed", url.pathname, error);
      if (!res.headersSent) send(res, 500, "text/plain", "Something went wrong");
    }
  });
  server.on("close", () => pool.end());
  return { server, auth, pool };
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

async function readJSON(req) {
  let body = "";
  for await (const chunk of req) {
    body += chunk;
    if (body.length > 64 * 1024) throw new Error("body too large");
  }
  return JSON.parse(body || "{}");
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
  return {
    id: row.id, name: row.name, configId: row.configId, start: row.start ?? null, metadata,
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
      `select id, name, "configId", start, metadata, "expiresAt", "createdAt", "lastRequest" from "apikey" where "referenceId" = $1 order by "createdAt"`,
      [organizationId],
    );
    send(res, 200, "application/json", JSON.stringify({ keys: rows.map(keyView) }));
  },
  // create makes a key as the person in actorUserId, or with the email actorEmail, which is what a dashboard knows of
  // them. Better Auth checks that they may: an owner or admin of the organization.
  async "/internal/api-keys/create"(req, res, auth, pool, token) {
    const organizationId = keyCaller(req, token);
    if (!organizationId) return send(res, 401, "text/plain", "Unauthorized");
    const { configId, name, expiresInDays, metadata = {}, actorUserId: givenId, actorEmail } = await readJSON(req);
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
