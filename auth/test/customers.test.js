// The list of customers for the management server's dashboard. Needs TEST_DATABASE_URL, which the test empties.
import { test, before, after } from "node:test";
import assert from "node:assert/strict";
import { randomBytes } from "node:crypto";
import pg from "pg";
import { memoryMailer, signUpWithCode } from "./codes.js";
const mailer = memoryMailer();

const databaseURL = process.env.TEST_DATABASE_URL;
const port = 3950 + Math.floor(Math.random() * 9);
const U = `http://localhost:${port}`;
let server;
let pool;

before(async () => {
  if (!databaseURL) return;
  const admin = new pg.Client({ connectionString: databaseURL });
  await admin.connect();
  await admin.query("drop schema public cascade; create schema public");
  await admin.end();
  const env = { BASE_URL: U, INTERNAL_TOKEN: "internal", BETTER_AUTH_SECRET: randomBytes(32).toString("hex"), DATABASE_URL: databaseURL, SMTP_HOST: "" };
  Object.assign(process.env, env);
  ({ server, pool } = await (await import("../src/server.js")).makeServer(env, { mailer }));
  await new Promise((resolve) => server.listen(port, resolve));
});
after(() => server?.close());

const list = (headers) => fetch(`${U}/internal/customers`, { method: "POST", headers, body: "{}" });
const internal = { authorization: "Bearer internal", "x-geass-internal": "1" };

test("each organization is listed with its owner and how many people it has, and nothing secret", { skip: !databaseURL }, async () => {
  const ada = await signUpWithCode(U, mailer, "Ada", "ada@customers.test");
  const bob = await signUpWithCode(U, mailer, "Bob", "bob@customers.test");
  const made = await fetch(`${U}/auth/api/organization/create`, {
    method: "POST", headers: { "content-type": "application/json", origin: U, cookie: ada.cookie }, body: JSON.stringify({ name: "Acme", slug: "acme" }),
  });
  const org = await made.json();
  await pool.query(`insert into "member" (id, "organizationId", "userId", role, "createdAt") values ('m-bob', $1, $2, 'member', now())`, [org.id, bob.data.user.id]);

  const res = await list(internal);
  assert.equal(res.status, 200);
  const { customers } = await res.json();
  assert.equal(customers.length, 1);
  assert.deepEqual(Object.keys(customers[0]).sort(), ["createdAt", "id", "name", "ownerEmail", "ownerName", "people"]);
  assert.deepEqual({ ...customers[0], createdAt: null }, { id: org.id, name: "Acme", createdAt: null, ownerName: "Ada", ownerEmail: "ada@customers.test", people: 2 });
});

test("an organization whose owner is gone is still listed", { skip: !databaseURL }, async () => {
  await pool.query(`delete from "member" where role = 'owner'`);
  const { customers } = await (await list(internal)).json();
  assert.equal(customers[0].ownerEmail, null);
  assert.equal(customers[0].people, 1);
});

test("only the internal token opens the list", { skip: !databaseURL }, async () => {
  assert.equal((await list({ ...internal, authorization: "Bearer wrong" })).status, 401);
  assert.equal((await list({ "x-geass-internal": "1" })).status, 401);
  assert.equal((await list({ authorization: "Bearer internal" })).status, 404);
});
