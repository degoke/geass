// geass-auth's pages in the browser. Everything that shows a name or an address is built with text nodes.
const api = "/auth/api";
const page = document.body.dataset.page;
const mailOn = document.body.dataset.mail === "on";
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

async function post(path, body) {
  const res = await fetch(api + path, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body), credentials: "same-origin" });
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
  async "sign-in"(form) {
    const r = await post("/sign-in/email", { email: form.elements.email.value, password: form.elements.password.value, oauth_query: oauthQuery() });
    if (r.ok && r.data.twoFactorRedirect) return askForCode(form);
    if (r.ok) return go(r.data.url || next());
    show(r.status === 403 ? "Confirm your email first. Check your inbox." : "The email or password is not correct.");
  },
  async "sign-up"(form) {
    const r = await post("/sign-up/email", {
      name: form.elements.name.value, email: form.elements.email.value, password: form.elements.password.value, callbackURL: next() || "/",
    });
    if (!r.ok) return show(r.status === 400 ? message(r, "Check the details and try again.") : "Could not create the account. If you have one, sign in.");
    if (r.data.token) return go(next());
    form.replaceChildren(el("p", { textContent: "Check your email to confirm your account." }));
  },
  async "new-organization"(form) {
    const name = form.elements.name.value;
    const slug = name.toLowerCase().replace(/[^a-z0-9]+/g, "-").replace(/^-|-$/g, "").slice(0, 40) + "-" + Math.random().toString(36).slice(2, 8);
    const r = await post("/organization/create", { name, slug });
    if (r.ok) return go("/");
    show(message(r, "Could not create the organization."));
  },
  async "forgot-password"(form) {
    await post("/request-password-reset", { email: form.elements.email.value, redirectTo: "/auth/reset-password" });
    form.replaceChildren(el("p", { textContent: "If the email has an account, a reset link is on its way." }));
  },
  async "reset-password"(form) {
    const token = new URLSearchParams(location.search).get("token");
    const r = await post("/reset-password", { newPassword: form.elements.password.value, token });
    if (r.ok) return go("/auth/sign-in");
    show("The link has expired. Ask for a new one.");
  },
};

function runForm(form, action) {
  form.addEventListener("submit", async (event) => {
    event.preventDefault();
    hideError();
    const button = form.querySelector("button");
    button.disabled = true;
    try { await action(form); } catch { show("Something went wrong. Try again."); } finally { button.disabled = false; }
  });
}

