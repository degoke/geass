import { useMemo, useState } from "react";
import { Group, Menu, Modal, Stack, Text } from "@mantine/core";
import { useQuery } from "@tanstack/react-query";
import { Copy, KeyRound, MoreVertical, Plus } from "lucide-react";
import { copyToClipboard } from "@/lib/clipboard";
import { action, api, resourceDisplayName, resourceName } from "@/lib/api";
import { dashboardSession, isPlatformSession, sessionScopes } from "@/lib/dashboard";
import { alertUser, alertError } from "@/lib/notify";
import { publicOrigin } from "@/lib/transport";
import { formatRelativeTime } from "@/lib/services";
import { SettingsSection } from "@/layout/SettingsShell";
import { Button, Checkbox, Field, Input, Muted, Select } from "@/components/geass-ui";

const EXPIRY_OPTIONS = [
  { value: "30", label: "30 days" },
  { value: "90", label: "90 days" },
  { value: "365", label: "1 year" },
  { value: "0", label: "No expiration" },
];

const SCOPED = "scoped";

const ROLE_OPTIONS = [
  { value: SCOPED, label: "Selected scopes" },
  { value: "viewer", label: "Read only" },
  { value: "observer", label: "Read only, with logs" },
  { value: "admin", label: "Full access" },
];

/** What the dashboard calls the things that scopes are about, where the name is not the same. */
const SCOPE_LABELS = { apps: "Services", compute: "Servers and clouds" };

const ROLE_LABELS = { admin: "Full access", observer: "Read only, with logs", viewer: "Read only" };

/** Where a token acts, when the platform has organizations: its organization (and workspace), or the whole install. */
function placeOf(token, names) {
  if (!names) return "";
  if (!token.org) return ", whole platform";
  const org = names.orgs[token.org] || token.org;
  return `, ${token.workspace ? `${org} / ${names.workspaces[token.workspace] || token.workspace}` : org}`;
}

function projectLabel(project) {
  return project.spec?.displayName || resourceDisplayName(project);
}

/** The projects that a scoped token is limited to. */
function reachOf(token, projects) {
  if (token.onlyCreated) return "Projects it creates";
  if (!token.projects?.length) return "All projects";
  return token.projects.map((grant) => {
    const [name, environment] = grant.split("/");
    const project = projects.find((item) => resourceName(item) === name);
    const label = project ? projectLabel(project) : name;
    return environment ? `${label} / ${environment}` : label;
  }).join(", ");
}

/** The scopes to select from, one row for each thing they are about. */
function ScopePicker({ scopes, value, onChange }) {
  const groups = new Map();
  for (const scope of scopes) {
    const [resource, action] = scope.name.split(":");
    if (!groups.has(resource)) groups.set(resource, []);
    groups.get(resource).push({ ...scope, action });
  }
  return (
    <Checkbox.Group value={value} onChange={onChange}>
      <div className="rw-scope-grid" role="group" aria-label="Scopes">
        {[...groups].map(([resource, items]) => (
          <div className="rw-scope-row" key={resource}>
            <span>{SCOPE_LABELS[resource] || resource[0].toUpperCase() + resource.slice(1)}</span>
            <Group gap="md">
              {items.map((scope) => (
                <Checkbox key={scope.name} size="xs" value={scope.name} label={scope.action} aria-label={scope.name} title={scope.description} />
              ))}
            </Group>
          </div>
        ))}
      </div>
    </Checkbox.Group>
  );
}

/** Projects to select, each as a whole or some of its environments. A grant is "project" or "project/environment". */
function ProjectPicker({ projects, value, onChange }) {
  if (!projects.length) return <Muted size="sm">No projects yet.</Muted>;
  return (
    <Checkbox.Group value={value} onChange={onChange}>
      <div className="rw-scope-grid" role="group" aria-label="Projects">
        {projects.map((project) => {
          const name = resourceName(project);
          const label = projectLabel(project);
          return (
            <div className="rw-scope-row" key={name}>
              <Checkbox size="xs" value={name} label={label} />
              <Group gap="md">
                {(project.spec?.environments || []).map((environment) => (
                  <Checkbox
                    key={environment}
                    size="xs"
                    value={`${name}/${environment}`}
                    label={environment}
                    aria-label={`${label} ${environment}`}
                    disabled={value.includes(name)}
                  />
                ))}
              </Group>
            </div>
          );
        })}
      </div>
    </Checkbox.Group>
  );
}

const lowerFirst = (text) => text.charAt(0).toLowerCase() + text.slice(1);

