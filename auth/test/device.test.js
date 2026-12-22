// The command line's sign-in: OAuth device authorization for the console. Needs TEST_DATABASE_URL, which the
// test empties.
import { test, before, after } from "node:test";
import assert from "node:assert/strict";
import { randomBytes } from "node:crypto";
import pg from "pg";
import { memoryMailer, signUpWithCode, signInWithCode, lastCode } from "./codes.js";
const mailer = memoryMailer();

const databaseURL = process.env.TEST_DATABASE_URL;
const port = 3950 + Math.floor(Math.random() * 9);
const U = `http://localhost:${port}`;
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
  ({ server } = await makeServer(env, { mailer }));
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

test("the command line gets an access token for the console, and refreshes it", { skip: !databaseURL }, async () => {
  const internal = (path, body, cookie = "") => fetch(U + path, {
    method: "POST", headers: { authorization: "Bearer internal", "content-type": "application/json", "x-session-cookie": cookie, "x-geass-internal": "1" },
    body: JSON.stringify(body ?? {}),
  });
  assert.equal((await internal("/internal/cli-client")).status, 401, "no client before anyone signs in");
  const ada = (await signUpWithCode(U, mailer, "Ada", "ada@device.test")).cookie;
  const made = await internal("/internal/cli-client", {}, ada);
  assert.equal(made.status, 200);
  const { clientId, resource } = await made.json();
  assert.ok(clientId);
  assert.equal(resource, U);
  assert.equal((await (await internal("/internal/cli-client")).json()).clientId, clientId, "one client for everyone");

  const code = await form("/device/code", { client_id: clientId, scope: "openid email profile offline_access", resource });
  assert.equal(code.status, 200, JSON.stringify(code.data));
  assert.match(code.data.verification_uri, /\/auth\/device$/);
  const pending = await form("/oauth2/token", { grant_type: "urn:ietf:params:oauth:grant-type:device_code", device_code: code.data.device_code, client_id: clientId });
  assert.equal(pending.data.error, "authorization_pending");

  // The page looks the code up as the signed-in person, which claims it for them, before they approve it.
  assert.equal((await fetch(`${U}/auth/api/device?user_code=${code.data.user_code}`, { headers: { cookie: ada } })).status, 200);
  const approved = await post("/device/approve", { userCode: code.data.user_code }, ada);
  assert.equal(approved.status, 200, JSON.stringify(approved.data));

  await new Promise((r) => setTimeout(r, (code.data.interval ?? 5) * 1000 + 200));
  const token = await form("/oauth2/token", { grant_type: "urn:ietf:params:oauth:grant-type:device_code", device_code: code.data.device_code, client_id: clientId });
  assert.equal(token.status, 200, JSON.stringify(token.data));
  assert.ok([].concat(claimsOf(token.data.access_token).aud).includes(resource));
  assert.ok(token.data.refresh_token, "a refresh token, so the command line stays signed in");

  // The console learns who the token is for from userinfo.
  const info = await fetch(`${U}/auth/api/oauth2/userinfo`, { headers: { authorization: `Bearer ${token.data.access_token}` } });
  assert.equal(info.status, 200);
  const who = await info.json();
  assert.equal(who.email, "ada@device.test");
  assert.ok(who.sub);

  const refreshed = await form("/oauth2/token", { grant_type: "refresh_token", refresh_token: token.data.refresh_token, client_id: clientId, resource });
  assert.equal(refreshed.status, 200, JSON.stringify(refreshed.data));
  assert.equal((await fetch(`${U}/auth/api/oauth2/userinfo`, { headers: { authorization: "Bearer nonsense" } })).status >= 400, true);
});
