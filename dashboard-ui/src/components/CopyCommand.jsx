import { useState } from "react";
import { Check, Copy } from "lucide-react";
import { Button } from "@/components/geass-ui";
import { copyToClipboard } from "@/lib/clipboard";
import { alertError } from "@/lib/notify";

/** A command to run on a server, with a button that copies it. */
export function CopyCommand({ command }) {
  const [copied, setCopied] = useState(false);
  return (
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
  );
}
