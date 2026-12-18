import { useState } from "react";
import { Group, Stack, Text } from "@mantine/core";
import { useQuery } from "@tanstack/react-query";
import { action, api } from "@/lib/api";
import { alertError, notify } from "@/lib/notify";
import { exchangeKeyPair, open, parseRecoveryKey, recoveryKeyText, seal } from "@/lib/sealed";
import { Badge, Button, Muted } from "@/components/geass-ui";

const wait = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

function download(name, text) {
  const link = document.createElement("a");
  link.href = URL.createObjectURL(new Blob([text], { type: "text/plain" }));
  link.download = name;
  link.click();
  URL.revokeObjectURL(link.href);
}

export function SecretsKeySettings({ mutable }) {
  const key = useQuery({ queryKey: ["secrets-key"], queryFn: () => api("/api/secrets/key"), retry: false });
  const requests = useQuery({ queryKey: ["secrets-key-requests"], queryFn: () => api("/api/secrets/key-requests"), enabled: mutable, refetchInterval: 15000 });
  const [busy, setBusy] = useState("");

  if (key.isLoading) return <Muted size="sm" className="rw-settings-empty-inline">Loading…</Muted>;
  if (key.isError) return <Muted size="sm" className="rw-settings-empty-inline">{key.error.message}</Muted>;

  const getRecoveryKey = async () => {
    setBusy("recovery");
    try {
      const pair = await exchangeKeyPair();
      const { id } = await action("/secrets/recovery", { publicKey: pair.publicKey });
      for (let attempt = 0; attempt < 40; attempt += 1) {
        const answer = await api(`/api/secrets/recovery?id=${encodeURIComponent(id)}`);
        if (answer.sealedKey) {
          download(`geass-recovery-${key.data.fingerprint}.txt`, recoveryKeyText(await open(pair.privateKey, answer.sealedKey)));
          await key.refetch();
          return;
        }
        await wait(3000);
      }
      throw new Error("No server answered. Try again when a server is online.");
    } catch (error) {
      alertError(error.message);
    } finally {
      setBusy("");
    }
  };

  const restore = async (request, file) => {
    if (!file) return;
    setBusy(request.id);
    try {
      const sealedKey = await seal(request.publicKey, parseRecoveryKey(await file.text()));
      await action("/secrets/key-requests/answer", { id: request.id, sealedKey });
      notify(`Key sent to ${request.node}`, "success");
      await requests.refetch();
    } catch (error) {
      alertError(error.message);
    } finally {
      setBusy("");
    }
  };

  const waiting = requests.data?.requests || [];
  return (
    <Stack gap="md">
      <Group gap="xs">
        <Text size="sm">Key fingerprint</Text>
        <Badge>{key.data.fingerprint}</Badge>
      </Group>
      {mutable && !key.data.recoveryIssued && (
        <Group>
          <Button size="sm" onClick={getRecoveryKey} disabled={busy !== ""}>{busy === "recovery" ? "Waiting for a server…" : "Download recovery key"}</Button>
          <Muted size="sm">You can download it once. Keep it safe.</Muted>
        </Group>
      )}
      {mutable && key.data.recoveryIssued && <Muted size="sm">Recovery key downloaded.</Muted>}
      {mutable && waiting.map((request) => (
        <Group key={request.id} gap="sm">
          <Text size="sm">{request.node} waits for the key</Text>
          <Button size="sm" variant="outline" component="label" disabled={busy !== ""}>
            {busy === request.id ? "Sending…" : "Restore from recovery key"}
            <input type="file" accept=".txt" hidden onChange={(event) => restore(request, event.target.files?.[0])} />
          </Button>
        </Group>
      ))}
    </Stack>
  );
}
