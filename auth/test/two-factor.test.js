// Two-factor sign-in after an email code, and passkeys. Needs TEST_DATABASE_URL, which the test empties.
import { test, before, after } from "node:test";
import assert from "node:assert/strict";
import { randomBytes } from "node:crypto";
import pg from "pg";
import { createOTP } from "@better-auth/utils/otp";
import { base32 } from "@better-auth/utils/base32";
import { memoryMailer, signUpWithCode, signInWithCode } from "./codes.js";

const databaseURL = process.env.TEST_DATABASE_URL;
const port = 3930 + Math.floor(Math.random() * 9);
const U = `http://localhost:${port}`;
const mailer = memoryMailer();
let server;
let pool;

before(async () => {
  if (!databaseURL) return;
  const admin = new pg.Client({ connectionString: databaseURL });
  await admin.connect();
  await admin.query("drop schema public cascade; create schema public");
  await admin.end();
  const env = { BASE_URL: U, INTERNAL_TOKEN: "internal", BETTER_AUTH_SECRET: randomBytes(32).toString("hex"), DATABASE_URL: databaseURL };
  Object.assign(process.env, env);
  const { makeServer } = await import("../src/server.js");
  ({ server, pool } = await makeServer(env, { mailer }));
  await new Promise((resolve) => server.listen(port, resolve));
});
after(() => server?.close());

const hasSession = (res) => res.headers.getSetCookie().some((c) => c.startsWith("better-auth.session_token=") && !c.includes("Max-Age=0"));
const cookieOf = (res) => res.headers.getSetCookie().map((c) => c.split(";")[0]).join("; ");
async function post(path, body, cookie = "") {
  const res = await fetch(U + "/auth/api" + path, { method: "POST", headers: { "content-type": "application/json", origin: U, cookie }, body: JSON.stringify(body) });
  return { status: res.status, data: await res.json().catch(() => null), res };
}
const codeOf = (totpURI) => createOTP(new TextDecoder().decode(base32.decode(new URL(totpURI).searchParams.get("secret")))).totp();

test("after the email code, a person with two-factor sign-in needs the app's code, and a trusted device skips it", { skip: !databaseURL }, async () => {
  const ada = (await signUpWithCode(U, mailer, "Ada", "ada@two.test")).cookie;
  await post("/organization/create", { name: "Acme", slug: "acme-2fa" }, ada);

  const enabled = await post("/two-factor/enable", {}, ada);
  assert.equal(enabled.status, 200, "no password to give");
  assert.match(enabled.data.totpURI, /^otpauth:\/\/totp\/Geass:/);
  assert.equal(enabled.data.backupCodes.length, 10);
  assert.equal((await post("/two-factor/verify-totp", { code: await codeOf(enabled.data.totpURI) }, ada)).status, 200, "the first code turns it on");

  const signIn = await signInWithCode(U, mailer, "ada@two.test");
  assert.equal(signIn.status, 200);
  assert.equal(signIn.data.twoFactorRedirect, true, "the email code is not enough");
  assert.equal(hasSession(signIn.res), false, "no session before the app's code");
  const pending = signIn.cookie;
  assert.equal((await post("/two-factor/verify-totp", { code: "000000" }, pending)).status, 401);
  const verified = await post("/two-factor/verify-totp", { code: await codeOf(enabled.data.totpURI) }, pending);
  assert.equal(verified.status, 200);
  assert.equal(hasSession(verified.res), true);

  const backup = await signInWithCode(U, mailer, "ada@two.test");
  assert.equal((await post("/two-factor/verify-backup-code", { code: enabled.data.backupCodes[0] }, backup.cookie)).status, 200, "a backup code works once");
  const again = await signInWithCode(U, mailer, "ada@two.test");
  assert.notEqual((await post("/two-factor/verify-backup-code", { code: enabled.data.backupCodes[0] }, again.cookie)).status, 200);

  const first = await signInWithCode(U, mailer, "ada@two.test");
  const second = await post("/two-factor/verify-totp", { code: await codeOf(enabled.data.totpURI), trustDevice: true }, first.cookie);
  assert.equal(hasSession(second.res), true);
  const trusted = second.res.headers.getSetCookie().map((c) => c.split(";")[0]).filter((c) => c.includes("trust_device")).join("; ");
  const trustedSignIn = await signInWithCode(U, mailer, "ada@two.test", trusted);
  assert.equal(trustedSignIn.data.twoFactorRedirect, undefined, "a trusted device skips the app's code");
  assert.equal(hasSession(trustedSignIn.res), true);

  const old = cookieOf(verified.res);
  await pool.query(`update "session" set "createdAt" = now() - interval '11 minutes' where "userId" = (select id from "user" where email = $1)`, ["ada@two.test"]);
  const stale = await post("/two-factor/disable", {}, old);
  assert.equal(stale.status, 403, "a session older than 10 minutes cannot turn it off");
  assert.equal(stale.data.code, "SIGN_IN_AGAIN");

  const latest = await signInWithCode(U, mailer, "ada@two.test");
  const recent = await post("/two-factor/verify-backup-code", { code: enabled.data.backupCodes[1] }, latest.cookie);
  assert.equal((await post("/two-factor/disable", {}, cookieOf(recent.res))).status, 200, "a new session can");
  const plain = await signInWithCode(U, mailer, "ada@two.test");
  assert.equal(plain.data.twoFactorRedirect, undefined, "off again, the email code is enough");
  assert.equal(hasSession(plain.res), true);
});

test("a passkey is registered for this site, and the pages load the libraries", { skip: !databaseURL }, async () => {
  const bob = (await signUpWithCode(U, mailer, "Bob", "bob@two.test")).cookie;
  const res = await fetch(U + "/auth/api/passkey/generate-register-options?name=Laptop", { headers: { cookie: bob } });
  assert.equal(res.status, 200);
  const options = await res.json();
  assert.equal(options.rp.id, "localhost");
  assert.equal(options.rp.name, "Geass");
  assert.equal((await fetch(U + "/auth/api/passkey/generate-register-options")).status, 401, "only for a signed-in person");
  const signIn = await fetch(U + "/auth/api/passkey/generate-authenticate-options");
  assert.equal(signIn.status, 200, "signing in with a passkey starts signed out");
  for (const path of ["/auth/assets/webauthn.js", "/auth/assets/qrcode.js", "/auth/security"]) {
    assert.equal((await fetch(U + path)).status, 200, path);
  }
});
