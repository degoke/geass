import { readFileSync } from "node:fs";

// The look of the dashboard's sign-in screen (dashboard-ui: styles.css, .rw-login). The tokens are geass-brand's. The
// dashboard's theme-init.js, which the console serves, sets data-mantine-color-scheme, so the theme follows the dashboard.
const style = `@font-face{font-family:"Space Grotesk Variable";font-style:normal;font-display:swap;font-weight:300 700;src:url(/auth/assets/fonts/space-grotesk-latin-wght-normal.woff2) format("woff2-variations");unicode-range:U+0000-00FF,U+0131,U+0152-0153,U+02BB-02BC,U+02C6,U+02DA,U+02DC,U+0304,U+0308,U+0329,U+2000-206F,U+20AC,U+2122,U+2191,U+2193,U+2212,U+2215,U+FEFF,U+FFFD}
@font-face{font-family:"Space Grotesk Variable";font-style:normal;font-display:swap;font-weight:300 700;src:url(/auth/assets/fonts/space-grotesk-latin-ext-wght-normal.woff2) format("woff2-variations");unicode-range:U+0100-02BA,U+02BD-02C5,U+02C7-02CC,U+02CE-02D7,U+02DD-02FF,U+0304,U+0308,U+0329,U+1D00-1DBF,U+1E00-1E9F,U+1EF2-1EFF,U+2020,U+20A0-20AB,U+20AD-20C0,U+2113,U+2C60-2C7F,U+A720-A7FF}
@font-face{font-family:"JetBrains Mono Variable";font-style:normal;font-display:swap;font-weight:100 800;src:url(/auth/assets/fonts/jetbrains-mono-latin-wght-normal.woff2) format("woff2-variations");unicode-range:U+0000-00FF,U+0131,U+0152-0153,U+02BB-02BC,U+02C6,U+02DA,U+02DC,U+0304,U+0308,U+0329,U+2000-206F,U+20AC,U+2122,U+2191,U+2193,U+2212,U+2215,U+FEFF,U+FFFD}
:root{color-scheme:light;--canvas:#fff;--surface:#fff;--subtle:#f4f4f2;--hover:#f4f4f2;--line:#e3e2de;--border:#d5d4cf;--text:#0a0a0a;--text-2:#45454b;--muted:#6b6b70;
--signal:#16935a;--signal-hover:#1ca468;--signal-text:#0f7a49;--on-signal:#fff;--critical:#c93c3c;--critical-text:#a32626;--critical-hover:#b33434;--grid:rgb(10 10 10/5%);
--sans:"Space Grotesk Variable","Space Grotesk",ui-sans-serif,system-ui,sans-serif;--mono:"JetBrains Mono Variable","JetBrains Mono",ui-monospace,SFMono-Regular,Menlo,monospace}
:root[data-mantine-color-scheme=dark]{color-scheme:dark;--canvas:#0a0a0a;--surface:#151515;--subtle:#111;--hover:#222;--line:#262626;--border:#333;--text:#f2f2f2;--text-2:#a1a1a1;--muted:#8f8f8f;
--signal:#7ce0a0;--signal-hover:#94e8b2;--signal-text:#7ce0a0;--on-signal:#151515;--critical:#ff8a8a;--critical-text:#ffb4b4;--grid:rgb(255 255 255/4.5%)}
*{box-sizing:border-box}html,body{min-height:100%}
body{margin:0;font:400 14px/1.45 var(--sans);color:var(--text);background-color:var(--canvas);-webkit-font-smoothing:antialiased;
background-image:linear-gradient(var(--grid) 1px,transparent 1px),linear-gradient(90deg,var(--grid) 1px,transparent 1px);background-size:48px 48px;background-position:center}
main{display:grid;place-items:center;min-height:100dvh;padding:20px}
.card{display:flex;flex-direction:column;gap:22px;width:100%;max-width:420px;padding:36px 36px 28px;border:1px solid var(--border);background:var(--surface)}
.card.wide{max-width:560px}
.logo{align-self:center;width:auto;height:30px;margin-bottom:4px}
:root[data-mantine-color-scheme=dark] .logo.light,:root:not([data-mantine-color-scheme=dark]) .logo.dark{display:none}
h1{margin:0;font-size:16px;font-weight:600;line-height:1.35;text-align:center}
h2{margin:0 0 2px;font-size:14px;font-weight:600;line-height:1.4}
section{display:flex;flex-direction:column;gap:12px;padding-top:20px;border-top:1px solid var(--line)}
form,.stack{display:flex;flex-direction:column;gap:16px;margin:0}
.stack.tight{gap:10px}
[hidden]{display:none!important}
p{margin:0}
label{display:block;margin-bottom:4px;font-weight:500}
input:not([type=checkbox]),select{display:block;width:100%;min-height:36px;padding:0 12px;border:1px solid var(--border);border-radius:0;background:var(--surface);color:var(--text);font:inherit;outline:none}
input::placeholder{color:var(--muted)}
input:focus{border-color:var(--signal);box-shadow:0 0 0 1px color-mix(in srgb,var(--signal) 35%,transparent)}
input.code{font-family:var(--mono);letter-spacing:.3em;text-align:center}
.check{display:flex;align-items:center;gap:8px;margin:0;font-weight:400;color:var(--text-2)}
.check input{width:16px;height:16px;margin:0;accent-color:var(--signal)}
button{display:inline-flex;align-items:center;justify-content:center;gap:8px;width:100%;height:32px;padding:0 12px;border:1px solid transparent;border-radius:0;
background:var(--signal);color:var(--on-signal);font:500 14px var(--sans);cursor:pointer}
button:hover{background:var(--signal-hover)}
button:disabled{opacity:.55;cursor:not-allowed}
button:focus-visible,a:focus-visible{outline:2px solid var(--signal);outline-offset:2px}
button.default{background:var(--surface);border-color:var(--border);color:var(--text)}
button.default:hover:not(:disabled){background:var(--hover)}
button.subtle{height:26px;background:transparent;color:var(--text-2);font-size:13px}
button.subtle:hover{background:var(--hover);color:var(--text)}
button.danger{background:var(--critical);color:#fff}button.danger:hover{background:var(--critical-hover,var(--critical))}
button.small{width:auto;height:28px;font-size:13px}
button svg{width:16px;height:16px;flex:none}
.row{display:flex;gap:8px}.row>button{flex:1}
.or{display:flex;align-items:center;gap:12px;color:var(--muted);font-size:12px}.or::before,.or::after{content:"";flex:1;border-top:1px solid var(--line)}
.who{display:flex;align-items:center;justify-content:space-between;gap:8px;padding:8px 12px;border:1px solid var(--line);background:var(--subtle)}
.who span{overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.who button{width:auto;height:auto;padding:0;border:0;background:none;color:var(--signal-text);font-size:13px}
a{color:var(--signal-text);text-decoration:none}a:hover{text-decoration:underline}
.links{display:flex;flex-wrap:wrap;justify-content:center;gap:4px 16px;font-size:13px;color:var(--text-2)}
.muted{color:var(--text-2)}
.error{padding:10px 12px;border:1px solid color-mix(in srgb,var(--critical) 40%,transparent);background:color-mix(in srgb,var(--critical) 8%,transparent);color:var(--critical-text)}
.note{padding:10px 12px;border:1px solid var(--line);background:var(--subtle);color:var(--text-2)}
pre{margin:0;padding:10px 12px;overflow-x:auto;border:1px solid var(--line);background:var(--subtle);font:400 13px/1.6 var(--mono)}
#qr{align-self:flex-start;padding:8px;background:#fff;line-height:0}
table{width:100%;border-collapse:collapse}td{padding:8px 0;border-bottom:1px solid var(--line);vertical-align:middle}td+td{padding-left:12px}
td.actions{text-align:right;white-space:nowrap}
.foot{margin:0;padding-top:18px;border-top:1px solid var(--line);color:var(--muted);font:400 11.5px var(--mono);text-align:center}`;

