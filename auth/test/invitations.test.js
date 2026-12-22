// Invitations and role changes, with email through a local Mailpit, and what a customer's dashboard sees after each.
// Needs TEST_DATABASE_URL, which the test empties, and a Mailpit. It reads only the messages to its own addresses.
import { test, before, after } from "node:test";
import assert from "node:assert/strict";
import { randomBytes } from "node:crypto";
import pg from "pg";

const databaseURL = process.env.TEST_DATABASE_URL;
const mailpit = process.env.MAILPIT_URL || "http://127.0.0.1:8025";
const reachable = await fetch(`${mailpit}/api/v1/info`).then((r) => r.ok, () => false);
const skip = !databaseURL || !reachable ? "needs TEST_DATABASE_URL and a Mailpit" : false;
const port = 3970 + Math.floor(Math.random() * 9);
const U = `http://localhost:${port}`;
const run = randomBytes(3).toString("hex");
let server;

before(async () => {
  if (skip) return;
  const admin = new pg.Client({ connectionString: databaseURL });
  await admin.connect();
  await admin.query("drop schema public cascade; create schema public");
  await admin.end();
  const env = {
    BASE_URL: U, INTERNAL_TOKEN: "internal", BETTER_AUTH_SECRET: randomBytes(32).toString("hex"), DATABASE_URL: databaseURL,
    SMTP_HOST: process.env.MAILPIT_SMTP_HOST || "127.0.0.1", SMTP_PORT: "1025", SMTP_SECURITY: "none", MAIL_FROM: "Geass <no-reply@geass.test>",
  };
  Object.assign(process.env, env);
  const { makeServer } = await import("../src/server.js");
  ({ server } = await makeServer(env));
  await new Promise((resolve) => server.listen(port, resolve));
});
after(() => server?.close());

const cookieOf = (res) => res.headers.getSetCookie().map((c) => c.split(";")[0]).join("; ");
const post = async (path, body, cookie = "") => {
  const res = await fetch(U + "/auth/api" + path, { method: "POST", redirect: "manual", headers: { "content-type": "application/json", origin: U, cookie }, body: JSON.stringify(body) });
  return { status: res.status, data: await res.json().catch(() => null), res };
};

// textIn waits for a message to the address with the subject, and returns its text.
async function textIn(to, subject) {
  for (let i = 0; i < 50; i++) {
    const found = await (await fetch(`${mailpit}/api/v1/search?query=${encodeURIComponent(`to:"${to}" subject:"${subject}"`)}`)).json();
    if (found.messages?.length) return (await (await fetch(`${mailpit}/api/v1/message/${found.messages[0].ID}`)).json()).Text;
    await new Promise((r) => setTimeout(r, 200));
  }
  throw new Error(`no "${subject}" mail to ${to}`);
}
const linkIn = async (to, subject) => (await textIn(to, subject)).match(/https?:\/\/\S+/)[0];

// person creates an account with the code from the email, and returns a session cookie.
async function person(name) {
  const email = `${name}-${run}@mail.test`;
  await fetch(U + "/auth/api/email-otp/send-verification-otp", {
    method: "POST", headers: { "content-type": "application/json", origin: U, "x-geass-sign-up": "1" }, body: JSON.stringify({ email, type: "sign-in" }),
  });
  const otp = (await textIn(email, "is your Geass code")).match(/\b\d{6}\b/)[0];
  const signIn = await post("/sign-in/email-otp", { email, name, otp });
  assert.equal(signIn.status, 200);
  return { email, cookie: cookieOf(signIn.res) };
}

// roleOf is the role the console sees for a person, as the front door checks it on each command line request.
async function roleOf(cookie, organizationId) {
  const session = await (await fetch(`${U}/auth/api/get-session`, { headers: { cookie } })).json();
  const res = await fetch(U + "/internal/members/role", {
    method: "POST", headers: { authorization: "Bearer internal", "content-type": "application/json", "x-geass-internal": "1" },
    body: JSON.stringify({ userId: session.user.id, organizationId }),
  });
  return res.status === 200 ? (await res.json()).role : null;
}

test("an invited person joins, and the console follows their role until they are removed", { skip }, async () => {
  const owner = await person("ada");
  const org = await post("/organization/create", { name: "Acme", slug: `acme-${run}` }, owner.cookie);
  assert.equal(org.status, 200);

  const bobEmail = `bob-${run}@mail.test`;
  const invited = await post("/organization/invite-member", { email: bobEmail, role: "member" }, owner.cookie);
  assert.equal(invited.status, 200, JSON.stringify(invited.data));
  const link = new URL(await linkIn(bobEmail, "Join Acme on Geass"));
  assert.equal(link.pathname, "/auth/accept-invitation");
  const invitationId = link.searchParams.get("id");

  const bob = await person("bob");
  const seen = await (await fetch(`${U}/auth/api/organization/get-invitation?id=${invitationId}`, { headers: { cookie: bob.cookie } })).json();
  assert.equal(seen.organizationName, "Acme");
  assert.equal((await post("/organization/accept-invitation", { invitationId }, bob.cookie)).status, 200);

  assert.equal(await roleOf(bob.cookie, org.data.id), "member");

  assert.equal((await post("/organization/invite-member", { email: `eve-${run}@mail.test`, role: "member" }, bob.cookie)).status, 403, "a member cannot invite");
  const full = await (await fetch(`${U}/auth/api/organization/get-full-organization`, { headers: { cookie: owner.cookie } })).json();
  const bobMember = full.members.find((m) => m.user.email === bobEmail);
  const ownerMember = full.members.find((m) => m.user.email === owner.email);
  assert.equal((await post("/organization/update-member-role", { memberId: ownerMember.id, role: "member" }, bob.cookie)).status, 403, "a member cannot change roles");

  assert.equal((await post("/organization/update-member-role", { memberId: bobMember.id, role: "admin" }, owner.cookie)).status, 200);
  assert.equal(await roleOf(bob.cookie, org.data.id), "admin", "the next request sees the new role");

  const own = await post("/organization/create", { name: "Bob's shop", slug: `bob-${run}` }, bob.cookie);
  assert.equal(own.status, 200, "a person invited elsewhere can still make an organization of their own");
  assert.notEqual((await post("/organization/create", { name: "Bob's second", slug: `bob2-${run}` }, bob.cookie)).status, 200, "but only one");

  assert.equal((await post("/organization/remove-member", { memberIdOrEmail: bobMember.id, organizationId: org.data.id }, owner.cookie)).status, 200);
  assert.equal(await roleOf(bob.cookie, org.data.id), null, "after removal the console refuses the person");
});
