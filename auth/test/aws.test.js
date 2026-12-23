// Customers' AWS roles, against a fake STS. Needs TEST_DATABASE_URL, which the test empties.
import { test, before, after } from "node:test";
import assert from "node:assert/strict";
import { createServer } from "node:http";
import { randomBytes } from "node:crypto";
import pg from "pg";
import { memoryMailer, signUpWithCode } from "./codes.js";
import { awsFrom, externalIdFor, launchURL, roleTemplate } from "../src/aws.js";

const databaseURL = process.env.TEST_DATABASE_URL;
const port = 3950 + Math.floor(Math.random() * 9);
const U = `http://localhost:${port}`;
const mailer = memoryMailer();
const calls = [];
let server;
let sts;
let keyCredential;
const regions = { "af-south-1": "DISABLED" };

before(async () => {
  if (!databaseURL) return;
  const admin = new pg.Client({ connectionString: databaseURL });
  await admin.connect();
  await admin.query("drop schema public cascade; create schema public");
  await admin.end();
  sts = createServer(async (req, res) => {
    let body = "";
    for await (const chunk of req) body += chunk;
    if (req.url === "/getRegionOptStatus" || req.url === "/enableRegion") {
      const input = JSON.parse(body);
      calls.push({ path: req.url, input, authorization: req.headers.authorization, token: req.headers["x-amz-security-token"] });
      res.setHeader("content-type", "application/json");
      if (req.headers.authorization.includes("Credential=ASIANOREGION/")) {
        res.statusCode = 403;
        res.setHeader("x-amzn-errortype", "AccessDeniedException:http://internal.amazon.com/coral/");
        return res.end(JSON.stringify({ message: "not authorized" }));
      }
      if (req.url === "/enableRegion") {
        regions[input.RegionName] = "ENABLING";
        return res.end();
      }
      return res.end(JSON.stringify({ RegionName: input.RegionName, RegionOptStatus: regions[input.RegionName] ?? "ENABLED_BY_DEFAULT" }));
    }
    const params = Object.fromEntries(new URLSearchParams(body));
    calls.push({ params, authorization: req.headers.authorization, date: req.headers["x-amz-date"] });
    res.setHeader("content-type", "text/xml");
    if (params.Action === "GetCallerIdentity") return res.end("<GetCallerIdentityResponse><GetCallerIdentityResult><Account>111122223333</Account></GetCallerIdentityResult></GetCallerIdentityResponse>");
    if (params.RoleArn.endsWith("/untrusted")) {
      res.statusCode = 403;
      return res.end("<ErrorResponse><Error><Code>AccessDenied</Code><Message>not authorized</Message></Error></ErrorResponse>");
    }
    const keyId = params.RoleArn.endsWith("/no-regions") ? "ASIANOREGION" : "ASIATEMP";
    res.end(`<AssumeRoleResponse><AssumeRoleResult><Credentials><AccessKeyId>${keyId}</AccessKeyId><SecretAccessKey>tempsecret</SecretAccessKey><SessionToken>tok</SessionToken><Expiration>2026-12-20T21:00:00Z</Expiration></Credentials></AssumeRoleResult></AssumeRoleResponse>`);
  });
  await new Promise((resolve) => sts.listen(0, "127.0.0.1", resolve));
  const env = {
    BASE_URL: U, INTERNAL_TOKEN: "internal", BETTER_AUTH_SECRET: randomBytes(32).toString("hex"), DATABASE_URL: databaseURL,
    AWS_ACCESS_KEY_ID: "AKIAGEASS", AWS_SECRET_ACCESS_KEY: "geass-secret", AWS_TEMPLATE_URL: "https://geass-templates.s3.amazonaws.com/geass-role.yaml",
    AWS_STS_ENDPOINT: `http://127.0.0.1:${sts.address().port}`,
    AWS_ACCOUNT_ENDPOINT: `http://127.0.0.1:${sts.address().port}`,
  };
  Object.assign(process.env, env);
  const mod = await import("../src/server.js");
  keyCredential = mod.keyCredential;
  ({ server } = await mod.makeServer(env, { mailer }));
  await new Promise((resolve) => server.listen(port, resolve));
});
after(() => { server?.close(); sts?.close(); });