const field = (name, label, type = "text", extra = "") =>
  `<div><label for="${name}">${label}</label><input id="${name}" name="${name}" type="${type}" required ${extra}></div>`;

const icons = {
  google: `<svg viewBox="0 0 24 24" aria-hidden="true"><path fill="#4285F4" d="M23.5 12.27c0-.85-.08-1.67-.22-2.45H12v4.63h6.45a5.5 5.5 0 0 1-2.4 3.62v3h3.88c2.27-2.1 3.57-5.18 3.57-8.8"/><path fill="#34A853" d="M12 24c3.24 0 5.96-1.07 7.95-2.9l-3.88-3.01c-1.08.72-2.45 1.15-4.07 1.15-3.13 0-5.78-2.11-6.73-4.95H1.27v3.1A12 12 0 0 0 12 24"/><path fill="#FBBC05" d="M5.27 14.29a7.2 7.2 0 0 1 0-4.58v-3.1H1.27a12 12 0 0 0 0 10.78z"/><path fill="#EA4335" d="M12 4.77c1.76 0 3.34.6 4.59 1.8l3.44-3.44A11.5 11.5 0 0 0 12 0 12 12 0 0 0 1.27 6.61l4 3.1C6.22 6.88 8.87 4.77 12 4.77"/></svg>`,
  github: `<svg viewBox="0 0 24 24" aria-hidden="true"><path fill="currentColor" d="M12 .3a12 12 0 0 0-3.8 23.38c.6.12.83-.26.83-.57v-2.23c-3.34.73-4.04-1.42-4.04-1.42-.55-1.39-1.33-1.76-1.33-1.76-1.09-.74.08-.73.08-.73 1.2.09 1.83 1.24 1.83 1.24 1.07 1.83 2.81 1.3 3.5 1 .1-.78.42-1.31.76-1.61-2.67-.3-5.47-1.33-5.47-5.93 0-1.31.47-2.38 1.24-3.22-.14-.3-.54-1.52.1-3.18 0 0 1-.32 3.3 1.23a11.5 11.5 0 0 1 6 0c2.28-1.55 3.29-1.23 3.29-1.23.64 1.66.24 2.88.12 3.18a4.65 4.65 0 0 1 1.23 3.22c0 4.61-2.8 5.63-5.48 5.92.42.36.81 1.1.81 2.22v3.29c0 .31.21.69.82.57A12 12 0 0 0 12 .3"/></svg>`,
  passkey: `<svg viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><circle cx="9" cy="7.5" r="3.5"/><path d="M3 20v-1.5A5.5 5.5 0 0 1 8.5 13h1.5"/><circle cx="17" cy="13" r="2.5"/><path d="M17 15.5V21l1.5-1.5L17 18"/></svg>`,
};

