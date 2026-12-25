import { afterEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MantineProvider } from "@mantine/core";
import { Notifications } from "@mantine/notifications";
import { BackupStorageChooser } from "@/components/BackupStorageChooser";
import { backupCost, deleteBackupNote, notBackedUpNote } from "@/lib/backups";
import { configureTransport } from "@/lib/transport";
import { geassTheme } from "@/theme";

const connection = (name, provider) => ({
  metadata: { name }, spec: { provider, project: "proj-1" }, status: { available: true },
});

const projectOf = (backupStorage) => ({ metadata: { name: "proj-1" }, spec: { backupStorage } });

function mount({ connections, storage, reply = { ok: true } }) {
  const project = projectOf(storage);
  const writes = [];
  configureTransport({
    fetch: vi.fn(async (url, init = {}) => {
      writes.push({ path: String(url), form: Object.fromEntries(new URLSearchParams(String(init.body || ""))) });
      return new Response(JSON.stringify(reply), { status: 200, headers: { "content-type": "application/json" } });
    }),
  });
  render(
    <MantineProvider theme={geassTheme}>
      <Notifications />
      <BackupStorageChooser project={project} data={{ projects: { items: [project] }, cloudConnections: { items: connections } }} reload={() => {}} />
    </MantineProvider>,
  );
  return writes;
}

afterEach(() => configureTransport());

describe("BackupStorageChooser", () => {
  it("asks for the bucket on a storage that is not AWS, and shows the server's warning", async () => {
    const writes = mount({ connections: [connection("r2", "S3")], reply: { ok: true, warning: "This storage is on one of your own servers." } });
    fireEvent.change(screen.getByLabelText("Bucket"), { target: { value: " acme-backups " } });
    fireEvent.submit(screen.getByLabelText("Bucket").closest("form"));
    await waitFor(() => expect(writes).toHaveLength(1));
    expect(writes[0]).toEqual({ path: "/api/projects/proj-1/backup-storage", form: { connection: "r2", bucket: "acme-backups" } });
    expect(await screen.findByText("This storage is on one of your own servers.")).toBeTruthy();
  });

  it("asks for no bucket on AWS, where Geass makes it", async () => {
    const writes = mount({ connections: [connection("aws", "AWS"), connection("r2", "S3")] });
    expect(screen.queryByLabelText("Bucket")).toBeNull();
    fireEvent.submit(screen.getByLabelText("Connection").closest("form"));
    await waitFor(() => expect(writes).toHaveLength(1));
    expect(writes[0].form).toEqual({ connection: "aws" });
  });

  it("shows the address of the storage that is in use", () => {
    mount({ connections: [connection("r2", "S3")], storage: { connectionRef: { name: "r2" }, bucket: "acme", region: "auto", endpoint: "https://acc.r2.cloudflarestorage.com" } });
    expect(screen.getByText("acc.r2.cloudflarestorage.com")).toBeTruthy();
  });
});

describe("backupCost", () => {
  const archive = (sizeBytes, storage) => ({ status: { sizeBytes }, spec: { storage: { bucket: "acme", ...storage } } });

  it.each([
    ["AWS", archive(100 * 1024 ** 3), "About $2.30 a month"],
    ["Cloudflare R2", archive(100 * 1024 ** 3, { endpoint: "https://acc.r2.cloudflarestorage.com" }), "About $1.50 a month"],
    ["a small copy", archive(1000), "Less than $0.01 a month"],
    ["a storage whose price is not known", archive(100 * 1024 ** 3, { endpoint: "https://s3.example.com" }), ""],
    ["a size that was not measured", archive(undefined), ""],
    ["a hidden storage", { status: { sizeBytes: 5e9 }, spec: { storage: {} } }, ""],
    ["no archive", null, ""],
  ])("%s", (_, input, want) => {
    expect(backupCost(input)).toBe(want);
  });
});

describe("notBackedUpNote", () => {
  it.each([
    ["databases", { spec: { engine: "Redis" } }, "Redis is not backed up."],
    ["databases", { spec: { engine: "Postgres" } }, ""],
    ["databases", { spec: { engine: "Redis", placement: "External" } }, ""],
    ["object-stores", { spec: { engine: "SeaweedFS" } }, "This bucket is not backed up."],
    ["object-stores", { spec: { engine: "S3", placement: "External" } }, ""],
  ])("%s %j", (kind, item, want) => {
    expect(notBackedUpNote(kind, item)).toBe(want);
  });
});

describe("deleteBackupNote", () => {
  it.each([
    ["Protected", true, /final backup first/],
    ["AtRisk", true, /do not work now/],
    ["NeedsStorage", true, /has no backups/],
    ["Protected", false, /has no backups/],
  ])("%s, backups on: %s", (state, enabled, want) => {
    expect(deleteBackupNote({ spec: { engine: "Postgres", backup: { enabled } }, status: { backup: { state } } })).toMatch(want);
  });
});
