import { describe, expect, it } from "vitest";
import { settingsLinksFor } from "@/lib/platform-nav";

describe("settingsLinksFor", () => {
  it("leaves Sign-in, Users, Domain, and Organizations out of a hosted dashboard", () => {
    const ids = (links) => links.map((item) => item.id);
    expect(ids(settingsLinksFor(true))).toEqual(expect.arrayContaining(["auth", "users"]));
    expect(ids(settingsLinksFor(true, true))).not.toEqual(expect.arrayContaining(["auth"]));
    expect(ids(settingsLinksFor(true, true))).not.toContain("users");
    expect(ids(settingsLinksFor(true, true))).toEqual(expect.arrayContaining(["tokens", "audit"]));
    expect(ids(settingsLinksFor(true))).not.toContain("audit");
    expect(ids(settingsLinksFor(true, true))).not.toContain("domain");
    expect(ids(settingsLinksFor(true, true))).not.toContain("organizations");
    expect(ids(settingsLinksFor(true))).toEqual(expect.arrayContaining(["domain", "organizations"]));
  });
});