// social are the Google and GitHub buttons. A provider without its OAuth app shows, turned off.
const social = (verb, configured, more = "") => `<div class="stack tight">${["google", "github"].map((id) => {
  const name = id === "google" ? "Google" : "GitHub";
  return `<button type="button" class="default" data-social="${id}"${configured.includes(id) ? "" : " disabled"}>${icons[id]}${verb} with ${name}</button>`;
}).join("")}${more}</div>`;

// A page is either a form, which browser.js runs against one Better Auth endpoint, or an app, which browser.js
// builds from what the API returns. An app is a function of which social sign-ins work.
const codeStep = `<form id="code-step" hidden><p class="note" id="code-note"></p>
<div><label for="otp">Code</label><input id="otp" name="otp" class="code" required autocomplete="one-time-code" inputmode="numeric" maxlength="6"></div>
<button type="submit" id="code-submit"></button><button type="button" id="resend" class="subtle">Send a new code</button></form>`;
const who = `<div class="who" id="who" hidden><span></span><button type="button" id="change">Change</button></div>`;

const pages = {
  "sign-in": {
    title: "Sign in",
    app: ({ social: on }) => `<div id="start" class="stack">${social("Continue", on, `<button type="button" id="passkey-sign-in" class="default">${icons.passkey}Sign in with a passkey</button>`)}
<div class="or">or</div>
<form id="email-step">${field("email", "Email", "email", 'autocomplete="username webauthn"')}<button type="submit">Email me a code</button></form></div>
${who}${codeStep}
<form id="two-factor" hidden><div><label for="code">Code from your authenticator app</label>
<input id="code" name="code" class="code" required autocomplete="one-time-code" inputmode="numeric"></div>
<label class="check"><input type="checkbox" name="trust"> Trust this device for 30 days</label>
<button type="submit">Verify</button><button type="button" id="use-backup" class="subtle">Use a backup code</button></form>
<p class="error" role="alert" hidden></p>
<p class="links"><a href="/auth/sign-up" data-keep-next>Create an account</a></p>`,
  },
  "sign-up": {
    title: "Create your account",
    app: ({ social: on }) => `<div id="start" class="stack">${social("Continue", on)}<div class="or">or</div>
<form id="email-step">${field("name", "Name", "text", 'autocomplete="name"')}${field("email", "Email", "email", 'autocomplete="email"')}
<button type="submit">Email me a code</button></form></div>
${who}${codeStep}
<p class="error" role="alert" hidden></p><p class="links"><a href="/auth/sign-in" data-keep-next>Sign in instead</a></p>`,
  },
  "new-organization": {
    title: "Name your organization",
    form: `${field("name", "Organization name", "text", 'autocomplete="organization"')}<button type="submit">Continue</button>`,
    links: "",
  },
  "sign-out": { title: "Signing out", app: () => "" },
  security: {
    title: "Sign-in security",
    wide: true,
    app: () => `<section><h2>Two-factor sign-in</h2><p id="two-factor-status" class="muted"></p>
<button type="button" id="two-factor-enable" hidden>Turn on</button>
<div id="two-factor-setup" class="stack" hidden><p class="muted">Scan the code with your authenticator app, or enter the key.</p><div id="qr"></div><pre id="totp-key"></pre>
<form id="two-factor-confirm">${field("totp", "Code from the app", "text", 'class="code" autocomplete="one-time-code" inputmode="numeric"')}<button type="submit">Verify</button></form></div>
<div id="backup-codes" class="stack" hidden><p class="muted">Keep these backup codes. Each one signs you in once.</p><pre id="backup-list"></pre></div>
<button type="button" id="two-factor-disable" class="default" hidden>Turn off</button></section>
<section><h2>Passkeys</h2><table><tbody id="passkeys"></tbody></table>
<form id="passkey-add">${field("passkey-name", "Passkey name", "text", 'autocomplete="off" placeholder="Work laptop"')}<button type="submit">Add a passkey</button></form></section>
<p class="error" role="alert" hidden></p>
<p class="links"><a href="/">Back to Geass</a></p>`,
  },
  device: {
    title: "Sign in the command line",
    app: () => `<form id="device">${field("code", "Code shown by the command line", "text", 'class="code" autocomplete="off"')}<button type="submit">Continue</button></form>
<p id="device-check" class="note" hidden></p><div id="device-choices" class="row" hidden>
<button type="button" id="device-deny" class="default">Deny</button><button type="button" id="device-approve">Approve</button></div>
<p class="error" role="alert" hidden></p>`,
  },
  "accept-invitation": {
    title: "Invitation",
    app: () => `<p id="invitation" class="note">Loading…</p><div id="choices" class="row" hidden><button type="button" id="decline" class="default">Decline</button>
<button type="button" id="accept">Accept</button></div><p class="error" role="alert" hidden></p>
<p class="links" id="signed-out" hidden><span><a href="/auth/sign-in" data-keep-next>Sign in</a> or <a href="/auth/sign-up" data-keep-next>create an account</a> with the address the invitation went to.</span></p>`,
  },
};