const role = "arn:aws:iam::444455556666:role/geass-GeassRole-ABC";
const assume = (organizationId, roleArn, credential = keyCredential("internal", organizationId)) => fetch(U + "/internal/aws/assume-role", {
  method: "POST",
  headers: { "content-type": "application/json", authorization: `Bearer ${credential}`, "x-geass-organization": organizationId, "x-geass-internal": "1" },
  body: JSON.stringify({ roleArn }),
});

test("an operator gets its own organization's role credentials, with the external ID geass-auth adds", { skip: !databaseURL }, async () => {
  const res = await assume("org-a", role);
  assert.equal(res.status, 200);
  assert.deepEqual(await res.json(), { accessKeyId: "ASIATEMP", secretAccessKey: "tempsecret", sessionToken: "tok", expiration: "2026-12-20T21:00:00Z" });
  const call = calls.findLast((c) => c.params.Action === "AssumeRole");
  assert.equal(call.params.RoleArn, role);
  assert.equal(call.params.ExternalId, externalIdFor("internal", "org-a"));
  assert.equal(call.params.RoleSessionName, "geass-org-a");
  assert.match(call.authorization, /^AWS4-HMAC-SHA256 Credential=AKIAGEASS\/\d{8}\/us-east-1\/sts\/aws4_request, SignedHeaders=content-type;host;x-amz-date, Signature=[0-9a-f]{64}$/);
  assert.notEqual(externalIdFor("internal", "org-a"), externalIdFor("internal", "org-b"));

  assert.equal((await assume("org-a", role, keyCredential("internal", "org-b"))).status, 401, "another organization's credential");
  assert.equal((await assume("org-a", "geass-role")).status, 400, "not an ARN");
  const refused = await assume("org-a", "arn:aws:iam::444455556666:role/untrusted");
  assert.equal(refused.status, 403);
  assert.match((await refused.json()).message, /could not assume the role/);
  const outside = await fetch(U + "/internal/aws/assume-role", { method: "POST", headers: { authorization: `Bearer ${keyCredential("internal", "org-a")}`, "x-geass-organization": "org-a" }, body: "{}" });
  assert.equal(outside.status, 404, "only with the header the console removes from forwarded requests");
});

