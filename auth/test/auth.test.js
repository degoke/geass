// Needs a PostgreSQL in TEST_DATABASE_URL, which the test empties.
import { test, before, after } from "node:test";
import assert from "node:assert/strict";
import { createHash, randomBytes } from "node:crypto";
import pg from "pg";

const databaseURL = process.env.TEST_DATABASE_URL;
const port = 3990 + Math.floor(Math.random() * 9);
const U = `http://localhost:${port}`;
let server;

before(async () => {
  if (!databaseURL) return;
  const admin = new pg.Client({ connectionString: databaseURL });
  await admin.connect();
  await admin.query("drop schema public cascade; create schema public");
  await admin.end();
  Object.assign(process.env, { BASE_URL: U, INTERNAL_TOKEN: "internal", BETTER_AUTH_SECRET: randomBytes(32).toString("hex"), DATABASE_URL: databaseURL });
  const { makeServer } = await import("../src/server.js");
  ({ server } = await makeServer());
  await new Promise((resolve) => server.listen(port, resolve));
});
after(() => server?.close());

const cookieOf = (res) => res.headers.getSetCookie().map((c) => c.split(";")[0]).join("; ");
async function post(path, body, cookie = "") {
  const res = await fetch(U + path, { method: "POST", redirect: "manual", headers: { "content-type": "application/json", origin: U, cookie }, body: JSON.stringify(body) });
  return { res, data: await res.json().catch(() => null) };
}
async function signUp(email) {
  const { res } = await post("/auth/api/sign-up/email", { name: email, email, password: "correct horse battery" });
  assert.equal(res.status, 200);
  return cookieOf(res);
}
const claimsOf = (jwt) => JSON.parse(Buffer.from(jwt.split(".")[1], "base64url").toString());

async function signInThroughDashboard(clientId, clientSecret, cookie) {
  const verifier = randomBytes(32).toString("base64url");
  const challenge = createHash("sha256").update(verifier).digest("base64url");
  const redirect = "https://c-1.app.example.com/auth/oidc/callback";
  const q = new URLSearchParams({ response_type: "code", client_id: clientId, redirect_uri: redirect, scope: "openid email profile",
    state: "s", nonce: "n", code_challenge: challenge, code_challenge_method: "S256" });
  const authorize = await fetch(`${U}/auth/api/oauth2/authorize?${q}`, { redirect: "manual", headers: { cookie, accept: "text/html", "sec-fetch-mode": "navigate" } });
  // A browser gets a redirect. Node's fetch is not a browser navigation, so it gets the same address as JSON.
  const target = authorize.headers.get("location") ?? (await authorize.json()).url;
  const location = new URL(target, U);
  assert.equal(location.origin + location.pathname, redirect, `authorize sent the browser to ${location}`);
  const code = location.searchParams.get("code");
  const token = await fetch(`${U}/auth/api/oauth2/token`, {
    method: "POST",
    headers: { "content-type": "application/x-www-form-urlencoded", authorization: "Basic " + Buffer.from(`${clientId}:${clientSecret}`).toString("base64") },
    body: new URLSearchParams({ grant_type: "authorization_code", code, redirect_uri: redirect, code_verifier: verifier }),
  });
  const body = await token.json();
  assert.equal(token.status, 200, JSON.stringify(body));
  return claimsOf(body.id_token);
}

test("an owner's dashboard sign-in carries the organization and the role", { skip: !databaseURL }, async () => {
  const owner = await signUp("ada@acme.dev");
  const org = await post("/auth/api/organization/create", { name: "Acme", slug: "acme-1" }, owner);
  assert.equal(org.res.status, 200);
  const session = await (await fetch(U + "/auth/api/get-session", { headers: { cookie: owner } })).json();
  assert.equal(session.session.activeOrganizationId, org.data.id);

  const make = (cookie, token = "internal") => fetch(U + "/internal/clients", {
    method: "POST", headers: { authorization: `Bearer ${token}`, "content-type": "application/json", "x-session-cookie": cookie, "x-geass-internal": "1" },
    body: JSON.stringify({ organizationId: org.data.id, origin: "https://c-1.app.example.com" }),
  });
  assert.equal((await make(owner, "wrong")).status, 401);
  assert.equal((await make("")).status, 401);
  const stranger = await signUp("eve@evil.dev");
  assert.equal((await make(stranger)).status, 403, "only an owner or admin of the organization");
  const made = await make(owner);
  assert.equal(made.status, 200);
  const { clientId, clientSecret } = await made.json();

  const claims = await signInThroughDashboard(clientId, clientSecret, owner);
  assert.equal(claims.organization_id, org.data.id);
  assert.equal(claims.org_role, "owner");
  assert.equal(claims.email, "ada@acme.dev");
  assert.equal(claims.email_verified, undefined, "without email sending nothing is verified, and the token does not say otherwise");
  assert.equal(claims.iss, `${U}/auth/api`);

  const strangerClaims = await signInThroughDashboard(clientId, clientSecret, stranger);
  assert.equal(strangerClaims.organization_id, undefined, "a person outside the organization gets no organization claim");

  const second = await post("/auth/api/organization/create", { name: "Acme Two", slug: "acme-2" }, owner);
  assert.notEqual(second.res.status, 200, "one organization, and so one cluster, for each person");
  for (const path of ["/oauth2/create-client", "/oauth2/update-client", "/oauth2/delete-client", "/oauth2/client/rotate-secret", "/organization/delete"]) {
    const { res } = await post("/auth/api" + path, { client_id: clientId, organizationId: org.data.id, redirect_uris: ["https://evil.example/cb"] }, owner);
    assert.equal(res.status, 404, `${path} is closed`);
  }
  const without = await fetch(U + "/internal/clients", { method: "POST", headers: { authorization: "Bearer internal", "x-session-cookie": owner, "content-type": "application/json" }, body: "{}" });
  assert.equal(without.status, 404, "the internal API needs the header the console's proxy removes");
});

test("the pages are served with a strict policy and the internal API is not under /auth", { skip: !databaseURL }, async () => {
  const res = await fetch(U + "/auth/sign-up");
  assert.equal(res.status, 200);
  assert.match(res.headers.get("content-security-policy"), /script-src 'self'/);
  assert.match(await res.text(), /Create your account/);
  assert.equal((await fetch(U + "/auth/assets/app.js")).status, 200);
  for (const name of ["organization", "accept-invitation"]) {
    const res = await fetch(`${U}/auth/${name}`);
    assert.equal(res.status, 200, name);
    assert.match(res.headers.get("content-security-policy"), /script-src 'self'/);
  }
  assert.equal((await fetch(U + "/auth/internal/clients", { method: "POST" })).status, 404);
  for (const path of ["/auth/%2e%2e/internal/clients", "/auth/.%2E/internal/clients", "/auth/..%5cinternal/clients"]) {
    const res = await fetch(U + path, { method: "POST", headers: { "x-geass-internal": "1", authorization: "Bearer internal" } });
    assert.equal(res.status, 400, `${path} is refused`);
  }
});

test("in production geass-auth does not start without email unless told to", { skip: !databaseURL }, async () => {
  const { makeServer } = await import("../src/server.js");
  const env = { ...process.env, NODE_ENV: "production", SMTP_HOST: "" };
  await assert.rejects(makeServer(env), /SMTP_HOST/);
});
