// Needs a PostgreSQL in TEST_DATABASE_URL, which the test empties.
import { test, before, after } from "node:test";
import assert from "node:assert/strict";
import { randomBytes } from "node:crypto";
import { request } from "node:http";
import pg from "pg";
import { memoryMailer, signUpWithCode, signInWithCode, lastCode } from "./codes.js";
const mailer = memoryMailer();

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
  ({ server } = await makeServer(process.env, { mailer }));
  await new Promise((resolve) => server.listen(port, resolve));
});
after(() => server?.close());

const cookieOf = (res) => res.headers.getSetCookie().map((c) => c.split(";")[0]).join("; ");
async function post(path, body, cookie = "") {
  const res = await fetch(U + path, { method: "POST", redirect: "manual", headers: { "content-type": "application/json", origin: U, cookie }, body: JSON.stringify(body) });
  return { res, data: await res.json().catch(() => null) };
}
async function signUp(email) {
  const up = await signUpWithCode(U, mailer, email, email);
  assert.equal(up.status, 200);
  return up.cookie;
}
test("a new session opens the person's organization, and the internal API needs the console's token", { skip: !databaseURL }, async () => {
  const owner = await signUp("ada@acme.dev");
  const org = await post("/auth/api/organization/create", { name: "Acme", slug: "acme-1" }, owner);
  assert.equal(org.res.status, 200);
  const session = await (await fetch(U + "/auth/api/get-session", { headers: { cookie: owner } })).json();
  assert.equal(session.session.activeOrganizationId, org.data.id);

  const internal = (path, body, token = "internal", headers = { "x-geass-internal": "1" }) => fetch(U + path, {
    method: "POST", headers: { authorization: `Bearer ${token}`, "content-type": "application/json", "x-session-cookie": owner, ...headers }, body: JSON.stringify(body),
  });
  for (const path of ["/internal/cli-client", "/internal/members/role", "/internal/api-keys/organization", "/internal/organizations/slug"]) {
    assert.equal((await internal(path, {}, "wrong")).status, 401, `${path} needs the token`);
    assert.equal((await internal(path, {}, "internal", {})).status, 404, `${path} needs the header the console's proxy removes`);
  }
  assert.equal((await (await internal("/internal/members/role", { userId: session.user.id, organizationId: org.data.id })).json()).role, "owner");
  assert.equal((await (await internal("/internal/members/role", { userId: session.user.id })).json()).organizationId, org.data.id, "the first organization when none is named");
  assert.equal((await internal("/internal/members/role", { userId: session.user.id, organizationId: "other" })).status, 404);
  assert.equal((await (await internal("/internal/organizations/slug", { organizationId: org.data.id })).json()).slug, org.data.slug);
  assert.equal((await internal("/internal/organizations/slug", { organizationId: "other" })).status, 404);

  const second = await post("/auth/api/organization/create", { name: "Acme Two", slug: "acme-2" }, owner);
  assert.notEqual(second.res.status, 200, "one organization, and so one cluster, for each person");
  for (const path of ["/oauth2/create-client", "/oauth2/update-client", "/oauth2/delete-client", "/oauth2/client/rotate-secret", "/organization/delete"]) {
    const { res } = await post("/auth/api" + path, { organizationId: org.data.id, redirect_uris: ["https://evil.example/cb"] }, owner);
    assert.equal(res.status, 404, `${path} is closed`);
  }
});

test("the pages are served with a strict policy and the internal API is not under /auth", { skip: !databaseURL }, async () => {
  const res = await fetch(U + "/auth/sign-up");
  assert.equal(res.status, 200);
  assert.match(res.headers.get("content-security-policy"), /script-src 'self'/);
  assert.match(await res.text(), /Create your account/);
  assert.equal((await fetch(U + "/auth/assets/app.js")).status, 200);
  for (const name of ["new-organization", "accept-invitation", "device"]) {
    const res = await fetch(`${U}/auth/${name}`);
    assert.equal(res.status, 200, name);
    assert.match(res.headers.get("content-security-policy"), /script-src 'self'/);
  }
  assert.equal((await fetch(U + "/auth/internal/cli-client", { method: "POST" })).status, 404);
  for (const path of ["/auth/%2e%2e/internal/cli-client", "/auth/.%2E/internal/cli-client", "/auth/..%5cinternal/clients"]) {
    // fetch would normalize the path, so the request is sent as it is.
    const status = await new Promise((resolve, reject) => {
      const req = request(U + "/", { method: "POST", path, headers: { "x-geass-internal": "1", authorization: "Bearer internal" } }, (res) => { res.resume(); resolve(res.statusCode); });
      req.on("error", reject);
      req.end();
    });
    assert.equal(status, 400, `${path} is refused`);
  }
});

test("geass-auth does not start without email, and has no passwords", { skip: !databaseURL }, async () => {
  const { makeServer } = await import("../src/server.js");
  await assert.rejects(makeServer({ ...process.env, SMTP_HOST: "" }), /SMTP_HOST/);
  for (const path of ["/sign-up/email", "/sign-in/email", "/request-password-reset", "/reset-password", "/change-password"]) {
    assert.equal((await post("/auth/api" + path, { email: "ada@acme.dev", password: "correct horse battery" })).res.status, 404, `${path} is closed`);
  }
});
