// Deleting an organization, as the console asks after it deleted the cluster. Needs TEST_DATABASE_URL, which the test
// empties.
import { test, before, after } from "node:test";
import assert from "node:assert/strict";
import { randomBytes } from "node:crypto";
import pg from "pg";
import { memoryMailer, signUpWithCode, signInWithCode, lastCode } from "./codes.js";
const mailer = memoryMailer();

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
  ({ server, pool } = await mod.makeServer(env, { mailer }));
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

test("an owner deletes the organization and its keys, and the shared command line client stays", { skip: !databaseURL }, async () => {
  const up = await signUpWithCode(U, mailer, "Ada", "ada@delete.test");
  const ada = up.cookie;
  const org = (await post("/organization/create", { name: "Acme", slug: "acme" }, ada)).data;
  assert.equal((await internal("/internal/cli-client", {}, ada)).status, 200);
  // Releases before the front door made a client and a resource for each organization's dashboard.
  const legacy = (table, id, extra) => pool.query(
    `insert into "${table}" select (jsonb_populate_record(null::"${table}", to_jsonb(t) || jsonb_build_object('id', $1::text, 'metadata', $2::jsonb) || $3::jsonb)).* from "${table}" t limit 1`,
    [id, JSON.stringify({ organizationId: org.id }), JSON.stringify(extra)],
  );
  await legacy("oauthClient", "legacy-client", { clientId: "legacy-client" });
  await legacy("oauthResource", "legacy-resource", { identifier: "https://c-1.app.example.com" });
  const key = await fetch(`${U}/internal/api-keys/create`, {
    method: "POST",
    headers: { "content-type": "application/json", "x-geass-internal": "1", "x-geass-organization": org.id, authorization: `Bearer ${keyCredential("internal", org.id)}` },
    body: JSON.stringify({ configId: "workspace", name: "ci", metadata: { role: "admin" }, actorUserId: up.data.user.id }),
  });
  assert.equal(key.status, 200);

  const bob = (await signUpWithCode(U, mailer, "Bob", "bob@delete.test")).cookie;
  const invitation = await post("/organization/invite-member", { email: "bob@delete.test", role: "admin" }, ada);
  await post("/organization/accept-invitation", { invitationId: invitation.data.id }, bob);
  assert.equal((await internal("/internal/organizations/delete", { organizationId: org.id, confirmName: "Acme" }, bob)).status, 403, "an admin cannot");
  assert.equal((await internal("/internal/organizations/delete", { organizationId: org.id, confirmName: "acme" }, ada)).status, 400, "the name must match");
  assert.equal((await post("/organization/delete", { organizationId: org.id }, ada)).status, 404, "Better Auth's own route stays closed");

  assert.equal(await count(`select count(*) as n from "oauthClient" where metadata::jsonb ->> 'organizationId' = $1`, [org.id]), 1, "before: the old dashboard client");
  assert.equal(await count(`select count(*) as n from "oauthResource" where metadata::jsonb ->> 'organizationId' = $1`, [org.id]), 1);
  assert.equal(await count('select count(*) as n from "apikey" where "referenceId" = $1', [org.id]), 1);

  const deleted = await internal("/internal/organizations/delete", { organizationId: org.id, confirmName: "Acme" }, ada);
  assert.equal(deleted.status, 200);
  assert.equal(await count('select count(*) as n from "organization" where id = $1', [org.id]), 0);
  assert.equal(await count('select count(*) as n from "member" where "organizationId" = $1', [org.id]), 0);
  assert.equal(await count(`select count(*) as n from "oauthClient" where metadata::jsonb ->> 'organizationId' = $1`, [org.id]), 0, "the old dashboard client");
  assert.equal(await count(`select count(*) as n from "oauthResource" where metadata::jsonb ->> 'organizationId' = $1`, [org.id]), 0);
  assert.equal(await count('select count(*) as n from "apikey" where "referenceId" = $1', [org.id]), 0);
  assert.equal(await count(`select count(*) as n from "oauthClient" where metadata::jsonb ->> 'purpose' = 'cli'`), 1, "the shared command line client");
  assert.equal(await count(`select count(*) as n from "oauthResource" where identifier = $1`, [U]), 1, "the shared resource");
  assert.equal((await post("/organization/create", { name: "Acme again", slug: "acme-again" }, ada)).status, 200, "the owner can start again");
});