function describeToken(token, projects, names) {
  if (token.scope === "service") {
    return `Deploy hook of ${token.app}, ${token.environment}`;
  }
  if (token.scope === "project") {
    const project = projects.find((item) => resourceName(item) === token.project);
    return `Project ${project ? project.spec?.displayName || resourceDisplayName(project) : token.project}, ${token.environment}`;
  }
  if (token.scopes?.length) {
    const count = `${token.scopes.length} ${token.scopes.length === 1 ? "scope" : "scopes"}`;
    return `${count}, ${reachOf(token, projects)}${placeOf(token, names)}`;
  }
  return `${ROLE_LABELS[token.role] || "Read only"}${placeOf(token, names)}`;
}

/**
 * The places a new token may act in, with what each is called. A platform administrator may pick any organization, or the
 * whole platform; a person who works in all of an organization may narrow a token to one of its workspaces; a person who
 * works in one workspace has no choice, so there is nothing to pick.
 */
function usePlaces({ data, enabled }) {
  const scopes = sessionScopes(data);
  const platform = isPlatformSession(data);
  const session = dashboardSession(data);
  const orgs = useQuery({ queryKey: ["orgs"], queryFn: () => api("/api/orgs"), enabled: enabled && platform && scopes.length > 0 });
  return useMemo(() => {
    if (!scopes.length) return { names: null, options: [] };
    const names = { orgs: {}, workspaces: {} };
    const options = [];
    if (platform) {
      options.push({ value: "", label: "The whole platform" });
      for (const org of orgs.data?.items || []) {
        names.orgs[org.name] = org.displayName;
        options.push({ value: `${org.name}|`, label: org.displayName });
        for (const workspace of org.workspaces || []) {
          names.workspaces[workspace.id] = workspace.displayName;
          options.push({ value: `${org.name}|${workspace.id}`, label: `${org.displayName} / ${workspace.displayName}` });
        }
      }
      return { names, options };
    }
    for (const scope of scopes) {
      names.orgs[scope.org] = scope.orgName || scope.org;
      if (scope.workspace) names.workspaces[scope.workspace] = scope.workspaceName || scope.workspace;
    }
    if (!session.workspace) {
      options.push({ value: "", label: `All of ${names.orgs[session.org] || "your organization"}` });
      for (const scope of scopes) {
        if (scope.org === session.org && scope.workspace) options.push({ value: `${scope.org}|${scope.workspace}`, label: scope.workspaceName || scope.workspace });
      }
    }
    return { names, options };
  }, [scopes, platform, session.org, session.workspace, orgs.data]);
}

const REACH_OPTIONS = [
  { value: "all", label: "All projects" },
  { value: "projects", label: "Selected projects" },
  { value: "created", label: "Only projects it creates" },
];

/** What can be selected for a new token: the platform's own scopes are only for a token of the whole platform. */
function scopeChoices(all, editing, wholePlatform) {
  return all.filter((scope) => (!scope.platform || (wholePlatform && !editing.place)) && (!scope.whole || editing.reach === "all"));
}

/** The form fields of a token's scopes and of the projects it is limited to. */
function scopeFields(editing, choices, projects) {
  const names = projects.map(resourceName);
  const grants = editing.projects.filter((grant) => {
    const [name, environment] = grant.split("/");
    return names.includes(name) && !(environment && editing.projects.includes(name));
  });
  return {
    scopes: editing.scopes.filter((name) => choices.some((scope) => scope.name === name)),
    ...(editing.reach === "projects" ? { projects: grants } : {}),
    ...(editing.reach === "created" ? { onlyCreated: "on" } : {}),
  };
}

/** The form fields that say where a token acts, from a picked place "org|workspace". Empty is the maker's own. */
function placeFields(place) {
  if (!place) return {};
  const [org, workspace] = place.split("|");
  return { org, ...(workspace ? { workspace } : {}) };
}

function expiryLabel(token) {
  if (!token.expiresAt) return "No expiration";
  if (token.expired) return "Expired";
  return `Expires ${formatRelativeTime(token.expiresAt)}`;
}

/**
 * API tokens let scripts, CI, and the CLI call Geass without a browser login.
 * scope "project" manages tokens limited to one environment of the project; scope "workspace" manages
 * tokens that act like a dashboard user and lists every token in the workspace.
 */
