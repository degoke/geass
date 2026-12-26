import { describe, expect, it } from "vitest";
import { exchangeKeyPair, isSealed, open, seal } from "./sealed.js";

describe("sealed", () => {
  it("opens what it seals with the matching key only", async () => {
    const pair = await exchangeKeyPair();
    const value = await seal(pair.publicKey, "s3cret");
    expect(isSealed(value)).toBe(true);
    expect(new TextDecoder().decode(await open(pair.privateKey, value))).toBe("s3cret");
    const other = await exchangeKeyPair();
    await expect(open(other.privateKey, value)).rejects.toThrow();
  });
});
