import { readFileSync } from "node:fs";

const style = `body{font-family:system-ui,sans-serif;max-width:24rem;margin:5rem auto;padding:0 1rem;color:#1b1f1d;background:#fff}
body.wide{max-width:44rem}
@media (prefers-color-scheme:dark){body{color:#e6ebe8;background:#0e1110}input,select{background:#1a1f1d;color:inherit}}
h1{font-size:1.4rem}h2{font-size:1.1rem;margin-top:2rem}label{display:block;margin:.8rem 0 .3rem}
input,select{width:100%;box-sizing:border-box;padding:.55rem;border:1px solid #9aa5a0;border-radius:6px;font-size:1rem}
button{margin-top:1.2rem;width:100%;padding:.65rem;border:0;border-radius:6px;background:#2f9e63;color:#fff;font-size:1rem;cursor:pointer}
button.small,select.small{width:auto;margin:0;padding:.35rem .7rem;font-size:.9rem}button.quiet{background:#7d8a84}button.danger{background:#c0392b}
pre{padding:.8rem;overflow-x:auto;background:#9aa5a020;border-radius:6px}
table{width:100%;border-collapse:collapse}td{padding:.45rem .3rem;border-bottom:1px solid #9aa5a040;vertical-align:middle}
td.actions{text-align:right;white-space:nowrap}.muted{opacity:.7}
p.error{color:#c0392b}.links{margin-top:1.2rem;font-size:.95rem}`;

const field = (name, label, type = "text", extra = "") =>
  `<label for="${name}">${label}</label><input id="${name}" name="${name}" type="${type}" required ${extra}>`;

const roleSelect = `<label for="role">Role</label><select id="role" name="role">
<option value="member">Member: reads the dashboard</option><option value="admin">Admin: changes everything</option>
<option value="owner">Owner: also changes owners</option></select>`;