export function ApiTokens({ title, scope, project, projects = [], mutable, data }) {
  const projectName = project ? resourceName(project) : "";
  const environments = project?.spec?.environments || [];
  const queryKey = ["api-tokens", projectName || "all"];
  const tokens = useQuery({
    queryKey,
    queryFn: () => api(projectName ? `/api/tokens?project=${encodeURIComponent(projectName)}` : "/api/tokens"),
    enabled: mutable,
    staleTime: 0,
    refetchOnMount: "always",
  });
  const places = usePlaces({ data, enabled: mutable && scope === "workspace" });
  const [editing, setEditing] = useState(null); // null | { name, environment, role, expires, place, scopes, reach, projects }
  const [created, setCreated] = useState(null); // { token, item }
  const [revoking, setRevoking] = useState(null);
  const [busy, setBusy] = useState(false);

  const scopes = useQuery({
    queryKey: ["api-token-scopes"],
    queryFn: () => api("/api/tokens/scopes"),
    enabled: mutable && scope === "workspace" && editing?.role === SCOPED,
  });
  const scoped = scope === "workspace" && editing?.role === SCOPED;
  const choices = scoped ? scopeChoices(scopes.data?.items || [], editing, isPlatformSession(data) || !sessionScopes(data).length) : [];
  const [placeOrg, placeWorkspace] = (editing?.place || "").split("|");
  const reachable = projects.filter((item) =>
    (!placeOrg || item.spec?.org === placeOrg) && (!placeWorkspace || item.spec?.workspace === placeWorkspace));
  const chosen = scoped ? scopeFields(editing, choices, reachable) : null;
  const incomplete = scoped && (!chosen.scopes.length || (editing.reach === "projects" && !chosen.projects.length));

  const items = (tokens.data?.items || []).filter((item) => scope === "workspace" || item.scope === "project" || item.scope === "service");

  const create = async (event) => {
    event.preventDefault();
    setBusy(true);
    try {
      const result = await action("/tokens/create", {
        name: editing.name,
        scope,
        expiresInDays: editing.expires,
        ...(scope === "project" ? { project: projectName, environment: editing.environment } : { ...(scoped ? chosen : { role: editing.role }), ...placeFields(editing.place) }),
      });
      setEditing(null);
      setCreated(result);
      await tokens.refetch();
    } catch (error) {
      alertError(error.message);
    } finally {
      setBusy(false);
    }
  };

  const revoke = async () => {
    setBusy(true);
    try {
      await action("/tokens/revoke", { id: revoking.id });
      setRevoking(null);
      await tokens.refetch();
      alertUser("Removed token");
    } catch (error) {
      alertError(error.message);
    } finally {
      setBusy(false);
    }
  };

  const copy = (text, message) => {
    copyToClipboard(text).then(
      () => alertUser(message),
      () => alertUser("Could not copy"),
    );
  };

  const origin = publicOrigin() || "https://geass.example.com";
  const usage = created?.item?.scope === "project"
    ? `export GEASS_TOKEN=${created.token}\ncurl -X POST -H "Authorization: Bearer $GEASS_TOKEN" ${origin}/api/token/deploy`
    : `export GEASS_TOKEN=${created?.token}\ncurl -H "Authorization: Bearer $GEASS_TOKEN" ${origin}/api/v1/me`;

  const newToken = mutable ? (
    <Button
      leftSection={<Plus size={14} />}
      onClick={() => setEditing({ name: "", environment: environments[0] || "", role: "viewer", expires: "90", place: "", scopes: [], reach: "all", projects: [] })}
    >
      New token
    </Button>
  ) : null;

  return (
    <SettingsSection title={title} flat actions={newToken}>
      {!mutable ? (
        <Muted size="sm" className="rw-settings-empty-inline">Only admins can manage API tokens.</Muted>
      ) : tokens.isLoading ? (
        <Muted size="sm" className="rw-settings-empty-inline">Loading tokens…</Muted>
      ) : tokens.isError ? (
        <Muted size="sm" className="rw-settings-empty-inline">{tokens.error.message}</Muted>
      ) : items.length ? (
        <div className="rw-rail-stack">
          {items.map((token) => (
            <div className={`rw-token-row${token.expired ? " is-expired" : ""}`} key={token.id}>
              <KeyRound size={16} aria-hidden="true" className="rw-webhook-icon" />
              <div className="rw-webhook-main">
                <div className="rw-webhook-url">
                  <span>{token.name}</span>
                  {token.expired ? <span className="rw-vars-kind">Expired</span> : null}
                </div>
                <div className="rw-webhook-meta">{describeToken(token, projects, places.names)}</div>
                <div className="rw-webhook-meta">
                  {token.lastUsedAt ? `Last used ${formatRelativeTime(token.lastUsedAt)}` : "Never used"}, {lowerFirst(expiryLabel(token))}, created {formatRelativeTime(token.createdAt)}
                  {token.createdBy ? ` by ${token.createdBy}` : ""}
                </div>
              </div>
              <Menu position="bottom-end" withinPortal>
                <Menu.Target>
                  <button type="button" className="rw-icon-btn" aria-label={`Actions for ${token.name}`}>
                    <MoreVertical size={15} />
                  </button>
                </Menu.Target>
                <Menu.Dropdown>
                  <Menu.Item color="red" onClick={() => setRevoking(token)}>Revoke</Menu.Item>
                </Menu.Dropdown>
              </Menu>
            </div>
          ))}
        </div>
      ) : (
        <Muted size="sm" className="rw-settings-empty-inline">No tokens yet.</Muted>
      )}

      <Modal opened={Boolean(editing)} onClose={() => { if (!busy) setEditing(null); }} title="New API token" centered size={scoped ? "lg" : "md"}>
        {editing ? (
          <form onSubmit={create}>
            <Stack gap="sm">
              <Field label="Name">
                <Input
                  required
                  autoFocus
                  maxLength={60}
                  value={editing.name}
                  aria-label="Token name"
                  onChange={(event) => setEditing({ ...editing, name: event.currentTarget.value })}
                />
              </Field>
              {scope === "project" ? (
                <Field label="Environment" description="The token works in this environment only.">
                  <Select
                    value={editing.environment}
                    aria-label="Token environment"
                    onChange={(event) => setEditing({ ...editing, environment: event.target.value })}
                  >
                    {environments.map((env) => <option key={env}>{env}</option>)}
                  </Select>
                </Field>
              ) : (
                <Field label="Access" description={scoped ? "" : "With logs also reads logs and variable names."}>
                  <Select
                    value={editing.role}
                    aria-label="Token access"
                    onChange={(event) => setEditing({ ...editing, role: event.target.value })}
                  >
                    {ROLE_OPTIONS.map((option) => <option key={option.value} value={option.value}>{option.label}</option>)}
                  </Select>
                </Field>
              )}
              {scoped && scopes.isError ? <Muted size="sm">{scopes.error.message}</Muted> : null}
              {scoped ? (
                <Field label="Projects">
                  <Select
                    value={editing.reach}
                    aria-label="Token projects"
                    onChange={(event) => setEditing({ ...editing, reach: event.target.value })}
                  >
                    {REACH_OPTIONS.map((option) => <option key={option.value} value={option.value}>{option.label}</option>)}
                  </Select>
                </Field>
              ) : null}
              {scoped && editing.reach === "projects" ? (
                <ProjectPicker projects={reachable} value={editing.projects} onChange={(next) => setEditing({ ...editing, projects: next })} />
              ) : null}
              {scoped ? (
                <ScopePicker scopes={choices} value={editing.scopes} onChange={(next) => setEditing({ ...editing, scopes: next })} />
              ) : null}
              {scoped && editing.reach === "created" && !chosen.scopes.includes("projects:write") ? (
                <Muted size="sm">Select write for Projects, or the token cannot create a project.</Muted>
              ) : null}
              {scope === "workspace" && places.options.length > 1 ? (
                <Field label="Acts in">
                  <Select
                    value={editing.place}
                    aria-label="Token scope"
                    onChange={(event) => setEditing({ ...editing, place: event.target.value })}
                  >
                    {places.options.map((option) => <option key={option.value} value={option.value}>{option.label}</option>)}
                  </Select>
                </Field>
              ) : null}
              <Field label="Expiration">
                <Select
                  value={editing.expires}
                  aria-label="Token expiration"
                  onChange={(event) => setEditing({ ...editing, expires: event.target.value })}
                >
                  {EXPIRY_OPTIONS.map((option) => <option key={option.value} value={option.value}>{option.label}</option>)}
                </Select>
              </Field>
              <Group justify="flex-end" gap="sm">
                <Button type="button" variant="outline" disabled={busy} onClick={() => setEditing(null)}>Cancel</Button>
                <Button type="submit" loading={busy} disabled={incomplete}>Create token</Button>
              </Group>
            </Stack>
          </form>
        ) : null}
      </Modal>

      <Modal opened={Boolean(created)} onClose={() => setCreated(null)} title="Your new token" centered size="lg">
        <Stack gap="sm">
          <Text size="sm">
            Copy this token now. It is shown only once.
          </Text>
          <div className="rw-webhook-secret">
            <code>{created?.token}</code>
            <button type="button" className="rw-icon-btn" aria-label="Copy token" onClick={() => copy(created.token, "Token copied")}>
              <Copy size={15} />
            </button>
          </div>
          <Text size="xs" c="dimmed">Send it as a Bearer token:</Text>
          <pre className="rw-token-usage">{usage}</pre>
          <Group justify="flex-end"><Button onClick={() => setCreated(null)}>Done</Button></Group>
        </Stack>
      </Modal>

      <Modal opened={Boolean(revoking)} onClose={() => { if (!busy) setRevoking(null); }} title="Revoke token?" centered>
        <Text size="sm" mb="md">
          Anything using <strong>{revoking?.name}</strong> stops working immediately.
        </Text>
        <Group justify="flex-end" gap="sm">
          <Button variant="outline" disabled={busy} onClick={() => setRevoking(null)}>Cancel</Button>
          <Button variant="danger" loading={busy} onClick={revoke}>Revoke token</Button>
        </Group>
      </Modal>
    </SettingsSection>
  );
}
