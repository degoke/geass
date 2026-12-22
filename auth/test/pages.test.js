// The pages' HTML, without a database.
import { test } from "node:test";
import assert from "node:assert/strict";
import { fonts, page, pageCSP, pageNames } from "../src/pages.js";

test("the pages use the dashboard's theme, logo, and fonts, and have no password", () => {
  for (const name of pageNames) {
    const html = page(name);
    assert.match(html, /<script src="\/theme-init.js"><\/script>/, `${name} loads the dashboard's theme script`);
    assert.match(html, /geass-logo-light\.svg.*geass-logo-dark\.svg/s, `${name} shows the logo`);
    assert.doesNotMatch(html, /type="password"/, `${name} asks for no password`);
  }
  assert.ok(!pageNames.includes("forgot-password") && !pageNames.includes("reset-password"));
  assert.equal(Object.keys(fonts).length, 3);
  for (const body of Object.values(fonts)) assert.ok(body.length > 10_000);
  assert.match(pageCSP, /font-src 'self'/);
  assert.match(pageCSP, /img-src 'self'/);
});

test("sign-in and sign-up ask for a code by email, and offer Google, GitHub, and passkeys", () => {
  const signIn = page("sign-in");
  assert.match(signIn, /Email me a code/);
  assert.match(signIn, /data-social="google" disabled/, "Google shows, turned off until it is set up");
  assert.match(signIn, /data-social="github" disabled/);
  assert.match(signIn, /Sign in with a passkey/);
  assert.match(page("sign-in", { social: ["github"] }), /data-social="github">/, "GitHub works once its app is set");

  const signUp = page("sign-up", { social: ["google"] });
  assert.match(signUp, /id="name"/);
  assert.match(signUp, /Email me a code/);
  assert.match(signUp, /data-social="google">/);
});
