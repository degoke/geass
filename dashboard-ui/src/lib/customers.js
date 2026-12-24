import { formatBytes } from "@/lib/usage";

/** How each status of a customer is shown. `problem` ones count as needing attention. */
export const CUSTOMER_STATUS = {
  down: { label: "Down", tone: "danger", problem: true },
  attention: { label: "Needs attention", tone: "warning", problem: true },
  unknown: { label: "Unknown", tone: "neutral" },
  starting: { label: "Starting", tone: "neutral" },
  paused: { label: "Paused", tone: "neutral" },
  healthy: { label: "Healthy", tone: "success" },
  noServer: { label: "No server", tone: "neutral" },
};

export const CUSTOMER_FILTERS = [
  { value: "", label: "All" },
  { value: "healthy", label: "Healthy" },
  { value: "attention", label: "Needs attention" },
  { value: "paused", label: "Paused" },
  { value: "noServer", label: "No server" },
];

const GiB = 1024 ** 3;

export const MEMORY_LIMITS = [1, 1.5, 2, 3, 4, 6, 8].map((size) => ({ value: String(size * GiB), label: `${size} GB` }));

export const CPU_LIMITS = [500, 1000, 2000, 4000].map((millis) => ({ value: `${millis}m`, label: `${millis / 1000} CPU` }));

/** The choices, with the present limit added when it is not one of them. */
export function limitOptions(options, current) {
  if (options.some((option) => option.value === current)) return options;
  const label = current.endsWith("m") ? `${parseInt(current, 10) / 1000} CPU` : formatBytes(current);
  return [{ value: current, label }, ...options];
}

const MISSING = {
  signUp: "names and owners",
  metrics: "servers, disks, and backups",
  alerts: "alerts",
  memory: "memory",
};

/** "Could not load alerts and memory." or "" when every part of the report was read. */
export function missingText(missing = []) {
  const parts = missing.map((part) => MISSING[part] || part);
  if (!parts.length) return "";
  return `Could not load ${new Intl.ListFormat("en", { type: "conjunction" }).format(parts)}.`;
}

export const needsAttention = (customer) => Boolean(CUSTOMER_STATUS[customer.status]?.problem);

export function filterCustomers(items, { search = "", status = "" } = {}) {
  const words = search.trim().toLowerCase();
  return items.filter((item) => {
    if (status === "attention" ? !needsAttention(item) : status && item.status !== status) return false;
    return !words || [item.name, item.ownerEmail, item.ownerName, item.controlPlane].some((text) => text?.toLowerCase().includes(words));
  });
}
