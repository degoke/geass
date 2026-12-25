// The audit log: who may write and read it, what geass-auth records itself, and how long it is kept. Needs
// TEST_DATABASE_URL, which the test empties.
import { test, before, after } from "node:test";
import assert from "node:assert/strict";
import { randomBytes, randomUUID } from "node:crypto";
import pg from "pg";
import { lastCode, memoryMailer, signInWithCode, signUpWithCode } from "./codes.js";
import { ACTIONS, NOT_RECORDED } from "../src/audit.js";
import { CLOSED_PATHS } from "../src/auth.js";

const databaseURL = process.env.TEST_DATABASE_URL;
const port = 3940 + Math.floor(Math.random() * 9);
const U = `http://localhost:${port}`;
const mailer = memoryMailer();
let server, auth, pool, audit, keyCredential;
const logged = [];

before(async () => {
  if (!databaseURL) return;
  const admin = new pg.Client({ connectionString: databaseURL });
  await admin.connect();
  await admin.query("drop schema public cascade; create schema public");
  await admin.end();
  const env = { BASE_URL: U, INTERNAL_TOKEN: "internal", BETTER_AUTH_SECRET: randomBytes(32).toString("hex"), DATABASE_URL: databaseURL };
  Object.assign(process.env, env);
  for (const name of ["log", "error", "warn"]) {
    const original = console[name];
    console[name] = (...args) => { logged.push(args.map(String).join(" ")); original(...args); };
  }
  const mod = await import("../src/server.js");
  keyCredential = mod.keyCredential;
  ({ server, auth, pool, audit } = await mod.makeServer(env, { mailer, audit: { retentionDays: 90, maxRecords: 50, failedSignInsMs: 3000 } }));
  await new Promise((resolve) => server.listen(port, resolve));
});
after(() => server?.close());

async function post(path, body, cookie = "", headers = {}) {
  const res = await fetch(U + "/auth/api" + path, { method: "POST", redirect: "manual", headers: { "content-type": "application/json", origin: U, cookie, ...headers }, body: JSON.stringify(body) });
  return { status: res.status, data: await res.json().catch(() => null), cookie: res.headers.getSetCookie().map((c) => c.split(";")[0]).join("; ") };
}
async function owner(name) {
  const up = await signUpWithCode(U, mailer, name, `${name}@audit.test`);
  assert.equal(up.status, 200);
  const org = await post("/organization/create", { name, slug: `${name}-org` }, up.cookie);
  assert.equal(org.status, 200);
  return { cookie: up.cookie, id: up.data.user.id, org: org.data.id };
}
async function call(route, org, body, credential = keyCredential("internal", org), headers = { "x-geass-internal": "1" }) {
  const res = await fetch(`${U}/internal/audit/${route}`, {
    method: "POST", headers: { "content-type": "application/json", "x-geass-organization": org, authorization: `Bearer ${credential}`, ...headers }, body: JSON.stringify(body),
  });
  return { status: res.status, data: await res.json().catch(() => null) };
}
// recorded waits for a record that matches, which is written after the answer.
async function recorded(org, action, match = () => true) {
  for (let i = 0; i < 100; i++) {
    const { data } = await call("list", org, { action, limit: 200 });
    if (data.records.some(match)) return data.records;
    await new Promise((resolve) => setTimeout(resolve, 20));
  }
  return [];
}
const record = (more = {}) => ({ id: randomUUID(), time: new Date().toISOString(), actorType: "user", actor: "ada@audit.test", action: "apps.deploy", result: "succeeded", status: 200, ...more });

test("every route of Better Auth that takes a POST is recorded, or is on the list of those that are not", { skip: !databaseURL }, () => {
  for (const endpoint of Object.values(auth.api)) {
    const methods = [endpoint.options?.method ?? []].flat();
    if (!endpoint.path || !methods.some((method) => method !== "GET") || CLOSED_PATHS.includes(endpoint.path) || endpoint.options?.metadata?.SERVER_ONLY) continue;
    assert.ok(ACTIONS[endpoint.path] || NOT_RECORDED.has(endpoint.path), `${endpoint.path} changes something: name it in ACTIONS in src/audit.js`);
    assert.ok(!(ACTIONS[endpoint.path] && NOT_RECORDED.has(endpoint.path)), endpoint.path);
  }
});

test("an organization reads and writes only its own records", { skip: !databaseURL }, async () => {
  const ada = await owner("ada1");
  const eve = await owner("eve1");
  assert.equal((await call("append", ada.org, { records: [record({ target: "web", organization: eve.org, organizationId: eve.org })] })).status, 200);
  assert.equal((await call("list", ada.org, { action: "apps.deploy" })).data.records.length, 1);
  assert.equal((await call("list", eve.org, { action: "apps.deploy" })).data.records.length, 0, "the credential says whose log it is, not the record");
  for (const route of ["append", "list"]) {
    assert.equal((await call(route, ada.org, { records: [record()] }, keyCredential("internal", eve.org))).status, 401);
    assert.equal((await call(route, ada.org, { records: [record()] }, "internal")).status, 401);
    assert.equal((await call(route, ada.org, { records: [record()] }, undefined, {})).status, 404, "not from the internet");
  }
});

