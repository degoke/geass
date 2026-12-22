import { useEffect, useState } from "react";
import { Modal, Stack, Text } from "@mantine/core";
import { action } from "@/lib/api";
import { alertUser, alertError } from "@/lib/notify";
import { parseTagList, platformRegions, platformTags } from "@/lib/placement";
import { Badge, Button, Field, Input, Muted, Switch } from "@/components/geass-ui";

/**
 * Edits where a node sits (its region and zone) and what it is for (its tags). A reserved tag keeps
 * every workload that does not ask for it off the node, so the node is dedicated to the work that does.
 * Running workloads are never moved; a workload that restarts only returns to nodes that match.
 */
export function NodePlacementDialog({ node, data, reload, onClose }) {
  const [region, setRegion] = useState("");
  const [zone, setZone] = useState("");
  const [tagText, setTagText] = useState("");
  const [reserved, setReserved] = useState([]);
  const [compliance, setCompliance] = useState([]);
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    setRegion(node?.region || "");
    setZone(node?.zone || "");
    setTagText((node?.tags || []).map((tag) => tag.name).join(", "));
    setReserved((node?.tags || []).filter((tag) => tag.reserved && !tag.compliance).map((tag) => tag.name));
    setCompliance((node?.tags || []).filter((tag) => tag.compliance).map((tag) => tag.name));
  }, [node]);

  const tags = parseTagList(tagText);
  const knownRegions = platformRegions(data).map((entry) => entry.name);
  const knownTags = platformTags(data).map((entry) => entry.name).filter((name) => !tags.includes(name));

  const toggleReserved = (name, on) => {
    setReserved((current) => (on ? [...current.filter((tag) => tag !== name), name] : current.filter((tag) => tag !== name)));
  };

  const toggleCompliance = (name, on) => {
    setCompliance((current) => (on ? [...current.filter((tag) => tag !== name), name] : current.filter((tag) => tag !== name)));
  };

  const submit = async (event) => {
    event.preventDefault();
    setBusy(true);
    try {
      const result = await action(`/nodes/${node.name}/placement`, {
        region: region.trim(),
        zone: zone.trim(),
        tags: tags.join(","),
        reserved: reserved.filter((name) => tags.includes(name)).join(","),
        compliance: compliance.filter((name) => tags.includes(name)).join(","),
      });
      await reload?.();
      (result?.warnings || []).forEach((warning) => alertUser(warning));
      alertUser("Node updated");
      onClose();
    } catch (error) {
      alertError(error.message);
    } finally {
      setBusy(false);
    }
  };

  return (
    <Modal opened={Boolean(node)} onClose={() => { if (!busy) onClose(); }} title={node ? `Edit ${node.name}` : ""} centered>
      {node ? (
        <form onSubmit={submit}>
          <Stack gap="sm">
            <Field label={<>Region <Badge tone="warning">Experimental</Badge></>} description="Projects pinned to a region only run on nodes in it.">
              <Input
                value={region}
                onChange={(event) => setRegion(event.currentTarget.value)}
                list="geass-known-regions"
                placeholder="us"
                aria-label="Region"
              />
              <datalist id="geass-known-regions">
                {knownRegions.map((name) => <option key={name} value={name} />)}
              </datalist>
            </Field>
            <Field label="Site">
              <Input value={zone} onChange={(event) => setZone(event.currentTarget.value)} placeholder="aws-us-east-1" aria-label="Site" />
            </Field>
            <Field label="Tags" description="Separate with commas.">
              <Input value={tagText} onChange={(event) => setTagText(event.currentTarget.value)} placeholder="storage, compute" aria-label="Tags" />
            </Field>
            {knownTags.length ? <Muted size="xs">Tags in use elsewhere: {knownTags.join(", ")}</Muted> : null}
            {tags.length ? (
              <>
              <Stack gap={6}>
                <Text size="sm" fw={500}>Reserve for a tag</Text>
                <Muted size="xs">
                  Reserved nodes run only workloads that ask for the tag.
                </Muted>
                {tags.map((name) => (
                  <Switch
                    key={name}
                    label={`Reserve this node for ${name}`}
                    checked={reserved.includes(name) || compliance.includes(name)}
                    disabled={compliance.includes(name)}
                    onChange={(event) => toggleReserved(name, event.currentTarget.checked)}
                  />
                ))}
              </Stack>
              <Stack gap={6}>
                <Text size="sm" fw={500}>Compliance tags</Text>
                <Muted size="xs">
                  Compliance tags are always reserved. Projects that require one run only on nodes that carry it.
                </Muted>
                {tags.map((name) => (
                  <Switch
                    key={name}
                    label={`${name} is a compliance tag`}
                    checked={compliance.includes(name)}
                    onChange={(event) => toggleCompliance(name, event.currentTarget.checked)}
                  />
                ))}
              </Stack>
              </>
            ) : null}
            <Muted size="xs">
              Running workloads are not moved.
            </Muted>
            <Button type="submit" loading={busy}>Save</Button>
          </Stack>
        </form>
      ) : null}
    </Modal>
  );
}
