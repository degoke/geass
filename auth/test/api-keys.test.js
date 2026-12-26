// API keys of an organization, through the internal routes a customer's dashboard calls. Needs TEST_DATABASE_URL, which
// the test empties.
import { test, before, after } from "node:test";
import assert from "node:assert/strict";
import { randomBytes } from "node:crypto";
import pg from "pg";
import { memoryMailer, signUpWithCode, signInWithCode, lastCode } from "./codes.js";
const mailer = memoryMailer();

const databaseURL = process.env.TEST_DATABASE_URL;
const port = 3960 + Math.floor(Math.random() * 9);
const U = `http://localhost:${port}`;
let server;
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
  ({ server } = await mod.makeServer(env, { mailer }));
  await new Promise((resolve) => server.listen(port, resolve));
});
after(() => server?.close());

const cookieOf = (res) => res.headers.getSetCookie().map((c) => c.split(";")[0]).join("; ");
async function post(path, body, cookie = "") {
  const res = await fetch(U + "/auth/api" + path, { method: "POST", headers: { "content-type": "application/json", origin: U, cookie }, body: JSON.stringify(body) });
  return { status: res.status, data: await res.json().catch(() => null), res };
}
async function person(name) {
  const r = await signUpWithCode(U, mailer, name, `${name}@keys.test`);
  assert.equal(r.status, 200);
  return { cookie: r.cookie, id: r.data.user.id };
}
// keys calls an internal key route as the control plane of organizationId.
async function keys(route, organizationId, body, credential = keyCredential("internal", organizationId)) {
  const res = await fetch(`${U}/internal/api-keys/${route}`, {
    method: "POST",
    headers: { "content-type": "application/json", "x-geass-internal": "1", "x-geass-organization": organizationId, authorization: `Bearer ${credential}` },
    body: JSON.stringify(body),
  });
  return { status: res.status, data: await res.json().catch(() => null) };
}

test("an organization's keys are made by owners and admins, and work only for that organization", { skip: !databaseURL }, async () => {
  const ada = await person("ada");
  const acme = (await post("/organization/create", { name: "Acme", slug: "acme" }, ada.cookie)).data;
  const eve = await person("eve");
  const other = (await post("/organization/create", { name: "Other", slug: "other" }, eve.cookie)).data;

  const made = await keys("create", acme.id, { configId: "workspace", name: "ci", metadata: { role: "admin" }, actorEmail: "ADA@keys.test" });
  assert.equal(made.status, 200, JSON.stringify(made.data));
  assert.match(made.data.key, /^gsw_/);
  assert.equal(made.data.record.metadata.createdById, ada.id);

  const verified = await keys("verify", acme.id, { key: made.data.key });
  assert.equal(verified.data.valid, true);
  assert.equal(verified.data.key.configId, "workspace");
  assert.equal(verified.data.key.metadata.role, "admin");
  assert.equal((await keys("verify", other.id, { key: made.data.key })).data.valid, false, "not for another organization");
  assert.equal((await keys("verify", acme.id, { key: made.data.key }, keyCredential("internal", other.id))).status, 401, "a credential is for one organization");
  assert.equal((await keys("verify", acme.id, { key: "gsw_not-a-key" })).data.valid, false);
  assert.equal((await keys("create", acme.id, { configId: "workspace", name: "x", actorUserId: eve.id })).status, 403, "someone outside the organization cannot make one");

  const lookup = (key, token = "internal") => fetch(`${U}/internal/api-keys/organization`, {
    method: "POST", headers: { "content-type": "application/json", "x-geass-internal": "1", authorization: `Bearer ${token}` }, body: JSON.stringify({ key }),
  });
  assert.equal((await (await lookup(made.data.key)).json()).organizationId, acme.id, "the console finds the key's organization");
  assert.equal((await lookup("gsw_not-a-key")).status, 404);
  assert.equal((await lookup(made.data.key, keyCredential("internal", acme.id))).status, 401, "only the console asks");

  const list = await keys("list", acme.id, {});
  assert.equal(list.data.keys.length, 1);
  assert.equal(list.data.keys[0].key, undefined, "a list never has the key");
  assert.equal((await keys("list", other.id, {})).data.keys.length, 0);
});

