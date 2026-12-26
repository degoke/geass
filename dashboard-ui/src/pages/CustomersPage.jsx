import { useState } from "react";
import { Anchor, Group, Stack, Text } from "@mantine/core";
import { useQuery } from "@tanstack/react-query";
import { api } from "@/lib/api";
import { formatDateTime, formatWhen } from "@/lib/backups";
import { relativeTime } from "@/lib/compute";
import { CUSTOMER_FILTERS, CUSTOMER_STATUS, filterCustomers, missingText, needsAttention } from "@/lib/customers";
import { formatBytes } from "@/lib/usage";
import { CustomerLimits, CustomerPause } from "@/components/CustomerControls";
import { Badge, DataTable, Input, KeyValueTable, Muted, Select } from "@/components/geass-ui";
import { SettingsAlert, SettingsSheet } from "@/layout/SettingsShell";

const NONE = "—";

function CustomerStatus({ status }) {
  const { label, tone } = CUSTOMER_STATUS[status] || { label: status };
  return tone === "success" ? <Text size="sm">{label}</Text> : <Badge tone={tone}>{label}</Badge>;
}

function Tile({ label, value }) {
  return (
    <div className="rw-usage-tile">
      <span className="rw-usage-tile-label">{label}</span>
      <strong>{value}</strong>
    </div>
  );
}

function lastBackup(customer, format) {
  if (customer.backupsOn === false) return "Off";
  return customer.lastBackupAt ? format(customer.lastBackupAt) : NONE;
}

const bytes = (value) => (value === undefined ? NONE : formatBytes(value));

function CustomerDetails({ customer, refetch }) {
  const owner = [customer.ownerName, customer.ownerEmail].filter(Boolean).join(", ");
  const connected = customer.controlPlane ? [
    { label: "Servers", value: customer.servers ?? NONE },
    { label: "Geass version", value: customer.version || NONE },
    { label: "Memory on this server", value: bytes(customer.memoryBytes) },
    { label: "Disk on this server", value: customer.diskLimitBytes ? `${bytes(customer.diskUsedBytes)} of ${bytes(customer.diskLimitBytes)}` : NONE },
    { label: "Last backup", value: lastBackup(customer, formatWhen) },
    { label: "Control plane", value: customer.controlPlane },
  ] : [];
  return (
    <Stack gap="md">
      <div><CustomerStatus status={customer.status} /></div>
      {customer.alerts.map((alert) => (
        <SettingsAlert key={`${alert.since}-${alert.summary}`} tone={alert.severity === "critical" ? "danger" : "warning"}>
          {alert.summary} {relativeTime(alert.since)}
        </SettingsAlert>
      ))}
      <KeyValueTable
        items={[
          { label: "Owner", value: owner || NONE },
          { label: "Signed up", value: formatDateTime(customer.signedUpAt) || NONE },
          { label: "People", value: customer.people || NONE },
          ...(customer.pausedAt ? [{ label: "Paused", value: formatWhen(customer.pausedAt) }] : []),
          ...connected,
        ]}
      />
      {customer.controlPlane ? (
        <>
          <CustomerLimits key={`${customer.cpuLimitMillis}/${customer.memoryLimitBytes}`} customer={customer} refetch={refetch} />
          <CustomerPause customer={customer} refetch={refetch} />
        </>
      ) : null}
    </Stack>
  );
}

export function CustomersPage() {
  const [search, setSearch] = useState("");
  const [status, setStatus] = useState("");
  const [openID, setOpenID] = useState("");
  const customers = useQuery({ queryKey: ["customers"], queryFn: () => api("/api/customers"), refetchInterval: 30000 });
  const report = customers.data;
  const items = report?.items || [];
  const measured = report && !report.missing.includes("metrics");
  const open = items.find((item) => item.id === openID);

  const columns = [
    {
      key: "name",
      label: "Customer",
      render: (row) => (
        <div>
          <Anchor component="button" type="button" size="sm" fw={500} c="inherit" onClick={() => setOpenID(row.id)}>{row.name}</Anchor>
          {row.ownerEmail ? <Muted size="xs">{row.ownerEmail}</Muted> : null}
        </div>
      ),
    },
    { key: "status", label: "Status", render: (row) => <CustomerStatus status={row.status} /> },
    { key: "servers", label: "Servers", render: (row) => row.servers ?? NONE },
    { key: "memory", label: "Memory", render: (row) => bytes(row.memoryBytes) },
    { key: "backup", label: "Last backup", render: (row) => lastBackup(row, relativeTime) },
  ];

  return (
    <div className="rw-usage-page">
      <div className="rw-usage-head"><h1>Customers</h1></div>
      {customers.isError ? <SettingsAlert>{customers.error.message}</SettingsAlert> : null}
      {customers.isPending ? <Muted>Loading customers…</Muted> : null}
      {report?.missing.length ? <SettingsAlert tone="warning">{missingText(report.missing)}</SettingsAlert> : null}
      {(report?.alerts || []).map((alert) => (
        <SettingsAlert key={`${alert.since}-${alert.summary}`} tone={alert.severity === "critical" ? "danger" : "warning"}>{alert.summary}</SettingsAlert>
      ))}
      {report ? (
        <>
          <div className="rw-usage-tiles">
            <Tile label="Customers" value={items.length} />
            <Tile label="Connected" value={measured ? items.filter((item) => item.servers > 0).length : NONE} />
            <Tile label="Need attention" value={items.filter(needsAttention).length} />
            <Tile
              label="Memory free"
              value={report.memoryTotalBytes ? `${formatBytes(report.memoryAvailableBytes)} of ${formatBytes(report.memoryTotalBytes)}` : NONE}
            />
          </div>
          <section className="rw-usage-section">
            <Group gap="sm">
              <Input type="search" aria-label="Search customers" placeholder="Search by name or email" value={search} w={280} onChange={(event) => setSearch(event.currentTarget.value)} />
              <Select aria-label="Status" value={status} w={180} onChange={(event) => setStatus(event.currentTarget.value)}>
                {CUSTOMER_FILTERS.map((option) => <option key={option.value} value={option.value}>{option.label}</option>)}
              </Select>
            </Group>
            <DataTable
              columns={columns}
              rows={filterCustomers(items, { search, status })}
              getRowKey={(row) => row.id}
              onRowClick={(row) => setOpenID(row.id)}
              empty={<Text size="sm" c="dimmed">{items.length ? "No customer matches." : "No customers yet."}</Text>}
            />
          </section>
        </>
      ) : null}
      <SettingsSheet opened={Boolean(open)} onClose={() => setOpenID("")} title={open?.name}>
        {open ? <CustomerDetails key={open.id} customer={open} refetch={customers.refetch} /> : null}
      </SettingsSheet>
    </div>
  );
}
