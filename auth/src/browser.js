// geass-auth's pages in the browser. Everything that shows a name or an address is built with text nodes.
const api = "/auth/api";
const page = document.body.dataset.page;
// The error line of the part of the page that shows.
const errorLine = () => [...document.querySelectorAll(".error")].find((e) => !e.parentElement.closest("[hidden]"));
const show = (text) => { const error = errorLine(); if (error) { error.textContent = text; error.hidden = false; } };
const hideError = () => { for (const error of document.querySelectorAll(".error")) error.hidden = true; };

// next is where to go after signing in or up: a path on this site, such as an invitation. Anything else is ignored.
function next() {
  const target = new URLSearchParams(location.search).get("next") || "";
  return target.startsWith("/") && !target.startsWith("//") && !target.includes("\\") ? target : "";
}
for (const link of document.querySelectorAll("a[data-keep-next]")) {
  if (next()) link.href = link.pathname + "?next=" + encodeURIComponent(next());
}

// The authorize step sends the browser here with a signed query; signing in with it continues to the dashboard.
function oauthQuery() {
  const params = new URLSearchParams(location.search);
  if (!params.has("sig")) return undefined;
  const names = new Set(params.getAll("ba_param"));
  const signed = new URLSearchParams();
  for (const [k, v] of params) if (k === "sig" || k === "ba_param" || names.has(k)) signed.append(k, v);
  return signed.toString();
}

async function post(path, body, headers = {}) {
  const res = await fetch(api + path, { method: "POST", headers: { "Content-Type": "application/json", ...headers }, body: JSON.stringify(body), credentials: "same-origin" });
  const data = await res.json().catch(() => ({}));
  return { ok: res.ok, status: res.status, data };
}

async function get(path) {
  const res = await fetch(api + path, { credentials: "same-origin" });
  if (!res.ok) return null;
  return res.json().catch(() => null);
}

const go = (url) => { location.href = url || "/"; };
const el = (tag, props = {}, ...children) => {
  const node = Object.assign(document.createElement(tag), props);
  node.append(...children);
  return node;
};
const message = (r, fallback) => r.data?.message || fallback;

// The form pages: one form, one endpoint.
const forms = {
  async "new-organization"(form) {
    const name = form.elements.name.value;
    const slug = name.toLowerCase().replace(/[^a-z0-9]+/g, "-").replace(/^-|-$/g, "").slice(0, 40) + "-" + Math.random().toString(36).slice(2, 8);
    const r = await post("/organization/create", { name, slug });
    if (r.ok) return go("/");
    show(message(r, "Could not create the organization."));
  },
};

function runForm(form, action) {
  form.addEventListener("submit", async (event) => {
    event.preventDefault();
    hideError();
    const button = form.querySelector("button[type=submit]");
    button.disabled = true;
    try { await action(form); } catch { show("Something went wrong. Try again."); } finally { button.disabled = false; }
  });
}

// What Better Auth sends back after a sign-in that did not finish, such as a refused Google sign-in.
const ERRORS = {
  TWO_FACTOR_REQUIRED: "This account uses two-factor sign-in. Sign in with a code by email.",
  account_not_linked: "An account with this email exists. Sign in with a code by email.",
};

// codeSignIn runs the sign-in and create-account pages: the email (and a name, to create an account), then the code from
// the email, then the authenticator code for a person who turned on two-factor sign-in.
function codeSignIn(signUp) {
  const $ = (id) => document.getElementById(id);
  const steps = ["start", "code-step", "two-factor"].filter((id) => $(id));
  let email = "";
  let name = "";
  const step = (id) => {
    hideError();
    for (const s of steps) $(s).hidden = s !== id;
    $("who").hidden = id === "start";
    $("who").firstElementChild.textContent = email;
    $(id).querySelector("input")?.focus();
  };
  $("code-note").textContent = signUp
    ? "Enter the 6-digit code from the email. It works for 5 minutes."
    : "If this email has an account, a 6-digit code is on its way. It works for 5 minutes.";
  $("code-submit").textContent = signUp ? "Create account" : "Sign in";
  if (!signUp) {
    $("code-note").append(" No account? ", el("a", { href: "/auth/sign-up" + location.search, textContent: "Create one" }), ".");
  }
  const failure = new URLSearchParams(location.search).get("error");
  if (failure) show(ERRORS[failure] || "The sign-in did not finish. Try again.");

  const send = async () => {
    const r = await post("/email-otp/send-verification-otp", { email, type: "sign-in" }, signUp ? { "X-Geass-Sign-Up": "1" } : {});
    if (!r.ok) return show(r.status === 429 ? "Too many codes. Wait a minute and try again." : message(r, "Could not send the code."));
    step("code-step");
  };
  runForm($("email-step"), async (form) => {
    email = form.elements.email.value.trim();
    if (signUp) name = form.elements.name.value.trim();
    await send();
  });
  $("resend").onclick = () => send().catch(() => show("Something went wrong. Try again."));
  $("change").onclick = () => step("start");
  runForm($("code-step"), async (form) => {
    const r = await post("/sign-in/email-otp", { email, otp: form.elements.otp.value.trim(), oauth_query: oauthQuery(), ...(signUp && { name }) });
    if (r.ok && r.data.twoFactorRedirect && $("two-factor")) return step("two-factor");
    if (r.ok && r.data.twoFactorRedirect) return go("/auth/sign-in" + location.search);
    if (r.ok) return go(r.data.url || next());
    show(r.status === 429 ? "Too many tries. Wait a minute and try again." : "The code is not correct, or has expired.");
  });

  if (!$("two-factor")) return;
  const twoFactor = $("two-factor");
  let backup = false;
  $("use-backup").onclick = (event) => {
    backup = !backup;
    twoFactor.querySelector("label[for=code]").textContent = backup ? "Backup code" : "Code from your authenticator app";
    event.target.textContent = backup ? "Use the authenticator app" : "Use a backup code";
  };
  runForm(twoFactor, async () => {
    const r = await post(backup ? "/two-factor/verify-backup-code" : "/two-factor/verify-totp",
      { code: twoFactor.elements.code.value.trim(), trustDevice: twoFactor.elements.trust.checked, oauth_query: oauthQuery() });
    if (r.ok) return go(r.data.url || next());
    show("The code is not correct.");
  });
  $("passkey-sign-in").onclick = () => signInWithPasskey().catch(() => show("Something went wrong. Try again."));
}

