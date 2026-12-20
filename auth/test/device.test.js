// The command line's sign-in: OAuth device authorization for a cluster's dashboard. Needs TEST_DATABASE_URL, which the
// test empties.
import { test, before, after } from "node:test";
import assert from "node:assert/strict";
import { randomBytes } from "node:crypto";
import pg from "pg";

const databaseURL = process.env.TEST_DATABASE_URL;
const port = 3950 + Math.floor(Math.random() * 9);
const U = `http://localhost:${port}`;
const dashboard = "https://c-1.app.example.com";
let server;

before(async () => {
  if (!databaseURL) return;
  const admin = new pg.Client({ connectionString: databaseURL });
  await admin.connect();
  await admin.query("drop schema public cascade; create schema public");
  await admin.end();
  const env = { BASE_URL: U, INTERNAL_TOKEN: "internal", BETTER_AUTH_SECRET: randomBytes(32).toString("hex"), DATABASE_URL: databaseURL, SMTP_HOST: "" };
  Object.assign(process.env, env);
  const { makeServer } = await import("../src/server.js");
  ({ server } = await makeServer(env));
  await new Promise((resolve) => server.listen(port, resolve));
});
after(() => server?.close());

const cookieOf = (res) => res.headers.getSetCookie().map((c) => c.split(";")[0]).join("; ");
async function post(path, body, cookie = "") {
  const res = await fetch(U + "/auth/api" + path, { method: "POST", headers: { "content-type": "application/json", origin: U, cookie }, body: JSON.stringify(body) });
  return { status: res.status, data: await res.json().catch(() => null), res };
}
async function form(path, fields) {
  const res = await fetch(U + "/auth/api" + path, { method: "POST", headers: { "content-type": "application/x-www-form-urlencoded" }, body: new URLSearchParams(fields) });
  return { status: res.status, data: await res.json().catch(() => null) };
}
const claimsOf = (jwt) => JSON.parse(Buffer.from(jwt.split(".")[1], "base64url").toString());

test("the command line gets an access token for its organization's dashboard, and refreshes it", { skip: !databaseURL }, async () => {
  const up = await post("/sign-up/email", { name: "Ada", email: "ada@device.test", password: "correct horse battery" });
  const ada = cookieOf(up.res);
  const org = (await post("/organization/create", { name: "Acme", slug: "acme" }, ada)).data;
  const made = await fetch(U + "/internal/clients", {
    method: "POST", headers: { authorization: "Bearer internal", "content-type": "application/json", "x-session-cookie": ada, "x-geass-internal": "1" },
    body: JSON.stringify({ organizationId: org.id, origin: dashboard }),
  });
  assert.equal(made.status, 200);
  const { cliClientId, resource } = await made.json();
  assert.ok(cliClientId);
  assert.equal(resource, dashboard);

  const code = await form("/device/code", { client_id: cliClientId, scope: "openid email profile offline_access", resource });
  assert.equal(code.status, 200, JSON.stringify(code.data));
  assert.match(code.data.verification_uri, /\/auth\/device$/);
  const pending = await form("/oauth2/token", { grant_type: "urn:ietf:params:oauth:grant-type:device_code", device_code: code.data.device_code, client_id: cliClientId });
  assert.equal(pending.data.error, "authorization_pending");

  const page = await fetch(`${U}/auth/device?user_code=${code.data.user_code}`);
  assert.equal(page.status, 200);
  // The page looks the code up as the signed-in person, which claims it for them, before they approve it.
  assert.equal((await fetch(`${U}/auth/api/device?user_code=${code.data.user_code}`, { headers: { cookie: ada } })).status, 200);
  const approved = await post("/device/approve", { userCode: code.data.user_code }, ada);
  assert.equal(approved.status, 200, JSON.stringify(approved.data));

  await new Promise((r) => setTimeout(r, (code.data.interval ?? 5) * 1000 + 200));
  const token = await form("/oauth2/token", { grant_type: "urn:ietf:params:oauth:grant-type:device_code", device_code: code.data.device_code, client_id: cliClientId });
  assert.equal(token.status, 200, JSON.stringify(token.data));
  const access = claimsOf(token.data.access_token);
  const header = JSON.parse(Buffer.from(token.data.access_token.split(".")[0], "base64url").toString());
  assert.equal(header.typ, "at+jwt", "the type a Geass dashboard takes as an access token");
  const audience = [].concat(access.aud);
  assert.ok(audience.includes(dashboard), `the token is for the dashboard: ${JSON.stringify(access.aud)}`);
  assert.equal(access.organization_id, org.id);
  assert.equal(access.org_role, "owner");
  assert.ok(token.data.refresh_token, "a refresh token, so the command line stays signed in");

  const refreshed = await form("/oauth2/token", { grant_type: "refresh_token", refresh_token: token.data.refresh_token, client_id: cliClientId, resource });
  assert.equal(refreshed.status, 200, JSON.stringify(refreshed.data));
  assert.equal(claimsOf(refreshed.data.access_token).org_role, "owner");

  const other = await form("/device/code", { client_id: cliClientId, scope: "openid", resource: "https://c-2.app.example.com" });
  assert.notEqual(other.status, 200, "the command line of one organization cannot ask for another cluster");
});
