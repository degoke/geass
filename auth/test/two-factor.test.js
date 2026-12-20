// Two-factor sign-in and passkeys. Needs TEST_DATABASE_URL, which the test empties.
import { test, before, after } from "node:test";
import assert from "node:assert/strict";
import { createHash, randomBytes } from "node:crypto";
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

// oauthQuery is what the sign-in page sends from the address the authorize step sent the browser to.
function oauthQuery(location) {
  const params = new URL(location, U).searchParams;
  const names = new Set(params.getAll("ba_param"));
  const signed = new URLSearchParams();
  for (const [k, v] of params) if (k === "sig" || k === "ba_param" || names.has(k)) signed.append(k, v);
  return signed.toString();
}

test("a person with two-factor sign-in needs the code, and the dashboard sign-in continues after it", { skip: !databaseURL }, async () => {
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

  // A dashboard sign-in: the authorize step sends a signed-out browser to the sign-in page, which signs in with the
  // signed query, and the code step then continues to the dashboard.
  const made = await fetch(U + "/internal/clients", {
    method: "POST", headers: { authorization: "Bearer internal", "content-type": "application/json", "x-session-cookie": cookieOf(verified.res), "x-geass-internal": "1" },
    body: JSON.stringify({ organizationId: org.id, origin: "https://c-1.app.example.com" }),
  });
  assert.equal(made.status, 200);
  const { clientId } = await made.json();
  const redirect = "https://c-1.app.example.com/auth/oidc/callback";
  const challenge = createHash("sha256").update(randomBytes(32).toString("base64url")).digest("base64url");
  const q = new URLSearchParams({ response_type: "code", client_id: clientId, redirect_uri: redirect, scope: "openid email",
    state: "s", code_challenge: challenge, code_challenge_method: "S256" });
  const authorize = await fetch(`${U}/auth/api/oauth2/authorize?${q}`, { redirect: "manual", headers: { accept: "text/html", "sec-fetch-mode": "navigate" } });
  const toSignIn = authorize.headers.get("location") ?? (await authorize.json()).url;
  assert.match(toSignIn, /\/auth\/sign-in\?/);
  const query = oauthQuery(toSignIn);
  const first = await post("/sign-in/email", { email: "ada@two.test", password, oauth_query: query });
  assert.equal(first.data.twoFactorRedirect, true);
  const second = await post("/two-factor/verify-totp", { code: await codeOf(enabled.data.totpURI), trustDevice: true, oauth_query: query }, cookieOf(first.res));
  assert.equal(second.status, 200);
  const to = new URL(second.data.url);
  assert.equal(to.origin + to.pathname, redirect, "the code step continues to the dashboard");
  assert.ok(to.searchParams.get("code"));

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
