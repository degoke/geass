// Two-factor sign-in and passkeys. Needs TEST_DATABASE_URL, which the test empties.
import { test, before, after } from "node:test";
import assert from "node:assert/strict";
import { randomBytes } from "node:crypto";
import pg from "pg";
import { createOTP } from "@better-auth/utils/otp";
import { base32 } from "@better-auth/utils/base32";

const databaseURL = process.env.TEST_DATABASE_URL;
const port = 3930 + Math.floor(Math.random() * 9);
const U = `http://localhost:${port}`;
const password = "correct horse battery";
let server;

before(async () => {
  if (!databaseURL) return;
  const admin = new pg.Client({ connectionString: databaseURL });
  await admin.connect();
  await admin.query("drop schema public cascade; create schema public");
  await admin.end();
  const env = { BASE_URL: U, INTERNAL_TOKEN: "internal", BETTER_AUTH_SECRET: randomBytes(32).toString("hex"), DATABASE_URL: databaseURL, SMTP_HOST: "" };
  Object.assign(process.env, env);
  const { makeServer } = await import("../src/server.js");
  ({ server } = await makeServer(env));
  await new Promise((resolve) => server.listen(port, resolve));
});
after(() => server?.close());

const cookieOf = (res) => res.headers.getSetCookie().map((c) => c.split(";")[0]).join("; ");
const hasSession = (res) => res.headers.getSetCookie().some((c) => c.startsWith("better-auth.session_token=") && !c.includes("Max-Age=0"));
async function post(path, body, cookie = "") {
  const res = await fetch(U + "/auth/api" + path, { method: "POST", headers: { "content-type": "application/json", origin: U, cookie }, body: JSON.stringify(body) });
  return { status: res.status, data: await res.json().catch(() => null), res };
}
const codeOf = (totpURI) => createOTP(new TextDecoder().decode(base32.decode(new URL(totpURI).searchParams.get("secret")))).totp();

test("a person with two-factor sign-in needs the code, and a trusted device skips it", { skip: !databaseURL }, async () => {
  const up = await post("/sign-up/email", { name: "Ada", email: "ada@two.test", password });
  const ada = cookieOf(up.res);
  const org = (await post("/organization/create", { name: "Acme", slug: "acme-2fa" }, ada)).data;

  assert.equal((await post("/two-factor/enable", { password: "wrong password" }, ada)).status, 400, "the password is checked");
  const enabled = await post("/two-factor/enable", { password }, ada);
  assert.equal(enabled.status, 200);
  assert.match(enabled.data.totpURI, /^otpauth:\/\/totp\/Geass:/);
  assert.equal(enabled.data.backupCodes.length, 10);
  assert.equal((await post("/two-factor/verify-totp", { code: await codeOf(enabled.data.totpURI) }, ada)).status, 200, "the first code turns it on");

  const signIn = await post("/sign-in/email", { email: "ada@two.test", password });
  assert.equal(signIn.data.twoFactorRedirect, true);
  assert.equal(hasSession(signIn.res), false, "no session before the code");
  const pending = cookieOf(signIn.res);
  assert.equal((await post("/two-factor/verify-totp", { code: "000000" }, pending)).status, 401);
  const verified = await post("/two-factor/verify-totp", { code: await codeOf(enabled.data.totpURI) }, pending);
  assert.equal(verified.status, 200);
  assert.equal(hasSession(verified.res), true);

  const backup = await post("/sign-in/email", { email: "ada@two.test", password });
  const used = await post("/two-factor/verify-backup-code", { code: enabled.data.backupCodes[0] }, cookieOf(backup.res));
  assert.equal(used.status, 200, "a backup code works once");
  const again = await post("/sign-in/email", { email: "ada@two.test", password });
  assert.notEqual((await post("/two-factor/verify-backup-code", { code: enabled.data.backupCodes[0] }, cookieOf(again.res))).status, 200);

  const first = await post("/sign-in/email", { email: "ada@two.test", password });
  assert.equal(first.data.twoFactorRedirect, true);
  const second = await post("/two-factor/verify-totp", { code: await codeOf(enabled.data.totpURI), trustDevice: true }, cookieOf(first.res));
  assert.equal(second.status, 200);
  assert.equal(hasSession(second.res), true);

  const trusted = second.res.headers.getSetCookie().map((c) => c.split(";")[0]).filter((c) => c.includes("trust_device")).join("; ");
  const trustedSignIn = await post("/sign-in/email", { email: "ada@two.test", password }, trusted);
  assert.equal(trustedSignIn.data.twoFactorRedirect, undefined, "a trusted device skips the code");

  assert.equal((await post("/two-factor/disable", { password }, cookieOf(verified.res))).status, 200);
  const plain = await post("/sign-in/email", { email: "ada@two.test", password });
  assert.equal(hasSession(plain.res), true, "off again, the password is enough");
});

test("a passkey is registered for this site, and the pages load the libraries", { skip: !databaseURL }, async () => {
  const up = await post("/sign-up/email", { name: "Bob", email: "bob@two.test", password });
  const res = await fetch(U + "/auth/api/passkey/generate-register-options?name=Laptop", { headers: { cookie: cookieOf(up.res) } });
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