test("a record is stored once, and only with the fields it has", { skip: !databaseURL }, async () => {
  const { org } = await owner("ada2");
  const one = record({ password: "planted-secret", body: { value: "planted-secret" }, fields: ["image", 7], sourceIp: "not an address", detail: "a\nb" });
  await call("append", org, { records: [one] });
  await call("append", org, { records: [one] });
  const { records } = (await call("list", org, { action: "apps.deploy" })).data;
  assert.equal(records.length, 1);
  assert.deepEqual([records[0].fields, records[0].sourceIp, records[0].detail], [["image"], "", "a b"]);
  assert.ok(!JSON.stringify((await pool.query("select * from geass_audit")).rows).includes("planted-secret"));
  for (const bad of [{ result: "maybe" }, { actorType: "root" }, { time: "yesterday" }, { action: "" }, { id: "" }]) {
    assert.equal((await call("append", org, { records: [record(bad)] })).status, 400, JSON.stringify(bad));
  }
});

test("records come newest first, in pages, and by filter", { skip: !databaseURL }, async () => {
  const { org } = await owner("ada3");
  const at = (minutes) => new Date(Date.now() - minutes * 60_000).toISOString();
  await call("append", org, { records: [
    ...Array.from({ length: 5 }, (_, i) => record({ time: at(10), action: "apps.scale", target: `s${i}` })), // all at one moment
    record({ time: at(60), action: "apps.update", project: "p1", actor: "bob%x", result: "refused" }),
    record({ time: at(50), action: "apps.updates", project: "p2" }),
  ] });
  const seen = [];
  for (let cursor, n = 0; n < 5; n++) {
    const { data } = await call("list", org, { action: "apps", limit: 3, cursor });
    seen.push(...data.records);
    if (!(cursor = data.cursor)) break;
  }
  assert.equal(seen.length, 7);
  assert.equal(new Set(seen.map((r) => r.id)).size, 7);
  assert.deepEqual(seen.map((r) => r.time), seen.map((r) => r.time).toSorted().toReversed());
  const count = async (filter) => (await call("list", org, { ...filter })).data.records.length;
  assert.equal(await count({ action: "apps.update" }), 1, "a name, not the start of another");
  assert.equal(await count({ project: "p1" }), 1);
  assert.equal(await count({ actor: "BOB%" }), 1);
  assert.equal(await count({ actor: "%zz" }), 0, "a wildcard is text");
  assert.equal(await count({ result: "refused" }), 1);
  assert.equal(await count({ action: "apps", from: at(55), to: at(20) }), 1);
  assert.equal((await call("list", org, { from: "x" })).status, 400);
  assert.equal((await call("list", org, { cursor: "x" })).status, 400);
});

test("nothing changes or deletes a record but the end of its time and the limit", { skip: !databaseURL }, async () => {
  const { org } = await owner("ada4");
  const day = 86_400_000;
  await call("append", org, { records: [record({ time: new Date(Date.now() - 91 * day).toISOString(), target: "old" }), record({ time: new Date(Date.now() - 89 * day).toISOString(), target: "kept" })] });
  for (const statement of ["update geass_audit set actor = 'x'", "delete from geass_audit", "truncate geass_audit"]) {
    await assert.rejects(pool.query(statement), /audit records cannot be changed/);
  }
  await audit.prune();
  assert.deepEqual((await call("list", org, { action: "apps.deploy" })).data.records.map((r) => r.target), ["kept"]);

  await call("append", org, { records: Array.from({ length: 60 }, (_, i) => record({ target: `n${i}` })) });
  await audit.prune();
  const { records } = (await call("list", org, { limit: 1000 })).data;
  assert.equal(records.length, 50, "the limit, with the record that says so");
  const [trimmed] = records.filter((r) => r.action === "audit.trimmed");
  assert.match(trimmed.detail, /^\d+ oldest records were deleted/);
  assert.ok(logged.some((line) => line.includes("over 50 records")));
});

