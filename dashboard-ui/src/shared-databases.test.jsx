import { afterEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";
import { MantineProvider } from "@mantine/core";
import { createMemoryHistory } from "@tanstack/react-router";
import { GeassDashboard } from "@/GeassDashboard";
import { geassTheme } from "@/theme";

const json = (body) => new Response(JSON.stringify(body), { status: 200, headers: { "content-type": "application/json" } });

const bootstrap = {
  projects: { items: [] },
  platformConfig: { items: [{ metadata: { name: "platform" }, spec: {} }] },
  platform: { session: { username: "admin", role: "admin", canMutate: true, platformAdmin: true }, release: { geass: "v0.1.0", k3s: "v1.31.0+k3s1" } },
};

function mount(path) {
  const fetchStub = vi.fn(async (url) => {
    switch (String(url).replace("/proxy/c1", "")) {
      case "/api/bootstrap": return json(bootstrap);
      case "/api/events": return new Response(new ReadableStream({ start() {} }), { status: 200 });
      default: return json({});
    }
  });
  const history = createMemoryHistory({ initialEntries: [`/acme/clusters/c1${path}`] });
  render(
    <MantineProvider theme={geassTheme}>
      <div style={{ height: 600 }}>
        <GeassDashboard basePath="/acme/clusters/c1" history={history} apiBaseUrl="/proxy/c1" getToken={() => "gsw_test"} fetch={fetchStub} />
      </div>
    </MantineProvider>,
  );
}

afterEach(() => vi.restoreAllMocks());

describe("Screens that did not open", () => {
  it("opens the form for a shared database server", async () => {
    mount("/shared-databases");
    fireEvent.click(await screen.findByRole("button", { name: "Set up a server" }));
    expect(await screen.findByText("Shared servers are not backed up.")).toBeTruthy();
  });

  it("says that a page does not exist", async () => {
    mount("/no-such-page");
    expect(await screen.findByText("Page not found")).toBeTruthy();
    expect(screen.getByRole("link", { name: "Open projects" })).toBeTruthy();
  });
});
