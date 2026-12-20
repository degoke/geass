// Email checks and password resets against a local Mailpit (SMTP on 1025, API on 8025). Needs TEST_DATABASE_URL, which
// the test empties. It reads only the messages sent to its own addresses, and deletes none.
import { test, before, after } from "node:test";
import assert from "node:assert/strict";
import { randomBytes } from "node:crypto";
import pg from "pg";

const databaseURL = process.env.TEST_DATABASE_URL;
const mailpit = process.env.MAILPIT_URL || "http://127.0.0.1:8025";
const smtpHost = process.env.MAILPIT_SMTP_HOST || "127.0.0.1";
const reachable = await fetch(`${mailpit}/api/v1/info`).then((r) => r.ok, () => false);
const skip = !databaseURL || !reachable ? "needs TEST_DATABASE_URL and a Mailpit" : false;
const port = 3980 + Math.floor(Math.random() * 9);
const U = `http://localhost:${port}`;
let server;

before(async () => {
  if (skip) return;
  const admin = new pg.Client({ connectionString: databaseURL });
  await admin.connect();
  await admin.query("drop schema public cascade; create schema public");
  await admin.end();
  const env = {
    BASE_URL: U, INTERNAL_TOKEN: "internal", BETTER_AUTH_SECRET: randomBytes(32).toString("hex"), DATABASE_URL: databaseURL,
    SMTP_HOST: smtpHost, SMTP_PORT: "1025", SMTP_SECURITY: "none", MAIL_FROM: "Geass <no-reply@geass.test>",
  };
  Object.assign(process.env, env);
  const { makeServer } = await import("../src/server.js");
  ({ server } = await makeServer(env));
  await new Promise((resolve) => server.listen(port, resolve));
});
after(() => server?.close());

const cookieOf = (res) => res.headers.getSetCookie().map((c) => c.split(";")[0]).join("; ");
const post = (path, body, cookie = "") =>
  fetch(U + path, { method: "POST", redirect: "manual", headers: { "content-type": "application/json", origin: U, cookie }, body: JSON.stringify(body) });

// linkIn waits for a message to the address with the subject, and returns the first link in it.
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

test("a new account signs in only after its email is confirmed", { skip }, async () => {
  const email = `ada-${randomBytes(4).toString("hex")}@mail.test`;
  const up = await post("/auth/api/sign-up/email", { name: "Ada", email, password: "correct horse battery" });
  assert.equal(up.status, 200);
  assert.equal((await up.json()).token, null, "no session before the email is confirmed");
  assert.equal((await post("/auth/api/sign-in/email", { email, password: "correct horse battery" })).status, 403);

  const verify = await fetch(await linkIn(email, "Confirm your Geass email"), { redirect: "manual" });
  assert.ok(verify.status === 302 || verify.status === 200, `verify answered ${verify.status}`);
  const session = await (await fetch(U + "/auth/api/get-session", { headers: { cookie: cookieOf(verify) } })).json();
  assert.equal(session.user.emailVerified, true);
  assert.equal((await post("/auth/api/sign-in/email", { email, password: "correct horse battery" })).status, 200);
});

test("a password is reset through the emailed link", { skip }, async () => {
  const email = `bob-${randomBytes(4).toString("hex")}@mail.test`;
  await post("/auth/api/sign-up/email", { name: "Bob", email, password: "correct horse battery" });
  await fetch(await linkIn(email, "Confirm your Geass email"), { redirect: "manual" });

  assert.equal((await post("/auth/api/request-password-reset", { email, redirectTo: "/auth/reset-password" })).status, 200);
  const reset = await fetch(await linkIn(email, "Reset your Geass password"), { redirect: "manual" });
  const target = new URL(reset.headers.get("location"), U);
  assert.equal(target.pathname, "/auth/reset-password");
  const token = target.searchParams.get("token");
  assert.ok(token);
  assert.equal((await post("/auth/api/reset-password", { newPassword: "a brand new password", token })).status, 200);
  assert.equal((await post("/auth/api/sign-in/email", { email, password: "correct horse battery" })).status, 401);
  assert.equal((await post("/auth/api/sign-in/email", { email, password: "a brand new password" })).status, 200);
  assert.equal((await post("/auth/api/reset-password", { newPassword: "another one entirely", token })).status, 400, "a link works once");
});
