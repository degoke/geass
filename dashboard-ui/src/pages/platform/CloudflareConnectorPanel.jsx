import { useEffect, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { action } from "@/lib/api";
import { canMutate, isHosted, useBootstrap } from "@/lib/dashboard";
import { alertUser, alertError } from "@/lib/notify";
import { Button, Field, FormStack, Input, KeyValueTable, Select } from "@/components/geass-ui";
import { SettingsDivider, SettingsFormActions, SettingsPanel } from "@/layout/SettingsShell";

const CF_CREATE_TOKEN_URL = "https://dash.cloudflare.com/profile/api-tokens";

function zoneAccountId(zone) {
  return zone?.account?.id || zone?.accountId || "";
}

function resolveCloudflareSelection({ accounts = [], zones = [], accountId = "", zoneId = "" }) {
  let nextZoneId = zoneId || (zones.length === 1 ? zones[0].id : "");
  let nextAccountId = accountId || accounts[0]?.id || "";
  const zone = zones.find((entry) => entry.id === nextZoneId) || (zones.length === 1 ? zones[0] : null);
  if (!nextAccountId && zone) {
    nextAccountId = zoneAccountId(zone);
  }
  return { accountId: nextAccountId, zoneId: nextZoneId, zones };
}

function shortId(value) {
  const text = String(value || "").trim();
  if (text.length <= 14) return text;
  return `${text.slice(0, 8)}…${text.slice(-4)}`;
}

const TUNNEL = "cloudflare-tunnel";

export function CloudflareConnectorPanel({ reload, info, inSheet = false }) {
  const { data } = useBootstrap();
  const queryClient = useQueryClient();
  const connected = Boolean(info?.connected);
  const ready = Boolean(info?.ready);
  const hosted = isHosted(data);
  const [values, setValues] = useState({
    apiToken: "",
    accountId: info?.accountId || "",
    zoneId: info?.zoneId || "",
    exposure: info?.exposure || "ingress",
    address: info?.address || "",
  });
  const [zones, setZones] = useState([]);
  const [saving, setSaving] = useState(false);
  const [refreshing, setRefreshing] = useState(false);
  const [confirm, setConfirm] = useState("");
  const [editing, setEditing] = useState(false);

  const zoneDomain =
    info?.zoneName ||
    data?.platformConfig?.items?.[0]?.spec?.rootDomain ||
    zones.find((z) => z.id === (info?.zoneId || values.zoneId))?.name ||
    "";

  useEffect(() => {
    if (info?.accountId) setValues((prev) => ({ ...prev, accountId: info.accountId }));
    if (info?.zoneId) setValues((prev) => ({ ...prev, zoneId: info.zoneId }));
  }, [info?.accountId, info?.zoneId]);

  useEffect(() => {
    setValues((prev) => ({ ...prev, exposure: info?.exposure || "ingress", address: info?.address || "" }));
  }, [info?.exposure, info?.address]);

  useEffect(() => {
    if (info?.zones?.length) setZones(info.zones);
  }, [info?.zones]);

  useEffect(() => {
    if (!connected) setEditing(false);
  }, [connected]);

  const discover = async (token) => {
    const result = await action("/settings/cloudflare/discover", { apiToken: token });
    const nextZones = result.zones || [];
    const nextAccounts = result.accounts || [];
    setZones(nextZones);
    return resolveCloudflareSelection({
      accounts: nextAccounts,
      zones: nextZones,
      accountId: values.accountId,
      zoneId: values.zoneId,
    });
  };

  const submit = async (event) => {
    event.preventDefault();
    const token = values.apiToken.trim();
    if (!connected && !token) {
      alertUser("Paste your Cloudflare API token");
      return;
    }
    if (connected && !token && !editing) {
      return;
    }
    setSaving(true);
    try {
      let accountId = values.accountId;
      let zoneId = values.zoneId;
      let zonesForSave = zones;
      if (token) {
        const found = await discover(token);
        zonesForSave = found.zones || [];
        setZones(zonesForSave);
        ({ accountId, zoneId } = resolveCloudflareSelection({
          zones: zonesForSave,
          accountId: values.accountId || found.accountId,
          zoneId: values.zoneId || found.zoneId,
        }));
        if (!zoneId && found.zones.length > 1) {
          alertUser("Choose a DNS zone");
          setSaving(false);
          return;
        }
        if (!zoneId && found.zones.length === 0) {
          alertUser("No zones on this token (needs Zone read)");
          setSaving(false);
          return;
        }
      }
      if (!accountId || !zoneId) {
        alertUser("Account and zone are required");
        setSaving(false);
        return;
      }
      const zoneName =
        zonesForSave.find((z) => z.id === zoneId)?.name ||
        zones.find((z) => z.id === zoneId)?.name ||
        (zoneId === info?.zoneId ? info?.zoneName : "") ||
        "";
      if (!zoneName) {
        alertUser("DNS zone name is missing");
        setSaving(false);
        return;
      }
      const payload = { accountId, zoneId, zoneName };
      if (hosted) {
        payload.exposure = values.exposure;
        payload.address = values.exposure === TUNNEL ? "" : values.address.trim();
      }
      if (zonesForSave.length > 0) {
        payload.zonesJson = JSON.stringify(
          zonesForSave.map((zone) => ({ id: zone.id, name: zone.name })),
        );
      }
      if (token) payload.apiToken = token;
      else if (connected) payload.keepExisting = "true";
      await action("/settings/cloudflare/save", payload);
      reload();
      queryClient.invalidateQueries({ queryKey: ["cloudflare-settings"] });
      queryClient.invalidateQueries({ queryKey: ["dashboard", "bootstrap"] });
      setValues((prev) => ({ ...prev, apiToken: "" }));
      setEditing(false);
      alertUser(connected ? "Cloudflare updated" : "Cloudflare connected");
    } catch (error) {
      alertError(error.message);
    } finally {
      setSaving(false);
    }
  };

  const showZoneSelect = zones.length > 0;
  const connectionStatus = !connected ? "disconnected" : ready ? "connected" : "pending";

  const refreshConnection = async () => {
    setRefreshing(true);
    try {
      const result = await action("/settings/cloudflare/refresh", {});
      reload();
      queryClient.invalidateQueries({ queryKey: ["cloudflare-settings"] });
      queryClient.invalidateQueries({ queryKey: ["dashboard", "bootstrap"] });
      if (result?.warning) {
        alertUser(result.warning);
        return;
      }
      const count = result?.zones;
      alertUser(
        typeof count === "number" && count > 0
          ? `Updated, ${count} zone${count === 1 ? "" : "s"}`
          : "Cloudflare updated",
      );
    } catch (error) {
      alertError(error.message);
    } finally {
      setRefreshing(false);
    }
  };

  const readyLabel = hosted ? "Connected" : "Connected — tunnel active";
  const summaryItems = [{ label: "Status", value: ready ? readyLabel : "Pending — finishing setup" }];
  if (zoneDomain) {
    summaryItems.push({ label: "DNS zone", value: zoneDomain });
  }
  if (hosted) {
    const tunnel = info?.exposure === TUNNEL;
    summaryItems.push({ label: "Publish services with", value: tunnel ? "Cloudflare Tunnel" : "DNS records" });
    if (!tunnel) summaryItems.push({ label: "Server IP address", value: info?.address || info?.detectedAddress || "—" });
  }
  if (info?.zoneId) {
    summaryItems.push({ label: "Zone ID", value: info.zoneId });
  }
  if (info?.tunnelId && (!hosted || info.exposure === TUNNEL)) {
    summaryItems.push({ label: "Tunnel ID", value: info.tunnelId });
  }

  const cancelEditing = () => {
    setEditing(false);
    setValues({
      apiToken: "",
      accountId: info?.accountId || "",
      zoneId: info?.zoneId || "",
      exposure: info?.exposure || "ingress",
      address: info?.address || "",
    });
  };

  const setupForm = (
    <FormStack className="rw-rail-form rw-cf-form" onSubmit={submit}>
      <Field label="API token">
        <Input
          type="password"
          aria-label="API token"
          value={values.apiToken}
          onChange={(event) => setValues({ ...values, apiToken: event.target.value })}
          autoComplete="off"
          placeholder={connected && hosted ? "Leave empty to keep the current token" : "Paste token from Cloudflare"}
        />
      </Field>

      {!connected && (
        <div className="rw-form-actions rw-cf-form-lead">
          <Button type="button" variant="outline" component="a" href={CF_CREATE_TOKEN_URL} target="_blank" rel="noopener noreferrer">
            Open Cloudflare to create token
          </Button>
        </div>
      )}

      {showZoneSelect ? (
        <Field label="DNS zone">
          <Select
            required
            aria-label="DNS zone"
            value={values.zoneId}
            onChange={(event) => {
              const nextZoneId = event.target.value;
              const zone = zones.find((entry) => entry.id === nextZoneId);
              setValues({
                ...values,
                zoneId: nextZoneId,
                accountId: zoneAccountId(zone) || values.accountId,
              });
            }}
          >
            <option value="">Select zone</option>
            {zones.map((zone) => (
              <option key={zone.id} value={zone.id}>{zone.name}</option>
            ))}
          </Select>
        </Field>
      ) : connected && editing && values.zoneId ? (
        <Field label="DNS zone" description="Needs a new token to change.">
          <Input readOnly value={zoneDomain || shortId(values.zoneId)} />
        </Field>
      ) : null}

      {hosted ? (
        <>
          <Field label="Publish services with">
            <Select aria-label="Publish services with" value={values.exposure} onChange={(event) => setValues({ ...values, exposure: event.target.value })}>
              <option value="ingress">DNS records</option>
              <option value={TUNNEL}>Cloudflare Tunnel</option>
            </Select>
          </Field>
          {values.exposure === TUNNEL ? null : (
            <Field label="Server IP address">
              <Input
                aria-label="Server IP address"
                value={values.address}
                onChange={(event) => setValues({ ...values, address: event.target.value })}
                autoComplete="off"
                placeholder={info?.detectedAddress || "203.0.113.10"}
              />
            </Field>
          )}
          <p className="rw-settings-section-desc">Each service without a domain gets a public one in this zone.</p>
        </>
      ) : null}

      <SettingsFormActions>
        {connected && editing ? (
          <>
            <Button type="button" variant="outline" onClick={cancelEditing}>
              Cancel
            </Button>
            <Button type="submit" disabled={!canMutate(data) || saving || (!hosted && !values.apiToken.trim())}>
              {saving ? "Saving…" : "Save changes"}
            </Button>
          </>
        ) : (
          <Button type="submit" disabled={!canMutate(data) || saving}>
            {saving ? "Connecting…" : "Connect"}
          </Button>
        )}
      </SettingsFormActions>
    </FormStack>
  );

  return (
    <div className={inSheet ? "rw-settings-sheet-panel" : undefined}>
      {connected ? (
        <>
          <div className={`rw-cf-connected-banner is-${connectionStatus}`}>
            <span className={`rw-integration-status is-${connectionStatus}`}>
              {ready ? "Connected" : "Pending"}
            </span>
            {info?.message || !ready ? (
              <p className="rw-cf-connected-lead">{info?.message || (hosted ? "Creating the DNS records." : "Creating the tunnel and DNS records.")}</p>
            ) : null}
          </div>

          <SettingsPanel className="rw-cf-summary">
            <KeyValueTable items={summaryItems} />
          </SettingsPanel>

          {!editing ? (
            <div className="rw-cf-actions">
              <Button
                type="button"
                variant="outline"
                disabled={!canMutate(data) || refreshing}
                onClick={refreshConnection}
              >
                {refreshing ? "Refreshing…" : "Refresh zones"}
              </Button>
              <Button type="button" variant="outline" disabled={!canMutate(data)} onClick={() => setEditing(true)}>
                {hosted ? "Change" : "Update API token"}
              </Button>
              <Button
                type="button"
                variant="outline"
                component="a"
                href={CF_CREATE_TOKEN_URL}
                target="_blank"
                rel="noopener noreferrer"
              >
                Open Cloudflare dashboard
              </Button>
            </div>
          ) : (
            <div className="rw-cf-update-block">
              <h3 className="rw-settings-subtitle">{hosted ? "Change the connection" : "Update credentials"}</h3>
              {setupForm}
            </div>
          )}
        </>
      ) : (
        <>
          <p className="rw-cf-intro">
            Needs an API token (not the Global API Key) with Account → Cloudflare Tunnel → Edit, Zone → DNS → Edit and
            Zone → Zone → Read.
          </p>
          {setupForm}
        </>
      )}

      {connected && canMutate(data) && (
        <>
          <SettingsDivider />
          <SettingsPanel className="rw-cf-disconnect">
            <h3 className="rw-settings-subtitle">Disconnect Cloudflare</h3>
            <p className="rw-settings-section-desc">
              {hosted
                ? "Geass stops updating DNS and stops the tunnel. The DNS records and the tunnel stay in Cloudflare."
                : "Stops cloudflared and automatic DNS updates. Your Cloudflare account and tunnel are kept."}
            </p>
            <FormStack className="rw-rail-form rw-cf-disconnect-form">
              <Field label="Confirmation" description='Type "remove-cloudflare".'>
                <Input value={confirm} onChange={(event) => setConfirm(event.target.value)} autoComplete="off" placeholder="remove-cloudflare" />
              </Field>
              <SettingsFormActions>
                <Button
                  type="button"
                  variant="danger"
                  disabled={confirm !== "remove-cloudflare"}
                  onClick={() =>
                    action("/settings/cloudflare/clear")
                      .then(() => {
                        reload();
                        queryClient.invalidateQueries({ queryKey: ["cloudflare-settings"] });
                        queryClient.invalidateQueries({ queryKey: ["dashboard", "bootstrap"] });
                        setConfirm("");
                        setEditing(false);
                        alertUser("Cloudflare removed");
                      })
                      .catch((error) => alertError(error.message))
                  }
                >
                  Disconnect
                </Button>
              </SettingsFormActions>
            </FormStack>
          </SettingsPanel>
        </>
      )}
    </div>
  );
}
