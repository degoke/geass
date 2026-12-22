import { describe, expect, it } from "vitest";
import { exchangeKeyPair, open, parseRecoveryKey, recoveryKeyText, seal } from "@/lib/sealed";

describe("recovery key", () => {
  it("round-trips through the file text and seals as bytes", async () => {
    const bytes = Uint8Array.from({ length: 32 }, (_, i) => i + 1);
    expect(parseRecoveryKey(recoveryKeyText(bytes))).toEqual(bytes);
    expect(() => parseRecoveryKey("hello")).toThrow("not a Geass recovery key");

    const pair = await exchangeKeyPair();
    const sealedKey = await seal(pair.publicKey, bytes);
    expect(await open(pair.privateKey, sealedKey)).toEqual(bytes);
  });
});
