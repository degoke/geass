import { betterAuth } from "better-auth";
import { APIError, createAuthMiddleware, getSessionFromCtx } from "better-auth/api";
import { emailOTP, jwt, organization, twoFactor } from "better-auth/plugins";
import { createAccessControl } from "better-auth/plugins/access";
import { adminAc, defaultStatements, memberAc, ownerAc } from "better-auth/plugins/organization/access";
import { oauthDeviceAuthorization, oauthProvider } from "@better-auth/oauth-provider";
import { apiKey } from "@better-auth/api-key";
import { passkey } from "@better-auth/passkey";
import { auditPlugin } from "./audit.js";
import { invitation, signInCode } from "./emails.js";

export const BASE_PATH = "/auth/api";

// The kinds of API key a customer's dashboard accepts, with Geass's prefixes: a whole workspace with a role, one project
// environment, and a deploy hook for one service. The dashboard makes and revokes them through server.js.
export const KEY_CONFIGS = { gsw_: "workspace", gsp_: "project", gsh_: "deploy-hook" };

// Owners and admins make and revoke the organization's API keys. Members do not.
const ac = createAccessControl({ ...defaultStatements, apiKey: ["create", "read", "update", "delete"] });
const roles = {
  owner: ac.newRole({ ...ownerAc.statements, apiKey: ["create", "read", "update", "delete"] }),
  admin: ac.newRole({ ...adminAc.statements, apiKey: ["create", "read", "update", "delete"] }),
  member: ac.newRole({ ...memberAc.statements }),
};

// deleteKeysOf deletes the API keys a person made for an organization: a person who leaves takes their keys with them.
export async function deleteKeysOf(pool, organizationId, userId) {
  await pool.query(
    `delete from "apikey" where "referenceId" = $1 and coalesce(metadata, '{}')::jsonb ->> 'createdById' = $2`,
    [organizationId, userId],
  );
}

// SOCIAL_PROVIDERS are the sign-in buttons the pages show. Each works once its OAuth app is set (socialFrom).
export const SOCIAL_PROVIDERS = { google: "Google", github: "GitHub" };

/** socialFrom reads the OAuth apps for SOCIAL_PROVIDERS from GOOGLE_CLIENT_ID, GOOGLE_CLIENT_SECRET, and so on. */
export function socialFrom(env) {
  return Object.fromEntries(Object.keys(SOCIAL_PROVIDERS).flatMap((id) => {
    const clientId = env[`${id.toUpperCase()}_CLIENT_ID`];
    const clientSecret = env[`${id.toUpperCase()}_CLIENT_SECRET`];
    return clientId && clientSecret ? [[id, { clientId, clientSecret }]] : [];
  }));
}

// A Google or GitHub sign-in ends in a redirect, where the two-factor plugin cannot ask for the code. A person with
// two-factor sign-in turned on signs in with an email code instead.
const WITHOUT_TWO_FACTOR = new Set(["/callback/:id"]);
export const TWO_FACTOR_REQUIRED = "TWO_FACTOR_REQUIRED";

// Turning two-factor sign-in on or off needs a session from the last 10 minutes, so a stolen session cannot change it.
const RECENT_SIGN_IN_PATHS = new Set(["/two-factor/enable", "/two-factor/disable"]);
const RECENT_SIGN_IN_MS = 10 * 60 * 1000;
export const SIGN_IN_AGAIN = "SIGN_IN_AGAIN";

// codeThenTwoFactor is the two-factor plugin, which asks for the authenticator code after an email code too. The plugin
// checks only the paths it knows, and its check does not depend on the path.
function codeThenTwoFactor(options) {
  const plugin = twoFactor(options);
  const check = plugin.hooks?.after?.[0];
  if (plugin.hooks.after.length !== 1 || typeof check?.matcher !== "function") {
    throw new Error("geass-auth: the two-factor plugin changed. Check codeThenTwoFactor in src/auth.js");
  }
  const known = check.matcher;
  check.matcher = (ctx) => known(ctx) || ctx.path === "/sign-in/email-otp";
  return plugin;
}

