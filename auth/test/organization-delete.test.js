// Deleting an organization, as the console asks after it deleted the cluster. Needs TEST_DATABASE_URL, which the test
// empties.
import { test, before, after } from "node:test";
import assert from "node:assert/strict";
import { randomBytes } from "node:crypto";
import pg from "pg";

const databaseURL = process.env.TEST_DATABASE_URL;
const port = 3940 + Math.floor(Math.random() * 9);
const U = `http://localhost:${port}`;
let server;
let pool;
let keyCredential;

before(async () => {
  if (!databaseURL) return;
  const admin = new pg.Client({ connectionString: databaseURL });
  await admin.connect();
  await admin.query("drop schema public cascade; create schema public");
  await admin.end();
  const env = { BASE_URL: U, INTERNAL_TOKEN: "internal", BETTER_AUTH_SECRET: randomBytes(32).toString("hex"), DATABASE_URL: databaseURL, SMTP_HOST: "" };
  Object.assign(process.env, env);
  const mod = await import("../src/server.js");
  keyCredential = mod.keyCredential;
  ({ server, pool } = await mod.makeServer(env));
  await new Promise((resolve) => server.listen(port, resolve));
});
after(() => server?.close());

const cookieOf = (res) => res.headers.getSetCookie().map((c) => c.split(";")[0]).join("; ");
async function post(path, body, cookie = "") {
  const res = await fetch(U + "/auth/api" + path, { method: "POST", headers: { "content-type": "application/json", origin: U, cookie }, body: JSON.stringify(body) });
  return { status: res.status, data: await res.json().catch(() => null), res };
}
const internal = (path, body, cookie) => fetch(U + path, {
  method: "POST", headers: { authorization: "Bearer internal", "content-type": "application/json", "x-session-cookie": cookie, "x-geass-internal": "1" },
  body: JSON.stringify(body),
});
const count = async (sql, args) => Number((await pool.query(sql, args)).rows[0].n);

test("an owner deletes the organization, its clients, its resource, and its keys", { skip: !databaseURL }, async () => {
  const up = await post("/sign-up/email", { name: "Ada", email: "ada@delete.test", password: "correct horse battery" });
  const ada = cookieOf(up.res);
  const org = (await post("/organization/create", { name: "Acme", slug: "acme" }, ada)).data;
  assert.equal((await internal("/internal/clients", { organizationId: org.id, origin: "https://c-1.app.example.com" }, ada)).status, 200);
  const key = await fetch(`${U}/internal/api-keys/create`, {
    method: "POST",
    headers: { "content-type": "application/json", "x-geass-internal": "1", "x-geass-organization": org.id, authorization: `Bearer ${keyCredential("internal", org.id)}` },
    body: JSON.stringify({ configId: "workspace", name: "ci", metadata: { role: "admin" }, actorUserId: up.data.user.id }),
  });
  assert.equal(key.status, 200);

  const bob = cookieOf((await post("/sign-up/email", { name: "Bob", email: "bob@delete.test", password: "correct horse battery" })).res);
  const invitation = await post("/organization/invite-member", { email: "bob@delete.test", role: "admin" }, ada);
  await post("/organization/accept-invitation", { invitationId: invitation.data.id }, bob);
  assert.equal((await internal("/internal/organizations/delete", { organizationId: org.id, confirmName: "Acme" }, bob)).status, 403, "an admin cannot");
  assert.equal((await internal("/internal/organizations/delete", { organizationId: org.id, confirmName: "acme" }, ada)).status, 400, "the name must match");
  assert.equal((await post("/organization/delete", { organizationId: org.id }, ada)).status, 404, "Better Auth's own route stays closed");

  assert.equal(await count(`select count(*) as n from "oauthClient" where metadata::jsonb ->> 'organizationId' = $1`, [org.id]), 2, "before: the two clients");
  assert.equal(await count(`select count(*) as n from "oauthResource" where metadata::jsonb ->> 'organizationId' = $1`, [org.id]), 1);
  assert.equal(await count('select count(*) as n from "apikey" where "referenceId" = $1', [org.id]), 1);

  const deleted = await internal("/internal/organizations/delete", { organizationId: org.id, confirmName: "Acme" }, ada);
  assert.equal(deleted.status, 200);
  assert.equal(await count('select count(*) as n from "organization" where id = $1', [org.id]), 0);
  assert.equal(await count('select count(*) as n from "member" where "organizationId" = $1', [org.id]), 0);
  assert.equal(await count(`select count(*) as n from "oauthClient" where metadata::jsonb ->> 'organizationId' = $1`, [org.id]), 0, "the dashboard's and the command line's clients");
  assert.equal(await count(`select count(*) as n from "oauthResource" where metadata::jsonb ->> 'organizationId' = $1`, [org.id]), 0);
  assert.equal(await count('select count(*) as n from "apikey" where "referenceId" = $1', [org.id]), 0);
  assert.equal((await post("/organization/create", { name: "Acme again", slug: "acme-again" }, ada)).status, 200, "the owner can start again");
});
