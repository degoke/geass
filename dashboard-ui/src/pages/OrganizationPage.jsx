import { useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Code, Group, NativeSelect, Stack, Text, TextInput } from "@mantine/core";
import { Button, DataTable, PageSection } from "@/components/geass-ui";
import { copyToClipboard } from "@/lib/clipboard";
import { authApi, deleteOrganization } from "@/lib/console";
import { alertError, notify } from "@/lib/notify";

const ROLES = [
  { value: "member", label: "Member: reads" },
  { value: "admin", label: "Admin: changes everything" },
  { value: "owner", label: "Owner: also changes owners" },
];

/** The organization's people, roles, and invitations, kept by Better Auth's organization plugin. */
export function OrganizationPage({ info }) {
  const queryClient = useQueryClient();
  const query = useQuery({
    queryKey: ["console", "organization", info.organization],
    queryFn: async () => {
      const [session, full] = await Promise.all([authApi("/get-session"), authApi("/organization/get-full-organization")]);
      return { session, full };
    },
  });
  const [email, setEmail] = useState("");
  const [role, setRole] = useState("member");
  const [busy, setBusy] = useState(false);
  const [confirmName, setConfirmName] = useState("");
  const [uninstall, setUninstall] = useState("");
  if (uninstall) {
    return (
      <Stack gap="lg" p="md" maw={880}>
        <PageSection title="Organization deleted">
          <Text size="sm">Run this on each server to remove Geass from it.</Text>
          <Code block>{uninstall}</Code>
          <Group><Button onClick={() => window.location.assign("/")}>Continue</Button></Group>
        </PageSection>
      </Stack>
    );
  }
  if (!query.data?.full) return query.isPending ? null : <Text size="sm">Could not load the organization.</Text>;
  const { session, full } = query.data;
  const me = full.members.find((member) => member.userId === session.user.id);
  const manage = me?.role === "owner" || me?.role === "admin";
  const reload = () => queryClient.invalidateQueries({ queryKey: ["console"] });
  const run = (request, done) => request().then(() => { if (done) notify(done, "success"); return reload(); }).catch((error) => alertError(error.message));

  const invite = (event) => {
    event.preventDefault();
    setBusy(true);
    run(() => authApi("/organization/invite-member", { email, role }), "Invited")
      .then(() => setEmail(""))
      .finally(() => setBusy(false));
  };
  const remove = (event) => {
    event.preventDefault();
    setBusy(true);
    deleteOrganization(full.id, confirmName)
      .then(setUninstall)
      .catch((error) => alertError(error.message))
      .finally(() => setBusy(false));
  };
  const members = full.members.map((member) => ({ ...member, self: member.id === me?.id }));
  const pending = (full.invitations || []).filter((invitation) => invitation.status === "pending");

  return (
    <Stack gap="lg" p="md" maw={880}>
      <PageSection title={full.name}>
        <DataTable
          getRowKey={(row) => row.id}
          columns={[
            { key: "who", label: "Person", render: (row) => (
              <Stack gap={0}><Text size="sm">{row.user.name || row.user.email}</Text><Text size="xs" c="dimmed">{row.user.email}</Text></Stack>
            ) },
            { key: "role", label: "Role", render: (row) => (manage && !row.self ? (
              <NativeSelect
                aria-label={`Role of ${row.user.email}`}
                size="xs"
                data={ROLES.map((r) => r.value)}
                value={row.role}
                onChange={(event) => run(() => authApi("/organization/update-member-role", { memberId: row.id, role: event.currentTarget.value }), "Role changed")}
              />
            ) : row.role) },
            { key: "actions", label: "", align: "right", render: (row) => (manage && !row.self ? (
              <Button size="sm" variant="danger" onClick={() => window.confirm(`Remove ${row.user.email} from ${full.name}?`)
                && run(() => authApi("/organization/remove-member", { memberIdOrEmail: row.id }), "Removed")}>Remove</Button>
            ) : null) },
          ]}
          rows={members}
        />
      </PageSection>

      {manage ? (
        <PageSection title="Invite a person">
          <form onSubmit={invite}>
            <Group align="end" gap="sm">
              <TextInput label="Email" type="email" required value={email} onChange={(event) => setEmail(event.currentTarget.value)} autoComplete="off" />
              <NativeSelect label="Role" data={ROLES} value={role} onChange={(event) => setRole(event.currentTarget.value)} />
              <Button type="submit" loading={busy}>Invite</Button>
            </Group>
          </form>
          <DataTable
            getRowKey={(row) => row.id}
            empty="No invitations."
            columns={[
              { key: "email", label: "Invited" },
              { key: "role", label: "Role" },
              { key: "actions", label: "", align: "right", render: (row) => (
                <Group gap="xs" justify="end">
                  <Button size="sm" variant="outline" onClick={() => copyToClipboard(`${window.location.origin}/auth/accept-invitation?id=${encodeURIComponent(row.id)}`)
                    .then(() => notify("Link copied", "success"), () => alertError("Could not copy the link."))}>Copy link</Button>
                  <Button size="sm" variant="outline" onClick={() => run(() => authApi("/organization/cancel-invitation", { invitationId: row.id }), "Invitation cancelled")}>Cancel</Button>
                </Group>
              ) },
            ]}
            rows={pending}
          />
        </PageSection>
      ) : null}

      {me?.role === "owner" ? (
        <PageSection title="Delete the organization">
          <form onSubmit={remove}>
            <Text size="sm" mb="sm">This deletes the organization and everything in it.</Text>
            <Group align="end" gap="sm">
              <TextInput label="Organization name" required value={confirmName} onChange={(event) => setConfirmName(event.currentTarget.value)} autoComplete="off" />
              <Button type="submit" variant="danger" loading={busy} disabled={confirmName.trim() !== full.name}>Delete organization</Button>
            </Group>
          </form>
        </PageSection>
      ) : null}

      <Group>
        <Button variant="outline" onClick={() => window.location.assign("/auth/new-organization")}>New organization</Button>
        {me?.role === "owner" ? null : (
          <Button variant="danger" onClick={() => window.confirm(`Leave ${full.name}?`)
            && authApi("/organization/leave", { organizationId: full.id }).then(() => window.location.assign("/")).catch((error) => alertError(error.message))}>
            Leave the organization
          </Button>
        )}
      </Group>
    </Stack>
  );
}
