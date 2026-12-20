const style = `body{font-family:system-ui,sans-serif;max-width:24rem;margin:5rem auto;padding:0 1rem;color:#1b1f1d;background:#fff}
@media (prefers-color-scheme:dark){body{color:#e6ebe8;background:#0e1110}input{background:#1a1f1d;color:inherit}}
h1{font-size:1.4rem}label{display:block;margin:.8rem 0 .3rem}input{width:100%;box-sizing:border-box;padding:.55rem;border:1px solid #9aa5a0;border-radius:6px;font-size:1rem}
button{margin-top:1.2rem;width:100%;padding:.65rem;border:0;border-radius:6px;background:#2f9e63;color:#fff;font-size:1rem;cursor:pointer}
p.error{color:#c0392b}.links{margin-top:1.2rem;font-size:.95rem}`;

const field = (name, label, type = "text", extra = "") =>
  `<label for="${name}">${label}</label><input id="${name}" name="${name}" type="${type}" required ${extra}>`;

const forms = {
  "sign-in": {
    title: "Sign in",
    body: `${field("email", "Email", "email", 'autocomplete="email"')}${field("password", "Password", "password", 'autocomplete="current-password"')}
<button type="submit">Sign in</button>`,
    links: `<a href="/auth/sign-up">Create an account</a> · <a href="/auth/forgot-password">Forgot your password?</a>`,
  },
  "sign-up": {
    title: "Create your account",
    body: `${field("name", "Name", "text", 'autocomplete="name"')}${field("email", "Email", "email", 'autocomplete="email"')}
${field("password", "Password", "password", 'autocomplete="new-password" minlength="8"')}<button type="submit">Create account</button>`,
    links: `<a href="/auth/sign-in">Sign in instead</a>`,
  },
  "new-organization": {
    title: "Name your organization",
    body: `${field("name", "Organization name", "text", 'autocomplete="organization"')}<button type="submit">Continue</button>`,
    links: "",
  },
  "forgot-password": {
    title: "Reset your password",
    body: `${field("email", "Email", "email", 'autocomplete="email"')}<button type="submit">Send the link</button>`,
    links: `<a href="/auth/sign-in">Back to sign in</a>`,
  },
  "reset-password": {
    title: "Choose a new password",
    body: `${field("password", "New password", "password", 'autocomplete="new-password" minlength="8"')}<button type="submit">Save password</button>`,
    links: "",
  },
  "sign-out": { title: "Signing out", body: "", links: "" },
};

export const pageNames = Object.keys(forms);

/** page is the HTML of one of the sign-in pages. */
export function page(name) {
  const f = forms[name];
  return `<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>${f.title} · Geass</title><style>${style}</style><script type="module" src="/auth/assets/app.js"></script></head>
<body data-page="${name}"><h1>${f.title}</h1><form>${f.body}<p class="error" role="alert" hidden></p></form>
<p class="links">${f.links}</p></body></html>`;
}

export const pageCSP = "default-src 'none'; script-src 'self'; style-src 'unsafe-inline'; connect-src 'self'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'";

// app.js runs the forms against Better Auth's endpoints.
export const appJS = `const api = "/auth/api";
const page = document.body.dataset.page;
const form = document.querySelector("form");
const error = document.querySelector(".error");
const show = (text) => { error.textContent = text; error.hidden = false; };
const value = (name) => form.elements[name]?.value ?? "";

// The authorize step sends the browser here with a signed query; signing in with it continues to the dashboard.
function oauthQuery() {
  const params = new URLSearchParams(location.search);
  if (!params.has("sig")) return undefined;
  const names = new Set(params.getAll("ba_param"));
  const signed = new URLSearchParams();
  for (const [k, v] of params) if (k === "sig" || k === "ba_param" || names.has(k)) signed.append(k, v);
  return signed.toString();
}

async function post(path, body) {
  const res = await fetch(api + path, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body), credentials: "same-origin" });
  const data = await res.json().catch(() => ({}));
  return { ok: res.ok, status: res.status, data };
}

const go = (url) => { location.href = url || "/"; };

const actions = {
  async "sign-in"() {
    const r = await post("/sign-in/email", { email: value("email"), password: value("password"), oauth_query: oauthQuery() });
    if (r.ok) return go(r.data.url);
    show(r.status === 403 ? "Confirm your email first. Check your inbox." : "The email or password is not correct.");
  },
  async "sign-up"() {
    const r = await post("/sign-up/email", { name: value("name"), email: value("email"), password: value("password"), callbackURL: "/" });
    if (!r.ok) return show(r.status === 400 ? (r.data.message || "Check the details and try again.") : "Could not create the account. If you have one, sign in.");
    if (r.data.token) return go("/");
    form.replaceChildren(Object.assign(document.createElement("p"), { textContent: "Check your email to confirm your account." }));
  },
  async "new-organization"() {
    const name = value("name");
    const slug = name.toLowerCase().replace(/[^a-z0-9]+/g, "-").replace(/^-|-$/g, "").slice(0, 40) + "-" + Math.random().toString(36).slice(2, 8);
    const r = await post("/organization/create", { name, slug });
    if (r.ok) return go("/");
    show(r.data.message || "Could not create the organization.");
  },
  async "forgot-password"() {
    await post("/request-password-reset", { email: value("email"), redirectTo: "/auth/reset-password" });
    form.replaceChildren(Object.assign(document.createElement("p"), { textContent: "If the email has an account, a reset link is on its way." }));
  },
  async "reset-password"() {
    const token = new URLSearchParams(location.search).get("token");
    const r = await post("/reset-password", { newPassword: value("password"), token });
    if (r.ok) return go("/auth/sign-in");
    show("The link has expired. Ask for a new one.");
  },
};

if (page === "sign-out") {
  post("/sign-out", {}).finally(() => go("/auth/sign-in"));
} else {
  form.addEventListener("submit", async (event) => {
    event.preventDefault();
    error.hidden = true;
    const button = form.querySelector("button");
    button.disabled = true;
    try { await actions[page](); } catch { show("Something went wrong. Try again."); } finally { button.disabled = false; }
  });
}
`;