// The create-account page sends this header when it asks for a code.
export const SIGN_UP_HEADER = "x-geass-sign-up";

/**
 * makeAuth builds Better Auth for hosted Geass.
 * @param {{baseURL: string, secret: string, pool: import("pg").Pool, mailer: import("./mail.js").Mailer,
 *   social?: Record<string, {clientId: string, clientSecret: string}>}} options
 */
// CLOSED_PATHS are Better Auth routes nobody reaches over HTTP. geass-auth itself makes the command line's client
// (server.js), and a client made or changed by one person would let them redirect other people's sign-ins. An
// organization's cluster is not deleted with it yet.
export const CLOSED_PATHS = [
  "/oauth2/create-client", "/oauth2/update-client", "/oauth2/delete-client", "/oauth2/get-client", "/oauth2/get-clients",
  "/oauth2/client/rotate-secret", "/oauth2/client/rotate-keys", "/oauth2/register", "/organization/delete",
  // People sign in with a code by email, Google, GitHub, or a passkey. There are no passwords.
  "/sign-up/email", "/sign-in/email", "/request-password-reset", "/reset-password", "/reset-password/:token", "/change-password",
  "/verify-email", "/send-verification-email",
  "/email-otp/check-verification-otp", "/email-otp/verify-email", "/email-otp/request-password-reset", "/forget-password/email-otp",
  "/email-otp/reset-password", "/email-otp/request-email-change", "/email-otp/change-email",
];

