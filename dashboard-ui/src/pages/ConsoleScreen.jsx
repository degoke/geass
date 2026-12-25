import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { Anchor, Center, Stack, Text, Title } from "@mantine/core";
import { Link } from "@tanstack/react-router";
import { Button, DetailTabsButtons } from "@/components/geass-ui";
import { GeassLogo } from "@/components/GeassLogo";
import { AddServerCommand } from "@/components/AddServerCommand";
import { CreateOnAws, PendingAwsServer } from "@/components/CreateOnAws";
import { OrganizationMenu } from "@/components/OrganizationMenu";
import { OrganizationPage } from "@/pages/OrganizationPage";
import { authApi, signOutOfConsole, switchOrganization } from "@/lib/console";
import { alertError } from "@/lib/notify";

/** The console before the organization has a running cluster: the first server, or the choice of an organization. */
export function ConsoleScreen({ info, mode, pending, setPending }) {
  let content;
  if (!info.organization) content = <ChooseOrganization />;
  else if (mode === "organization") content = <OrganizationPage info={info} />;
  else if (info.cluster === "paused") content = <Paused />;
  else content = <FirstServer info={info} pending={pending} setPending={setPending} />;
  return (
    <div className="rw-shell">
      <header className="rw-top is-console">
        <Link to="/" className="rw-top-brand" aria-label="Geass home">
          <GeassLogo height={24} width={91} />
        </Link>
        {info.organization ? <OrganizationMenu info={info} /> : null}
        <div className="rw-top-end">
          <button type="button" className="rw-top-signout" onClick={signOutOfConsole}>Sign out</button>
        </div>
      </header>
      <main className="rw-main">{content}</main>
    </div>
  );
}

function Paused() {
  return (
    <Center py={64} px="md">
      <Stack align="center" gap="md" maw={760} w="100%">
        <Title order={2}>This organization is paused</Title>
        <Text size="sm" c="dimmed">Your apps keep running. To resume, email <Anchor href="mailto:support@rungeass.com">support@rungeass.com</Anchor>.</Text>
      </Stack>
    </Center>
  );
}

function FirstServer({ info, pending, setPending }) {
  const [way, setWay] = useState("command");
  if (pending) {
    return (
      <Center py={64} px="md">
        <Stack align="center" gap="md" maw={760} w="100%">
          <Title order={2}>Creating your server on AWS</Title>
          <PendingAwsServer pending={pending} cluster={info.cluster} onDone={() => setPending(null)} onCancel={() => setPending(null)} />
        </Stack>
      </Center>
    );
  }
  return (
    <Center py={64} px="md">
      <Stack align="center" gap="md" maw={760} w="100%">
        <Title order={2}>{info.cluster === "starting" ? "Your cluster is starting" : "Add your first server"}</Title>
        {info.canConnect ? (
          <DetailTabsButtons value={way} onChange={setWay} tabs={[{ id: "command", label: "Run a command" }, { id: "aws", label: "Create on AWS" }]} />
        ) : null}
        {way === "aws" && info.canConnect ? <CreateOnAws onStart={setPending} /> : (
          <>
            <Text size="sm" c="dimmed">Ubuntu 22.04 or later, with ports 80 and 443 open.</Text>
            <AddServerCommand canConnect={info.canConnect} centered />
          </>
        )}
      </Stack>
    </Center>
  );
}

function ChooseOrganization() {
  const { data } = useQuery({ queryKey: ["console", "organizations"], queryFn: () => authApi("/organization/list") });
  const organizations = data || [];
  const choose = (id) => switchOrganization(id).catch((error) => alertError(error.message));
  return (
    <Center py={64} px="md">
      <Stack gap="sm" w={320} maw="100%">
        <Title order={2} ta="center">Choose an organization</Title>
        {organizations.map((org) => <Button key={org.id} variant="outline" fullWidth onClick={() => choose(org.id)}>{org.name}</Button>)}
        <Button fullWidth onClick={() => window.location.assign("/auth/new-organization")}>New organization</Button>
      </Stack>
    </Center>
  );
}
