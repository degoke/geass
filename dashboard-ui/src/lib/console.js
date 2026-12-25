import { useQuery } from "@tanstack/react-query";

/**
 * What the console at console.<domain> says about the signed-in person, or null when the dashboard is not behind it.
 * cluster is "none", "starting", "paused" or "ready".
 */
export function useConsole(enabled = true) {
  return useQuery({
    queryKey: ["console", "me"],
    enabled,
    queryFn: async () => {
      const response = await fetch("/console/me", { credentials: "same-origin", headers: { Accept: "application/json" } });
      if (response.headers.get("X-Geass-Console") !== "1") return null;
      if (response.status === 401) {
        window.location.assign(`/auth/sign-in?next=${encodeURIComponent(window.location.pathname + window.location.search)}`);
        return null;
      }
      const type = response.headers.get("content-type") || "";
      if (!response.ok || !type.includes("json")) return null;
      return response.json();
    },
    staleTime: 2000,
    retry: false,
    refetchInterval: (query) => (query.state.data && query.state.data.cluster !== "ready" ? 5000 : false),
  });
}

/** A call to Better Auth, through the console. */
export async function authApi(path, body) {
  const response = await fetch(`/auth/api${path}`, {
    method: body === undefined ? "GET" : "POST",
    credentials: "same-origin",
    headers: body === undefined ? { Accept: "application/json" } : { "Content-Type": "application/json", Accept: "application/json" },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  const data = await response.json().catch(() => null);
  if (!response.ok) throw new Error(data?.message || "Something went wrong. Try again.");
  return data;
}

/** A command that joins one server to the organization's cluster. */
export async function joinCommand() {
  const response = await fetch("/console/join-tokens", { method: "POST", credentials: "same-origin", headers: { Accept: "application/json" } });
  const data = await response.json().catch(() => null);
  if (!response.ok) throw new Error(data?.error || "Could not make the command.");
  return data.command;
}

/** Deletes the organization and its cluster. Answers with the command that removes Geass from a server. */
export async function deleteOrganization(organizationId, confirmName) {
  const response = await fetch("/console/delete-organization", {
    method: "POST",
    credentials: "same-origin",
    headers: { "Content-Type": "application/json", Accept: "application/json" },
    body: JSON.stringify({ organizationId, confirmName }),
  });
  const data = await response.json().catch(() => null);
  if (!response.ok) throw new Error(data?.error || "Could not delete the organization.");
  return data.uninstall;
}

export async function switchOrganization(organizationId) {
  await authApi("/organization/set-active", { organizationId });
  window.location.assign("/");
}

export const signOutOfConsole = () => window.location.assign("/auth/sign-out");

/** Starts the organization's cluster before it has a server. */
export async function startCluster() {
  const response = await fetch("/console/cluster", { method: "POST", credentials: "same-origin", headers: { Accept: "application/json" } });
  const data = await response.json().catch(() => null);
  if (!response.ok) throw new Error(data?.error || "Could not start the cluster.");
  return data.cluster;
}

/** What the organization's AWS account needs to let Geass create servers. */
export async function awsSetup() {
  const response = await fetch("/auth/aws/setup", { credentials: "same-origin", headers: { Accept: "application/json" } });
  const data = await response.json().catch(() => null);
  if (!response.ok) throw new Error(data?.message || "Could not read the AWS settings.");
  return data;
}

const PENDING_SERVER = "geass.pendingAwsServer";

/** The AWS server to create once the cluster runs, kept across reloads of the tab. */
export function readPendingServer() {
  try {
    return JSON.parse(window.sessionStorage.getItem(PENDING_SERVER)) || null;
  } catch {
    return null;
  }
}

export function savePendingServer(value) {
  if (value) window.sessionStorage.setItem(PENDING_SERVER, JSON.stringify(value));
  else window.sessionStorage.removeItem(PENDING_SERVER);
}

/** Checks that Geass can assume the role, and turns on the Region if the account has it off. */
export async function awsCheck(roleArn, region) {
  const response = await fetch("/auth/aws/check", {
    method: "POST",
    credentials: "same-origin",
    headers: { "Content-Type": "application/json", Accept: "application/json" },
    body: JSON.stringify({ roleArn, region }),
  });
  const data = await response.json().catch(() => null);
  if (!response.ok) {
    const error = new Error(data?.message || "Could not check the role.");
    error.status = response.status;
    error.link = data?.link;
    throw error;
  }
  return data;
}
