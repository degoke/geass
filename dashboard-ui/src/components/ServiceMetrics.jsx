import { useMemo, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { api } from "@/lib/api";
import { Muted } from "@/components/geass-ui";

export const WINDOWS = [
  { value: "15m", label: "Last 15 min" },
  { value: "1h", label: "Last hour" },
  { value: "6h", label: "Last 6 hours" },
  { value: "24h", label: "Last 24 hours" },
];

function formatBytes(value) {
  const units = ["B", "KB", "MB", "GB", "TB"];
  let size = Math.max(0, value);
  let unit = 0;
  while (size >= 1024 && unit < units.length - 1) {
    size /= 1024;
    unit += 1;
  }
  return `${size >= 100 || unit === 0 ? Math.round(size) : size.toFixed(1)} ${units[unit]}`;
}

function formatCPU(value) {
  // Small services use thousandths of a CPU, which two decimals would show as 0.00.
  return `${value >= 10 ? value.toFixed(0) : value >= 0.1 ? value.toFixed(2) : Number(value.toFixed(3))} vCPU`;
}

function formatRate(value) {
  return `${formatBytes(value)}/s`;
}

function formatRequests(value) {
  return `${value >= 10 ? value.toFixed(0) : value.toFixed(2)} req/s`;
}

function formatSeconds(value) {
  if (value >= 10) return `${value.toFixed(0)} s`;
  if (value >= 1) return `${value.toFixed(1)} s`;
  return `${(value * 1000).toFixed(value >= 0.1 ? 0 : 1)} ms`;
}

function formatPerSecond(value) {
  return `${value >= 10 ? value.toFixed(0) : value.toFixed(2)} /s`;
}

function formatCount(value) {
  return `${value >= 10 ? value.toFixed(0) : value.toFixed(1)}`;
}

function formatFraction(value) {
  return `${(Math.max(0, value) * 100).toFixed(value >= 0.1 || value <= 0 ? 0 : 1)}%`;
}

const CHARTS = [
  { key: "cpu", title: "CPU", format: formatCPU },
  { key: "memory", title: "Memory", format: formatBytes },
  { key: "network", title: "Network out", format: formatRate },
  { key: "networkIn", title: "Network in", format: formatRate },
  { key: "requests", title: "Requests", format: formatRequests },
];

const W = 420;
const H = 150;
const PAD = { left: 4, right: 4, top: 8, bottom: 4 };

function timeLabel(seconds) {
  return new Date(seconds * 1000).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" });
}

/** `max` fixes the top of the scale, for a share of something. Without it the scale follows the data. */
export function LineChart({ points, format, max }) {
  const [hovered, setHovered] = useState(null);
  const shape = useMemo(() => {
    if (!points?.length) return null;
    const maxValue = Math.max(...points.map((point) => point.v), 0);
    const top = max || (maxValue > 0 ? maxValue * 1.15 : 1);
    const minT = points[0].t;
    const maxT = points[points.length - 1].t;
    const span = Math.max(1, maxT - minT);
    const x = (t) => PAD.left + ((t - minT) / span) * (W - PAD.left - PAD.right);
    const y = (v) => H - PAD.bottom - (Math.min(v, top) / top) * (H - PAD.top - PAD.bottom);
    const line = points.map((point, index) => `${index ? "L" : "M"}${x(point.t).toFixed(1)},${y(point.v).toFixed(1)}`).join(" ");
    const area = `${line} L${x(maxT).toFixed(1)},${H - PAD.bottom} L${x(minT).toFixed(1)},${H - PAD.bottom} Z`;
    return { line, area, top, minT, maxT, x, y, last: points[points.length - 1].v };
  }, [points, max]);

  if (!shape) {
    return <div className="rw-chart-empty">No data for this time range</div>;
  }
  // The data is refreshed while the pointer rests on the chart, and the new series can be shorter.
  const index = hovered === null ? null : Math.min(hovered, points.length - 1);
  const point = index === null ? null : points[index];
  const left = point ? (shape.x(point.t) / W) * 100 : 0;
  const follow = (event) => {
    const box = event.currentTarget.getBoundingClientRect();
    if (!box.width) return;
    const at = ((event.clientX - box.left) / box.width) * W;
    let nearest = 0;
    points.forEach((candidate, i) => {
      if (Math.abs(shape.x(candidate.t) - at) < Math.abs(shape.x(points[nearest].t) - at)) nearest = i;
    });
    setHovered(nearest);
  };
  const step = (event) => {
    const by = { ArrowLeft: -1, ArrowRight: 1 }[event.key];
    if (!by) return;
    event.preventDefault();
    setHovered(Math.max(0, Math.min(points.length - 1, (index ?? points.length) + by)));
  };
  return (
    <div className="rw-chart">
      <div className="rw-chart-scale">
        <span>{format(shape.top)}</span>
        <span>{format(shape.top / 2)}</span>
        <span>{format(0)}</span>
      </div>
      <div className="rw-chart-plot">
        <div
          className="rw-chart-hit"
          role="group"
          aria-label="Chart. Use the left and right arrow keys to read values."
          tabIndex={0}
          onPointerMove={follow}
          onPointerDown={follow}
          onPointerLeave={() => setHovered(null)}
          onKeyDown={step}
          onBlur={() => setHovered(null)}
        >
          <svg viewBox={`0 0 ${W} ${H}`} preserveAspectRatio="none" role="img" aria-label={`Latest ${format(shape.last)}`}>
            {[0.25, 0.5, 0.75].map((fraction) => (
              <line key={fraction} x1="0" x2={W} y1={H * fraction} y2={H * fraction} className="rw-chart-grid" />
            ))}
            <path d={shape.area} className="rw-chart-area" />
            <path d={shape.line} className="rw-chart-line" vectorEffect="non-scaling-stroke" />
          </svg>
          {point ? (
            <>
              <span className="rw-chart-cursor" style={{ left: `${left}%` }} aria-hidden="true" />
              <span className="rw-chart-dot" style={{ left: `${left}%`, top: `${(shape.y(point.v) / H) * 100}%` }} aria-hidden="true" />
              <span className={`rw-chart-tip${left > 50 ? " is-left" : ""}`} style={{ left: `${left}%` }} role="status">
                <strong>{format(point.v)}</strong>
                <span>{timeLabel(point.t)}</span>
              </span>
            </>
          ) : null}
        </div>
        <div className="rw-chart-axis">
          <span>{timeLabel(shape.minT)}</span>
          <span>{timeLabel((shape.minT + shape.maxT) / 2)}</span>
          <span>{timeLabel(shape.maxT)}</span>
        </div>
      </div>
    </div>
  );
}

/** Whole-cluster scopes ("cluster", "operator") have no name in the path: /api/cluster/metrics. */
function metricsPath(scope, name) {
  return scope === name ? `/api/${scope}/metrics` : `/api/${scope}/${name}/metrics`;
}

export function RangeSelect({ value, onChange }) {
  return (
    <select className="rw-rail-select rw-metrics-window" value={value} onChange={(event) => onChange(event.currentTarget.value)} aria-label="Time range">
      {WINDOWS.map((option) => <option key={option.value} value={option.value}>{option.label}</option>)}
    </select>
  );
}

/**
 * Time-series metrics for a service (scope="apps") or a whole project (scope="projects").
 * Data comes from Prometheus through the dashboard API. A page with one time range for all its charts passes `range`.
 */
export function ServiceMetrics({ scope, name, environment, charts = CHARTS, range: pageRange }) {
  const [ownRange, setRange] = useState("15m");
  const range = pageRange || ownRange;
  const query = useQuery({
    queryKey: ["metrics", scope, name, environment || "", range],
    queryFn: () => api(`${metricsPath(scope, name)}?window=${range}${environment ? `&environment=${encodeURIComponent(environment)}` : ""}`),
    refetchInterval: 15000,
  });
  const available = query.data?.available;
  const visible = charts.filter((chart) => chart.key !== "requests" || scope === "apps");

  return (
    <div className={pageRange ? "rw-metrics is-flush" : "rw-metrics"}>
      {pageRange ? null : <div className="rw-metrics-bar"><RangeSelect value={range} onChange={setRange} /></div>}
      {query.isError ? <Muted size="sm">{query.error.message}</Muted> : null}
      {query.data && !available ? (
        <div className="rw-metrics-unavailable">
          <strong>Metrics are not available yet</strong>
          <span>{query.data.message || "Prometheus is not installed or not reachable."}</span>
        </div>
      ) : null}
      <div className="rw-metrics-grid">
        {visible.map((chart) => (
          <section className="rw-metrics-card" key={chart.key}>
            <h3>
              {chart.title}
              {query.data?.series?.[chart.key]?.length ? <span>{chart.format(query.data.series[chart.key].at(-1).v)}</span> : null}
            </h3>
            {query.isPending ? (
              <div className="rw-chart-empty">Loading…</div>
            ) : (
              <LineChart points={query.data?.series?.[chart.key]} format={chart.format} max={chart.max} />
            )}
          </section>
        ))}
      </div>
    </div>
  );
}

/** Charts for a database: its pods, and the space its volume has used. */
export const DATABASE_CHARTS = [
  { key: "cpu", title: "CPU", format: formatCPU },
  { key: "memory", title: "Memory", format: formatBytes },
  { key: "storage", title: "Disk used", format: formatBytes },
  { key: "network", title: "Network out", format: formatRate },
  { key: "networkIn", title: "Network in", format: formatRate },
];

/** Charts for the whole cluster: what pods use, and what the machines themselves are doing. */
export const CLUSTER_CHARTS = [
  { key: "cpu", title: "CPU used by services", format: formatCPU },
  { key: "memory", title: "Memory used by services", format: formatBytes },
  { key: "nodeCpu", title: "Machines busy (CPU)", format: formatFraction, max: 1 },
  { key: "nodeMemory", title: "Machines memory in use", format: formatFraction, max: 1 },
  { key: "network", title: "Network out", format: formatRate },
  { key: "networkIn", title: "Network in", format: formatRate },
];

/**
 * Charts for Geass itself: how the operator is doing. Failing reconciles and a deep queue mean it is behind;
 * slow API answers mean the Kubernetes API server is the problem and not the operator; the two status-write
 * lines show how much of what it would write it no longer has to.
 */
export const OPERATOR_CHARTS = [
  { key: "reconcileErrors", title: "Failed reconciles", format: formatPerSecond },
  { key: "reconcileTime", title: "Reconcile time (slowest 1%)", format: formatSeconds },
  { key: "apiLatency", title: "API server answer time (slowest 1%)", format: formatSeconds },
  { key: "apiRequests", title: "Requests to the API server", format: formatPerSecond },
  { key: "queueDepth", title: "Work waiting", format: formatCount },
  { key: "statusWrites", title: "Status writes", format: formatPerSecond },
  { key: "statusSkipped", title: "Status writes avoided", format: formatPerSecond },
  { key: "memory", title: "Operator memory", format: formatBytes },
];

export { CHARTS as METRIC_CHARTS };
