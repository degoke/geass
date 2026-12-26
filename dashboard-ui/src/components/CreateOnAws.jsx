import { useEffect, useRef, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { Code, Group, Loader, Stack, Text } from "@mantine/core";
import { ExternalLink } from "lucide-react";
import { Button, Field, Input, Select } from "@/components/geass-ui";
import { action } from "@/lib/api";
import { awsCheck, awsSetup, savePendingServer, startCluster } from "@/lib/console";

const SIZES = [
  ["t3.small", "t3.small: 2 vCPU, 2 GiB"],
  ["t3.medium", "t3.medium: 2 vCPU, 4 GiB"],
  ["t3.large", "t3.large: 2 vCPU, 8 GiB"],
  ["t3.xlarge", "t3.xlarge: 4 vCPU, 16 GiB"],
];

const CAPE_TOWN = "Geass turns on the Africa (Cape Town) Region in your AWS account.";

// A Local Zone is a zone of its parent region in another city. It sells fewer sizes.
const PLACES = [
  { id: "us-east-1", label: "US East (N. Virginia)" },
  { id: "us-east-2", label: "US East (Ohio)" },
  { id: "us-west-2", label: "US West (Oregon)" },
  { id: "ca-central-1", label: "Canada (Central)" },
  { id: "eu-west-1", label: "Europe (Ireland)" },
  { id: "eu-west-2", label: "Europe (London)" },
  { id: "eu-central-1", label: "Europe (Frankfurt)" },
  { id: "eu-north-1", label: "Europe (Stockholm)" },
  { id: "ap-south-1", label: "Asia Pacific (Mumbai)" },
  { id: "ap-southeast-1", label: "Asia Pacific (Singapore)" },
  { id: "ap-northeast-1", label: "Asia Pacific (Tokyo)" },
  { id: "ap-southeast-2", label: "Asia Pacific (Sydney)" },
  { id: "sa-east-1", label: "South America (São Paulo)" },
  { id: "af-south-1", label: "Africa (Cape Town)", note: CAPE_TOWN },
  {
    id: "af-south-1-los-1a", label: "Africa (Lagos), Local Zone", region: "af-south-1", zone: "af-south-1-los-1a", note: CAPE_TOWN,
    sizes: [
      ["t3.medium", "t3.medium: 2 vCPU, 4 GiB"],
      ["t3.xlarge", "t3.xlarge: 4 vCPU, 16 GiB"],
      ["m5.xlarge", "m5.xlarge: 4 vCPU, 16 GiB"],
      ["c5.2xlarge", "c5.2xlarge: 8 vCPU, 16 GiB"],
    ],
  },
];

const DEFAULT_PLACE = "af-south-1-los-1a";

const regionName = (region) => PLACES.find((p) => p.id === region)?.label || region;

function Failure({ error }) {
  if (!error) return null;
  return (
    <Text size="sm" c="red.4" ta="center">
      {error.message}
      {error.link ? <>{" "}<a href={error.link} target="_blank" rel="noreferrer">Open AWS Regions</a></> : null}
    </Text>
  );
}

const ROLE_ARN = /^arn:aws:iam::\d{12}:role\/[\w+=,.@/-]+$/;

/** Connects the organization's AWS account with a role, and asks Geass to create the first server there. */
export function CreateOnAws({ onStart }) {
  const setup = useQuery({ queryKey: ["console", "aws"], queryFn: awsSetup, staleTime: Infinity, retry: false });
  const [roleArn, setRoleArn] = useState("");
  const [placeId, setPlaceId] = useState(DEFAULT_PLACE);
  const [size, setSize] = useState("t3.medium");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState(null);

  if (setup.isPending) return <Loader color="signal" type="dots" />;
  if (setup.isError) return <Text size="sm" c="red.4" ta="center">{setup.error.message}</Text>;
  if (!setup.data.configured) return <Text size="sm" ta="center">Geass cannot create servers on AWS yet.</Text>;
  const { launchURL, accountId, externalId } = setup.data;
  const place = PLACES.find((p) => p.id === placeId);
  const sizes = place.sizes || SIZES;
  const choosePlace = (id) => {
    setPlaceId(id);
    const next = PLACES.find((p) => p.id === id).sizes || SIZES;
    if (!next.some(([value]) => value === size)) setSize(next[0][0]);
  };

  const submit = async (event) => {
    event.preventDefault();
    const arn = roleArn.trim();
    if (!ROLE_ARN.test(arn)) {
      setError({ message: "Paste the RoleArn value from the outputs of the geass stack." });
      return;
    }
    setError(null);
    setBusy(true);
    try {
      const region = place.region || place.id;
      const checked = await awsCheck(arn, region);
      await startCluster();
      const pending = { roleArn: arn, region, size, stage: checked?.region === "enabling" ? "region" : "connection" };
      if (place.zone) pending.zone = place.zone;
      savePendingServer(pending);
      onStart(pending);
    } catch (failure) {
      setError(failure);
      setBusy(false);
    }
  };

  return (
    <Stack gap="md" maw={520} w="100%">
      <Stack gap="xs">
        <Text size="sm" fw={500}>1. Make the Geass role in your AWS account</Text>
        {launchURL ? (
          <Button component="a" href={launchURL} target="_blank" rel="noopener noreferrer" variant="outline" fullWidth leftSection={<ExternalLink size={14} />}>
            Launch stack
          </Button>
        ) : (
          <>
            <Button component="a" href="/auth/aws/geass-role.yaml" download="geass-role.yaml" variant="outline" fullWidth>Download the template</Button>
            <Group gap="xs"><Text size="sm" c="dimmed">GeassAccountId</Text><Code>{accountId}</Code></Group>
            <Group gap="xs"><Text size="sm" c="dimmed">ExternalId</Text><Code>{externalId}</Code></Group>
          </>
        )}
      </Stack>
      <form onSubmit={submit}>
        <Stack gap="sm">
          <Text size="sm" fw={500}>2. Create the server</Text>
          <Field label="Role ARN">
            <Input
              value={roleArn}
              onChange={(event) => setRoleArn(event.currentTarget.value)}
              placeholder="arn:aws:iam::123456789012:role/geass-GeassRole-…"
              aria-label="Role ARN"
              autoComplete="off"
              spellCheck={false}
            />
          </Field>
          <Field label="Region" description={place.note}>
            <Select value={placeId} onChange={(event) => choosePlace(event.currentTarget.value)} aria-label="Region">
              {PLACES.map((p) => <option key={p.id} value={p.id}>{p.label}</option>)}
            </Select>
          </Field>
          <Field label="Size">
            <Select value={size} onChange={(event) => setSize(event.currentTarget.value)} aria-label="Size">
              {sizes.map(([id, label]) => <option key={id} value={id}>{label}</option>)}
            </Select>
          </Field>
          <Failure error={error} />
          <Button type="submit" loading={busy} fullWidth>Create server</Button>
        </Stack>
      </form>
    </Stack>
  );
}

const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

/** Creates the AWS connection and the server once the cluster runs. */
export function PendingAwsServer({ pending, cluster, onDone, onCancel }) {
  const [error, setError] = useState(null);
  const [attempt, setAttempt] = useState(0);
  const [stage, setStage] = useState(pending.stage);
  const running = useRef(false);
  const cancelled = useRef(false);

  useEffect(() => {
    if (cluster !== "ready" || running.current) return;
    running.current = true;
    let current = { ...pending, stage };
    (async () => {
      // Turning on a Region takes a few minutes, and sometimes hours.
      while (current.stage === "region" && !cancelled.current) {
        try {
          const checked = await awsCheck(current.roleArn, current.region);
          if (checked?.region !== "enabling") {
            current = { ...current, stage: "connection" };
            savePendingServer(current);
            setStage(current.stage);
            break;
          }
        } catch (failure) {
          if (failure.status && failure.status < 500) {
            setError(failure);
            running.current = false;
            return;
          }
        }
        await sleep(15000);
      }
      for (let tries = 0; !cancelled.current; tries += 1) {
        try {
          if (current.stage === "connection") {
            await action("/cloud-connections/create", {
              name: "aws", provider: "AWS", purposes: "Compute", roleArn: current.roleArn, region: current.region,
            }).catch((failure) => {
              if (!/already exists/.test(failure.message)) throw failure;
            });
            current = { ...current, stage: "server" };
            savePendingServer(current);
            setStage(current.stage);
          }
          const server = { source: "cloud", connection: "aws", size: current.size, region: current.region, storage: "Allow" };
          if (current.zone) server.settings = JSON.stringify({ zone: current.zone });
          await action("/servers/create", server);
          savePendingServer(null);
          onDone();
          return;
        } catch (failure) {
          // The dashboard starts a moment after the cluster, so its first answers can be errors from the console.
          if ((failure.status && failure.status < 500) || tries >= 36) {
            setError(failure);
            running.current = false;
            return;
          }
          await sleep(5000);
        }
      }
    })();
  }, [cluster, pending, stage, attempt, onDone]);

  return (
    <Stack align="center" gap="md">
      {error ? (
        <>
          <Failure error={error} />
          <Group>
            <Button onClick={() => { setError(null); setAttempt((n) => n + 1); }}>Try again</Button>
            <Button variant="outline" onClick={() => { cancelled.current = true; savePendingServer(null); onCancel(); }}>Start over</Button>
          </Group>
        </>
      ) : (
        <>
          <Loader color="signal" type="dots" />
          <Text size="sm" c="dimmed" ta="center">
            {cluster !== "ready" ? "Starting your cluster"
              : stage === "region" ? `Turning on ${regionName(pending.region)} in your AWS account. This can take a few minutes.`
                : `Creating a ${pending.size} server in ${pending.zone || pending.region}`}
          </Text>
        </>
      )}
    </Stack>
  );
}
