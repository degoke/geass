import { useState } from "react";
import { Group, Modal, Stack, Text } from "@mantine/core";
import { action } from "@/lib/api";
import { CPU_LIMITS, limitOptions, MEMORY_LIMITS } from "@/lib/customers";
import { alertError, notify } from "@/lib/notify";
import { Button, Field, Select } from "@/components/geass-ui";
import { SettingsFormActions } from "@/layout/SettingsShell";

function useChange(customer, refetch) {
  const [busy, setBusy] = useState("");
  const change = async (name, values, done) => {
    setBusy(name);
    try {
      await action(`/customers/${customer.controlPlane}/${name}`, values);
      await refetch();
      notify(done, "success");
      return true;
    } catch (error) {
      alertError(error.message);
      return false;
    } finally {
      setBusy("");
    }
  };
  return [busy, change];
}

function LimitSelect({ label, value, options, onChange }) {
  return (
    <Field label={label}>
      <Select aria-label={label} value={value} onChange={(event) => onChange(event.currentTarget.value)}>
        {options.map((option) => <option key={option.value} value={option.value}>{option.label}</option>)}
      </Select>
    </Field>
  );
}

export function CustomerLimits({ customer, refetch }) {
  const savedCPU = `${customer.cpuLimitMillis}m`;
  const savedMemory = String(customer.memoryLimitBytes);
  const [cpu, setCPU] = useState(savedCPU);
  const [memory, setMemory] = useState(savedMemory);
  const [busy, change] = useChange(customer, refetch);
  const save = (event) => {
    event.preventDefault();
    change("limits", { cpu, memory }, "Limits saved");
  };
  return (
    <form className="rw-limits-form" onSubmit={save}>
      <Stack gap="sm">
        <Text fw={600} size="sm">Limits on this server</Text>
        <Group grow gap="sm">
          <LimitSelect label="Memory" value={memory} options={limitOptions(MEMORY_LIMITS, savedMemory)} onChange={setMemory} />
          <LimitSelect label="CPU" value={cpu} options={limitOptions(CPU_LIMITS, savedCPU)} onChange={setCPU} />
        </Group>
        {customer.status === "paused" ? null : <Text size="xs" c="dimmed">A change restarts the control plane. Apps keep running.</Text>}
        <SettingsFormActions>
          <Button type="submit" loading={Boolean(busy)} disabled={cpu === savedCPU && memory === savedMemory}>Save limits</Button>
        </SettingsFormActions>
      </Stack>
    </form>
  );
}

export function CustomerPause({ customer, refetch }) {
  const [confirming, setConfirming] = useState(false);
  const [busy, change] = useChange(customer, refetch);
  if (customer.status === "paused") {
    return <Button loading={Boolean(busy)} onClick={() => change("resume", {}, `${customer.name} is starting`)}>Resume customer</Button>;
  }
  const pause = async () => {
    if (await change("pause", {}, `${customer.name} is paused`)) setConfirming(false);
  };
  return (
    <>
      <Button variant="danger" onClick={() => setConfirming(true)}>Pause customer</Button>
      <Modal opened={confirming} onClose={() => { if (!busy) setConfirming(false); }} title={`Pause ${customer.name}?`} centered classNames={{ content: "rw-danger-modal" }}>
        <Stack gap="md">
          <Text size="sm">
            Their apps keep running. Deploys, the dashboard, and scheduled backups stop, and a server that restarts does not start its apps again.
          </Text>
          <Group justify="flex-end" gap="sm">
            <Button variant="outline" disabled={Boolean(busy)} onClick={() => setConfirming(false)}>Cancel</Button>
            <Button variant="danger" loading={Boolean(busy)} onClick={pause}>Pause</Button>
          </Group>
        </Stack>
      </Modal>
    </>
  );
}
