// Codes by email against a local Mailpit (SMTP on 1025, API on 8025). Needs TEST_DATABASE_URL, which the test empties. It
// reads only the messages sent to its own addresses, and deletes none.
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
const hasSession = (res) => res.headers.getSetCookie().some((c) => c.startsWith("better-auth.session_token=") && !c.includes("Max-Age=0"));
const post = (path, body, headers = {}) =>
  fetch(U + "/auth/api" + path, { method: "POST", redirect: "manual", headers: { "content-type": "application/json", origin: U, ...headers }, body: JSON.stringify(body) });
const signUp = { "x-geass-sign-up": "1" };
const address = (name) => `${name}-${randomBytes(4).toString("hex")}@mail.test`;

// messageTo waits for the newest message to the address with the subject, and returns it.
async function messageTo(to, subject, tries = 50) {
  for (let i = 0; i < tries; i++) {
    const found = await (await fetch(`${mailpit}/api/v1/search?query=${encodeURIComponent(`to:"${to}" subject:"${subject}"`)}`)).json();
    if (found.messages?.length) return (await fetch(`${mailpit}/api/v1/message/${found.messages[0].ID}`)).json();
    await new Promise((r) => setTimeout(r, 200));
  }
  throw new Error(`no "${subject}" mail to ${to}`);
}
const mailTo = async (to, subject, tries) => (await messageTo(to, subject, tries)).Text;
const codeTo = async (to) => (await mailTo(to, "is your Geass code")).match(/\b\d{6}\b/)[0];

test("the create-account page makes an account with a name and a code by email", { skip }, async () => {
  const email = address("eve");
  assert.equal((await post("/email-otp/send-verification-otp", { email, type: "sign-in" }, signUp)).status, 200);
  const first = await messageTo(email, "is your Geass code");
  assert.match(first.Text, /create your Geass account/);
  assert.match(first.HTML, new RegExp(`>${first.Text.match(/\b\d{6}\b/)[0]}<`), "the HTML part has the code");

  const nameless = await post("/sign-in/email-otp", { email, otp: await codeTo(email) });
  assert.equal(nameless.status, 400, "an account needs the name from the create-account page");
  assert.equal((await nameless.json()).code, "NAME_REQUIRED");

  await post("/email-otp/send-verification-otp", { email, type: "sign-in" }, signUp);
  await new Promise((r) => setTimeout(r, 300));
  const made = await post("/sign-in/email-otp", { email, name: "Eve", otp: await codeTo(email) });
  assert.equal(made.status, 200);
  assert.equal(hasSession(made), true);
  const session = await (await fetch(U + "/auth/api/get-session", { headers: { cookie: cookieOf(made) } })).json();
  assert.equal(session.user.name, "Eve");
  assert.equal(session.user.emailVerified, true, "the code confirmed the email");
  assert.equal((await post("/organization/create", { name: "Eve Co", slug: `eve-${randomBytes(3).toString("hex")}` }, { cookie: cookieOf(made) })).status, 200);
});

test("the sign-in page sends a code only to an account, and a code works once", { skip }, async () => {
  const email = address("cy");
  await post("/email-otp/send-verification-otp", { email, type: "sign-in" }, signUp);
  await post("/sign-in/email-otp", { email, name: "Cy", otp: await codeTo(email) });
  await new Promise((r) => setTimeout(r, 300));

  assert.equal((await post("/email-otp/send-verification-otp", { email, type: "sign-in" })).status, 200);
  assert.match(await mailTo(email, "is your Geass code"), /sign in to Geass/);
  const code = await codeTo(email);
  const wrong = await post("/sign-in/email-otp", { email, otp: code === "000000" ? "111111" : "000000" });
  assert.notEqual(wrong.status, 200);
  assert.equal(hasSession(wrong), false);
  const right = await post("/sign-in/email-otp", { email, otp: code });
  assert.equal(right.status, 200);
  assert.equal(hasSession(right), true);
  assert.equal((await post("/sign-in/email-otp", { email, otp: code })).status, 400, "a code works once");

  const stranger = address("nobody");
  assert.equal((await post("/email-otp/send-verification-otp", { email: stranger, type: "sign-in" })).status, 200, "the answer does not tell who has an account");
  await assert.rejects(mailTo(stranger, "is your Geass code", 15), "no code to an email without an account");

  for (const path of ["/email-otp/verify-email", "/forget-password/email-otp", "/email-otp/reset-password", "/email-otp/change-email"]) {
    assert.equal((await post(path, { email, otp: code })).status, 404, `${path} is closed`);
  }
});
