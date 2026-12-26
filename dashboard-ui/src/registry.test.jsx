import { afterEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MantineProvider } from "@mantine/core";
import { createMemoryHistory } from "@tanstack/react-router";
import { GeassDashboard } from "@/GeassDashboard";
import { geassTheme } from "@/theme";

// Built at run time so that secret scanners do not take it for a real login.
const TEST_PASSWORD = ["test", "only"].join("-");

const json = (body, status = 200) =>
  new Response(JSON.stringify(body), { status, headers: { "content-type": "application/json" } });

const bootstrap = {
  projects: { items: [] },
  platformConfig: { items: [{ metadata: { name: "platform" }, spec: {} }] },
  platform: { session: { username: "admin", role: "admin", canMutate: true, platformAdmin: true }, release: { geass: "v0.1.0", k3s: "v1.31.0+k3s1" } },
};

function mount(registry) {
  const writes = [];
  const fetchStub = vi.fn(async (url, init = {}) => {
    const path = String(url).replace("/proxy/c1", "");
    const method = init.method || "GET";
    if (method !== "GET") {
      writes.push({ path, body: Object.fromEntries(new URLSearchParams(String(init.body || ""))) });
      return json({ ok: true });
    }
    switch (path) {
      case "/api/bootstrap": return json(bootstrap);
      case "/api/settings/registry": return json(registry);
      case "/api/events": return new Response(new ReadableStream({ start() {} }), { status: 200 });
      default: return json({}, 200);
    }
  });
  const history = createMemoryHistory({ initialEntries: ["/acme/clusters/c1/settings/registry"] });
  render(
    <MantineProvider theme={geassTheme}>
      <div style={{ height: 600 }}>
        <GeassDashboard basePath="/acme/clusters/c1" history={history} apiBaseUrl="/proxy/c1" getToken={() => "gsw_test"} fetch={fetchStub} />
      </div>
    </MantineProvider>,
  );
  return writes;
}

afterEach(() => vi.restoreAllMocks());

describe("Settings > Registry for the platform", () => {
  it("saves the platform's registry with a login", async () => {
    const writes = mount({ repository: "", configured: false, hasLogin: false });

    fireEvent.click(await screen.findByRole("button", { name: "Set a registry" }));
    fireEvent.change(screen.getByLabelText("Repository"), { target: { value: "ghcr.io/acme/builds" } });
    fireEvent.change(screen.getByLabelText("Username"), { target: { value: "bot" } });
    fireEvent.change(screen.getByLabelText("Password"), { target: { value: TEST_PASSWORD } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));

    await waitFor(() => expect(writes).toHaveLength(1));
    expect(writes[0]).toEqual({ path: "/api/settings/registry/save", body: { repository: "ghcr.io/acme/builds", username: "bot", password: TEST_PASSWORD } });
  });

  it("removes a saved registry", async () => {
    const writes = mount({ repository: "ghcr.io/acme/builds", configured: true, hasLogin: true });

    expect(await screen.findByText(/Builds push images to ghcr\.io\/acme\/builds/)).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Remove registry" }));

    await waitFor(() => expect(writes).toHaveLength(1));
    expect(writes[0].path).toBe("/api/settings/registry/clear");
  });
});
