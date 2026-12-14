import { describe, expect, it } from "vitest";
import { normalizeBasePath } from "@/lib/base-path";

describe("normalizeBasePath", () => {
  it.each([
    ["", "/"],
    ["/", "/"],
    ["acme/clusters/c1", "/acme/clusters/c1"],
    ["/acme/clusters/c1/", "/acme/clusters/c1"],
    ["//acme//c1//", "/acme/c1"],
    [undefined, "/"],
  ])("%j is %j", (input, want) => {
    expect(normalizeBasePath(input)).toBe(want);
  });
});
