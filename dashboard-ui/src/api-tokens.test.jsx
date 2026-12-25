import { afterEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MantineProvider } from "@mantine/core";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { ApiTokens } from "@/components/ApiTokens";
import { configureTransport } from "@/lib/transport";
import { geassTheme } from "@/theme";

const json = (body, status = 200) =>
  new Response(JSON.stringify(body), { status, headers: { "content-type": "application/json" } });

const SCOPES = [
  { name: "projects:read", description: "See projects" },
  { name: "projects:write", description: "Change projects" },
  { name: "apps:deploy", description: "Deploy services" },
  { name: "usage:read", description: "See resource use", whole: true },
  { name: "users:read", description: "See users", platform: true, whole: true },
];

const PROJECTS = [
  { metadata: { name: "p-shop" }, spec: { displayName: "Shop", environments: ["production", "staging"] } },
  { metadata: { name: "p-blog" }, spec: { displayName: "Blog", environments: ["production"] } },
];

function mount({ tokens = [], session = {} } = {}) {
  const writes = [];
  configureTransport({
    fetch: vi.fn(async (url, init = {}) => {
      const path = String(url);
      if (path.endsWith("/api/tokens/scopes")) return json({ items: SCOPES });
      if (init.method === "POST") {
        writes.push([...new URLSearchParams(String(init.body))]);
        return json({ ok: true, token: "gsw_new", item: { id: "1", name: "app", scope: "workspace" } });
      }
      return json({ items: tokens });
    }),
  });
  const data = { platform: { session: { username: "admin", role: "admin", canMutate: true, ...session } } };
  render(
    <MantineProvider theme={geassTheme}>
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <ApiTokens title="API tokens" scope="workspace" projects={PROJECTS} mutable data={data} />
      </QueryClientProvider>
    </MantineProvider>,
  );
  return writes;
}

async function openScoped() {
  fireEvent.click(await screen.findByRole("button", { name: "New token" }));
  fireEvent.change(await screen.findByLabelText("Token name"), { target: { value: "app" } });
  fireEvent.change(screen.getByLabelText("Token access"), { target: { value: "scoped" } });
  await screen.findByLabelText("projects:read");
}

const submit = () => fireEvent.submit(screen.getByLabelText("Token name").closest("form"));
const only = (writes, key) => writes[0].filter(([name]) => name === key).map(([, value]) => value);

afterEach(() => configureTransport());

describe("a token with scopes", () => {
  it("is made for selected projects and environments", async () => {
    const writes = mount();
    await openScoped();
    expect(screen.getByRole("button", { name: "Create token" }).disabled).toBe(true);
    fireEvent.click(screen.getByLabelText("usage:read"));
    fireEvent.click(screen.getByLabelText("apps:deploy"));
    fireEvent.change(screen.getByLabelText("Token projects"), { target: { value: "projects" } });
    expect(screen.queryByLabelText("usage:read")).toBeNull();
    expect(screen.getByRole("button", { name: "Create token" }).disabled).toBe(true);
    fireEvent.click(screen.getByLabelText("Shop production"));
    fireEvent.click(screen.getByLabelText("Blog production"));
    fireEvent.click(screen.getByLabelText("Blog"));
    submit();

    await waitFor(() => expect(writes).toHaveLength(1));
    expect(only(writes, "scopes")).toEqual(["apps:deploy"]);
    expect(only(writes, "projects")).toEqual(["p-shop/production", "p-blog"]);
    expect(only(writes, "role")).toEqual([]);
    expect(only(writes, "onlyCreated")).toEqual([]);
  });

  it("can reach only what it creates", async () => {
    const writes = mount();
    await openScoped();
    fireEvent.change(screen.getByLabelText("Token projects"), { target: { value: "created" } });
    expect(screen.getByText(/Select write for Projects/)).toBeTruthy();
    fireEvent.click(screen.getByLabelText("projects:write"));
    expect(screen.queryByText(/Select write for Projects/)).toBeNull();
    submit();

    await waitFor(() => expect(writes).toHaveLength(1));
    expect(only(writes, "onlyCreated")).toEqual(["on"]);
    expect(only(writes, "projects")).toEqual([]);
  });

  it("does not offer an organization what is the platform's", async () => {
    mount({ session: { org: "acme", scopes: [{ org: "acme", orgName: "Acme" }] } });
    await openScoped();
    expect(screen.queryByLabelText("users:read")).toBeNull();
    expect(screen.getByLabelText("usage:read")).toBeTruthy();
  });

  it("says in the list what it reaches", async () => {
    mount({ tokens: [
      { id: "1", name: "a", scope: "workspace", scopes: ["apps:read"], projects: ["p-shop/production"], createdAt: "2026-12-01T00:00:00Z" },
      { id: "2", name: "b", scope: "workspace", scopes: ["apps:read", "projects:write"], onlyCreated: true, createdAt: "2026-12-01T00:00:00Z" },
    ] });
    expect(await screen.findByText(/1 scope · Shop \/ production/)).toBeTruthy();
    expect(screen.getByText(/2 scopes · Projects it creates/)).toBeTruthy();
  });

  it("still makes a token with a role", async () => {
    const writes = mount();
    fireEvent.click(await screen.findByRole("button", { name: "New token" }));
    fireEvent.change(await screen.findByLabelText("Token name"), { target: { value: "ci" } });
    submit();
    await waitFor(() => expect(writes).toHaveLength(1));
    expect(only(writes, "role")).toEqual(["viewer"]);
    expect(only(writes, "scopes")).toEqual([]);
  });
});
