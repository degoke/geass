import { afterEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MantineProvider } from "@mantine/core";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { AuditLog } from "@/components/AuditLog";
import { geassTheme } from "@/theme";

const json = (body, status = 200) => new Response(JSON.stringify(body), { status, headers: { "content-type": "application/json" } });
const record = (id, more = {}) => ({
  id, time: "2026-12-01T10:00:00Z", actor: "ada@acme.dev", channel: "cli", action: "apps.deploy", targetKind: "apps", target: "web",
  project: "shop", environment: "production", result: "succeeded", sourceIp: "203.0.113.5", ...more,
});

function show(answer, props = {}) {
  const fetchStub = vi.fn(async (url) => answer(new URL(String(url), "http://localhost")));
  vi.stubGlobal("fetch", fetchStub);
  render(
    <MantineProvider theme={geassTheme}>
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <AuditLog mutable projects={[{ metadata: { name: "shop" }, spec: { displayName: "Shop" } }]} {...props} />
      </QueryClientProvider>
    </MantineProvider>,
  );
  return fetchStub;
}

afterEach(() => { vi.unstubAllGlobals(); vi.restoreAllMocks(); });

describe("the audit log", () => {
  it("shows who did what, and loads older records", async () => {
    show((url) => json(url.searchParams.get("cursor")
      ? { items: [record("2", { action: "members.role", actor: "bob@acme.dev", detail: "Role: admin", result: "refused" })], cursor: "" }
      : { items: [record("1")], cursor: "next" }));
    expect(await screen.findByText("ada@acme.dev")).toBeTruthy();
    expect(screen.getByText("Command line, 203.0.113.5")).toBeTruthy();
    expect(screen.getByText("shop, production")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Load older" }));
    expect(await screen.findByText("Role: admin")).toBeTruthy();
    expect(screen.getByText("ada@acme.dev")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Load older" })).toBeNull();
  });

  it("sends the filters, and exports with the same ones", async () => {
    const fetchStub = show((url) => (url.pathname.endsWith("/export") ? new Response("time\n") : json({ items: [], cursor: "" })));
    expect(await screen.findByText("No records.")).toBeTruthy();
    fireEvent.change(screen.getByLabelText("Who"), { target: { value: "ada" } });
    fireEvent.change(screen.getByLabelText("Project"), { target: { value: "shop" } });
    fireEvent.change(screen.getByLabelText("Result"), { target: { value: "failed" } });
    fireEvent.change(screen.getByLabelText("Time"), { target: { value: "" } });
    const asked = (path) => fetchStub.mock.calls.map(([url]) => String(url)).filter((url) => url.startsWith(path));
    await waitFor(() => expect(asked("/api/v1/audit-records?")).toContain("/api/v1/audit-records?actor=ada&project=shop&result=failed"));

    vi.stubGlobal("URL", Object.assign(URL, { createObjectURL: () => "blob:x", revokeObjectURL: () => {} }));
    const click = vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(() => {});
    fireEvent.click(screen.getByRole("button", { name: "Export CSV" }));
    await waitFor(() => expect(click).toHaveBeenCalled());
    expect(asked("/api/v1/audit-records/export")).toEqual(["/api/v1/audit-records/export?actor=ada&project=shop&result=failed"]);
  });

  it("says what went wrong", async () => {
    show(() => json({ error: "could not read the audit log" }, 502));
    expect(await screen.findByText("could not read the audit log")).toBeTruthy();
  });

  it("asks for nothing when the person is a viewer", () => {
    const fetchStub = show(() => json({ items: [] }), { mutable: false });
    expect(screen.getByText("Only admins can see the audit log.")).toBeTruthy();
    expect(fetchStub).not.toHaveBeenCalled();
  });
});