export function makeAuth({ baseURL, secret, pool, mailer, social = {} }) {
  // The console names the person by email, and only a verified address is said to be verified.
  const personClaims = async ({ user }) => ({ email: user.email, ...(user.emailVerified && { email_verified: true }) });

  return betterAuth({
    appName: "Geass",
    baseURL,
    basePath: BASE_PATH,
    secret,
    database: pool,
    telemetry: { enabled: false },
    trustedOrigins: [baseURL],
    disabledPaths: CLOSED_PATHS,
    // The console sends the visitor's address, as Traefik saw it, as the only X-Forwarded-For address. The rate limits
    // count each address apart.
    rateLimit: { enabled: process.env.NODE_ENV === "production", storage: "memory" },
    socialProviders: social,
    emailAndPassword: { enabled: false },
    hooks: {
      before: createAuthMiddleware(async (ctx) => {
        if (!RECENT_SIGN_IN_PATHS.has(ctx.path)) return;
        const session = await getSessionFromCtx(ctx);
        if (session && Date.now() - new Date(session.session.createdAt).getTime() > RECENT_SIGN_IN_MS) {
          throw APIError.from("FORBIDDEN", { code: SIGN_IN_AGAIN, message: "Sign in again to change two-factor sign-in." });
        }
      }),
      // Leaving is not a removal to the organization plugin, so its hook does not run.
      after: createAuthMiddleware(async (ctx) => {
        if (ctx.path !== "/organization/leave") return;
        // The route answers with the membership it deleted.
        const left = ctx.context.returned;
        if (left && typeof left === "object" && left.userId && left.organizationId) await deleteKeysOf(pool, left.organizationId, left.userId);
      }),
    },
    databaseHooks: {
      user: {
        create: {
          before: async (user, ctx) => {
            if (ctx?.path === "/sign-in/email-otp" && !user.name?.trim()) {
              throw APIError.from("BAD_REQUEST", { code: "NAME_REQUIRED", message: "Create your account on the sign-up page." });
            }
            return { data: user };
          },
        },
      },
      session: {
        create: {
          // A new session works in the person's first organization, so the console knows which cluster to show.
          before: async (session, ctx) => {
            if (WITHOUT_TWO_FACTOR.has(ctx?.path)) {
              const { rows } = await pool.query('select "twoFactorEnabled" from "user" where id = $1', [session.userId]);
              if (rows[0]?.twoFactorEnabled) {
                throw APIError.from("FORBIDDEN", { code: TWO_FACTOR_REQUIRED, message: "Sign in with a code by email, then the code from your authenticator app." });
              }
            }
            if (session.activeOrganizationId) return { data: session };
            const { rows } = await pool.query('select "organizationId" from "member" where "userId" = $1 order by "createdAt" limit 1', [session.userId]);
            return { data: { ...session, activeOrganizationId: rows[0]?.organizationId ?? null } };
          },
        },
      },
    },
    plugins: [
      // Each person owns at most one organization, and so one cluster. They can be invited to others. Only a confirmed
      // address makes one, and accepting an invitation needs a confirmed address too.
      organization({
        ac,
        roles,
        organizationHooks: {
          afterRemoveMember: async ({ user, organization: org }) => deleteKeysOf(pool, org.id, user.id),
        },
        organizationLimit: async (user) => {
          const { rows } = await pool.query('select count(*)::int as n from "member" where "userId" = $1 and role = $2', [user.id, "owner"]);
          return rows[0].n >= 1;
        },
        allowUserToCreateOrganization: async (user) => user.emailVerified === true,
        requireEmailVerificationOnInvitation: true,
        cancelPendingInvitationsOnReInvite: true,
        invitationLimit: 50,
        sendInvitationEmail: async ({ id, email, inviter, organization: org }) => {
          const m = invitation({
            link: `${baseURL}/auth/accept-invitation?id=${encodeURIComponent(id)}`,
            organization: org.name, inviterName: inviter.user.name, inviterEmail: inviter.user.email,
          });
          await mailer.send(email, m.subject, m.text, m.html);
        },
      }),
      jwt(),
      apiKey(
        Object.entries(KEY_CONFIGS).map(([prefix, configId]) => ({
          configId,
          defaultPrefix: prefix,
          references: "organization",
          enableMetadata: true,
          requireName: true,
          maximumNameLength: 60,
          keyExpiration: { defaultExpiresIn: null, minExpiresIn: 1, maxExpiresIn: 3650 },
          rateLimit: { enabled: true, timeWindow: 60_000, maxRequests: 600 },
        })),
      ),
      oauthProvider({
        loginPage: "/auth/sign-in",
        consentPage: "/auth/sign-in",
        allowDynamicClientRegistration: false,
        // A client may ask for a token only for the resources it is tied to: the command line, for the console.
        enforcePerClientResources: true,
        customIdTokenClaims: personClaims,
        customUserInfoClaims: personClaims,
        customAccessTokenClaims: personClaims,
      }),
      // The command line signs in with a code that the person approves on /auth/device.
      oauthDeviceAuthorization({ verificationUri: "/auth/device" }),
      // A code from an authenticator app after the email code, once the person turns it on, and passkeys.
      codeThenTwoFactor({ issuer: "Geass", allowPasswordless: true }),
      // A code by email in place of the password. An email without an account gets a code only from the create-account
      // page, and the account it makes has the name given there.
      emailOTP({
        allowedAttempts: 3,
        sendVerificationOTP: async ({ email, otp, type }, ctx) => {
          if (type !== "sign-in") return;
          const signUp = ctx?.headers?.get?.(SIGN_UP_HEADER) === "1";
          const { rows } = await pool.query('select 1 from "user" where lower(email) = lower($1)', [email]);
          if (!rows.length && !signUp) return;
          const m = signInCode({ code: otp, signUp: !rows.length });
          await mailer.send(email, m.subject, m.text, m.html);
        },
      }),
      passkey({ rpName: "Geass", rpID: new URL(baseURL).hostname, origin: new URL(baseURL).origin }),
      auditPlugin(),
    ],
  });
}
