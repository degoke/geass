import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { RefreshCw } from "lucide-react";
import { api } from "@/lib/api";
import { absoluteTime, relativeTime } from "@/lib/compute";
import { CodePanel } from "@/components/CodePanel";
import { Badge, Button, DataTable, Muted, PageSection } from "@/components/geass-ui";

const runTone = { Succeeded: "success", Failed: "danger", Running: "info" };

function RefreshButton({ query }) {
  return (
    <Button variant="outline" size="sm" onClick={() => query.refetch()} leftSection={<RefreshCw size={14} />} loading={query.isFetching}>
      Refresh
    </Button>
  );
}

export function ResourceEvents({ kind, name }) {
  const events = useQuery({ queryKey: ["events", kind, name], queryFn: () => api(`/api/${kind}/${name}/events`) });
  const rows = events.data?.items || [];
  return (
    <PageSection title="Events" actions={<RefreshButton query={events} />}>
      {events.error ? <Muted size="sm">{events.error.message}</Muted> : null}
      <DataTable
        rows={rows}
        empty={events.isLoading ? "Loading…" : "No events in the last hour."}
        getRowKey={(row, index) => `${row.time}-${row.reason}-${index}`}
        columns={[
          { key: "time", label: "When", render: (row) => <span title={absoluteTime(row.time)}>{relativeTime(row.time)}</span> },
          { key: "type", label: "Type", render: (row) => <Badge tone={row.type === "Warning" ? "warning" : "neutral"}>{row.type}</Badge> },
          { key: "reason", label: "Reason" },
          { key: "object", label: "Object" },
          { key: "message", label: "Message", render: (row) => (row.count > 1 ? `${row.message} (×${row.count})` : row.message) },
        ]}
      />
    </PageSection>
  );
}

/** What a run is depends on what ran it. */
const NO_RUNS = {
  databases: "No backup or restore has run yet.",
  "logical-databases": "No setup job has run yet.",
  apps: "No schedule has run yet.",
};

export function ResourceRuns({ kind, name }) {
  const [selected, setSelected] = useState("");
  const runs = useQuery({ queryKey: ["runs", kind, name], queryFn: () => api(`/api/${kind}/${name}/runs`) });
  const output = useQuery({
    queryKey: ["run-logs", kind, name, selected],
    queryFn: () => api(`/api/${kind}/${name}/runs/${selected}/logs`),
    enabled: Boolean(selected),
  });
  const rows = runs.data?.items || [];
  const text = (output.data?.lines || []).map((line) => line.line).join("\n");
  return (
    <>
      <PageSection title="Runs" actions={<RefreshButton query={runs} />}>
        {runs.error ? <Muted size="sm">{runs.error.message}</Muted> : null}
        <DataTable
          rows={rows}
          empty={runs.isLoading ? "Loading…" : NO_RUNS[kind] || "No runs yet."}
          getRowKey={(row) => row.name}
          onRowClick={(row) => setSelected(row.name)}
          rowClassName={(row) => (row.name === selected ? "selected" : "")}
          columns={[
            { key: "what", label: "Run" },
            { key: "status", label: "Status", render: (row) => <Badge tone={runTone[row.status] || "neutral"}>{row.status}</Badge> },
            { key: "startedAt", label: "Started", render: (row) => <span title={absoluteTime(row.startedAt)}>{relativeTime(row.startedAt) || "—"}</span> },
            { key: "message", label: "Message" },
          ]}
        />
      </PageSection>
      {selected ? (
        <PageSection title="Output" actions={<RefreshButton query={output} />}>
          <CodePanel code={text} language="bash" empty={output.isLoading ? "Loading…" : "No output left on the server."} />
        </PageSection>
      ) : null}
    </>
  );
}