// Google and GitHub: Better Auth sends the browser to the provider, and back to next or to the sign-in page with an error.
for (const button of document.querySelectorAll("button[data-social]")) {
  button.onclick = async () => {
    hideError();
    const r = await post("/sign-in/social", {
      provider: button.dataset.social, callbackURL: next() || "/", errorCallbackURL: "/auth/sign-in",
    }).catch(() => ({ ok: false, data: {} }));
    if (r.ok && r.data.url) return go(r.data.url);
    show(message(r, "Could not start the sign-in."));
  };
}

// webAuthn loads the passkey library only on the pages that use it.
async function webAuthn() {
  await import("/auth/assets/webauthn.js");
  return globalThis.SimpleWebAuthnBrowser;
}

async function signInWithPasskey() {
  hideError();
  const options = await get("/passkey/generate-authenticate-options");
  if (!options) return show("Could not start the passkey sign-in.");
  let response;
  try {
    response = await (await webAuthn()).startAuthentication({ optionsJSON: options });
  } catch {
    return show("The passkey sign-in was cancelled.");
  }
  const { clientExtensionResults, ...body } = response;
  const r = await post("/passkey/verify-authentication", { response: body, oauth_query: oauthQuery() });
  if (r.ok) return go(r.data.url || next());
  show(message(r, "The passkey was not accepted."));
}

// act runs a button's request, shows what went wrong, and loads the page again when it worked.
async function act(request, fallback, reload) {
  hideError();
  try {
    const r = await request();
    if (!r.ok) return show(message(r, fallback));
    await reload();
  } catch {
    show("Something went wrong. Try again.");
  }
}

// The invitation page: who invited the person to which organization, and the choice.
async function invitation() {
  const id = new URLSearchParams(location.search).get("id") || "";
  const text = document.getElementById("invitation");
  const session = await get("/get-session");
  if (!session) {
    text.textContent = "Sign in to see the invitation.";
    document.getElementById("signed-out").hidden = false;
    return;
  }
  const invite = await get("/organization/get-invitation?id=" + encodeURIComponent(id));
  if (!invite) {
    text.textContent = "This invitation is not for " + session.user.email + ", or has expired.";
    return;
  }
  text.textContent = (invite.inviterEmail || "Someone") + " invited you to " + invite.organizationName + " as " + invite.role + ".";
  document.getElementById("choices").hidden = false;
  document.getElementById("accept").onclick = () =>
    act(() => post("/organization/accept-invitation", { invitationId: id }), "Could not accept the invitation.", async () => go("/"));
  document.getElementById("decline").onclick = () =>
    act(() => post("/organization/reject-invitation", { invitationId: id }), "Could not decline the invitation.", async () => go("/"));
}

if (page === "accept-invitation") invitation().catch(() => show("Something went wrong. Try again."));

// The device page: the person checks the code the command line shows, and approves or denies it.
async function device() {
  const session = await get("/get-session");
  if (!session) return go("/auth/sign-in?next=" + encodeURIComponent(location.pathname + location.search));
  const form = document.getElementById("device");
  const given = new URLSearchParams(location.search).get("user_code");
  if (given) form.elements.code.value = given;
  runForm(form, async () => {
    const code = form.elements.code.value.trim().toUpperCase();
    const found = await get("/device?user_code=" + encodeURIComponent(code));
    if (!found) return show("That code is not valid, or has expired. Run geass login again.");
    form.hidden = true;
    const check = document.getElementById("device-check");
    check.textContent = "Sign in the command line on your computer as " + session.user.email + "? Approve only if you ran geass login.";
    check.hidden = false;
    document.getElementById("device-choices").hidden = false;
    const done = (text) => async () => { document.getElementById("device-choices").hidden = true; check.textContent = text; };
    document.getElementById("device-approve").onclick = () =>
      act(() => post("/device/approve", { userCode: code }), "Could not approve the code.", done("Approved. Go back to the command line."));
    document.getElementById("device-deny").onclick = () =>
      act(() => post("/device/deny", { userCode: code }), "Could not deny the code.", done("Denied."));
  });
}

