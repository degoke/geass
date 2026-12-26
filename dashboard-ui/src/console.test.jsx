import { afterEach, describe, expect, it, vi } from "vitest";
import { useState } from "react";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MantineProvider } from "@mantine/core";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { createMemoryHistory, createRootRoute, createRouter, RouterProvider } from "@tanstack/react-router";
import { ConsoleScreen } from "@/pages/ConsoleScreen";
import { PendingAwsServer } from "@/components/CreateOnAws";
import { OrganizationPage } from "@/pages/OrganizationPage";
import { geassTheme } from "@/theme";

const json = (body, status = 200) => new Response(JSON.stringify(body), { status, headers: { "content-type": "application/json" } });

function WithPending({ info }) {
  const [pending, setPending] = useState(null);
  return <ConsoleScreen info={info} mode="projects" pending={pending} setPending={setPending} />;
}

function show(info) {
  const router = createRouter({
    routeTree: createRootRoute({ component: () => <WithPending info={info} /> }),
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

afterEach(() => {
  vi.unstubAllGlobals();
  window.sessionStorage.clear();
});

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

  it("says that a paused organization is paused, and not that it starts", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => json([])));
    show({ organization: "org1", cluster: "paused", canConnect: true, role: "owner" });
    expect(await screen.findByText("This organization is paused")).toBeTruthy();
    expect(screen.getByRole("link", { name: "support@rungeass.com" })).toBeTruthy();
    expect(screen.queryByText("Add your first server")).toBeNull();
  });

  it("asks a person with no organization to choose one", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => json([{ id: "org2", name: "Beta" }])));
    show({ organization: "", cluster: "none", canConnect: false });
    expect(await screen.findByRole("button", { name: "Beta" })).toBeTruthy();
    expect(screen.getByRole("button", { name: "New organization" })).toBeTruthy();
  });
});

