import { createCipheriv, createECDH, hkdfSync, randomBytes } from "node:crypto";

/**
 * Encrypts a value to a public key: "gsenc1:" and the base64 of a P-256 public key made for this value, a nonce, and the
 * AES-256-GCM of the value, under a key from the two public keys.
 */
export function seal(publicKey: string, value: string): string {
  const mine = createECDH("prime256v1");
  const point = mine.generateKeys();
  const shared = mine.computeSecret(Buffer.from(publicKey, "base64"));
  const key = hkdfSync("sha256", shared, Buffer.alloc(0), Buffer.concat([Buffer.from("geass sealed v1"), point]), 32);
  const nonce = randomBytes(12);
  const cipher = createCipheriv("aes-256-gcm", Buffer.from(key), nonce);
  const sealed = Buffer.concat([cipher.update(value, "utf8"), cipher.final(), cipher.getAuthTag()]);
  return `gsenc1:${Buffer.concat([point, nonce, sealed]).toString("base64")}`;
}
