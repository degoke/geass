export const DOCS_URL = "https://rungeass.com/docs/";

export const ACCOUNT_PRIMARY = [
  {
    id: "projects",
    icon: "projects",
    label: "Projects",
    to: "/projects",
    active: (path) => path === "/" || path === "/projects" || path.startsWith("/projects/"),
  },
  {
    id: "templates",
    icon: "templates",
    label: "Templates",
    to: "/templates",
    active: (path) => path === "/templates" || path.startsWith("/templates/"),
  },
];

export const ACCOUNT_USAGE = {
  id: "usage",
  icon: "cluster",
  label: "Usage",
  to: "/usage",
  active: (path) => path === "/usage",
};

/** Only a management server has customers. */
export const ACCOUNT_CUSTOMERS = {
  id: "customers",
  icon: "customers",
  label: "Customers",
  to: "/customers",
  active: (path) => path === "/customers",
};

export const ACCOUNT_POOLS = {
  id: "pools",
  icon: "pools",
  label: "Pools",
  to: "/pools",
  active: (path) => path === "/pools" || path.startsWith("/pools/"),
};

export const SETTINGS_PATHS = [
  "/settings",
  "/settings/domain",
  "/settings/connectors",
  "/settings/github",
  "/settings/tokens",
  "/settings/auth",
  "/settings/users",
  "/settings/organizations",
  "/settings/alerts",
  "/settings/addons",
  "/settings/registry",
  "/object-storage",
  "/shared-databases",
  "/cluster",
  "/ha-readiness",
];

export function settingsActive(path) {
  return SETTINGS_PATHS.some((prefix) => path === prefix || path.startsWith(`${prefix}/`));
}

export const SETTINGS_LINKS = [
  { id: "general", label: "General", to: "/settings", active: (path) => path === "/settings" },
  { id: "usage", label: "Usage", to: "/cluster", active: (path) => path === "/cluster" || path === "/ha-readiness" || path.startsWith("/cluster/") },
  { id: "domain", label: "Domain", to: "/settings/domain", selfHosted: true, active: (path) => path.startsWith("/settings/domain") },
  { id: "connectors", label: "Connectors", to: "/settings/connectors", active: (path) => path.startsWith("/settings/connectors") || path.startsWith("/settings/github") },
  // `tenant` is what an organization's administrators are shown: the rest is the platform's.
  { id: "tokens", label: "Tokens", to: "/settings/tokens", tenant: true, active: (path) => path.startsWith("/settings/tokens") },
  // `selfHosted` links are left out of a customer's dashboard on hosted Geass.
  { id: "auth", label: "Sign-in", to: "/settings/auth", selfHosted: true, active: (path) => path.startsWith("/settings/auth") },
  { id: "users", label: "Users", to: "/settings/users", selfHosted: true, active: (path) => path.startsWith("/settings/users") },
  { id: "organizations", label: "Organizations", to: "/settings/organizations", selfHosted: true, active: (path) => path.startsWith("/settings/organizations") },
  { id: "alerts", label: "Alerts", to: "/settings/alerts", tenant: true, active: (path) => path.startsWith("/settings/alerts") },
  { id: "addons", label: "Add-ons", to: "/settings/addons", active: (path) => path.startsWith("/settings/addons") },
  { id: "secrets", label: "Secrets key", to: "/settings/secrets", tenant: true, hostedOnly: true, active: (path) => path.startsWith("/settings/secrets") },
  { id: "audit", label: "Audit log", to: "/settings/audit-log", hostedOnly: true, active: (path) => path.startsWith("/settings/audit-log") },
  { id: "registry", label: "Registry", to: "/settings/registry", tenant: true, active: (path) => path.startsWith("/settings/registry") },
  { id: "object", label: "Object storage", to: "/object-storage", active: (path) => path.startsWith("/object-storage") },
  { id: "databases", label: "Databases", to: "/shared-databases", active: (path) => path.startsWith("/shared-databases") },
];

/** The settings links a session is shown: all of them for the platform, and only the organization's own for an organization. */
export function settingsLinksFor(platform, hosted = false) {
  const links = SETTINGS_LINKS.filter((item) => (hosted ? !item.selfHosted : !item.hostedOnly));
  return platform ? links : links.filter((item) => item.tenant);
}

export const FOOTER_LINKS = [
  { id: "docs", label: "Docs", href: DOCS_URL },
  { id: "support", label: "Support", href: "mailto:support@rungeass.com" },
];
