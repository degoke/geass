import { canMutate, isHosted } from "@/lib/dashboard";

export function showDomainSetupBanner(data, pathname) {
  if (!data || !canMutate(data) || isHosted(data)) return false;
  if (data.platform?.hasDashboardURL) return false;
  if (pathname === "/settings/domain" || pathname.startsWith("/settings/domain/")) return false;
  return true;
}
