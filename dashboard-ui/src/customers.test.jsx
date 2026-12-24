import { afterEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { MantineProvider } from "@mantine/core";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { filterCustomers, limitOptions, MEMORY_LIMITS, missingText } from "@/lib/customers";
import { CustomersPage } from "@/pages/CustomersPage";
import { geassTheme } from "@/theme";

const GB = 1024 ** 3;
const report = {
  missing: [],
  alerts: [],
  memoryTotalBytes: 32 * GB,
  memoryAvailableBytes: 28.5 * GB,
  items: [
    { id: "o1", name: "Kolo Labs", ownerEmail: "sam@kolo.example", people: 2, status: "down", controlPlane: "c-kolo", servers: 2, alerts: [] },
    {
      id: "o2", name: "Bright Foods", ownerName: "Ops", ownerEmail: "ops@bright.example", people: 4, status: "attention", controlPlane: "c-bright", version: "v0.1.0",
      servers: 1, memoryBytes: 400 * 1024 * 1024, backupsOn: false, signedUpAt: "2026-12-02T09:00:00Z",
      alerts: [{ severity: "warning", summary: "The disk of Bright Foods is 84% full.", since: "2026-12-24T11:00:00Z" }],
    },
    { id: "o3", name: "Tunde Design", ownerEmail: "tunde@design.example", people: 1, status: "noServer", alerts: [] },
  ],
};

function show(body, status = 200) {
  vi.stubGlobal("fetch", vi.fn(async () => new Response(JSON.stringify(body), { status, headers: { "content-type": "application/json" } })));
  render(
    <MantineProvider theme={geassTheme}>
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <CustomersPage />
      </QueryClientProvider>
    </MantineProvider>,
  );
}

const tile = (label) => within(screen.getByText(label, { selector: ".rw-usage-tile-label" }).parentElement).getByRole("strong").textContent;

afterEach(() => vi.unstubAllGlobals());

describe("the Customers page", () => {
  it("shows the totals, and a dash for what is not known", async () => {
    show(report);
    const row = (await screen.findByText("Tunde Design")).closest("tr");
    expect(tile("Customers")).toBe("3");
    expect(tile("Connected")).toBe("2");
    expect(tile("Need attention")).toBe("2");
    expect(tile("Memory free")).toBe("28.5 GB of 32.0 GB");
    expect(within(row).getByText("No server")).toBeTruthy();
    expect(within(row).getAllByText("—")).toHaveLength(3);
  });

  it("opens a customer from the keyboard's button and shows the alert", async () => {
    show(report);
    fireEvent.click(await screen.findByRole("button", { name: "Bright Foods" }));
    const sheet = await screen.findByRole("dialog");
    expect(within(sheet).getByText(/84% full/)).toBeTruthy();
    expect(within(sheet).getByText("Ops · ops@bright.example")).toBeTruthy();
    expect(within(sheet).getByText("v0.1.0")).toBeTruthy();
    expect(within(sheet).getByText("Off")).toBeTruthy();
  });

  it("searches and filters", async () => {
    show(report);
    fireEvent.change(await screen.findByLabelText("Search customers"), { target: { value: "KOLO.example" } });
    expect(screen.queryByText("Bright Foods")).toBeNull();
    expect(screen.getByText("Kolo Labs")).toBeTruthy();
    fireEvent.change(screen.getByLabelText("Status"), { target: { value: "noServer" } });
    expect(screen.getByText("No customer matches.")).toBeTruthy();
  });

  it("says what could not be loaded, and does not count it as zero", async () => {
    show({ ...report, missing: ["alerts", "metrics"], items: report.items.map(({ servers, ...item }) => item) });
    expect(await screen.findByText("Could not load alerts and servers, disks, and backups.")).toBeTruthy();
    expect(tile("Connected")).toBe("—");
  });

  it("shows why the list did not load", async () => {
    show({ error: "this server has no customers" }, 404);
    expect(await screen.findByText(/no customers/)).toBeTruthy();
  });
});

describe("changing a customer", () => {
  const running = { ...report.items[1], cpuLimitMillis: 1000, memoryLimitBytes: 1.5 * GB };
  const open = async (customer) => {
    show({ ...report, items: [customer] });
    fireEvent.click(await screen.findByRole("button", { name: customer.name }));
    return within(await screen.findByRole("dialog"));
  };
  const posts = () => fetch.mock.calls.filter(([, options]) => options?.method === "POST").map(([url, options]) => [String(url), String(options.body)]);

  it("pauses only after a confirmation", async () => {
    const sheet = await open(running);
    fireEvent.click(sheet.getByRole("button", { name: "Pause customer" }));
    const dialog = within(await screen.findByRole("dialog", { name: "Pause Bright Foods?" }));
    expect(dialog.getByText(/Their apps keep running/)).toBeTruthy();
    expect(posts()).toEqual([]);
    fireEvent.click(dialog.getByRole("button", { name: "Pause" }));
    await waitFor(() => expect(posts()).toEqual([["/api/customers/c-bright/pause", ""]]));
  });

  it("resumes a paused customer", async () => {
    const sheet = await open({ ...running, status: "paused", pausedAt: "2026-12-24T11:00:00Z" });
    expect(sheet.queryByRole("button", { name: "Pause customer" })).toBeNull();
    fireEvent.click(sheet.getByRole("button", { name: "Resume customer" }));
    await waitFor(() => expect(posts()).toEqual([["/api/customers/c-bright/resume", ""]]));
  });

  it("saves new limits, and nothing when they did not change", async () => {
    const sheet = await open(running);
    expect(sheet.getByRole("button", { name: "Save limits" }).disabled).toBe(true);
    fireEvent.change(sheet.getByLabelText("Memory"), { target: { value: String(3 * GB) } });
    fireEvent.click(sheet.getByRole("button", { name: "Save limits" }));
    await waitFor(() => expect(posts()).toEqual([["/api/customers/c-bright/limits", `cpu=1000m&memory=${3 * GB}`]]));
  });

  it("has nothing to change for a customer with no control plane", async () => {
    const sheet = await open(report.items[2]);
    expect(sheet.queryByRole("button", { name: "Pause customer" })).toBeNull();
    expect(sheet.queryByText("Limits on this server")).toBeNull();
  });

  it("offers a limit that somebody set by hand", () => {
    expect(limitOptions(MEMORY_LIMITS, String(5 * GB))[0]).toEqual({ value: String(5 * GB), label: "5.0 GB" });
  });
});

describe("filterCustomers", () => {
  it("counts a control plane that is down as needing attention", () => {
    expect(filterCustomers(report.items, { status: "attention" }).map((item) => item.name)).toEqual(["Kolo Labs", "Bright Foods"]);
  });
});

describe("missingText", () => {
  it("is empty when everything was read", () => expect(missingText([])).toBe(""));
});