describe("creating the first server on AWS", () => {
  const role = "arn:aws:iam::444455556666:role/geass-GeassRole-ABC";

  it("checks the role, starts the cluster, and keeps the choice for when it runs", async () => {
    const fetchStub = vi.fn(async (url) => {
      if (url === "/auth/aws/setup") return json({ configured: true, accountId: "111122223333", externalId: "ext", launchURL: "https://console.aws.amazon.com/cloudformation/home#/stacks/quickcreate?stackName=geass" });
      if (url === "/auth/aws/check") return json({ ok: true });
      if (url === "/console/cluster") return json({ cluster: "starting" });
      return json([]);
    });
    vi.stubGlobal("fetch", fetchStub);
    show({ organization: "org1", cluster: "none", canConnect: true, role: "owner" });
    fireEvent.click(await screen.findByRole("button", { name: "Create on AWS" }));
    expect((await screen.findByRole("link", { name: "Launch stack" })).getAttribute("href")).toContain("quickcreate");
    fireEvent.change(screen.getByLabelText("Role ARN"), { target: { value: role } });
    fireEvent.change(screen.getByLabelText("Region"), { target: { value: "eu-north-1" } });
    fireEvent.click(screen.getByRole("button", { name: "Create server" }));
    expect(await screen.findByText("Creating your server on AWS")).toBeTruthy();
    expect(screen.getByText("Starting your cluster")).toBeTruthy();
    const check = fetchStub.mock.calls.find(([url]) => url === "/auth/aws/check");
    expect(JSON.parse(check[1].body)).toEqual({ roleArn: role, region: "eu-north-1" });
    expect(fetchStub).toHaveBeenCalledWith("/console/cluster", expect.objectContaining({ method: "POST" }));
    expect(JSON.parse(window.sessionStorage.getItem("geass.pendingAwsServer"))).toEqual({ roleArn: role, region: "eu-north-1", size: "t3.medium", stage: "connection" });
  });

  it("puts a Lagos server in the Local Zone with a size that Lagos sells", async () => {
    vi.stubGlobal("fetch", vi.fn(async (url) => {
      if (url === "/auth/aws/setup") return json({ configured: true, launchURL: "https://console.aws.amazon.com/x" });
      if (url === "/auth/aws/check") return json({ ok: true });
      if (url === "/console/cluster") return json({ cluster: "starting" });
      return json([]);
    }));
    show({ organization: "org1", cluster: "none", canConnect: true, role: "owner" });
    fireEvent.click(await screen.findByRole("button", { name: "Create on AWS" }));
    expect((await screen.findByLabelText("Region")).value).toBe("af-south-1-los-1a");
    fireEvent.change(screen.getByLabelText("Region"), { target: { value: "eu-north-1" } });
    fireEvent.change(screen.getByLabelText("Size"), { target: { value: "t3.small" } });
    fireEvent.change(screen.getByLabelText("Region"), { target: { value: "af-south-1-los-1a" } });
    expect(screen.getByText(/Geass turns on the Africa \(Cape Town\) Region/)).toBeTruthy();
    expect(screen.getByLabelText("Size").value).toBe("t3.medium");
    expect(screen.queryByRole("option", { name: /t3\.small/ })).toBeNull();
    fireEvent.change(screen.getByLabelText("Role ARN"), { target: { value: role } });
    fireEvent.click(screen.getByRole("button", { name: "Create server" }));
    expect(await screen.findByText("Creating your server on AWS")).toBeTruthy();
    expect(JSON.parse(window.sessionStorage.getItem("geass.pendingAwsServer"))).toEqual({ roleArn: role, region: "af-south-1", zone: "af-south-1-los-1a", size: "t3.medium", stage: "connection" });
  });

  it("does not start the cluster when Geass cannot assume the role", async () => {
    const fetchStub = vi.fn(async (url) => {
      if (url === "/auth/aws/setup") return json({ configured: true, launchURL: "https://console.aws.amazon.com/x" });
      if (url === "/auth/aws/check") return json({ message: "Geass could not assume that role." }, 400);
      return json([]);
    });
    vi.stubGlobal("fetch", fetchStub);
    show({ organization: "org1", cluster: "none", canConnect: true, role: "owner" });
    fireEvent.click(await screen.findByRole("button", { name: "Create on AWS" }));
    fireEvent.change(await screen.findByLabelText("Role ARN"), { target: { value: role } });
    fireEvent.click(screen.getByRole("button", { name: "Create server" }));
    expect(await screen.findByText("Geass could not assume that role.")).toBeTruthy();
    expect(fetchStub.mock.calls.some(([url]) => url === "/console/cluster")).toBe(false);
  });

  it("makes the connection and the server once the cluster runs", async () => {
    const bodies = {};
    vi.stubGlobal("fetch", vi.fn(async (url, init) => {
      bodies[String(url)] = Object.fromEntries(new URLSearchParams(String(init.body)));
      if (String(url).endsWith("/cloud-connections/create")) return json({ error: "A connection with that name already exists" }, 400);
      return json({ ok: true, name: "aws-1" });
    }));
    const done = vi.fn();
    render(
      <MantineProvider theme={geassTheme}>
        <PendingAwsServer pending={{ roleArn: role, region: "eu-north-1", size: "t3.small", stage: "connection" }} cluster="ready" onDone={done} onCancel={() => {}} />
      </MantineProvider>,
    );
    await waitFor(() => expect(done).toHaveBeenCalled());
    expect(bodies["/api/cloud-connections/create"]).toEqual({ name: "aws", provider: "AWS", purposes: "Compute", roleArn: role, region: "eu-north-1" });
    expect(bodies["/api/servers/create"]).toEqual({ source: "cloud", connection: "aws", size: "t3.small", region: "eu-north-1", storage: "Allow" });
    expect(window.sessionStorage.getItem("geass.pendingAwsServer")).toBeNull();
  });
  it("waits while Geass turns on the Region, then creates the server", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    let checks = 0;
    const urls = [];
    vi.stubGlobal("fetch", vi.fn(async (url) => {
      urls.push(String(url));
      if (url === "/auth/aws/check") {
        checks += 1;
        return json({ ok: true, region: checks < 2 ? "enabling" : "on" });
      }
      return json({ ok: true, name: "aws-1" });
    }));
    const done = vi.fn();
    render(
      <MantineProvider theme={geassTheme}>
        <PendingAwsServer pending={{ roleArn: role, region: "af-south-1", zone: "af-south-1-los-1a", size: "t3.medium", stage: "region" }} cluster="ready" onDone={done} onCancel={() => {}} />
      </MantineProvider>,
    );
    expect(await screen.findByText(/Turning on Africa \(Cape Town\) in your AWS account/)).toBeTruthy();
    expect(urls).not.toContain("/api/servers/create");
    await vi.advanceTimersByTimeAsync(16000);
    await waitFor(() => expect(done).toHaveBeenCalled());
    expect(urls.filter((u) => u === "/auth/aws/check")).toHaveLength(2);
    expect(urls).toContain("/api/servers/create");
    vi.useRealTimers();
  });

  it("links to AWS Regions when Geass cannot turn the Region on", async () => {
    vi.stubGlobal("fetch", vi.fn(async (url) => {
      if (url === "/auth/aws/setup") return json({ configured: true, launchURL: "https://console.aws.amazon.com/x" });
      if (url === "/auth/aws/check") return json({ message: "Geass cannot turn on af-south-1 in your AWS account. Turn it on in AWS Regions, then try again", link: "https://console.aws.amazon.com/billing/home#/account" }, 400);
      return json([]);
    }));
    show({ organization: "org1", cluster: "none", canConnect: true, role: "owner" });
    fireEvent.click(await screen.findByRole("button", { name: "Create on AWS" }));
    fireEvent.change(await screen.findByLabelText("Region"), { target: { value: "af-south-1" } });
    fireEvent.change(screen.getByLabelText("Role ARN"), { target: { value: role } });
    fireEvent.click(screen.getByRole("button", { name: "Create server" }));
    expect((await screen.findByRole("link", { name: "Open AWS Regions" })).getAttribute("href")).toBe("https://console.aws.amazon.com/billing/home#/account");
    expect(window.sessionStorage.getItem("geass.pendingAwsServer")).toBeNull();
  });

  it("sends the zone as a setting of the server", async () => {
    const bodies = {};
    vi.stubGlobal("fetch", vi.fn(async (url, init) => {
      bodies[String(url)] = Object.fromEntries(new URLSearchParams(String(init.body)));
      return json({ ok: true, name: "aws-1" });
    }));
    const done = vi.fn();
    render(
      <MantineProvider theme={geassTheme}>
        <PendingAwsServer pending={{ roleArn: role, region: "af-south-1", zone: "af-south-1-los-1a", size: "t3.medium", stage: "server" }} cluster="ready" onDone={done} onCancel={() => {}} />
      </MantineProvider>,
    );
    await waitFor(() => expect(done).toHaveBeenCalled());
    expect(bodies["/api/servers/create"]).toEqual({ source: "cloud", connection: "aws", size: "t3.medium", region: "af-south-1", storage: "Allow", settings: '{"zone":"af-south-1-los-1a"}' });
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
    const remove = await screen.findByRole("button", { name: "Delete organization" });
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