test("an owner gets the link that makes the role, and a member does not", { skip: !databaseURL }, async () => {
  const owner = (await signUpWithCode(U, mailer, "Ada", "ada@aws.test")).cookie;
  const org = await (await fetch(U + "/auth/api/organization/create", {
    method: "POST", headers: { "content-type": "application/json", origin: U, cookie: owner }, body: JSON.stringify({ name: "Acme", slug: "acme-aws" }),
  })).json();
  const setup = await fetch(U + "/auth/aws/setup", { headers: { cookie: owner } });
  assert.equal(setup.status, 200);
  const data = await setup.json();
  assert.equal(data.accountId, "111122223333");
  assert.equal(data.externalId, externalIdFor("internal", org.id));
  const link = new URLSearchParams(data.launchURL.split("#/stacks/quickcreate?")[1]);
  assert.equal(link.get("param_ExternalId"), data.externalId);
  assert.equal(link.get("param_GeassAccountId"), "111122223333");
  assert.equal(link.get("templateURL"), "https://geass-templates.s3.amazonaws.com/geass-role.yaml");

  const check = (roleArn, origin = U, region) => fetch(U + "/auth/aws/check", {
    method: "POST", headers: { "content-type": "application/json", origin, cookie: owner }, body: JSON.stringify({ roleArn, region }),
  });
  assert.equal((await check(role)).status, 200);
  assert.equal(calls.findLast((c) => c.params.Action === "AssumeRole").params.ExternalId, data.externalId, "the check uses the organization's external ID");
  const untrusted = await check("arn:aws:iam::444455556666:role/untrusted");
  assert.equal(untrusted.status, 400);
  assert.match((await untrusted.json()).message, /could not assume that role/);
  assert.equal((await check(role, "https://evil.test")).status, 403, "a post from another site");

  assert.deepEqual(await (await check(role, U, "eu-north-1")).json(), { ok: true, region: "on" }, "a Region that is always on");
  assert.equal(calls.filter((c) => c.path).length, 0, "no Account call for a Region that is always on");
  assert.deepEqual(await (await check(role, U, "af-south-1")).json(), { ok: true, region: "enabling" }, "Geass turns on Cape Town");
  const enable = calls.find((c) => c.path === "/enableRegion");
  assert.deepEqual(enable.input, { RegionName: "af-south-1" });
  assert.equal(enable.token, "tok", "with the customer's role, not Geass's key");
  assert.match(enable.authorization, /Credential=ASIATEMP\/\d{8}\/us-east-1\/account\/aws4_request, SignedHeaders=content-type;host;x-amz-date;x-amz-security-token,/);
  assert.deepEqual(await (await check(role, U, "af-south-1")).json(), { ok: true, region: "enabling" }, "still turning on");
  assert.equal(calls.filter((c) => c.path === "/enableRegion").length, 1, "turned on once");
  regions["af-south-1"] = "ENABLED";
  assert.deepEqual(await (await check(role, U, "af-south-1")).json(), { ok: true, region: "on" });
  regions["af-south-1"] = "DISABLED";
  const old = await check("arn:aws:iam::444455556666:role/no-regions", U, "af-south-1");
  assert.equal(old.status, 400, "a stack from before Geass turned on Regions");
  const oldAnswer = await old.json();
  assert.match(oldAnswer.message, /cannot turn on af-south-1/);
  assert.match(oldAnswer.link, /^https:\/\/console\.aws\.amazon\.com\//);
  assert.equal((await check(role, U, "../x")).status, 400, "not a Region");

  const bob = (await signUpWithCode(U, mailer, "Bob", "bob@aws.test")).cookie;
  assert.equal((await fetch(U + "/auth/aws/setup", { headers: { cookie: bob } })).status, 401, "no organization");
  assert.equal((await fetch(U + "/auth/aws/setup")).status, 401, "signed out");

  const template = await fetch(U + "/auth/aws/geass-role.yaml");
  assert.equal(template.status, 200);
  assert.equal(await template.text(), roleTemplate);
});

test("the template trusts Geass's account with the external ID, and allows only tagged instances", () => {
  assert.match(roleTemplate, /sts:ExternalId: !Ref ExternalId/);
  assert.match(roleTemplate, /arn:aws:iam::\$\{GeassAccountId\}:root/);
  assert.match(roleTemplate, /aws:RequestTag\/geass-managed: "true"/);
  assert.doesNotMatch(roleTemplate, /- (iam|s3|sts):|Action: "?\*/, "no IAM, S3, or wildcard actions");
  assert.equal(launchURL("", "1", "x"), null, "no template address, no link");
  assert.match(roleTemplate, /ec2:CreateSubnet[\s\S]*?aws:RequestTag\/geass-managed: "true"/, "only tagged subnets");
  assert.match(roleTemplate, /account:EnableRegion[\s\S]*?account:TargetRegion: af-south-1/, "turns on only Cape Town");
  assert.equal(awsFrom({ AWS_ACCESS_KEY_ID: "a", AWS_SECRET_ACCESS_KEY: "b" }).endpoint, "https://sts.us-east-1.amazonaws.com", "regional STS, for Lagos");
});

test("the launch link opens in the Region of the template", () => {
  for (const [templateURL, region] of [
    ["https://bucket.s3.eu-north-1.amazonaws.com/geass-role.yaml", "eu-north-1"],
    ["https://s3.eu-west-1.amazonaws.com/bucket/geass-role.yaml", "eu-west-1"],
    ["https://bucket.s3.dualstack.ap-southeast-2.amazonaws.com/geass-role.yaml", "ap-southeast-2"],
    ["https://bucket.s3.amazonaws.com/geass-role.yaml", "us-east-1"],
  ]) {
    const url = new URL(launchURL(templateURL, "111122223333", "ext"));
    assert.equal(url.hostname, `${region}.console.aws.amazon.com`);
    assert.equal(url.searchParams.get("region"), region);
    assert.equal(new URLSearchParams(url.hash.split("?")[1]).get("templateURL"), templateURL);
  }
});
