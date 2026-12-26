import { Text } from "@mantine/core";
import { Check, ChevronRight } from "lucide-react";
import { formatRelativeTime } from "@/lib/services";
import { Button, Muted } from "@/components/geass-ui";

const BADGES = {
  ACTIVE: { label: "Active", tone: "active" },
  FAILED: { label: "Failed", tone: "failed" },
  SKIPPED: { label: "Skipped", tone: "skipped" },
};

/** An older deploy that worked is the usual case in the history, so it has no badge. */
export function DeployStatusBadge({ badge }) {
  const shown = BADGES[badge];
  return shown ? <span className={`rw-deploy-badge rw-deploy-badge-${shown.tone}`}>{shown.label}</span> : null;
}

function deployedAt(row) {
  const via = row.meta ? `via ${row.meta.split(", ")[0] || row.meta}` : "";
  return [row.at ? formatRelativeTime(row.at) : "", via].filter(Boolean).join(" ");
}

export function DeployActiveCard({ row, onOpen, onViewLogs }) {
  return (
    <div className="rw-deploy-active-card">
      <button type="button" className="rw-deploy-active-main" onClick={() => onOpen?.(row.id)}>
        <DeployStatusBadge badge={row.badge} />
        <div className="rw-deploy-active-copy">
          <Text size="sm" fw={600} lineClamp={2}>{row.title}</Text>
          <Muted size="xs">
            {deployedAt(row)}
          </Muted>
        </div>
        <span className="rw-deploy-active-menu" aria-hidden><ChevronRight size={16} /></span>
      </button>
      <div className="rw-deploy-active-actions">
        <Button variant="outline" size="xs" onClick={() => (onViewLogs || onOpen)?.(row.id)}>View logs</Button>
      </div>
      {row.outcomeOk && row.outcome ? (
        <div className="rw-deploy-card-outcome rw-deploy-active-outcome">
          <Check size={14} className="rw-deploy-outcome-ok" aria-hidden />
          <Muted size="sm">{row.outcome}</Muted>
        </div>
      ) : null}
    </div>
  );
}

export function DeployHistoryRow({ row, onOpen }) {
  return (
    <button type="button" className="rw-deploy-history-row" onClick={() => onOpen?.(row.id)}>
      <div className="rw-deploy-history-row-line">
        <DeployStatusBadge badge={row.badge} />
        <Text size="sm" fw={500} className="rw-deploy-history-row-title" lineClamp={1}>{row.title}</Text>
        <Muted size="xs" className="rw-deploy-history-row-time">
          {deployedAt(row)}
        </Muted>
        <span className="rw-deploy-history-row-menu" aria-hidden><ChevronRight size={16} /></span>
      </div>
      {row.detail || row.outcome ? (
        <div className="rw-deploy-history-row-sub">
          <Muted size="xs">{row.detail || row.outcome}</Muted>
        </div>
      ) : null}
    </button>
  );
}
