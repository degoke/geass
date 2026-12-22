import { test } from "node:test";
import assert from "node:assert/strict";
import { escape, invitation, signInCode } from "../src/emails.js";

test("the code email has the code in both parts and the purpose in the text", () => {
  const signIn = signInCode({ code: "042917", signUp: false });
  assert.equal(signIn.subject, "042917 is your Geass code");
  assert.match(signIn.text, /sign in to Geass:\n\n042917\n/);
  assert.match(signIn.html, />042917</);
  assert.match(signIn.html, /Your code to sign in to Geass/);
  assert.equal(signIn.text.match(/\b\d{6}\b/)[0], "042917", "the tests read the first six digits in the text");

  const signUp = signInCode({ code: "042917", signUp: true });
  assert.match(signUp.text, /create your Geass account/);
  assert.match(signUp.html, /create your Geass account/);
  for (const m of [signIn, signUp]) {
    assert.match(m.text, /5 minutes/);
    assert.match(m.text, /If you did not ask for this code, ignore this email\./);
  }
});

test("the invitation has the link in both parts, and the first URL in the text is the link", () => {
  const link = "https://console.example.test/auth/accept-invitation?id=a%26b";
  const m = invitation({ link, organization: "Acme", inviterName: "Ada", inviterEmail: "ada@example.test" });
  assert.equal(m.subject, "Join Acme on Geass");
  assert.equal(m.text.match(/https?:\/\/\S+/)[0], link);
  assert.match(m.text, /Ada \(ada@example\.test\) invited you to the organization Acme on Geass\./);
  assert.match(m.text, /48 hours/);
  assert.equal(m.html.split(`href="${escape(link)}"`).length - 1, 2, "the button and the link under it");

  const nameless = invitation({ link, organization: "Acme", inviterName: "", inviterEmail: "ada@example.test" });
  assert.match(nameless.text, /^ada@example\.test invited you/);
});

test("the invitation escapes what people enter in the HTML", () => {
  const m = invitation({
    link: "https://console.example.test/auth/accept-invitation?id=x\"><script>",
    organization: `<img src=x onerror="alert(1)">&Co`,
    inviterName: "<b>Eve</b>",
    inviterEmail: "eve'@example.test",
  });
  assert.doesNotMatch(m.html, /<img src=x|<b>Eve|<script>|eve'@/);
  assert.match(m.html, /&lt;img src=x onerror=&quot;alert\(1\)&quot;&gt;&amp;Co/);
  assert.match(m.html, /&lt;b&gt;Eve&lt;\/b&gt; \(eve&#39;@example\.test\)/);
  assert.match(m.html, /id=x&quot;&gt;&lt;script&gt;/);
  assert.equal(m.subject, `Join <img src=x onerror="alert(1)">&Co on Geass`, "the subject is plain text");
});

test("escape covers the five HTML characters", () => {
  assert.equal(escape(`<a href="x">'&'</a>`), "&lt;a href=&quot;x&quot;&gt;&#39;&amp;&#39;&lt;/a&gt;");
});