// askForCode is the second step of signing in, for a person who turned on two-factor sign-in.
function askForCode(signIn) {
  const form = document.getElementById("two-factor");
  signIn.hidden = true;
  document.getElementById("passkey-sign-in").hidden = true;
  form.hidden = false;
  form.elements.code.focus();
  let backup = false;
  document.getElementById("use-backup").onclick = (event) => {
    backup = !backup;
    form.querySelector("label[for=code]").textContent = backup ? "Backup code" : "Code from your authenticator app";
    event.target.textContent = backup ? "Use the authenticator app" : "Use a backup code";
  };
  runForm(form, async () => {
    const r = await post(backup ? "/two-factor/verify-backup-code" : "/two-factor/verify-totp",
      { code: form.elements.code.value.trim(), trustDevice: form.elements.trust.checked, oauth_query: oauthQuery() });
    if (r.ok) return go(r.data.url || next());
    show(r.status === 401 && !backup ? "The code is not correct." : message(r, "The code is not correct."));
  });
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

// The organization page: the people, their roles, invitations, and the organizations the person can switch to.
async function organization() {
  const session = await get("/get-session");
  if (!session) return go("/auth/sign-in?next=/auth/organization");
  const full = await get("/organization/get-full-organization");
  if (!full) {
    // No active organization, or one the person has left: use another they belong to, or make one.
    const mine = (await get("/organization/list")) || [];
    if (!mine.length) return go("/auth/new-organization");
    const r = await post("/organization/set-active", { organizationId: mine[0].id });
    return r.ok ? organization() : show(message(r, "Could not open your organization."));
  }
  const me = full.members.find((m) => m.userId === session.user.id);
  const manage = me?.role === "owner" || me?.role === "admin";
  const reload = () => organization();
  document.querySelector("h1").textContent = full.name;

  const organizations = (await get("/organization/list")) || [];
  const switcher = document.getElementById("switch");
  const select = document.getElementById("organizations");
  switcher.hidden = organizations.length < 2;
  select.replaceChildren(...organizations.map((o) => el("option", { value: o.id, textContent: o.name, selected: o.id === full.id })));
  document.getElementById("switch-button").onclick = () =>
    act(() => post("/organization/set-active", { organizationId: select.value }), "Could not switch.", reload);

  const roles = ["member", "admin", "owner"];
  document.getElementById("members").replaceChildren(...full.members.map((m) => {
    const who = el("td", {}, el("div", { textContent: m.user.name || m.user.email }), el("div", { className: "muted", textContent: m.user.email }));
    let role = el("td", { textContent: m.role });
    const actions = el("td", { className: "actions" });
    if (manage && m.id !== me.id) {
      const change = el("select", { className: "small" }, ...roles.map((r) => el("option", { value: r, textContent: r, selected: r === m.role })));
      change.setAttribute("aria-label", "Role of " + m.user.email);
      change.onchange = () => act(() => post("/organization/update-member-role", { memberId: m.id, role: change.value }), "Could not change the role.", reload);
      role = el("td", {}, change);
      actions.append(el("button", {
        className: "small quiet", type: "button", textContent: "Remove",
        onclick: () => confirm("Remove " + m.user.email + " from " + full.name + "?") &&
          act(() => post("/organization/remove-member", { memberIdOrEmail: m.id }), "Could not remove the person.", reload),
      }));
    }
    return el("tr", {}, who, role, actions);
  }));

  document.getElementById("invite-section").hidden = !manage;
  if (manage) {
    const pending = (full.invitations || []).filter((i) => i.status === "pending");
    document.getElementById("invitations").replaceChildren(...(pending.length ? pending.map((i) => {
      const actions = el("td", { className: "actions" });
      if (!mailOn) {
        const link = location.origin + "/auth/accept-invitation?id=" + encodeURIComponent(i.id);
        actions.append(el("button", { className: "small", type: "button", textContent: "Copy link", onclick: () => navigator.clipboard.writeText(link) }), " ");
      }
      actions.append(el("button", {
        className: "small quiet", type: "button", textContent: "Cancel",
        onclick: () => act(() => post("/organization/cancel-invitation", { invitationId: i.id }), "Could not cancel the invitation.", reload),
      }));
      return el("tr", {}, el("td", { textContent: i.email }), el("td", { textContent: i.role }), actions);
    }) : [el("tr", {}, el("td", { className: "muted", textContent: "No invitations." }))]));
  }

  document.getElementById("delete-section").hidden = me?.role !== "owner";
  deleting = full.id;

  document.getElementById("leave").onclick = () => confirm("Leave " + full.name + "?") &&
    act(() => post("/organization/leave", { organizationId: full.id }), "Could not leave the organization.", async () => go("/"));
}

// deleting is the organization the delete form acts on.
let deleting = "";

if (page === "organization") {
  // The console deletes the cluster, then has geass-auth delete the organization.
  runForm(document.getElementById("delete-organization"), async (form) => {
    const res = await fetch("/delete-organization", {
      method: "POST", headers: { "Content-Type": "application/json" }, credentials: "same-origin",
      body: JSON.stringify({ organizationId: deleting, confirmName: form.elements.confirmName.value }),
    });
    const data = await res.json().catch(() => ({}));
    if (!res.ok) return show(data.message || "Could not delete the organization.");
    document.body.replaceChildren(
      el("h1", { textContent: "Organization deleted" }),
      el("p", { textContent: "On each of your servers, run:" }),
      el("pre", { textContent: data.uninstall }),
      el("p", {}, el("a", { href: "/", textContent: "Back to the console" })),
    );
  });
  runForm(document.getElementById("invite"), async (form) => {
    const r = await post("/organization/invite-member", { email: form.elements.email.value, role: form.elements.role.value });
    if (!r.ok) return show(message(r, "Could not send the invitation."));
    form.reset();
    if (!mailOn) show("Invited. Copy the link below and send it to them.");
    await organization();
  });
  organization().catch(() => show("Something went wrong. Try again."));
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
    text.textContent = mailOn
      ? "This invitation is not for " + session.user.email + ", has expired, or needs a confirmed email address."
      : "This invitation is not for " + session.user.email + ", or has expired.";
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

  runForm(enable, async () => {
    const r = await post("/two-factor/enable", { password: enable.elements.password.value });
    if (!r.ok) return show(message(r, "The password is not correct."));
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
  });
  const confirm = document.getElementById("two-factor-confirm");
  runForm(confirm, async () => {
    const r = await post("/two-factor/verify-totp", { code: confirm.elements.totp.value.trim() });
    if (!r.ok) return show("The code is not correct.");
    document.getElementById("two-factor-setup").hidden = true;
    document.getElementById("backup-codes").hidden = false;
    document.getElementById("two-factor-status").textContent = "On. Sign-in asks for a code from your authenticator app.";
  });
  runForm(disable, async () => {
    const r = await post("/two-factor/disable", { password: disable.elements.password.value });
    if (!r.ok) return show(message(r, "The password is not correct."));
    location.reload();
  });

  const keys = (await get("/passkey/list-user-passkeys")) || [];
  document.getElementById("passkeys").replaceChildren(...(keys.length ? keys.map((key) => el("tr", {},
    el("td", { textContent: key.name || "Passkey" }),
    el("td", { className: "muted", textContent: "Added " + new Date(key.createdAt).toLocaleDateString() }),
    el("td", { className: "actions" }, el("button", {
      type: "button", className: "small quiet", textContent: "Remove",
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
if (page === "sign-in") document.getElementById("passkey-sign-in").onclick = () => signInWithPasskey().catch(() => show("Something went wrong. Try again."));
if (page === "security") security().catch(() => show("Something went wrong. Try again."));
if (page === "sign-out") post("/sign-out", {}).finally(() => go("/auth/sign-in"));
const form = document.getElementById("main");
if (form && forms[page]) runForm(form, forms[page]);
