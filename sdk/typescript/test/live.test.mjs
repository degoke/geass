// These run against a real Geass. `make sdk-test` starts one and sets the variables.
import assert from "node:assert/strict";
import test from "node:test";
import { Geass, GeassError } from "../dist/index.js";

const { GEASS_TEST_URL, GEASS_TEST_SEALED_URL, GEASS_TEST_TOKEN } = process.env;

test("live", { skip: !GEASS_TEST_URL }, async () => {
  const geass = new Geass({ url: GEASS_TEST_URL, token: GEASS_TEST_TOKEN });
  assert.equal((await geass.me()).onlyCreated, true);

  const { project } = await geass.projects.create({ displayName: "TypeScript customer" });
  const [template] = (await geass.templates.list()).items;
  const made = await geass.templates.deploy(template.id, { project, environment: "production" });
  assert.ok(made.created.length > 0);

  const { name } = await geass.apps.create({ project, environment: "production", source: "image", image: "nginx:1.27", name: "ts-web" });
  await geass.apps.update(name, { port: 8081 });
  await geass.apps.setVariable(name, { key: "MODE", value: "live" });
  await geass.apps.setSecret(name, "KEY", "secret");
  const variables = await geass.apps.variables(name);
  assert.equal(variables.config.MODE, "live");
  assert.equal(variables.secrets.length, 1);
  const detail = await geass.apps.get(name);
  assert.equal(detail.resource.project, project);
  assert.equal(detail.spec.port, 8081);
  await geass.apps.status(name);
  assert.ok((await geass.apps.list({ project })).items.length > 0);
  await geass.projects.deploy(project, { environment: "production" });

  await assert.rejects(geass.users.list(), (error) => error instanceof GeassError && error.code === "missing_scope");
  await assert.rejects(geass.projects.get("payments"), (error) => error.isNotFound);
  await geass.apps.delete(name);
  await geass.projects.delete(project);
});

test("live, with secrets that are encrypted here", { skip: !GEASS_TEST_SEALED_URL }, async () => {
  const geass = new Geass({ url: GEASS_TEST_SEALED_URL, token: GEASS_TEST_TOKEN });
  await geass.apps.setSecret("web", "KEY", "a sëcret");
});
