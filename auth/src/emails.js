// The emails geass-auth sends, as { subject, text, html }. The HTML takes the look of the sign-in card in pages.js, with
// tables and inline styles for mail clients. The <style> block only adds dark mode and the narrow layout.

const light = {
  canvas: "#ffffff", surface: "#ffffff", subtle: "#f4f4f2", line: "#e3e2de", border: "#d5d4cf",
  text: "#0a0a0a", text2: "#45454b", muted: "#6b6b70", signal: "#16935a", signalText: "#0f7a49", onSignal: "#ffffff",
};
const dark = {
  canvas: "#0a0a0a", surface: "#151515", subtle: "#111111", line: "#262626", border: "#333333",
  text: "#f2f2f2", text2: "#a1a1a1", muted: "#8f8f8f", signal: "#7ce0a0", signalText: "#7ce0a0", onSignal: "#151515",
};
const SANS = "'Space Grotesk',-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif";
const MONO = "'JetBrains Mono',ui-monospace,SFMono-Regular,Menlo,Consolas,'Liberation Mono',monospace";
const FOOT = "Absolute command over servers you already own.";

// font is the longhand properties, because Gmail drops the font shorthand for accounts that are not Google's.
const font = (size, weight = 400, lineHeight = 1.5, family = SANS) =>
  `font-family:${family};font-size:${size}px;font-weight:${weight};line-height:${Math.round(size * lineHeight)}px;mso-line-height-rule:exactly`;

/** escape makes a value safe in HTML text and in a quoted attribute. */
export function escape(value) {
  return String(value).replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" })[c]);
}

const c = light;
// The grid behind the card, as on the sign-in page. A client without gradients shows the plain canvas.
const grid = (line) => `background-image:linear-gradient(${line} 1px,transparent 1px),linear-gradient(90deg,${line} 1px,transparent 1px);background-size:48px 48px;background-position:center top`;
const head = `<style>
:root{color-scheme:light dark;supported-color-schemes:light dark}
body{margin:0;padding:0;width:100%!important;-webkit-text-size-adjust:100%;-ms-text-size-adjust:100%}
table{border-collapse:collapse}
@media (max-width:520px){.g-pad{padding:28px 20px 22px!important}.g-outer{padding:20px 12px!important}.g-code{font-size:28px!important;letter-spacing:6px!important}}
@media (prefers-color-scheme:dark){
.g-canvas{background-color:${dark.canvas}!important}
.g-outer{background-image:linear-gradient(rgba(255,255,255,0.045) 1px,transparent 1px),linear-gradient(90deg,rgba(255,255,255,0.045) 1px,transparent 1px) !important}
.g-card{background-color:${dark.surface}!important;border-color:${dark.border}!important}
.g-text{color:${dark.text}!important}.g-text2{color:${dark.text2}!important}.g-muted{color:${dark.muted}!important}
.g-line{border-color:${dark.line}!important}
.g-code{background-color:${dark.subtle}!important;border-color:${dark.line}!important;color:${dark.text}!important}
.g-cursor{background-color:${dark.signal}!important}
.g-button-cell{background-color:${dark.signal}!important}a.g-button{background-color:${dark.signal}!important;color:${dark.onSignal}!important}
a.g-link{color:${dark.signalText}!important}
}
</style>`;

// The wordmark: "geass" and the green block cursor, as text, because many mail clients show no SVG.
const wordmark = `<p class="g-text" style="margin:0 0 24px;${font(28, 700, 1)};letter-spacing:-0.5px;color:${c.text};text-align:center">geass<!--[if mso]><span style="background:${c.signal};mso-highlight:${c.signal}">&nbsp;&nbsp;</span><![endif]--><!--[if !mso]><!--><span class="g-cursor" style="display:inline-block;width:11px;height:15px;margin-left:3px;background-color:${c.signal};vertical-align:baseline"></span><!--<![endif]--></p>`;

