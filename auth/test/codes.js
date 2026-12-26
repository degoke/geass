// A mailer that keeps what it sends, and accounts made and signed in with its codes.

/** memoryMailer keeps each message in sent. */
export function memoryMailer() {
  const sent = [];
  return { sent, async send(to, subject, text, html) { sent.push({ to, subject, text, html }); } };
}

/** lastCode is the code in the newest message to the address, or null. */
export function lastCode(mailer, to) {
  const message = mailer.sent.findLast((m) => m.to === to && /\b\d{6}\b/.test(m.text));
  return message ? message.text.match(/\b\d{6}\b/)[0] : null;
}

async function call(base, path, body, headers = {}) {
  const res = await fetch(base + "/auth/api" + path, {
    method: "POST", redirect: "manual", headers: { "content-type": "application/json", origin: base, ...headers }, body: JSON.stringify(body),
  });
  const cookie = res.headers.getSetCookie().map((c) => c.split(";")[0]).join("; ");
  return { status: res.status, data: await res.json().catch(() => null), res, cookie };
}

/** signUpWithCode makes an account the way the create-account page does: a name, an email, and the emailed code. */
export async function signUpWithCode(base, mailer, name, email) {
  await call(base, "/email-otp/send-verification-otp", { email, type: "sign-in" }, { "x-geass-sign-up": "1" });
  return call(base, "/sign-in/email-otp", { email, name, otp: lastCode(mailer, email) });
}

/** signInWithCode signs in the way the sign-in page does. cookie carries a trusted-device cookie, if any. */
export async function signInWithCode(base, mailer, email, cookie = "") {
  await call(base, "/email-otp/send-verification-otp", { email, type: "sign-in" });
  return call(base, "/sign-in/email-otp", { email, otp: lastCode(mailer, email) }, cookie ? { cookie } : {});
}