test("the scopes of a key are kept as its permissions", { skip: !databaseURL }, async () => {
  const sam = await person("sam");
  const org = (await post("/organization/create", { name: "Scopes", slug: "scopes" }, sam.cookie)).data;
  const permissions = { apps: ["read", "deploy"], templates: ["deploy"] };
  const made = await keys("create", org.id, { configId: "workspace", name: "app", metadata: { scoped: "true" }, permissions, actorEmail: "sam@keys.test" });
  assert.equal(made.status, 200, JSON.stringify(made.data));
  assert.deepEqual(made.data.record.permissions, permissions);
  assert.deepEqual((await keys("verify", org.id, { key: made.data.key })).data.key.permissions, permissions);
  assert.deepEqual((await keys("list", org.id, {})).data.keys[0].permissions, permissions);

  const plain = await keys("create", org.id, { configId: "workspace", name: "ci", actorEmail: "sam@keys.test" });
  assert.equal(plain.data.record.permissions, null);
});

test("a member cannot make keys, and a person's keys go when they leave or are removed", { skip: !databaseURL }, async () => {
  const owner = await person("olu");
  const org = (await post("/organization/create", { name: "Shop", slug: "shop" }, owner.cookie)).data;
  const bob = await person("bob");
  const carol = await person("carol");
  for (const [who, email] of [[bob, "bob@keys.test"], [carol, "carol@keys.test"]]) {
    const invitation = await post("/organization/invite-member", { email, role: "member" }, owner.cookie);
    assert.equal((await post("/organization/accept-invitation", { invitationId: invitation.data.id }, who.cookie)).status, 200);
  }
  assert.equal((await keys("create", org.id, { configId: "project", name: "x", actorUserId: bob.id })).status, 403, "a member cannot make keys");

  const full = (await (await fetch(`${U}/auth/api/organization/get-full-organization`, { headers: { cookie: owner.cookie } })).json());
  const memberOf = (id) => full.members.find((m) => m.userId === id).id;
  for (const who of [bob, carol]) {
    assert.equal((await post("/organization/update-member-role", { memberId: memberOf(who.id), role: "admin" }, owner.cookie)).status, 200);
  }
  const ownerKey = await keys("create", org.id, { configId: "project", name: "deploy", metadata: { project: "web", environment: "production" }, actorUserId: owner.id });
  const bobKey = await keys("create", org.id, { configId: "deploy-hook", name: "hook", metadata: { project: "web", environment: "production", app: "api" }, actorUserId: bob.id });
  const carolKey = await keys("create", org.id, { configId: "workspace", name: "laptop", metadata: { role: "viewer" }, actorUserId: carol.id });
  assert.match(ownerKey.data.key, /^gsp_/);
  assert.match(bobKey.data.key, /^gsh_/);

  assert.equal((await post("/organization/leave", { organizationId: org.id }, bob.cookie)).status, 200);
  assert.equal((await keys("verify", org.id, { key: bobKey.data.key })).data.valid, false, "bob left, and his key went with him");
  assert.equal((await post("/organization/remove-member", { memberIdOrEmail: memberOf(carol.id) }, owner.cookie)).status, 200);
  assert.equal((await keys("verify", org.id, { key: carolKey.data.key })).data.valid, false, "carol was removed, and so was her key");
  assert.equal((await keys("verify", org.id, { key: ownerKey.data.key })).data.valid, true, "the owner's key stays");

  assert.equal((await keys("delete", org.id, { project: "web", environment: "production" })).data.deleted, 1);
  assert.equal((await keys("verify", org.id, { key: ownerKey.data.key })).data.valid, false, "deleting the environment's keys");
  assert.equal((await keys("delete", org.id, {})).status, 400);
});
