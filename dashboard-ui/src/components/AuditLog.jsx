import { useState } from "react";
import { Group, NativeSelect, Stack, Text, TextInput } from "@mantine/core";
import { useDebouncedValue } from "@mantine/hooks";
import { useInfiniteQuery } from "@tanstack/react-query";
import { api, projectDisplayName, resourceName } from "@/lib/api";
import { formatDateTime } from "@/lib/backups";
import { alertError } from "@/lib/notify";
import { apiFetch } from "@/lib/transport";
import { SettingsSection } from "@/layout/SettingsShell";
import { Badge, Button, DataTable, Muted } from "@/components/geass-ui";

const DAY = 86_400_000;
const PERIODS = [
  { value: "1", label: "Last 24 hours" },
  { value: "7", label: "Last 7 days" },
  { value: "30", label: "Last 30 days" },
  { value: "", label: "All" },
];
const RESULTS = [
  { value: "", label: "All" },
  { value: "succeeded", label: "Succeeded" },
  { value: "failed", label: "Failed" },
  { value: "refused", label: "Refused" },
];
const TONES = { failed: "danger", refused: "warning" };
const CHANNELS = { dashboard: "Dashboard", api: "API", cli: "Command line", mcp: "AI agent", "deploy-hook": "Deploy hook", github: "GitHub" };

const NO_FILTERS = { days: "7", actor: "", action: "", project: "", result: "" };

function queryOf({ days, ...rest }) {
  const query = new URLSearchParams();
  if (days) query.set("from", new Date(Date.now() - Number(days) * DAY).toISOString());
  Object.entries(rest).forEach(([key, value]) => { if (value.trim()) query.set(key, value.trim()); });
  return query;
}

async function download(filters) {
  const response = await apiFetch(`/api/v1/audit-records/export?${queryOf(filters)}`);
  if (!response.ok) throw new Error((await response.json().catch(() => null))?.error || "Could not export the audit log");
  const link = document.createElement("a");
  link.href = URL.createObjectURL(await response.blob());
  link.download = `audit-log-${new Date().toISOString().slice(0, 10)}.csv`;
  link.click();
  URL.revokeObjectURL(link.href);
}

const columnsFor = (projectNames) => [
  { key: "time", label: "Time", render: (row) => <Text size="sm" style={{ whiteSpace: "nowrap" }}>{formatDateTime(row.time)}</Text> },
  { key: "who", label: "Who", render: (row) => (
    <TwoLines top={row.actor || row.actorId || "Unknown"} bottom={[CHANNELS[row.channel] || row.channel, row.sourceIp].filter(Boolean).join(", ")} />
  ) },
  { key: "what", label: "What", render: (row) => <TwoLines top={row.action} bottom={row.detail || row.fields?.join(", ")} /> },
  { key: "target", label: "Target", render: (row) => (
    <TwoLines top={row.target || row.targetKind || ""} bottom={[row.project !== row.target && (projectNames[row.project] || row.project), row.environment].filter(Boolean).join(", ")} />
  ) },
  { key: "result", label: "Result", render: (row) => {
    const label = RESULTS.find((item) => item.value === row.result)?.label || row.result;
    return row.result === "succeeded" ? <Text size="sm">{label}</Text> : <Badge tone={TONES[row.result]}>{label}</Badge>;
  } },
];

function TwoLines({ top, bottom }) {
  return (
    <Stack gap={0}>
      <Text size="sm" style={{ wordBreak: "break-word" }}>{top}</Text>
      {bottom ? <Text size="xs" c="dimmed" lineClamp={2}>{bottom}</Text> : null}
    </Stack>
  );
}

export function AuditLog({ mutable, projects = [] }) {
  const [filters, setFilters] = useState(NO_FILTERS);
  const [settled] = useDebouncedValue(filters, 300);
  const [exporting, setExporting] = useState(false);
  const records = useInfiniteQuery({
    queryKey: ["audit-log", settled],
    queryFn: ({ pageParam }) => {
      const query = queryOf(settled);
      if (pageParam) query.set("cursor", pageParam);
      return api(`/api/v1/audit-records?${query}`);
    },
    initialPageParam: "",
    getNextPageParam: (page) => page.cursor || undefined,
    enabled: mutable,
    retry: false,
    staleTime: 0,
  });
  const set = (key) => (event) => {
    const { value } = event.currentTarget;
    setFilters((current) => ({ ...current, [key]: value }));
  };
  const exportAll = () => {
    setExporting(true);
    download(filters).catch((error) => alertError(error.message)).finally(() => setExporting(false));
  };

  if (!mutable) {
    return (
      <SettingsSection title="Audit log" flat>
        <Muted size="sm" className="rw-settings-empty-inline">Only admins can see the audit log.</Muted>
      </SettingsSection>
    );
  }
  const projectNames = Object.fromEntries(projects.map((item) => [resourceName(item), projectDisplayName(item)]));
  const rows = records.data?.pages.flatMap((page) => page.items) || [];
  return (
    <SettingsSection title="Audit log" flat actions={<Button size="sm" variant="outline" loading={exporting} onClick={exportAll}>Export CSV</Button>}>
      <Stack gap="md">
        <Group gap="sm" align="end">
          <NativeSelect label="Time" size="xs" data={PERIODS} value={filters.days} onChange={set("days")} />
          <TextInput label="Who" size="xs" value={filters.actor} onChange={set("actor")} autoComplete="off" />
          <TextInput label="What" size="xs" placeholder="apps.deploy" value={filters.action} onChange={set("action")} autoComplete="off" />
          <NativeSelect
            label="Project"
            size="xs"
            data={[{ value: "", label: "All" }, ...projects.map((item) => ({ value: resourceName(item), label: projectDisplayName(item) }))]}
            value={filters.project}
            onChange={set("project")}
          />
          <NativeSelect label="Result" size="xs" data={RESULTS} value={filters.result} onChange={set("result")} />
        </Group>
        {records.isPending ? (
          <Muted size="sm" className="rw-settings-empty-inline">Loading…</Muted>
        ) : records.isError && !rows.length ? (
          <Muted size="sm" className="rw-settings-empty-inline">{records.error.message}</Muted>
        ) : (
          <DataTable columns={columnsFor(projectNames)} rows={rows} getRowKey={(row) => row.id} empty="No records." />
        )}
        {records.isError && rows.length ? <Muted size="sm">{records.error.message}</Muted> : null}
        {records.hasNextPage ? (
          <Group><Button size="sm" variant="outline" loading={records.isFetchingNextPage} onClick={() => records.fetchNextPage()}>Load older</Button></Group>
        ) : null}
      </Stack>
    </SettingsSection>
  );
}
