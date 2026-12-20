// Invitations and role changes, with email through a local Mailpit, and what a customer's dashboard sees after each.
// Needs TEST_DATABASE_URL, which the test empties, and a Mailpit. It reads only the messages to its own addresses.
import { test, before, after } from "node:test";
import assert from "node:assert/strict";
import { createHash, randomBytes } from "node:crypto";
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
const claimsOf = (jwt) => JSON.parse(Buffer.from(jwt.split(".")[1], "base64url").toString());

async function linkIn(to, subject) {
  for (let i = 0; i < 50; i++) {
    const found = await (await fetch(`${mailpit}/api/v1/search?query=${encodeURIComponent(`to:"${to}" subject:"${subject}"`)}`)).json();
    if (found.messages?.length) {
      const message = await (await fetch(`${mailpit}/api/v1/message/${found.messages[0].ID}`)).json();
      return message.Text.match(/https?:\/\/\S+/)[0];
    }
    await new Promise((r) => setTimeout(r, 200));
  }
  throw new Error(`no "${subject}" mail to ${to}`);
}

// person signs up, confirms the address from the email, and returns a session cookie.
async function person(name) {
  const email = `${name}-${run}@mail.test`;
  await post("/sign-up/email", { name, email, password: "correct horse battery" });
  await fetch(await linkIn(email, "Confirm your Geass email"), { redirect: "manual" });
  const signIn = await post("/sign-in/email", { email, password: "correct horse battery" });
  assert.equal(signIn.status, 200);
  return { email, cookie: cookieOf(signIn.res) };
}

// dashboard signs a person in to the organization's dashboard, and returns the ID token's claims and a refresh token.
async function dashboard(client, cookie) {
  const verifier = randomBytes(32).toString("base64url");
  const redirect = "https://c-1.app.example.com/auth/oidc/callback";
  const q = new URLSearchParams({ response_type: "code", client_id: client.clientId, redirect_uri: redirect, scope: "openid email profile offline_access",
    state: "s", nonce: "n", code_challenge: createHash("sha256").update(verifier).digest("base64url"), code_challenge_method: "S256" });
  const authorize = await fetch(`${U}/auth/api/oauth2/authorize?${q}`, { redirect: "manual", headers: { cookie } });
  const code = new URL(authorize.headers.get("location") ?? (await authorize.json()).url).searchParams.get("code");
  return token(client, { grant_type: "authorization_code", code, redirect_uri: redirect, code_verifier: verifier });
}

async function token(client, form) {
  const res = await fetch(`${U}/auth/api/oauth2/token`, {
    method: "POST",
    headers: { "content-type": "application/x-www-form-urlencoded", authorization: "Basic " + Buffer.from(`${client.clientId}:${client.clientSecret}`).toString("base64") },
    body: new URLSearchParams(form),
  });
  const body = await res.json();
  assert.equal(res.status, 200, JSON.stringify(body));
  return { claims: claimsOf(body.id_token), refresh: body.refresh_token };
}

test("an invited person joins, and the dashboard follows their role until they are removed", { skip }, async () => {
  const owner = await person("ada");
  const org = await post("/organization/create", { name: "Acme", slug: `acme-${run}` }, owner.cookie);
  assert.equal(org.status, 200);
  const made = await fetch(U + "/internal/clients", {
    method: "POST", headers: { authorization: "Bearer internal", "content-type": "application/json", "x-session-cookie": owner.cookie, "x-geass-internal": "1" },
    body: JSON.stringify({ organizationId: org.data.id, origin: "https://c-1.app.example.com" }),
  });
  const client = await made.json();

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

  const asMember = await dashboard(client, bob.cookie);
  assert.equal(asMember.claims.organization_id, org.data.id);
  assert.equal(asMember.claims.org_role, "member");
  assert.ok(asMember.refresh, "a refresh token, so the dashboard can ask again");

  assert.equal((await post("/organization/invite-member", { email: `eve-${run}@mail.test`, role: "member" }, bob.cookie)).status, 403, "a member cannot invite");
  const full = await (await fetch(`${U}/auth/api/organization/get-full-organization`, { headers: { cookie: owner.cookie } })).json();
  const bobMember = full.members.find((m) => m.user.email === bobEmail);
  const ownerMember = full.members.find((m) => m.user.email === owner.email);
  assert.equal((await post("/organization/update-member-role", { memberId: ownerMember.id, role: "member" }, bob.cookie)).status, 403, "a member cannot change roles");

  assert.equal((await post("/organization/update-member-role", { memberId: bobMember.id, role: "admin" }, owner.cookie)).status, 200);
  const asAdmin = await token(client, { grant_type: "refresh_token", refresh_token: asMember.refresh });
  assert.equal(asAdmin.claims.org_role, "admin", "the dashboard's next refresh sees the new role");

  const own = await post("/organization/create", { name: "Bob's shop", slug: `bob-${run}` }, bob.cookie);
  assert.equal(own.status, 200, "a person invited elsewhere can still make an organization of their own");
  assert.notEqual((await post("/organization/create", { name: "Bob's second", slug: `bob2-${run}` }, bob.cookie)).status, 200, "but only one");

  assert.equal((await post("/organization/remove-member", { memberIdOrEmail: bobMember.id, organizationId: org.data.id }, owner.cookie)).status, 200);
  const removed = await token(client, { grant_type: "refresh_token", refresh_token: asAdmin.refresh }).catch((e) => ({ error: e }));
  assert.ok(removed.error || removed.claims.organization_id === undefined, "after removal the dashboard gets no organization, so it ends the session");
});
