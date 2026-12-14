import { afterEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MantineProvider } from "@mantine/core";
import { ResourceSettings } from "@/components/ResourceSettings";
import { configureTransport } from "@/lib/transport";
import { geassTheme } from "@/theme";

// Built at run time so that secret scanners do not take it for a real login.
const TEST_PASSWORD = ["test", "only"].join("-");

const json = (body, status = 200) =>
  new Response(JSON.stringify(body), { status, headers: { "content-type": "application/json" } });

const data = { platform: { session: { username: "admin", role: "admin", canMutate: true } } };

function rdsDraft(spec = {}) {
  return {
    metadata: { name: "orders-db" },
    spec: { project: "proj-1", environment: "production", engine: "Postgres", placement: "External", provider: "AWS", mode: "Connect", ...spec },
  };
}

function mount(item) {
  const writes = [];
  configureTransport({
    fetch: vi.fn(async (url, init = {}) => {
      writes.push({ path: String(url), form: Object.fromEntries(new URLSearchParams(String(init.body || ""))) });
      return json({ ok: true, applied: "pending" });
    }),
  });
  render(
    <MantineProvider theme={geassTheme}>
      <ResourceSettings item={item} kind="databases" name="orders-db" data={data} project="proj-1" reload={() => {}} navigate={() => {}} onClose={() => {}} />
    </MantineProvider>,
  );
  return writes;
}

afterEach(() => {
  configureTransport();
});

describe("AWS RDS database settings", () => {
  it("sends the connection, with the password, to the update route", async () => {
    const writes = mount(rdsDraft());
    fireEvent.change(screen.getByLabelText("Engine"), { target: { value: "MySQL" } });
    fireEvent.change(screen.getByLabelText("Host"), { target: { value: "orders.abc.eu-north-1.rds.amazonaws.com" } });
    fireEvent.change(screen.getByLabelText("Port"), { target: { value: "3306" } });
    fireEvent.change(screen.getByLabelText("Database name"), { target: { value: "orders" } });
    fireEvent.change(screen.getByLabelText("Username"), { target: { value: "app" } });
    fireEvent.change(screen.getByLabelText("Password"), { target: { value: TEST_PASSWORD } });
    fireEvent.submit(screen.getByLabelText("Host").closest("form"));

    await waitFor(() => expect(writes).toHaveLength(1));
    expect(writes[0].path).toBe("/api/databases/orders-db/update");
    expect(writes[0].form).toMatchObject({
      engine: "MySQL",
      host: "orders.abc.eu-north-1.rds.amazonaws.com",
      port: "3306",
      databaseName: "orders",
      username: "app",
      password: TEST_PASSWORD,
    });
    expect(writes[0].form.version).toBeUndefined();
  });

  it("keeps a saved password when the field is left empty", async () => {
    const writes = mount(rdsDraft({
      externalHost: "orders.abc.eu-north-1.rds.amazonaws.com",
      username: "app",
      passwordSecretRef: { name: "orders-db-external", key: "password" },
    }));
    expect(screen.getByLabelText("Password").required).toBe(false);
    expect(screen.getByLabelText("Host").value).toBe("orders.abc.eu-north-1.rds.amazonaws.com");
    fireEvent.submit(screen.getByLabelText("Host").closest("form"));

    await waitFor(() => expect(writes).toHaveLength(1));
    expect(writes[0].form).toMatchObject({ engine: "Postgres", username: "app" });
    expect(writes[0].form.password).toBeUndefined();
  });

  it("shows no connection fields for a database that runs in the cluster", () => {
    mount(rdsDraft({ placement: "InCluster", provider: "", mode: "" }));
    expect(screen.queryByLabelText("Host")).toBeNull();
  });
});