export const pageNames = Object.keys(pages);

/** page is the HTML of one of geass-auth's pages. social says which social sign-ins work. */
export function page(name, { social: on = [] } = {}) {
  const p = pages[name];
  const body = p.form !== undefined
    ? `<form id="main">${p.form}</form><p class="error" role="alert" hidden></p>${p.links ? `<p class="links">${p.links}</p>` : ""}`
    : p.app({ social: on });
  return `<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="theme-color" content="#ffffff"><title>${p.title} · Geass</title><link rel="icon" href="/favicon.svg" type="image/svg+xml">
<script src="/theme-init.js"></script><style>${style}</style><script type="module" src="/auth/assets/app.js"></script></head>
<body data-page="${name}"><main><div class="card${p.wide ? " wide" : ""}">
<img class="logo light" src="/geass-logo-light.svg" alt="Geass"><img class="logo dark" src="/geass-logo-dark.svg" alt="Geass">
<h1>${p.title}</h1>${body}<p class="foot">Absolute command over servers you already own.</p></div></main></body></html>`;
}

export const pageCSP = "default-src 'none'; script-src 'self'; style-src 'unsafe-inline'; img-src 'self'; font-src 'self'; connect-src 'self'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'";

// browser.js runs the pages in the browser, against Better Auth's endpoints.
export const appJS = readFileSync(new URL("./browser.js", import.meta.url), "utf8");

// The libraries the pages load: SimpleWebAuthn for passkeys, and a QR code for the authenticator app.
const vendor = (path) => readFileSync(new URL("../node_modules/" + path, import.meta.url), "utf8");
export const assets = {
  "/auth/assets/webauthn.js": vendor("@simplewebauthn/browser/dist/bundle/index.umd.min.js"),
  "/auth/assets/qrcode.js": vendor("qrcode-generator/dist/qrcode.mjs"),
};

// The dashboard's fonts, from the same packages.
const FONTS = ["space-grotesk-latin", "space-grotesk-latin-ext", "jetbrains-mono-latin"];
export const fonts = Object.fromEntries(FONTS.map((name) => {
  const pkg = name.startsWith("space") ? "space-grotesk" : "jetbrains-mono";
  const file = `${name}-wght-normal.woff2`;
  return [`/auth/assets/fonts/${file}`, readFileSync(new URL(`../node_modules/@fontsource-variable/${pkg}/files/${file}`, import.meta.url))];
}));
