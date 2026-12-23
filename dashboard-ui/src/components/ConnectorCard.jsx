import { Badge, Button } from "@/components/geass-ui";

const STATUS_LABEL = {
  connected: "Connected",
  pending: "Pending",
  disconnected: "Not connected",
};

export function ConnectorCard({ icon: Icon, name, description, actionLabel, onConfigure, status = "disconnected", experimental = false }) {
  return (
    <div className={`rw-settings-integration-card is-${status}`} data-connection-status={status}>
      <div className="rw-settings-integration-icon" aria-hidden="true">
        <Icon size={22} />
      </div>
      <div className="rw-settings-integration-body">
        <div className="rw-settings-integration-heading">
          <h3>{name}</h3>
          <span className={`rw-integration-status is-${status}`}>{STATUS_LABEL[status]}</span>
          {experimental ? <Badge tone="warning">Experimental</Badge> : null}
        </div>
        <p>{description}</p>
        <Button type="button" variant="outline" onClick={onConfigure} aria-label={`${actionLabel} ${name}`}>
          {actionLabel}
        </Button>
      </div>
    </div>
  );
}
