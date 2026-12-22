import nodemailer from "nodemailer";

/** @typedef {{send: (to: string, subject: string, text: string, html?: string) => Promise<void>}} Mailer */

// security: "tls" connects with TLS (port 465), "starttls" upgrades a plain connection and refuses one that cannot
// (port 587), and "none" sends in the clear, which only a local test server such as Mailpit should get.
const SECURITY = ["tls", "starttls", "none"];

/**
 * makeMailer sends mail through SMTP_HOST. Without it there is no mailer, and sign-up works without email
 * verification. ZeptoMail, for example: SMTP_HOST=smtp.zeptomail.com, SMTP_USER=emailapikey, SMTP_PASSWORD=<token>.
 * @returns {Mailer | null}
 */
export function makeMailer(env) {
  const host = env.SMTP_HOST;
  if (!host) return null;
  const port = Number(env.SMTP_PORT || 465);
  const security = env.SMTP_SECURITY || (port === 465 ? "tls" : "starttls");
  if (!SECURITY.includes(security)) throw new Error(`geass-auth: SMTP_SECURITY must be one of ${SECURITY.join(", ")}`);
  if (!env.MAIL_FROM) throw new Error("geass-auth: set MAIL_FROM, an address on a domain the SMTP service sends for");
  const transport = nodemailer.createTransport({
    host,
    port,
    secure: security === "tls",
    requireTLS: security === "starttls",
    ignoreTLS: security === "none",
    ...(env.SMTP_USER && { auth: { user: env.SMTP_USER, pass: env.SMTP_PASSWORD ?? "" } }),
    tls: { minVersion: "TLSv1.2" },
  });
  return {
    async send(to, subject, text, html) {
      await transport.sendMail({ from: env.MAIL_FROM, to, subject, text, ...(html && { html }) });
    },
  };
}
