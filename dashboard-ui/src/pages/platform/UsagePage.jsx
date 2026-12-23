import { useState } from "react";
import { isPlatformSession } from "@/lib/dashboard";
import { formatBytes, formatCPU, formatPercent } from "@/lib/usage";
import { CLUSTER_CHARTS, OPERATOR_CHARTS, RangeSelect, ServiceMetrics } from "@/components/ServiceMetrics";
import { UsagePanel, useUsage } from "@/components/UsagePanel";
import { Muted } from "@/components/geass-ui";
import { SettingsAlert } from "@/layout/SettingsShell";

function UsageSection({ title, aside, children }) {
  return (
    <section className="rw-usage-section">
      <div className="rw-usage-section-head">
        <h2>{title}</h2>
        {aside}
      </div>
      {children}
    </section>
  );
}

const share = (part, whole) => (whole ? Math.min(1, Math.max(0, (part || 0) / whole)) : 0);

/** One bar out of `total`: what is in use drawn over what is reserved. `using` is undefined when it is not measured. */
function UsageMeter({ label, using, reserved, total, format }) {
  const parts = [
    using === undefined ? "" : `${format(using)} in use`,
    `${format(reserved)} reserved`,
    `${format(total)} in total`,
  ].filter(Boolean).join(", ");
  return (
    <div className="rw-usage-meter" role="img" aria-label={`${label}: ${parts}`} title={parts}>
      <span className="is-reserved" style={{ width: `${share(reserved, total) * 100}%` }} />
      {using === undefined ? null : <span className="is-using" style={{ width: `${share(using, total) * 100}%` }} />}
    </div>
  );
}

function UsageLegend({ actual }) {
  return (
    <div className="rw-usage-legend">
      {actual ? <span><i className="is-using" />In use</span> : null}
      <span><i className="is-reserved" />Reserved</span>
    </div>
  );
}

function CapacityTile({ label, using, reserved, total, format }) {
  const full = share(reserved, total);
  return (
    <div className="rw-usage-tile">
      <span className="rw-usage-tile-label">{label}</span>
      <strong>{formatPercent(full)} reserved</strong>
      <UsageMeter label={label} using={using} reserved={reserved} total={total} format={format} />
      <Muted size="xs">
        {using === undefined ? "" : `${format(using)} in use · `}{format(reserved)} reserved of {format(total)}
      </Muted>
      {full >= 0.9 ? <span className="rw-usage-tile-note is-danger">Almost full</span> : full >= 0.7 ? <span className="rw-usage-tile-note is-warning">Filling up</span> : null}
    </div>
  );
}

const RESOURCES = [
  { key: "cpu", label: "CPU", using: "cpuUsingMillis", reserved: "cpuReservedMillis", format: formatCPU },
  { key: "memory", label: "Memory", using: "memoryUsingBytes", reserved: "memoryReservedBytes", format: formatBytes },
  { key: "storage", label: "Storage", using: "storageUsingBytes", reserved: "storageReservedBytes", format: formatBytes },
];

/** One chart per resource, with a bar for each project. The bars of a chart share a scale, so they compare. */
function ProjectBars({ rows, actual }) {
  return (
    <div className="rw-metrics-grid">
      {RESOURCES.map((resource) => {
        const top = Math.max(...rows.map((row) => Math.max(row[resource.reserved] || 0, actual ? row[resource.using] || 0 : 0)), 0);
        return (
          <section className="rw-metrics-card" key={resource.key}>
            <h3>{resource.label}</h3>
            {top > 0 ? rows.map((row) => (
              <div className="rw-usage-row" key={row.key}>
                <span className="rw-usage-row-name" title={row.label}>{row.label}</span>
                <span className="rw-usage-row-value">
                  {actual ? `${resource.format(row[resource.using])} of ` : ""}{resource.format(row[resource.reserved])}
                </span>
                <UsageMeter
                  label={`${row.label} ${resource.label}`}
                  using={actual ? row[resource.using] || 0 : undefined}
                  reserved={row[resource.reserved] || 0}
                  total={top}
                  format={resource.format}
                />
              </div>
            )) : <Muted size="sm">None reserved.</Muted>}
          </section>
        );
      })}
    </div>
  );
}

const total = (rows, key) => rows.reduce((sum, row) => sum + (row[key] || 0), 0);

export function UsagePage({ data }) {
  const [range, setRange] = useState("1h");
  const platform = isPlatformSession(data);
  const usage = useUsage(platform);
  if (!platform) return <Muted size="sm">Only the platform's administrators can see this.</Muted>;

  const report = usage.data;
  const actual = Boolean(report?.actualAvailable);
  const capacity = data?.platform?.capacity || {};
  const rows = [
    ...(report?.projects || []).map((row) => ({ ...row, key: row.name, label: row.displayName || row.name })),
    ...(report?.platform ? [{ ...report.platform, key: "__platform", label: "Geass and system" }] : []),
  ];
  const servers = capacity.nodes?.length ?? report?.nodes ?? 0;

  return (
    <div className="rw-usage-page">
      <div className="rw-usage-head">
        <h1>Usage</h1>
        <RangeSelect value={range} onChange={setRange} />
      </div>

      {(capacity.issues || []).map((issue, index) => (
        <SettingsAlert key={`${issue.message}-${index}`} tone="warning">{issue.message}</SettingsAlert>
      ))}

      {usage.isError ? <SettingsAlert>{usage.error.message}</SettingsAlert> : null}
      {usage.isPending ? <Muted size="sm">Loading usage…</Muted> : null}
      {report ? (
        <UsageSection title="Capacity" aside={<UsageLegend actual={actual} />}>
          {capacity.known ? null : <Muted size="sm">Capacity is not known yet.</Muted>}
          <div className="rw-usage-tiles">
            <CapacityTile
              label="CPU"
              using={actual ? total(rows, "cpuUsingMillis") : undefined}
              reserved={total(rows, "cpuReservedMillis")}
              total={report.cpuAllocatableMillis}
              format={formatCPU}
            />
            <CapacityTile
              label="Memory"
              using={actual ? total(rows, "memoryUsingBytes") : undefined}
              reserved={total(rows, "memoryReservedBytes")}
              total={report.memoryAllocatableBytes}
              format={formatBytes}
            />
            <div className="rw-usage-tile">
              <span className="rw-usage-tile-label">Storage</span>
              <strong>{formatBytes(total(rows, "storageReservedBytes"))} reserved</strong>
              <Muted size="xs">{actual ? `${formatBytes(total(rows, "storageUsingBytes"))} in use` : "Volumes of every project"}</Muted>
            </div>
            <div className="rw-usage-tile">
              <span className="rw-usage-tile-label">Healthy servers</span>
              <strong>{capacity.healthyNodes ?? 0} of {servers}</strong>
              <Muted size="xs">{capacity.schedulableNodes ?? 0} can take new work</Muted>
            </div>
          </div>
        </UsageSection>
      ) : null}

      <UsageSection title="Over time">
        <ServiceMetrics scope="cluster" name="cluster" charts={CLUSTER_CHARTS} range={range} />
      </UsageSection>

      {report ? (
        <UsageSection title="By project" aside={<UsageLegend actual={actual} />}>
          <ProjectBars rows={rows} actual={actual} />
          <UsagePanel title="" />
        </UsageSection>
      ) : null}

      <UsageSection title="Geass health">
        <ServiceMetrics scope="operator" name="operator" charts={OPERATOR_CHARTS} range={range} />
      </UsageSection>
    </div>
  );
}
