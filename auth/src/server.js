import { createServer } from "node:http";
import { timingSafeEqual } from "node:crypto";
import pg from "pg";
import { toNodeHandler } from "better-auth/node";
import { getMigrations } from "better-auth/db/migration";
import { makeAuth, BASE_PATH } from "./auth.js";
import { makeMailer } from "./mail.js";
import { appJS, page, pageCSP, pageNames } from "./pages.js";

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

  const server = createServer(async (req, res) => {
    const url = new URL(req.url, "http://geass-auth");
    try {
      if (url.pathname === "/healthz") return send(res, 200, "text/plain", "ok");
      if (url.pathname.startsWith(BASE_PATH + "/")) return await handleAuth(req, res);
      // A path with encoded dots or backslashes is refused, so that no public path normalizes into the internal API.
      if (/%2e|%5c|\\/i.test(req.url)) return send(res, 400, "text/plain", "Bad request");
      if (req.url === "/internal/clients" && req.method === "POST") {
        // The console's proxy removes this header from every request it forwards from the internet.
        if (req.headers["x-geass-internal"] !== "1") return send(res, 404, "text/plain", "Not found");
        return await makeClient(req, res, auth, pool, internalToken);
      }
      if (url.pathname === "/auth/assets/app.js") return send(res, 200, "text/javascript; charset=utf-8", appJS);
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

// makeClient makes the sign-in client of a customer's dashboard at origin, for one organization. Better Auth makes a
// client only for a session, so the console forwards the cookie of the owner or admin who asked for a join command.
async function makeClient(req, res, auth, pool, token) {
  if (!authorized(req, token)) return send(res, 401, "text/plain", "Unauthorized");
  const { organizationId, origin } = await readJSON(req);
  if (typeof organizationId !== "string" || !organizationId || typeof origin !== "string" || !/^https:\/\/[^/]+$/.test(origin)) {
    return send(res, 400, "text/plain", "organizationId and an https origin are required");
  }
  const headers = new Headers({ cookie: req.headers["x-session-cookie"] ?? "" });
  const session = await auth.api.getSession({ headers });
  if (!session) return send(res, 401, "text/plain", "Not signed in");
  const { rows } = await pool.query('select role from "member" where "userId" = $1 and "organizationId" = $2', [session.user.id, organizationId]);
  if (!["owner", "admin"].includes(rows[0]?.role)) return send(res, 403, "text/plain", "Only an owner or admin");
  const client = await auth.api.adminCreateOAuthClient({
    headers,
    body: {
      client_name: "Geass dashboard",
      redirect_uris: [origin + "/auth/oidc/callback"],
      backchannel_logout_uri: origin + "/auth/oidc/backchannel-logout",
      token_endpoint_auth_method: "client_secret_basic",
      grant_types: ["authorization_code", "refresh_token"],
      response_types: ["code"],
      scope: "openid email profile offline_access",
      skip_consent: true,
      require_pkce: true,
      metadata: { organizationId },
    },
  });
  send(res, 200, "application/json", JSON.stringify({ clientId: client.client_id, clientSecret: client.client_secret }));
}

if (import.meta.url === `file://${process.argv[1]}`) {
  const { server } = await makeServer();
  const port = Number(process.env.PORT || 3000);
  server.listen(port, () => console.log(`geass-auth: listening on ${port}`));
  for (const signal of ["SIGTERM", "SIGINT"]) process.on(signal, () => server.close(() => process.exit(0)));
}
