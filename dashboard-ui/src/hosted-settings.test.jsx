import { afterEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { MantineProvider } from "@mantine/core";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { createMemoryHistory, createRootRoute, createRouter, RouterProvider } from "@tanstack/react-router";
import { ClusterCapacityPage } from "@/pages/platform/ClusterCapacityPage";
import { CloudflareConnectorPanel } from "@/pages/platform/CloudflareConnectorPanel";
import { geassTheme } from "@/theme";

const json = (body, status = 200) => new Response(JSON.stringify(body), { status, headers: { "content-type": "application/json" } });
const uninstall = "sudo /usr/local/bin/k3s-agent-uninstall.sh";

function hostedData(nodes = []) {
  return { platform: { hosted: true, session: { role: "admin", canMutate: true }, capacity: { nodes } } };
}

/** Renders ui, and answers each request from routes: a path to a body, or to a function of the request. */
function show(ui, routes = {}, data = hostedData()) {
  const fetchStub = vi.fn(async (url, options) => {
    const path = String(url).split("?")[0];
    const answer = routes[path];
    if (typeof answer === "function") return answer(options);
    return json(answer ?? (path === "/api/bootstrap" ? data : {}));
  });
  vi.stubGlobal("fetch", fetchStub);
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  queryClient.setQueryData(["dashboard", "bootstrap"], data);
  const router = createRouter({ routeTree: createRootRoute({ component: () => ui }), history: createMemoryHistory({ initialEntries: ["/"] }) });
  render(
    <MantineProvider theme={geassTheme}>
      <QueryClientProvider client={queryClient}>
        <RouterProvider router={router} />
      </QueryClientProvider>
    </MantineProvider>,
  );
  return fetchStub;
}

const sent = (fetchStub, path) => {
  const call = fetchStub.mock.calls.find(([url]) => String(url) === path);
  return call ? Object.fromEntries(new URLSearchParams(String(call[1].body))) : null;
};

afterEach(() => vi.unstubAllGlobals());

describe("removing a server that joined with a command", () => {
  const nodes = [
    { name: "main", role: "control-plane", ready: true, schedulable: true },
    { name: "laptop", role: "worker", ready: false, schedulable: true },
    { name: "leaving", role: "worker", ready: true, schedulable: false, removing: true },
  ];

  it("warns, removes it, and shows what to run on the machine", async () => {
    const data = hostedData(nodes);
    const fetchStub = show(<ClusterCapacityPage data={data} embedded />, {
      "/api/servers/laptop/impact": { server: "laptop", volumes: [{ name: "orders", namespace: "shop", database: true, otherCopies: 0 }], only: true },
      "/api/servers/laptop/delete": () => json({ ok: true, name: "laptop", uninstall }),
    }, data);
    expect(await screen.findByText("Removing")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Actions for laptop" }));
    fireEvent.click(await screen.findByRole("menuitem", { name: "Remove" }));
    const dialog = await screen.findByRole("dialog");
    expect(await within(dialog).findByText(/only copy is on this server/)).toBeTruthy();
    expect(within(dialog).getByText(/No other server is ready/)).toBeTruthy();
    expect(within(dialog).getByRole("link", { name: "Secrets key" })).toBeTruthy();
    fireEvent.change(within(dialog).getByLabelText("Type laptop to confirm"), { target: { value: "laptop" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Remove server" }));
    expect(await screen.findByText(uninstall)).toBeTruthy();
    expect(fetchStub.mock.calls.some(([url]) => String(url) === "/api/servers/laptop/delete")).toBe(true);
  }, 20000);

  it("names servers that cannot reach each other, and leaves other issues to the Usage page", async () => {
    const data = hostedData(nodes);
    const message = "laptop and leaving cannot reach each other. Open port 51820/udp on one of them";
    data.platform.capacity.issues = [{ severity: "warning", kind: "network", message }, { severity: "warning", message: "Memory is low" }];
    show(<ClusterCapacityPage data={data} embedded />, {}, data);
    expect(await screen.findByText(message)).toBeTruthy();
    expect(screen.queryByText("Memory is low")).toBeNull();
  });

  it("does not offer to remove a server that is leaving", async () => {
    const data = hostedData(nodes);
    show(<ClusterCapacityPage data={data} embedded />, {}, data);
    fireEvent.click(await screen.findByRole("button", { name: "Actions for leaving" }));
    expect(await screen.findByRole("menuitem", { name: "Uncordon" })).toBeTruthy();
    expect(screen.queryByRole("menuitem", { name: "Remove" })).toBeNull();
  });
});

describe("the Cloudflare connector on hosted Geass", () => {
  const discovered = { accounts: [{ id: "acct" }], zones: [{ id: "z1", name: "example.com" }] };
  const connected = {
    connected: true, ready: true, accountId: "acct", zoneId: "z1", zoneName: "example.com", exposure: "ingress", address: "", detectedAddress: "203.0.113.10",
    zones: [{ id: "z1", name: "example.com" }, { id: "z2", name: "example.org" }],
  };

  it("connects with the address of a server", async () => {
    const fetchStub = show(<CloudflareConnectorPanel reload={() => {}} info={{}} />, { "/api/settings/cloudflare/discover": discovered, "/api/settings/cloudflare/save": { ok: true } });
    fireEvent.change(await screen.findByLabelText("API token"), { target: { value: "token" } });
    fireEvent.change(screen.getByLabelText("Server IP address"), { target: { value: "203.0.113.99" } });
    fireEvent.click(screen.getByRole("button", { name: "Connect" }));
    await waitFor(() => expect(sent(fetchStub, "/api/settings/cloudflare/save")).toMatchObject({ zoneName: "example.com", exposure: "ingress", address: "203.0.113.99", apiToken: "token" }));
  });

  it("changes the zone and moves to a tunnel with the token it has", async () => {
    const fetchStub = show(<CloudflareConnectorPanel reload={() => {}} info={connected} />, { "/api/settings/cloudflare/save": { ok: true } });
    expect(await screen.findByText("203.0.113.10")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Change" }));
    fireEvent.change(screen.getByLabelText("DNS zone"), { target: { value: "z2" } });
    fireEvent.change(screen.getByLabelText("Publish services with"), { target: { value: "cloudflare-tunnel" } });
    expect(screen.queryByLabelText("Server IP address")).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Save changes" }));
    await waitFor(() => expect(sent(fetchStub, "/api/settings/cloudflare/save")).toMatchObject({ zoneId: "z2", zoneName: "example.org", exposure: "cloudflare-tunnel", keepExisting: "true" }));
  });

  it("says why it is not ready", async () => {
    show(<CloudflareConnectorPanel reload={() => {}} info={{ ...connected, ready: false, message: "Enter the public IP address of a server" }} />);
    expect(await screen.findByText("Enter the public IP address of a server")).toBeTruthy();
  });

  it("does not offer the choice when the dashboard is in the cluster", async () => {
    show(<CloudflareConnectorPanel reload={() => {}} info={{}} />, {}, { platform: { ...hostedData().platform, hosted: false } });
    expect(await screen.findByLabelText("API token")).toBeTruthy();
    expect(screen.queryByLabelText("Publish services with")).toBeNull();
  });
});
