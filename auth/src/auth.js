import { betterAuth } from "better-auth";
import { createAuthMiddleware } from "better-auth/api";
import { jwt, organization, twoFactor } from "better-auth/plugins";
import { createAccessControl } from "better-auth/plugins/access";
import { adminAc, defaultStatements, memberAc, ownerAc } from "better-auth/plugins/organization/access";
import { oauthDeviceAuthorization, oauthProvider } from "@better-auth/oauth-provider";
import { apiKey } from "@better-auth/api-key";
import { passkey } from "@better-auth/passkey";

// The claims a customer's dashboard checks: the organization the dashboard belongs to, and the person's role there.
export const CLAIM_ORGANIZATION = "organization_id";
export const CLAIM_ROLE = "org_role";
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

/**
 * makeAuth builds Better Auth for hosted Geass.
 * @param {{baseURL: string, secret: string, pool: import("pg").Pool, mailer: import("./mail.js").Mailer | null}} options
 */
// CLOSED_PATHS are Better Auth routes nobody reaches over HTTP. geass-auth itself makes dashboards' clients
// (server.js), and a client made or changed by one person would let them redirect the organization's sign-ins. An
// organization's cluster is not deleted with it yet.
export const CLOSED_PATHS = [
  "/oauth2/create-client", "/oauth2/update-client", "/oauth2/delete-client", "/oauth2/get-client", "/oauth2/get-clients",
  "/oauth2/client/rotate-secret", "/oauth2/client/rotate-keys", "/oauth2/register", "/organization/delete",
];

export function makeAuth({ baseURL, secret, pool, mailer }) {
  // The organization a dashboard's client belongs to is in its metadata. A person who is not a member gets no
  // organization claim, and the dashboard refuses them. The dashboard names the person by email, and refuses an address the token says is not verified. Without email
  // sending nothing can be verified, so the token then says nothing about it.
  const organizationClaims = async ({ user, metadata }) => {
    const claims = { email: user.email, ...(user.emailVerified && { email_verified: true }) };
    const organizationId = metadata?.organizationId;
    if (typeof organizationId !== "string" || !organizationId) return claims;
    const { rows } = await pool.query('select role from "member" where "userId" = $1 and "organizationId" = $2', [user.id, organizationId]);
    if (rows.length === 0) return claims;
    return { ...claims, [CLAIM_ORGANIZATION]: organizationId, [CLAIM_ROLE]: rows[0].role };
  };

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
    emailAndPassword: {
      enabled: true,
      requireEmailVerification: Boolean(mailer),
      autoSignIn: !mailer,
      ...(mailer && {
        sendResetPassword: async ({ user, url }) =>
          mailer.send(user.email, "Reset your Geass password", `Reset your password:\n\n${url}\n\nIf you did not ask for this, ignore this email.`),
      }),
    },
    ...(mailer && {
      emailVerification: {
        sendOnSignUp: true,
        autoSignInAfterVerification: true,
        sendVerificationEmail: async ({ user, url }) =>
          mailer.send(user.email, "Confirm your Geass email", `Confirm your email address:\n\n${url}\n\nIf you did not sign up, ignore this email.`),
      },
    }),
    hooks: {
      // Leaving is not a removal to the organization plugin, so its hook does not run.
      after: createAuthMiddleware(async (ctx) => {
        if (ctx.path !== "/organization/leave") return;
        // The route answers with the membership it deleted.
        const left = ctx.context.returned;
        if (left && typeof left === "object" && left.userId && left.organizationId) await deleteKeysOf(pool, left.organizationId, left.userId);
      }),
    },
    databaseHooks: {
      session: {
        create: {
          // A new session works in the person's first organization, so the console knows which cluster to show.
          before: async (session) => {
            if (session.activeOrganizationId) return { data: session };
            const { rows } = await pool.query('select "organizationId" from "member" where "userId" = $1 order by "createdAt" limit 1', [session.userId]);
            return { data: { ...session, activeOrganizationId: rows[0]?.organizationId ?? null } };
          },
        },
      },
    },
    plugins: [
      // Each person owns at most one organization, and so one cluster. They can be invited to others. With email on,
      // only a confirmed address makes one, and accepting an invitation needs a confirmed address too.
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
        allowUserToCreateOrganization: async (user) => !mailer || user.emailVerified === true,
        requireEmailVerificationOnInvitation: Boolean(mailer),
        cancelPendingInvitationsOnReInvite: true,
        invitationLimit: 50,
        ...(mailer && {
          sendInvitationEmail: async ({ id, email, inviter, organization: org }) =>
            mailer.send(email, `Join ${org.name} on Geass`,
              `${inviter.user.name || inviter.user.email} invited you to the organization ${org.name} on Geass.\n\n` +
              `Accept the invitation:\n\n${baseURL}/auth/accept-invitation?id=${encodeURIComponent(id)}\n\nIf you do not know them, ignore this email.`),
        }),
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
        // A client may ask for a token only for the resources it is tied to: the command line of an organization, for
        // its own cluster's dashboard.
        enforcePerClientResources: true,
        customIdTokenClaims: organizationClaims,
        customUserInfoClaims: organizationClaims,
        customAccessTokenClaims: organizationClaims,
      }),
      // The command line signs in with a code that the person approves on /auth/device.
      oauthDeviceAuthorization({ verificationUri: "/auth/device" }),
      // A code from an authenticator app after the password, once the person turns it on, and passkeys.
      twoFactor({ issuer: "Geass" }),
      passkey({ rpName: "Geass", rpID: new URL(baseURL).hostname, origin: new URL(baseURL).origin }),
    ],
  });
}
