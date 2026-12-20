import { useQuery } from "@tanstack/react-query";
import { Center, Stack, Text, Title } from "@mantine/core";
import { Link } from "@tanstack/react-router";
import { Button } from "@/components/geass-ui";
import { GeassLogo } from "@/components/GeassLogo";
import { AddServerCommand } from "@/components/AddServerCommand";
import { OrganizationMenu } from "@/components/OrganizationMenu";
import { OrganizationPage } from "@/pages/OrganizationPage";
import { authApi, signOutOfConsole, switchOrganization } from "@/lib/console";
import { alertError } from "@/lib/notify";

/** The console before the organization has a running cluster: the first server, or the choice of an organization. */
export function ConsoleScreen({ info, mode }) {
  let content;
  if (!info.organization) content = <ChooseOrganization />;
  else if (mode === "organization") content = <OrganizationPage info={info} />;
  else content = <FirstServer info={info} />;
  return (
    <div className="rw-shell">
      <header className="rw-top">
        <Link to="/" className="rw-top-brand" aria-label="Geass home">
          <GeassLogo height={24} width={91} />
        </Link>
        {info.organization ? <OrganizationMenu info={info} /> : null}
        <div className="rw-top-end">
          <Button size="sm" variant="outline" onClick={signOutOfConsole}>Sign out</Button>
        </div>
      </header>
      <main className="rw-main">{content}</main>
    </div>
  );
}

function FirstServer({ info }) {
  return (
    <Center py={64} px="md">
      <Stack align="center" gap="md" maw={760} w="100%">
        <Title order={2}>{info.cluster === "starting" ? "Your cluster is starting" : "Add your first server"}</Title>
        <Text size="sm" c="dimmed">Ubuntu 22.04 or later, with ports 80 and 443 open.</Text>
        <AddServerCommand canConnect={info.canConnect} />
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
      <Stack align="center" gap="sm">
        <Title order={2}>Choose an organization</Title>
        {organizations.map((org) => <Button key={org.id} variant="outline" onClick={() => choose(org.id)}>{org.name}</Button>)}
        <Button onClick={() => window.location.assign("/auth/new-organization")}>New organization</Button>
      </Stack>
    </Center>
  );
}
