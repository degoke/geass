// Encrypts a secret in the browser to the public key of the customer's servers. pkg/sealed in Geass decrypts it.
const PREFIX = "gsenc1:";
const INFO = "geass sealed v1";

const toBase64 = (bytes) => btoa(String.fromCharCode(...bytes));
const fromBase64 = (text) => Uint8Array.from(atob(text), (c) => c.charCodeAt(0));

async function aesKey(subtle, secret, ephemeralPoint) {
  const info = new Uint8Array([...new TextEncoder().encode(INFO), ...ephemeralPoint]);
  const hkdf = await subtle.importKey("raw", secret, "HKDF", false, ["deriveKey"]);
  return subtle.deriveKey(
    { name: "HKDF", hash: "SHA-256", salt: new Uint8Array(0), info },
    hkdf,
    { name: "AES-GCM", length: 256 },
    false,
    ["encrypt", "decrypt"],
  );
}

export function isSealed(value) {
  return typeof value === "string" && value.startsWith(PREFIX);
}

export async function seal(publicKeyBase64, plaintext, subtle = globalThis.crypto.subtle) {
  const recipient = await subtle.importKey("raw", fromBase64(publicKeyBase64), { name: "ECDH", namedCurve: "P-256" }, false, []);
  const ephemeral = await subtle.generateKey({ name: "ECDH", namedCurve: "P-256" }, true, ["deriveBits"]);
  const secret = await subtle.deriveBits({ name: "ECDH", public: recipient }, ephemeral.privateKey, 256);
  const point = new Uint8Array(await subtle.exportKey("raw", ephemeral.publicKey));
  const key = await aesKey(subtle, secret, point);
  const nonce = globalThis.crypto.getRandomValues(new Uint8Array(12));
  const body = new Uint8Array(await subtle.encrypt({ name: "AES-GCM", iv: nonce }, key, typeof plaintext === "string" ? new TextEncoder().encode(plaintext) : plaintext));
  return PREFIX + toBase64(new Uint8Array([...point, ...nonce, ...body]));
}

// A key pair for a one-time exchange: the servers seal the recovery key to its public half.
export async function exchangeKeyPair(subtle = globalThis.crypto.subtle) {
  const pair = await subtle.generateKey({ name: "ECDH", namedCurve: "P-256" }, false, ["deriveBits"]);
  const publicKey = toBase64(new Uint8Array(await subtle.exportKey("raw", pair.publicKey)));
  return { publicKey, privateKey: pair.privateKey };
}

export async function open(privateKey, value, subtle = globalThis.crypto.subtle) {
  if (!isSealed(value)) throw new Error("The value is not sealed");
  const raw = fromBase64(value.slice(PREFIX.length));
  const point = raw.slice(0, 65);
  const nonce = raw.slice(65, 77);
  const ephemeral = await subtle.importKey("raw", point, { name: "ECDH", namedCurve: "P-256" }, false, []);
  const secret = await subtle.deriveBits({ name: "ECDH", public: ephemeral }, privateKey, 256);
  const key = await aesKey(subtle, secret, point);
  return new Uint8Array(await subtle.decrypt({ name: "AES-GCM", iv: nonce }, key, raw.slice(77)));
}

const RECOVERY_PREFIX = "geass-recovery-v1:";

/** The text of the recovery key file. */
export function recoveryKeyText(keyBytes) {
  return RECOVERY_PREFIX + toBase64(keyBytes);
}

export function parseRecoveryKey(text) {
  const trimmed = (text || "").trim();
  if (!trimmed.startsWith(RECOVERY_PREFIX)) throw new Error("This is not a Geass recovery key file");
  const bytes = fromBase64(trimmed.slice(RECOVERY_PREFIX.length));
  if (bytes.length !== 32) throw new Error("This is not a Geass recovery key file");
  return bytes;
}