test("sign-ins, people, and roles are recorded in the organization they are for", { skip: !databaseURL }, async () => {
  const ada = await owner("ada5");
  const eve = await owner("eve5");
  assert.equal((await recorded(ada.org, "organization.create"))[0].actor, "ada5@audit.test");

  const invited = await post("/organization/invite-member", { email: "bob5@audit.test", role: "member" }, ada.cookie);
  assert.equal(invited.status, 200);
  const [invite] = await recorded(ada.org, "members.invite");
  assert.deepEqual([invite.target, invite.detail, invite.result, invite.actorId], ["bob5@audit.test", "Role: member", "succeeded", ada.id]);

  const bob = await signUpWithCode(U, mailer, "Bob", "bob5@audit.test");
  assert.equal((await post("/organization/accept-invitation", { invitationId: invited.data.id }, bob.cookie)).status, 200);
  assert.equal((await recorded(ada.org, "members.invitations.accept"))[0].actor, "bob5@audit.test");

  const refused = await post("/organization/invite-member", { email: "x@audit.test", role: "admin", organizationId: ada.org }, bob.cookie);
  assert.equal(refused.status, 403);
  const byBob = (r) => r.result === "refused" && r.status === 403 && r.actor === "bob5@audit.test";
  assert.ok((await recorded(ada.org, "members.invite", byBob)).some(byBob));

  const members = await (await fetch(`${U}/auth/api/organization/get-full-organization`, { headers: { cookie: ada.cookie } })).json();
  const member = members.members.find((m) => m.userId === bob.data.user.id);
  assert.equal((await post("/organization/update-member-role", { memberId: member.id, role: "admin" }, ada.cookie)).status, 200);
  const [role] = await recorded(ada.org, "members.role");
  assert.deepEqual([role.target, role.detail], ["bob5@audit.test", "Role: admin"]);

  // Eve is not in Ada's organization, so nothing that she sends is in Ada's log.
  await post("/organization/invite-member", { email: "y@audit.test", role: "admin", organizationId: ada.org }, eve.cookie);
  await recorded(eve.org, "members.invite");
  assert.ok(!(await recorded(ada.org, "members.invite")).some((r) => r.actor === "eve5@audit.test"));

  assert.equal((await post("/organization/remove-member", { memberIdOrEmail: member.id }, ada.cookie)).status, 200);
  assert.equal((await recorded(ada.org, "members.remove"))[0].target, "bob5@audit.test");
});

test("a sign-in counts when there is a session, and a wrong code is a failed one, without the code", { skip: !databaseURL }, async () => {
  const ada = await owner("ada6");
  await post("/email-otp/send-verification-otp", { email: "ada6@audit.test", type: "sign-in" });
  const code = lastCode(mailer, "ada6@audit.test");
  const wrong = code === "123456" ? "654321" : "123456";
  assert.notEqual((await post("/sign-in/email-otp", { email: "ada6@audit.test", otp: wrong })).status, 200);
  const [failed] = await recorded(ada.org, "auth.sign-in");
  assert.deepEqual([failed.result, failed.actor, failed.sourceIp !== ""], ["failed", "ada6@audit.test", true]);
  // An address without an account belongs to no organization.
  await post("/sign-in/email-otp", { email: "nobody@audit.test", otp: wrong });

  const again = await signInWithCode(U, mailer, "ada6@audit.test");
  assert.equal(again.status, 200);
  assert.deepEqual((await recorded(ada.org, "auth.sign-in", (r) => r.result === "succeeded")).map((r) => r.result), ["succeeded", "failed"]);
  const out = await fetch(U + "/auth/api/sign-out", { method: "POST", headers: { "content-type": "application/json", origin: U, cookie: again.cookie, "x-forwarded-for": "203.0.113.9" }, body: "{}" });
  assert.equal(out.status, 200);
  assert.equal((await recorded(ada.org, "auth.sign-out"))[0].sourceIp, "203.0.113.9");

  const stored = JSON.stringify((await pool.query("select * from geass_audit where organization_id = $1", [ada.org])).rows);
  const session = decodeURIComponent(again.cookie).match(/session_token=([^;.]+)/)[1];
  for (const secret of [wrong, code, session]) {
    assert.ok(!stored.includes(secret), "no code or session is stored");
    assert.ok(!logged.some((line) => line.includes(secret)), "nor logged");
  }
});

test("a stranger who tries many codes cannot fill the log", { skip: !databaseURL }, async () => {
  const { org } = await owner("ada9");
  for (let i = 0; i < 14; i++) assert.ok((await post("/sign-in/email-otp", { email: "ada9@audit.test", otp: "000000" })).status >= 400);
  const failed = async () => (await call("list", org, { action: "auth.sign-in", result: "failed" })).data.records;
  let records = [];
  for (let i = 0; i < 100 && !records.some((r) => r.actorType === "system"); i++) {
    await new Promise((resolve) => setTimeout(resolve, 50));
    records = await failed();
  }
  assert.equal(records.filter((r) => r.actorType === "user").length, 10);
  assert.equal(records.find((r) => r.actorType === "system")?.detail, "4 more failed sign-ins in one hour");
});

test("a store that fails does not fail the request, and the record is in the log", { skip: !databaseURL }, async () => {
  const ada = await owner("ada7");
  await recorded(ada.org, "organization.create");
  await pool.query("alter table geass_audit rename to geass_audit_away");
  try {
    assert.equal((await post("/organization/update", { data: { name: "New" } }, ada.cookie)).status, 200);
    await new Promise((resolve) => setTimeout(resolve, 200));
  } finally {
    await pool.query("alter table geass_audit_away rename to geass_audit");
  }
  assert.ok(logged.some((line) => line.includes("could not store an audit record") && line.includes('"organization.update"')));
});
