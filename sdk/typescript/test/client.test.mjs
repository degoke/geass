import assert from "node:assert/strict";
import { createServer } from "node:http";
import { readFile } from "node:fs/promises";
import test from "node:test";
import { DeployFailedError, Geass, GeassError } from "../dist/index.js";

async function serve(t, handler) {
  const server = createServer(async (req, res) => {
    let body = "";
    for await (const chunk of req) body += chunk;
    handler({ method: req.method, url: req.url, headers: req.headers, body, req }, (status, answer, headers = {}) => {
      res.writeHead(status, headers).end(typeof answer === "string" ? answer : JSON.stringify(answer));
    }, res);
  });
  await new Promise((resolve) => server.listen(0, "127.0.0.1", resolve));
  t.after(() => { server.closeAllConnections(); server.close(); });
  return new Geass({ url: `http://127.0.0.1:${server.address().port}`, token: "gsw_test" });
}

test("a request", async (t) => {
  let seen;
  const geass = await serve(t, (request, answer) => { seen = request; answer(200, { ok: true, created: [{ kind: "app", name: "web" }], aNewField: 1 }); });
  const made = await geass.templates.deploy("a/b", { project: "p1", environment: "production" });
  assert.equal(seen.method, "POST");
  assert.equal(seen.url, "/api/v1/templates/a%2Fb/deploy");
  assert.equal(seen.headers.authorization, "Bearer gsw_test");
  assert.deepEqual(JSON.parse(seen.body), { project: "p1", environment: "production" });
  assert.equal(made.created[0].name, "web");
  await geass.apps.delete("web");
  assert.deepEqual(JSON.parse(seen.body), { confirmName: "web" });
  await geass.apps.logs("web", { since: "15m", q: "a b", level: undefined });
  assert.equal(seen.url, "/api/v1/apps/web/logs?since=15m&q=a+b");
});

test("an error", async (t) => {
  const geass = await serve(t, (_, answer) => answer(403, { error: "this token does not have the scope apps:write", code: "missing_scope" }));
  await assert.rejects(geass.apps.create({ project: "p", environment: "e", source: "image" }), (error) =>
    error instanceof GeassError && error.isForbidden && error.code === "missing_scope" && error.message.includes("apps:write"));
});

for (const [name, status, call, want] of [
  ["a read of a server that is away", 503, (g) => g.projects.list(), 3],
  ["a write of one that is away", 503, (g) => g.projects.create(), 1],
  ["a write that came too often", 429, (g) => g.projects.create(), 3],
  ["a read that is refused", 404, (g) => g.projects.list(), 1],
]) {
  test(`what is sent again: ${name}`, async (t) => {
    let requests = 0;
    const geass = await serve(t, (_, answer) => { requests++; answer(status, "<html>", { "Retry-After": "0" }); });
    await assert.rejects(call(geass), (error) => error.status === status && !error.message.includes("html"));
    assert.equal(requests, want);
  });
}

test("a stream ends with its loop", async (t) => {
  let closed;
  const ended = new Promise((resolve) => { closed = resolve; });
  const geass = await serve(t, (_, __, res) => {
    res.on("close", closed);
    res.write(': hello\n\ndata: {"line":"one"}\n\nda');
    setTimeout(() => res.write('ta: {"line":"two"}\n\n'), 20);
  });
  const lines = [];
  for await (const line of geass.apps.streamLogs("web")) {
    lines.push(line.line);
    if (lines.length === 2) break;
  }
  assert.deepEqual(lines, ["one", "two"]);
  await ended;
});

test("a stream ends with its signal", async (t) => {
  const geass = await serve(t, (_, __, res) => res.write('data: {"line":"one"}\n\n'));
  const stop = new AbortController();
  await assert.rejects(async () => {
    for await (const _ of geass.apps.streamLogs("web", {}, { signal: stop.signal })) stop.abort(new Error("enough"));
  });
});

test("a request that takes too long", async (t) => {
  const slow = await serve(t, () => {});
  const signal = AbortSignal.timeout(50);
  await assert.rejects(slow.me({ signal }), { name: "TimeoutError" });
});

test("waiting", async (t) => {
  let reads = 0;
  const geass = await serve(t, ({ url }, answer) => {
    if (url.includes("broken")) return answer(200, { state: "failed", message: "it crashed" });
    answer(200, ++reads < 3 ? { state: "deploying", build: { phase: "Running" } } : { state: "running", ready: true, build: { phase: "Succeeded" } });
  });
  assert.equal((await geass.apps.waitUntilReady("web", { interval: 1 })).ready, true);
  assert.equal(reads, 3);
  await assert.rejects(geass.apps.waitUntilReady("broken"), (error) => error instanceof DeployFailedError && error.message.includes("it crashed"));
});

test("the address and the token", () => {
  assert.throws(() => new Geass({ url: "http://geass.example.com", token: "t" }), /https/);
  assert.throws(() => new Geass({ url: "geass", token: "t" }), /address/);
  assert.throws(() => new Geass({ url: "https://geass.example.com", token: "" }), /token/);
});

test("it does not run in a browser", () => {
  globalThis.window = {};
  globalThis.document = {};
  try {
    assert.throws(() => new Geass({ url: "https://geass.example.com", token: "t" }), /server only/);
  } finally {
    delete globalThis.window;
    delete globalThis.document;
  }
});

test("every part of the API is on the client", async () => {
  const source = await readFile(new URL("../src/api.gen.ts", import.meta.url), "utf8");
  const geass = new Geass({ url: "https://geass.example.com", token: "t" });
  for (const [, name] of source.matchAll(/export class (\w+)Api/g)) {
    if (name !== "Root") assert.ok(geass[name[0].toLowerCase() + name.slice(1)], name);
  }
});