function layout({ title, preheader, body, ignore }) {
  return `<!doctype html>
<html lang="en" dir="ltr" xmlns="http://www.w3.org/1999/xhtml" xmlns:o="urn:schemas-microsoft-com:office:office">
<head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="color-scheme" content="light dark"><meta name="supported-color-schemes" content="light dark">
<meta name="x-apple-disable-message-reformatting"><title>${title}</title>
<!--[if mso]><noscript><xml><o:OfficeDocumentSettings><o:PixelsPerInch>96</o:PixelsPerInch></o:OfficeDocumentSettings></xml></noscript><![endif]-->
${head}</head>
<body class="g-canvas" style="margin:0;padding:0;background-color:${c.canvas}">
<div style="display:none;font-size:1px;line-height:1px;max-height:0;max-width:0;opacity:0;overflow:hidden;mso-hide:all">${preheader}</div>
<table role="presentation" class="g-canvas" width="100%" cellpadding="0" cellspacing="0" border="0" style="background-color:${c.canvas}">
<tr><td class="g-outer" align="center" style="padding:40px 16px;${grid("rgba(10,10,10,0.05)")}">
<!--[if mso]><table role="presentation" width="480" cellpadding="0" cellspacing="0" border="0"><tr><td><![endif]-->
<div style="max-width:480px;margin:0 auto">
<table role="presentation" class="g-card" width="100%" cellpadding="0" cellspacing="0" border="0" style="background-color:${c.surface};border:1px solid ${c.border}">
<tr><td class="g-pad" style="padding:36px 36px 28px;${font(15)};color:${c.text}">
${wordmark}${body}
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" border="0" style="margin-top:28px"><tr>
<td class="g-muted g-line" align="center" style="padding-top:18px;border-top:1px solid ${c.line};${font(13)};color:${c.muted}">${ignore}</td></tr><tr>
<td class="g-muted" align="center" style="padding-top:10px;${font(11.5, 400, 1.5, MONO)};color:${c.muted}">${FOOT}</td></tr></table>
</td></tr></table>
</div>
<!--[if mso]></td></tr></table><![endif]-->
</td></tr></table>
</body></html>`;
}

const h1 = (text) => `<h1 class="g-text" style="margin:0 0 16px;${font(18, 600, 1.35)};color:${c.text};text-align:center">${text}</h1>`;
const p = (text, extra = "") => `<p class="g-text2" style="margin:0 0 16px;${font(15)};color:${c.text2};text-align:center${extra}">${text}</p>`;

/** signInCode is the email with a code that signs in, or that makes the account when signUp is true. */
export function signInCode({ code, signUp }) {
  const purpose = signUp ? "create your Geass account" : "sign in to Geass";
  const ignore = "If you did not ask for this code, ignore this email.";
  const subject = `${code} is your Geass code`;
  return {
    subject,
    text: `Your code to ${purpose}:\n\n${code}\n\nIt works for 5 minutes.\n\n${ignore}\n\n--\nGeass. ${FOOT}\n`,
    html: layout({
      title: escape(subject),
      preheader: "It works for 5 minutes.",
      ignore,
      body: `${h1(`Your code to ${purpose}`)}
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" border="0"><tr>
<td class="g-code" align="center" style="padding:16px 8px;background-color:${c.subtle};border:1px solid ${c.line};${font(32, 600, 1.2, MONO)};letter-spacing:8px;color:${c.text}">${escape(code)}</td>
</tr></table>
${p("It works for 5 minutes.", ";margin-top:16px;margin-bottom:0")}`,
    }),
  };
}

/** invitation is the email that invites a person to an organization. */
export function invitation({ link, organization, inviterName, inviterEmail }) {
  const subject = `Join ${organization} on Geass`;
  const who = inviterName && inviterName !== inviterEmail ? `${inviterName} (${inviterEmail})` : inviterEmail;
  const ignore = "If you do not know this person, ignore this email.";
  const button = `<table role="presentation" align="center" cellpadding="0" cellspacing="0" border="0" style="margin-top:4px;margin-bottom:20px"><tr>
<td class="g-button-cell" align="center" bgcolor="${c.signal}" style="background-color:${c.signal};mso-padding-alt:10px 22px">
<a class="g-button" href="${escape(link)}" target="_blank" style="display:inline-block;padding:10px 22px;background-color:${c.signal};color:${c.onSignal};${font(15, 500, 1.2)};text-decoration:none">Accept the invitation</a>
</td></tr></table>`;
  return {
    subject,
    text: `${who} invited you to the organization ${organization} on Geass.\n\nAccept the invitation:\n\n${link}\n\n` +
      `The invitation works for 48 hours.\n\n${ignore}\n\n--\nGeass. ${FOOT}\n`,
    html: layout({
      title: escape(subject),
      preheader: `${escape(who)} invited you to ${escape(organization)}.`,
      ignore,
      body: `${h1(`Join ${escape(organization)} on Geass`)}
${p(`<span class="g-text" style="color:${c.text};font-weight:500">${escape(who)}</span> invited you to the organization <span class="g-text" style="color:${c.text};font-weight:500">${escape(organization)}</span>.`, ";margin-bottom:24px")}
${button}
${p("The invitation works for 48 hours.", ";font-size:13px;margin-bottom:8px")}
<p class="g-muted" style="margin:0;${font(12, 400, 1.5, MONO)};color:${c.muted};text-align:center;word-break:break-all"><a class="g-link" href="${escape(link)}" target="_blank" style="color:${c.signalText};text-decoration:none">${escape(link)}</a></p>`,
    }),
  };
}
