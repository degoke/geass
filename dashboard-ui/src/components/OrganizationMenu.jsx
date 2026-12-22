import { useQuery } from "@tanstack/react-query";
import { Menu } from "@mantine/core";
import { useNavigate } from "@tanstack/react-router";
import { Building2, Check, ChevronDown, Plus, Users } from "lucide-react";
import { authApi, switchOrganization } from "@/lib/console";
import { alertError } from "@/lib/notify";

/** The organization the person works in, and the others they can switch to. */
export function OrganizationMenu({ info }) {
  const navigate = useNavigate();
  const { data } = useQuery({ queryKey: ["console", "organizations"], queryFn: () => authApi("/organization/list") });
  const organizations = data || [];
  const current = organizations.find((org) => org.id === info.organization);
  return (
    <Menu position="bottom-start" width={260}>
      <Menu.Target>
        <button type="button" className="rw-top-project" aria-label="Switch organization">
          <Building2 size={14} aria-hidden="true" />
          {current?.name || "Organization"}
          <ChevronDown size={14} aria-hidden="true" />
        </button>
      </Menu.Target>
      <Menu.Dropdown>
        {organizations.map((org) => (
          <Menu.Item
            key={org.id}
            leftSection={org.id === info.organization ? <Check size={14} /> : <span style={{ width: 14 }} />}
            onClick={() => org.id !== info.organization && switchOrganization(org.id).catch((error) => alertError(error.message))}
          >
            {org.name}
          </Menu.Item>
        ))}
        <Menu.Divider />
        <Menu.Item leftSection={<Users size={14} />} onClick={() => navigate({ to: "/organization" })}>People</Menu.Item>
        <Menu.Item leftSection={<Plus size={14} />} onClick={() => window.location.assign("/auth/new-organization")}>New organization</Menu.Item>
      </Menu.Dropdown>
    </Menu>
  );
}
