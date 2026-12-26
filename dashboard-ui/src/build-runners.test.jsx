import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { MantineProvider } from "@mantine/core";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { BuildRunners, BuildRunnerSelect, ProjectBuilds } from "@/components/compute/BuildRunners";
import { geassTheme } from "@/theme";

const base = { timeoutMinutes: 60, maxConcurrent: 5, canChange: true, createdAt: "2026-12-01T00:00:00Z" };
const actions = {
  ...base, name: "actions", type: "GitHubActions", runsOn: ["ubuntu-latest"], workflow: "geass-build.yml", state: "Failed",
  repositories: [{ repository: "acme/web", ready: false, workflowURL: "https://github.com/acme/web/new/main" }, { repository: "acme/api", ready: true }],
};
const fast = { ...base, name: "fast", type: "Servers", tags: ["builds"], maxMemory: "8Gi", state: "Ready", usedBy: ["the service web"] };

let sent;
let reply;

beforeEach(() => {
  sent = [];
  reply = { items: [actions, fast], selected: "", inherited: "geass" };
  vi.stubGlobal("fetch", vi.fn(async (url, options = {}) => {
    const path = new URL(url, "http://geass.test").pathname;
    if ((options.method || "GET") !== "GET") {
      const body = options.body;
      sent.push({ path, body: typeof body === "string" && body.startsWith("{") ? JSON.parse(body) : Object.fromEntries(new URLSearchParams(body)) });
    }
    const answer = path.endsWith("/build-runners") ? reply : path.endsWith("/nodes") ? { items: [{ name: "server-1" }, { name: "server-2" }] } : { ok: true };
    return new Response(JSON.stringify(answer), { status: 200, headers: { "content-type": "application/json" } });
  }));
});

afterEach(() => vi.unstubAllGlobals());

function show(children) {
  render(
    <MantineProvider theme={geassTheme} env="test">
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>{children}</QueryClientProvider>
    </MantineProvider>,
  );
}

const options = (label) => within(screen.getByLabelText(label)).getAllByRole("option").map((option) => option.textContent);

describe("build runners", () => {
  it("adds a Depot runner, and asks for what is missing first", async () => {
    show(<BuildRunners mutable />);
    fireEvent.click(await screen.findByRole("button", { name: "Configure Depot" }));
    const sheet = await screen.findByRole("dialog");
    fireEvent.change(within(sheet).getByLabelText("Project ID"), { target: { value: "abc" } });
    fireEvent.click(within(sheet).getByRole("button", { name: "Add runner" }));
    expect(within(sheet).getByRole("alert").textContent).toBe("Enter Project token.");
    expect(sent).toEqual([]);
    fireEvent.change(within(sheet).getByLabelText("Project token"), { target: { value: "secret" } });
    fireEvent.click(within(sheet).getByRole("button", { name: "Add runner" }));
    await waitFor(() => expect(sent).toHaveLength(1));
    expect(sent[0].path).toBe("/api/build-runners/create");
    expect(sent[0].body).toMatchObject({ name: "depot", type: "Depot", depotProject: "abc", token: "secret" });
  });

  it("links to the workflow file that a repository lacks, and does not list the ones that work", async () => {
    show(<BuildRunners mutable />);
    fireEvent.click(await screen.findByRole("button", { name: "Manage GitHub Actions" }));
    const link = await screen.findByRole("link", { name: "Add the workflow file" });
    expect(link.getAttribute("href")).toBe("https://github.com/acme/web/new/main");
    expect(screen.queryByText(/acme\/api/)).toBeNull();
  });

  it("sends only what was changed", async () => {
    show(<BuildRunners mutable />);
    fireEvent.click(await screen.findByRole("button", { name: "Manage Build servers" }));
    fireEvent.click(await screen.findByRole("button", { name: "Edit fast" }));
    fireEvent.change(screen.getByLabelText("Memory limit per build"), { target: { value: "" } });
    fireEvent.click(await screen.findByLabelText("server-2"));
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(sent).toHaveLength(1));
    expect(sent[0].path).toBe("/api/build-runners/fast/update");
    expect(Object.keys(sent[0].body).sort()).toEqual(["maxMemory", "nodes"]);
  });

  it("does not remove a runner that is selected", async () => {
    show(<BuildRunners mutable />);
    fireEvent.click(await screen.findByRole("button", { name: "Manage Build servers" }));
    fireEvent.click(await screen.findByRole("button", { name: "Remove fast" }));
    expect(await screen.findByText(/It is selected for the service web/)).toBeTruthy();
  });

  it("selects the runner for the whole platform", async () => {
    show(<BuildRunners mutable />);
    await screen.findByLabelText("Build on");
    expect(options("Build on")).toEqual(["Built-in", "actions", "fast"]);
    fireEvent.change(screen.getByLabelText("Build on"), { target: { value: "fast" } });
    await waitFor(() => expect(sent[0]).toMatchObject({ path: "/api/build-runners/default", body: { runner: "fast" } }));
  });

  it("gives a project the default and its own runners, and no servers", async () => {
    reply = { ...reply, inherited: "fast" };
    show(<ProjectBuilds project="shop" mutable />);
    await screen.findByLabelText("Build on");
    expect(options("Build on")).toEqual(["Default (fast)", "Built-in", "actions", "fast"]);
    expect(screen.queryByText("Build servers")).toBeNull();
    fireEvent.change(screen.getByLabelText("Build on"), { target: { value: "actions" } });
    await waitFor(() => expect(sent[0].body).toMatchObject({ runner: "actions", project: "shop" }));
  });

  it("shows a service why it cannot use a runner", async () => {
    reply = { items: [{ ...actions, problem: "the project requires servers with the tags pci" }, fast], selected: "fast", inherited: "geass" };
    show(<BuildRunnerSelect project="shop" value="actions" onChange={() => {}} />);
    expect(await screen.findByText(/requires servers with the tags pci/)).toBeTruthy();
    expect(options("Build runner")[0]).toBe("Default (fast)");
  });

  it("hides build servers from a customer that has none", async () => {
    reply = { items: [], selected: "", inherited: "geass" };
    show(<BuildRunners mutable hosted />);
    await screen.findByText("Depot");
    expect(screen.queryByText("Build servers")).toBeNull();
  });
});
