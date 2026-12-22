// geass-auth serves HTTPS when the installer gives it a certificate. Needs TEST_DATABASE_URL and openssl.
import { test } from "node:test";
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { mkdtempSync, readFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { request } from "node:https";
import { randomBytes } from "node:crypto";
import { memoryMailer } from "./codes.js";

const databaseURL = process.env.TEST_DATABASE_URL;

test("geass-auth serves HTTPS with TLS_CERT and TLS_KEY", { skip: !databaseURL }, async () => {
  const dir = mkdtempSync(join(tmpdir(), "geass-auth-tls-"));
  execFileSync("openssl", ["req", "-x509", "-newkey", "ec", "-pkeyopt", "ec_paramgen_curve:P-256", "-nodes", "-days", "1",
    "-subj", "/CN=localhost", "-addext", "subjectAltName=DNS:localhost", "-keyout", join(dir, "key.pem"), "-out", join(dir, "cert.pem")], { stdio: "ignore" });
  const cert = readFileSync(join(dir, "cert.pem"), "utf8");
  const port = 3960 + Math.floor(Math.random() * 9);
  const { makeServer } = await import("../src/server.js");
  const env = {
    BASE_URL: `https://localhost:${port}`, INTERNAL_TOKEN: "internal", BETTER_AUTH_SECRET: randomBytes(32).toString("hex"),
    DATABASE_URL: databaseURL, SMTP_HOST: "", TLS_CERT: cert, TLS_KEY: readFileSync(join(dir, "key.pem"), "utf8"),
  };
  Object.assign(process.env, env);
  const { server } = await makeServer(env, { mailer: memoryMailer() });
  await new Promise((resolve) => server.listen(port, resolve));
  try {
    const status = await new Promise((resolve, reject) => {
      request({ host: "localhost", port, path: "/auth/api/ok", ca: cert }, (res) => { res.resume(); resolve(res.statusCode); })
        .on("error", reject).end();
    });
    assert.equal(status, 200);
    const plain = await fetch(`http://localhost:${port}/auth/api/ok`).then(() => "answered", () => "refused");
    assert.equal(plain, "refused", "plain HTTP is not served");
  } finally {
    server.close();
  }
});
