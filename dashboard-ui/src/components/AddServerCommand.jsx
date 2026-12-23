import { useState } from "react";
import { Stack, Text } from "@mantine/core";
import { Check, Copy } from "lucide-react";
import { Button } from "@/components/geass-ui";
import { copyToClipboard } from "@/lib/clipboard";
import { joinCommand } from "@/lib/console";
import { alertError } from "@/lib/notify";

/** The command that joins a server to the organization's cluster. centered puts the button and text in the middle. */
export function AddServerCommand({ canConnect, centered = false }) {
  const [command, setCommand] = useState("");
  const [busy, setBusy] = useState(false);
  const [copied, setCopied] = useState(false);
  if (!canConnect) return <Text size="sm" ta={centered ? "center" : undefined}>An owner or admin adds servers.</Text>;
  const show = () => {
    setBusy(true);
    joinCommand()
      .then(setCommand)
      .catch((error) => alertError(error.message))
      .finally(() => setBusy(false));
  };
  if (!command) return <Button onClick={show} loading={busy} style={centered ? { alignSelf: "center" } : undefined}>Show the command</Button>;
  return (
    <Stack gap="xs" maw={720} w="100%">
      <Text size="sm" ta={centered ? "center" : undefined}>Run this on the server as root. It works once, for one hour.</Text>
      <div className="rw-webhook-secret">
        <code>{command}</code>
        <Button
          size="sm"
          variant="outline"
          leftSection={copied ? <Check size={14} /> : <Copy size={14} />}
          style={{ alignSelf: "center" }}
          onClick={() => copyToClipboard(command).then(() => setCopied(true), () => alertError("Could not copy the command. Select it, and copy it yourself."))}
        >
          {copied ? "Copied" : "Copy"}
        </Button>
      </div>
    </Stack>
  );
}