// The security page: two-factor sign-in and passkeys.
async function security() {
  const session = await get("/get-session");
  if (!session) return go("/auth/sign-in?next=/auth/security");
  const on = session.user.twoFactorEnabled === true;
  document.getElementById("two-factor-status").textContent = on ? "On. Sign-in asks for a code from your authenticator app." : "Off.";
  const enable = document.getElementById("two-factor-enable");
  const disable = document.getElementById("two-factor-disable");
  enable.hidden = on;
  disable.hidden = !on;
  const recent = (r, fallback) => r.data?.code === "SIGN_IN_AGAIN" ? "Sign out and sign in again to change two-factor sign-in." : message(r, fallback);

  enable.onclick = () => act(async () => {
    const r = await post("/two-factor/enable", {});
    if (!r.ok) return { ok: false, data: { message: recent(r, "Could not turn on two-factor sign-in.") } };
    enable.hidden = true;
    const { default: qrcode } = await import("/auth/assets/qrcode.js");
    const qr = qrcode(0, "M");
    qr.addData(r.data.totpURI);
    qr.make();
    const svg = new DOMParser().parseFromString(qr.createSvgTag({ cellSize: 4, margin: 4, scalable: true }), "image/svg+xml").documentElement;
    svg.setAttribute("width", "200");
    svg.setAttribute("height", "200");
    svg.setAttribute("role", "img");
    svg.setAttribute("aria-label", "Authenticator app code");
    document.getElementById("qr").replaceChildren(svg);
    document.getElementById("totp-key").textContent = new URL(r.data.totpURI).searchParams.get("secret");
    document.getElementById("backup-list").textContent = r.data.backupCodes.join("\n");
    document.getElementById("two-factor-setup").hidden = false;
    return r;
  }, "Could not turn on two-factor sign-in.", async () => {});
  const confirm = document.getElementById("two-factor-confirm");
  runForm(confirm, async () => {
    const r = await post("/two-factor/verify-totp", { code: confirm.elements.totp.value.trim() });
    if (!r.ok) return show("The code is not correct.");
    document.getElementById("two-factor-setup").hidden = true;
    document.getElementById("backup-codes").hidden = false;
    document.getElementById("two-factor-status").textContent = "On. Sign-in asks for a code from your authenticator app.";
  });
  disable.onclick = () => act(async () => {
    const r = await post("/two-factor/disable", {});
    return r.ok ? r : { ok: false, data: { message: recent(r, "Could not turn off two-factor sign-in.") } };
  }, "Could not turn off two-factor sign-in.", async () => location.reload());

  const keys = (await get("/passkey/list-user-passkeys")) || [];
  document.getElementById("passkeys").replaceChildren(...(keys.length ? keys.map((key) => el("tr", {},
    el("td", { textContent: key.name || "Passkey" }),
    el("td", { className: "muted", textContent: "Added " + new Date(key.createdAt).toLocaleDateString() }),
    el("td", { className: "actions" }, el("button", {
      type: "button", className: "small default", textContent: "Remove",
      onclick: () => window.confirm("Remove the passkey " + (key.name || "") + "?") &&
        act(() => post("/passkey/delete-passkey", { id: key.id }), "Could not remove the passkey.", () => location.reload()),
    })),
  )) : [el("tr", {}, el("td", { className: "muted", textContent: "No passkeys." }))]));

  const add = document.getElementById("passkey-add");
  runForm(add, async () => {
    const name = add.elements["passkey-name"].value.trim();
    const options = await get("/passkey/generate-register-options?name=" + encodeURIComponent(name));
    if (!options) return show("Could not start adding the passkey.");
    let response;
    try {
      response = await (await webAuthn()).startRegistration({ optionsJSON: options });
    } catch {
      return show("Adding the passkey was cancelled.");
    }
    const { clientExtensionResults, ...body } = response;
    const r = await post("/passkey/verify-registration", { response: body, name });
    if (!r.ok) return show(message(r, "Could not add the passkey."));
    location.reload();
  });
}

if (page === "device") device().catch(() => show("Something went wrong. Try again."));
if (page === "sign-in" || page === "sign-up") codeSignIn(page === "sign-up");
if (page === "security") security().catch(() => show("Something went wrong. Try again."));
if (page === "sign-out") post("/sign-out", {}).finally(() => go("/auth/sign-in"));
const form = document.getElementById("main");
if (form && forms[page]) runForm(form, forms[page]);
