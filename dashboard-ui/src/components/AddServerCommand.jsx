import { useState } from "react";
import { Code, Stack, Text } from "@mantine/core";
import { Button } from "@/components/geass-ui";
import { joinCommand } from "@/lib/console";
import { alertError } from "@/lib/notify";

/** The command that joins a server to the organization's cluster. */
export function AddServerCommand({ canConnect }) {
  const [command, setCommand] = useState("");
  const [busy, setBusy] = useState(false);
  if (!canConnect) return <Text size="sm">An owner or admin adds servers.</Text>;
  const show = () => {
    setBusy(true);
    joinCommand()
      .then(setCommand)
      .catch((error) => alertError(error.message))
      .finally(() => setBusy(false));
  };
  if (!command) return <Button onClick={show} loading={busy}>Show the command</Button>;
  return (
    <Stack gap="xs" maw={720} w="100%">
      <Text size="sm">Run this on the server as root. It works once, for one hour.</Text>
      <Code block>{command}</Code>
    </Stack>
  );
}
