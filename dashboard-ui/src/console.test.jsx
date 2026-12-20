import { afterEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";
import { MantineProvider } from "@mantine/core";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { createMemoryHistory, createRootRoute, createRouter, RouterProvider } from "@tanstack/react-router";
import { ConsoleScreen } from "@/pages/ConsoleScreen";
import { OrganizationPage } from "@/pages/OrganizationPage";
import { geassTheme } from "@/theme";

const json = (body, status = 200) => new Response(JSON.stringify(body), { status, headers: { "content-type": "application/json" } });

function show(info) {
  const router = createRouter({
    routeTree: createRootRoute({ component: () => <ConsoleScreen info={info} mode="projects" /> }),
    history: createMemoryHistory({ initialEntries: ["/"] }),
  });
  render(
    <MantineProvider theme={geassTheme}>
      <QueryClientProvider client={new QueryClient()}>
        <RouterProvider router={router} />
      </QueryClientProvider>
    </MantineProvider>,
  );
}

afterEach(() => vi.unstubAllGlobals());

describe("the console before the first server", () => {
  it("shows an owner the command that adds a server", async () => {
    const fetchStub = vi.fn(async (url) => {
      if (String(url) === "/console/join-tokens") return json({ command: "curl -fsSL https://console.example.com/join/gjt_x | sudo sh" });
      return json([{ id: "org1", name: "Acme" }]);
    });
    vi.stubGlobal("fetch", fetchStub);
    show({ organization: "org1", cluster: "none", canConnect: true, role: "owner" });
    expect(await screen.findByText("Add your first server")).toBeTruthy();
    fireEvent.click(await screen.findByRole("button", { name: "Show the command" }));
    expect(await screen.findByText(/join\/gjt_x/)).toBeTruthy();
    expect(fetchStub).toHaveBeenCalledWith("/console/join-tokens", expect.objectContaining({ method: "POST" }));
  });

  it("tells a member who adds servers", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => json([])));
    show({ organization: "org1", cluster: "starting", canConnect: false, role: "member" });
    expect(await screen.findByText("Your cluster is starting")).toBeTruthy();
    expect(screen.getByText("An owner or admin adds servers.")).toBeTruthy();
  });

  it("asks a person with no organization to choose one", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => json([{ id: "org2", name: "Beta" }])));
    show({ organization: "", cluster: "none", canConnect: false });
    expect(await screen.findByRole("button", { name: "Beta" })).toBeTruthy();
    expect(screen.getByRole("button", { name: "New organization" })).toBeTruthy();
  });
});

function showOrganization() {
  const router = createRouter({
    routeTree: createRootRoute({ component: () => <OrganizationPage info={{ organization: "org1" }} /> }),
    history: createMemoryHistory({ initialEntries: ["/"] }),
  });
  render(
    <MantineProvider theme={geassTheme}>
      <QueryClientProvider client={new QueryClient()}>
        <RouterProvider router={router} />
      </QueryClientProvider>
    </MantineProvider>,
  );
}

function organizationFetch(role, extra = () => null) {
  return vi.fn(async (url, init) => {
    const answer = extra(String(url), init);
    if (answer) return answer;
    if (String(url) === "/auth/api/get-session") return json({ user: { id: "u1" } });
    return json({ id: "org1", name: "Acme", members: [{ id: "m1", userId: "u1", role, user: { email: "ada@example.com" } }], invitations: [] });
  });
}

describe("deleting the organization", () => {
  it("deletes after an owner types the name, and shows the uninstall command", async () => {
    const fetchStub = organizationFetch("owner", (url) => (url === "/console/delete-organization" ? json({ deleted: true, uninstall: "sudo /usr/local/bin/k3s-agent-uninstall.sh" }) : null));
    vi.stubGlobal("fetch", fetchStub);
    showOrganization();
    const remove = await screen.findByRole("button", { name: "Delete" });
    expect(remove.disabled).toBe(true);
    fireEvent.change(screen.getByLabelText(/Organization name/), { target: { value: "Acme" } });
    expect(remove.disabled).toBe(false);
    fireEvent.click(remove);
    expect(await screen.findByText(/k3s-agent-uninstall/)).toBeTruthy();
    const call = fetchStub.mock.calls.find(([url]) => url === "/console/delete-organization");
    expect(JSON.parse(call[1].body)).toEqual({ organizationId: "org1", confirmName: "Acme" });
  });

  it("is not offered to an admin", async () => {
    vi.stubGlobal("fetch", organizationFetch("admin"));
    showOrganization();
    expect(await screen.findByText("Invite a person")).toBeTruthy();
    expect(screen.queryByText("Delete the organization")).toBeNull();
  });
});
