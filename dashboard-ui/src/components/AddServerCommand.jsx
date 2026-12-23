import { useState } from "react";
import { Stack, Text } from "@mantine/core";
import { CopyCommand } from "@/components/CopyCommand";
import { Button } from "@/components/geass-ui";
import { joinCommand } from "@/lib/console";
import { alertError } from "@/lib/notify";

/** The command that joins a server to the organization's cluster. centered puts the button and text in the middle. */
export function AddServerCommand({ canConnect, centered = false }) {
  const [command, setCommand] = useState("");
  const [busy, setBusy] = useState(false);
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
      <CopyCommand command={command} />
    </Stack>
  );
}