// A page is either a form, which browser.js runs against one Better Auth endpoint, or an app, which browser.js
// builds from what the API returns.
const pages = {
  "sign-in": {
    title: "Sign in",
    form: `${field("email", "Email", "email", 'autocomplete="email"')}${field("password", "Password", "password", 'autocomplete="current-password"')}
<button type="submit">Sign in</button>`,
    after: `<button type="button" id="passkey-sign-in" class="quiet">Sign in with a passkey</button>
<form id="two-factor" hidden><label for="code">Code from your authenticator app</label>
<input id="code" name="code" required autocomplete="one-time-code" inputmode="numeric">
<label><input type="checkbox" name="trust" style="width:auto"> Trust this device for 30 days</label>
<button type="submit">Verify</button><button type="button" id="use-backup" class="small quiet" style="margin-top:.6rem">Use a backup code</button>
<p class="error" role="alert" hidden></p></form>`,
    links: `<a href="/auth/sign-up" data-keep-next>Create an account</a> · <a href="/auth/forgot-password">Forgot your password?</a>`,
  },
  "sign-up": {
    title: "Create your account",
    form: `${field("name", "Name", "text", 'autocomplete="name"')}${field("email", "Email", "email", 'autocomplete="email"')}
${field("password", "Password", "password", 'autocomplete="new-password" minlength="8"')}<button type="submit">Create account</button>`,
    links: `<a href="/auth/sign-in" data-keep-next>Sign in instead</a>`,
  },
  "new-organization": {
    title: "Name your organization",
    form: `${field("name", "Organization name", "text", 'autocomplete="organization"')}<button type="submit">Continue</button>`,
    links: "",
  },
  "forgot-password": {
    title: "Reset your password",
    form: `${field("email", "Email", "email", 'autocomplete="email"')}<button type="submit">Send the link</button>`,
    links: `<a href="/auth/sign-in">Back to sign in</a>`,
  },
  "reset-password": {
    title: "Choose a new password",
    form: `${field("password", "New password", "password", 'autocomplete="new-password" minlength="8"')}<button type="submit">Save password</button>`,
    links: "",
  },
  "sign-out": { title: "Signing out", app: "" },
  organization: {
    title: "Organization",
    wide: true,
    app: `<div id="switch" hidden><label for="organizations">Organization</label><select id="organizations"></select>
<button type="button" id="switch-button" class="small">Switch</button></div>
<h2>People</h2><table><tbody id="members"></tbody></table>
<section id="invite-section" hidden><h2>Invite a person</h2><form id="invite">${field("email", "Email", "email", 'autocomplete="off"')}${roleSelect}
<button type="submit">Send the invitation</button></form>
<h2>Invitations</h2><table><tbody id="invitations"></tbody></table></section>
<section id="delete-section" hidden><h2>Delete the organization</h2>
<form id="delete-organization"><p>Deleting the organization deletes its cluster and everything in it.</p>
<label for="confirm-name">Type the organization's name</label><input id="confirm-name" name="confirmName" required autocomplete="off">
<button type="submit" class="danger">Delete the organization</button></form></section>
<p class="error" role="alert" hidden></p>
<p class="links"><a href="/">Back to the console</a> · <a href="/auth/security">Sign-in security</a> · <button type="button" id="leave" class="small quiet">Leave the organization</button></p>`,
  },
  security: {
    title: "Sign-in security",
    wide: true,
    app: `<h2>Two-factor sign-in</h2><p id="two-factor-status"></p>
<form id="two-factor-enable" hidden>${field("password", "Password", "password", 'autocomplete="current-password"')}<button type="submit">Turn on</button></form>
<div id="two-factor-setup" hidden><p>Scan the code with your authenticator app, or enter the key.</p><div id="qr"></div><pre id="totp-key"></pre>
<form id="two-factor-confirm">${field("totp", "Code from the app", "text", 'autocomplete="one-time-code" inputmode="numeric"')}<button type="submit">Verify</button></form></div>
<div id="backup-codes" hidden><p>Keep these backup codes. Each one signs you in once.</p><pre id="backup-list"></pre></div>
<form id="two-factor-disable" hidden><label for="off-password">Password</label><input id="off-password" name="password" type="password" required autocomplete="current-password">
<button type="submit" class="quiet">Turn off</button></form>
<h2>Passkeys</h2><table><tbody id="passkeys"></tbody></table>
<form id="passkey-add">${field("passkey-name", "Passkey name", "text", 'autocomplete="off" placeholder="Work laptop"')}<button type="submit">Add a passkey</button></form>
<p class="error" role="alert" hidden></p>
<p class="links"><a href="/">Back to the console</a></p>`,
  },
  device: {
    title: "Sign in the command line",
    app: `<form id="device"><label for="code">Code shown by the command line</label><input id="code" name="code" required autocomplete="off">
<button type="submit">Continue</button></form><p id="device-check" hidden></p><div id="device-choices" hidden>
<button type="button" id="device-approve">Approve</button><button type="button" id="device-deny" class="quiet">Deny</button></div>
<p class="error" role="alert" hidden></p>`,
  },
  "accept-invitation": {
    title: "Invitation",
    app: `<p id="invitation">Loading…</p><div id="choices" hidden><button type="button" id="accept">Accept</button>
<button type="button" id="decline" class="quiet">Decline</button></div><p class="error" role="alert" hidden></p>
<p class="links" id="signed-out" hidden><a href="/auth/sign-in" data-keep-next>Sign in</a> or <a href="/auth/sign-up" data-keep-next>create an account</a> with the address the invitation went to.</p>`,
  },
};

export const pageNames = Object.keys(pages);

/** page is the HTML of one of geass-auth's pages. mail says whether geass-auth sends email. */
export function page(name, { mail = false } = {}) {
  const p = pages[name];
  const body = p.form !== undefined
    ? `<form id="main">${p.form}<p class="error" role="alert" hidden></p></form>${p.after ?? ""}<p class="links">${p.links}</p>`
    : p.app;
  return `<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>${p.title} · Geass</title><style>${style}</style><script type="module" src="/auth/assets/app.js"></script></head>
<body data-page="${name}" data-mail="${mail ? "on" : "off"}"${p.wide ? ' class="wide"' : ""}><h1>${p.title}</h1>${body}</body></html>`;
}

export const pageCSP = "default-src 'none'; script-src 'self'; style-src 'unsafe-inline'; connect-src 'self'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'";

// browser.js runs the pages in the browser, against Better Auth's endpoints.
export const appJS = readFileSync(new URL("./browser.js", import.meta.url), "utf8");

// The libraries the pages load: SimpleWebAuthn for passkeys, and a QR code for the authenticator app.
const vendor = (path) => readFileSync(new URL("../node_modules/" + path, import.meta.url), "utf8");
export const assets = {
  "/auth/assets/webauthn.js": vendor("@simplewebauthn/browser/dist/bundle/index.umd.min.js"),
  "/auth/assets/qrcode.js": vendor("qrcode-generator/dist/qrcode.mjs"),
};
