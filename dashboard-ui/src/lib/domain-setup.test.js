import { describe, expect, it } from "vitest";
import { showDomainSetupBanner } from "@/lib/domain-setup";

describe("showDomainSetupBanner", () => {
  const admin = { platform: { hasDashboardURL: false, session: { canMutate: true } } };
  it("asks an administrator for a domain", () => {
    expect(showDomainSetupBanner(admin, "/")).toBe(true);
  });
  it("does not ask on a hosted dashboard, whose domain rungeass sets", () => {
    expect(showDomainSetupBanner({ platform: { ...admin.platform, hosted: true } }, "/")).toBe(false);
  });
});
