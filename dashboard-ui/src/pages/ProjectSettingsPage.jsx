import { useMemo, useState } from "react";
import { Link, useNavigate, useSearch } from "@tanstack/react-router";
import { Group, Modal, Text } from "@mantine/core";
import { useQueryClient } from "@tanstack/react-query";
import {
  AlertTriangle,
  BarChart3,
  Box,
  Database,
  Gauge,
  GitBranch,
  Hammer,
  HardDrive,
  KeyRound,
  Layers,
  Lock,
  Network,
  Settings,
  ShieldCheck,
  Variable,
  Webhook,
} from "lucide-react";
import { copyToClipboard } from "@/lib/clipboard";
import { action, resourceDisplayName, resourceName } from "@/lib/api";
import { canMutate, isHosted, sessionScopes } from "@/lib/dashboard";
import { ProjectOrganization } from "@/components/ProjectOrganization";
import { alertUser, alertError } from "@/lib/notify";
import { normalizeProjectName } from "@/lib/project-names";
import { projectResources } from "@/lib/project-resources";
import { defaultRegion, platformRegions } from "@/lib/placement";
import { RailCopyField } from "@/components/rail-controls";
import { ApiTokens } from "@/components/ApiTokens";
import { PREnvironments } from "@/components/PREnvironments";
import { ProjectBuilds } from "@/components/compute/BuildRunners";
import { ProjectBackups } from "@/components/ProjectBackups";
import { ProjectCompliance } from "@/components/ProjectCompliance";
import { ProjectNetwork } from "@/components/ProjectNetwork";
import { ProjectQuota } from "@/components/ProjectQuota";
import { ProjectWebhooks } from "@/components/ProjectWebhooks";
import { ServiceMetrics } from "@/components/ServiceMetrics";
import { UsagePanel } from "@/components/UsagePanel";
import { Button, Field, Input, Muted, Select, Switch } from "@/components/geass-ui";
import {
  SettingsAlert,
  SettingsDivider,
  SettingsFormActions,
  SettingsPanel,
  SettingsSection,
  SettingsShell,
} from "@/layout/SettingsShell";

const SECTIONS = [
  { id: "general", label: "General", icon: Settings },
  { id: "usage", label: "Usage", icon: BarChart3 },
  { id: "environments", label: "Environments", icon: Layers },
  { id: "variables", label: "Shared variables", icon: Variable },
  { id: "webhooks", label: "Webhooks", icon: Webhook },
  { id: "builds", label: "Builds", icon: Hammer },
  { id: "backups", label: "Backups", icon: ShieldCheck },
  { id: "network", label: "Network", icon: Network },
  { id: "limits", label: "Limits", icon: Gauge },
  { id: "compliance", label: "Compliance", icon: Lock },
  { id: "tokens", label: "Tokens", icon: KeyRound },
  { id: "integrations", label: "GitHub", icon: GitBranch },
  { id: "danger", label: "Danger", icon: AlertTriangle, danger: true },
];

export function ProjectSettingsPage({ project, data, reload, environment: workspaceEnvironment }) {
  const name = resourceName(project);
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const opened = useSearch({ strict: false }).view;
  const section = SECTIONS.some((item) => item.id === opened) ? opened : "general";
  const [displayName, setDisplayName] = useState(project.spec?.displayName || name);
  const [region, setRegion] = useState(project.spec?.region || "");
  const [newEnvironment, setNewEnvironment] = useState("");
  const [confirmDelete, setConfirmDelete] = useState("");
  const [deleteModalOpen, setDeleteModalOpen] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const [templateName, setTemplateName] = useState("");
  const [templateDescription, setTemplateDescription] = useState("");
  const [templateEnvironment, setTemplateEnvironment] = useState(workspaceEnvironment || project.spec?.environments?.[0] || "");
  const [templateResult, setTemplateResult] = useState(null);
  const [archiveTarget, setArchiveTarget] = useState("");
  const [removeTarget, setRemoveTarget] = useState(null);
  const [busy, setBusy] = useState(false);
  const githubEnvironment = workspaceEnvironment || project.spec?.environments?.[0] || "";
  const [variable, setVariable] = useState({ environment: githubEnvironment, name: "", value: "", secret: false });
  const mutable = canMutate(data);
  const regions = platformRegions(data);
  const hasDatabases = (projectResources(data, name).databases || []).some((db) => db.spec?.placement !== "External");
  const deleteConfirmLabel = project.spec?.displayName || name;
  const deleteConfirmTarget = useMemo(
    () => normalizeProjectName(deleteConfirmLabel) || name,
    [deleteConfirmLabel, name],
  );
  const deleteConfirmed = normalizeProjectName(confirmDelete) === deleteConfirmTarget;
  const environmentCount = (project.spec?.environments || []).length;

  const deleteProject = () => {
    setDeleting(true);
    action(`/projects/${name}/settings/delete`, { confirmName: confirmDelete })
      .then(() => {
        setDeleteModalOpen(false);
        queryClient.invalidateQueries({ queryKey: ["dashboard", "bootstrap"] });
        alertUser("Project deleted");
        navigate({ to: "/projects" });
      })
      .catch((error) => alertError(error.message))
      .finally(() => setDeleting(false));
  };

  const variables = (project.spec?.sharedVariables || []).filter((entry) => entry.environment === variable.environment);

  const githubLinked = Boolean(project.spec?.githubConnectionRef?.name);
  const githubReady = Boolean(data?.platform?.hasGitHubApp);
  const allResources = projectResources(data, name);
  const serviceRows = [
    ...allResources.apps.map((item) => ({ item, segment: "apps", icon: Box })),
    ...allResources.databases.map((item) => ({ item, segment: "databases", icon: Database })),
    ...allResources.logical.map((item) => ({ item, segment: "logical-databases", icon: Database })),
    ...allResources.stores.map((item) => ({ item, segment: "object-stores", icon: HardDrive })),
  ];

  const runBusy = (promise, message) => {
    setBusy(true);
    return promise
      .then(() => { reload(); if (message) alertUser(message); return true; })
      .catch((error) => { alertError(error.message); return false; })
      .finally(() => setBusy(false));
  };

  const saveAsTemplate = (event) => {
    event.preventDefault();
    setTemplateResult(null);
    runBusy(
      action("/templates/create", {
        project: name,
        environment: templateEnvironment,
        name: templateName,
        description: templateDescription,
      }).then((result) => {
        setTemplateResult(result);
        setTemplateName("");
        setTemplateDescription("");
      }),
      "Template saved",
    );
  };

  const connectGitHub = () => {
    runBusy(
      action(`/projects/${name}/github/install`, { environment: githubEnvironment }).then((result) => {
        if (result?.url) window.location.assign(result.url);
      }),
    );
  };

  // Unset means on: a project made before the setting existed reports as soon as its GitHub App is allowed to.
  const githubReporting = project.spec?.githubReporting !== false;
  const setGitHubReporting = (on) => runBusy(
    action(`/projects/${name}/github-reporting/save`, on ? { enabled: "on" } : {}),
    "Reporting to GitHub saved",
  );

  const disconnectGitHub = () => runBusy(
    action(`/projects/${name}/github/disconnect`, { environment: githubEnvironment }),
    "GitHub disconnected from this project",
  );

  const archiveResourceCount = archiveTarget
    ? (() => {
      const scoped = projectResources(data, name, archiveTarget);
      return scoped.apps.length + scoped.databases.length + scoped.logical.length + scoped.stores.length;
    })()
    : 0;

  const archiveEnvironment = () => runBusy(
    action(`/projects/${name}/environments/archive`, { environment: archiveTarget, confirmName: archiveTarget }),
    `Environment ${archiveTarget} deleted`,
  ).then((ok) => { if (ok) setArchiveTarget(""); });

  const removeResource = () => {
    const target = removeTarget;
    if (!target) return undefined;
    const id = resourceName(target.item);
    return runBusy(action(`/${target.segment}/${id}/delete`, { confirmName: id }), "Resource deleted")
      .then((ok) => { if (ok) setRemoveTarget(null); });
  };

  const nav = SECTIONS.map((item) => ({
    ...item,
    active: section === item.id,
    onClick: () => navigate({ to: `/projects/${name}/settings`, search: (current) => ({ ...current, view: item.id }) }),
  }));

  const resourceTotal = serviceRows.length;

  const copyProjectId = () => {
    copyToClipboard(name).then(
      () => alertUser("Copied to clipboard"),
      () => alertUser("Could not copy"),
    );
  };

  return (
    <SettingsShell title="Project settings" nav={nav}>
      {section === "general" && (
        <>
          <SettingsSection title="Project" flat>
            <form
              className="rw-rail-form"
              onSubmit={(event) => {
                event.preventDefault();
                const values = { displayName, environments: project.spec?.environments || [] };
                if (regions.length) values.region = region;
                action(`/projects/${name}/settings/save`, values)
                  .then(() => { reload(); alertUser("Project settings saved"); })
                  .catch((error) => alertError(error.message));
              }}
            >
              <Field label="Name">
                <Input value={displayName} onChange={(event) => setDisplayName(event.target.value)} aria-label="Project name" />
              </Field>
              {regions.length ? (
                <Field
                  label="Region"
                  description={hasDatabases ? "Fixed: this project has databases." : "Services restart when the region changes."}
                >
                  <Select value={region} onChange={(event) => setRegion(event.target.value)} disabled={!mutable || hasDatabases} aria-label="Project region">
                    <option value="">{defaultRegion(data) ? `Default region (${defaultRegion(data)})` : "Any region"}</option>
                    {regions.map((entry) => <option key={entry.name} value={entry.name}>{entry.name}</option>)}
                  </Select>
                </Field>
              ) : null}
              <RailCopyField label="Project ID" value={name} onCopy={copyProjectId} />
              <SettingsFormActions>
                <Button type="submit" disabled={!mutable}>Save</Button>
              </SettingsFormActions>
            </form>
          </SettingsSection>
          <SettingsDivider />
          <SettingsSection title="Save as template" flat>
            <p className="rw-rail-body">
              Copies the services and databases of one environment, with their variables. Secret values are not copied.
            </p>
            <form className="rw-rail-form" onSubmit={saveAsTemplate}>
              <Field label="Template name">
                <Input required value={templateName} onChange={(event) => setTemplateName(event.target.value)} placeholder="My stack" aria-label="Template name" />
              </Field>
              <Field label="Description">
                <Input value={templateDescription} onChange={(event) => setTemplateDescription(event.target.value)} placeholder="Optional" aria-label="Template description" />
              </Field>
              {(project.spec?.environments || []).length > 1 ? (
                <Field label="Environment">
                  <Select value={templateEnvironment} onChange={(event) => setTemplateEnvironment(event.target.value)} aria-label="Template environment">
                    {(project.spec?.environments || []).map((env) => <option key={env}>{env}</option>)}
                  </Select>
                </Field>
              ) : null}
              <SettingsFormActions>
                <Button type="submit" variant="outline" disabled={!mutable || busy}>Save template</Button>
                {templateResult ? <Link to="/templates" className="rw-settings-text-btn">View in Templates</Link> : null}
              </SettingsFormActions>
            </form>
            {templateResult?.skipped?.length ? (
              <p className="rw-rail-hint">Not included: {templateResult.skipped.join("; ")}.</p>
            ) : null}
          </SettingsSection>
          {sessionScopes(data).length ? (
            <>
              <SettingsDivider />
              <SettingsSection title="Visibility" flat>
                <ProjectOrganization project={project} data={data} reload={reload} />
              </SettingsSection>
            </>
          ) : null}
        </>
      )}

      {section === "usage" && (
        <>
          <UsagePanel projectName={name} title="Reserved" />
          <SettingsDivider />
          <SettingsSection title="Over time" flat>
            <ServiceMetrics scope="projects" name={name} environment={workspaceEnvironment} />
          </SettingsSection>
        </>
      )}

      {section === "environments" && (
        <SettingsSection title="Environments" flat>
          <div className="rw-rail-stack">
            {(project.spec?.environments || []).map((env) => (
              <div className="rw-rail-list-row" key={env}>
                <span className="rw-rail-list-title">{env}</span>
                {(project.status?.pullRequests || []).some((entry) => entry.environment === env) ? (
                  <span className="rw-vars-kind">Pull request</span>
                ) : null}
                {mutable && environmentCount > 1 ? (
                  <button type="button" className="rw-settings-text-btn is-danger rw-list-row-end" onClick={() => setArchiveTarget(env)}>
                    Delete
                  </button>
                ) : null}
              </div>
            ))}
          </div>
          <form
            className="rw-rail-form rw-rail-form-inline"
            onSubmit={(event) => {
              event.preventDefault();
              action(`/projects/${name}/environments/create`, { environment: newEnvironment })
                .then(() => { reload(); setNewEnvironment(""); alertUser("Environment created"); })
                .catch((error) => alertError(error.message));
            }}
          >
            <Input
              value={newEnvironment}
              onChange={(event) => setNewEnvironment(event.target.value)}
              placeholder="staging"
              aria-label="New environment"
            />
            <Button type="submit" disabled={!mutable}>Create environment</Button>
          </form>
          <SettingsDivider />
          <PREnvironments project={project} mutable={mutable} reload={reload} />
        </SettingsSection>
      )}

      {section === "variables" && (
        <SettingsSection title="Shared variables" flat>
          <Select
            className="rw-rail-var-env-select"
            value={variable.environment}
            onChange={(event) => setVariable({ ...variable, environment: event.target.value })}
            aria-label="Variable environment"
          >
            {(project.spec?.environments || []).map((env) => <option key={env}>{env}</option>)}
          </Select>
          <form
            className="rw-rail-var-form"
            onSubmit={(event) => {
              event.preventDefault();
              action(`/projects/${name}/variables/save`, { ...variable, secret: variable.secret ? "on" : "" })
                .then(() => { reload(); setVariable({ ...variable, name: "", value: "" }); alertUser("Shared variable saved"); })
                .catch((error) => alertError(error.message));
            }}
          >
            <Input
              required
              value={variable.name}
              onChange={(event) => setVariable({ ...variable, name: event.target.value })}
              placeholder="VARIABLE_NAME"
              aria-label="Variable name"
            />
            <Input
              required
              type={variable.secret ? "password" : "text"}
              value={variable.value}
              onChange={(event) => setVariable({ ...variable, value: event.target.value })}
              placeholder="VALUE or ${{REF}}"
              aria-label="Variable value"
            />
            <Switch
              label="Secret"
              checked={variable.secret}
              onChange={(event) => setVariable({ ...variable, secret: event.currentTarget.checked })}
            />
            <Button type="submit" disabled={!mutable}>Add variable</Button>
          </form>
          <div className="rw-settings-var-list">
            {variables.length ? variables.map((entry) => (
              <div className="rw-settings-var-row" key={entry.name}>
                <code>{entry.name}</code>
                {mutable ? (
                  <button
                    type="button"
                    className="rw-settings-text-btn is-danger"
                    onClick={() => action(`/projects/${name}/variables/delete`, { environment: entry.environment, name: entry.name })
                      .then(() => { reload(); alertUser("Shared variable deleted"); })}
                  >
                    Remove
                  </button>
                ) : null}
              </div>
            )) : (
              <p className="rw-settings-empty-inline">No shared variables in {variable.environment}.</p>
            )}
          </div>
        </SettingsSection>
      )}

      {section === "webhooks" && (
        <SettingsSection title="Webhooks" flat>
          <ProjectWebhooks project={project} mutable={mutable} reload={reload} />
        </SettingsSection>
      )}

      {section === "builds" && (
        <SettingsSection title="Builds" flat>
          <ProjectBuilds project={name} mutable={mutable} hosted={isHosted(data)} />
        </SettingsSection>
      )}

      {section === "backups" && (
        <SettingsSection title="Backups" flat>
          <ProjectBackups project={project} data={data} mutable={mutable} reload={reload} />
        </SettingsSection>
      )}

      {section === "network" && (
        <SettingsSection title="Network" flat>
          <ProjectNetwork project={project} data={data} mutable={mutable} reload={reload} />
        </SettingsSection>
      )}

      {section === "limits" && (
        <SettingsSection title="Limits" flat>
          <ProjectQuota project={project} mutable={mutable} reload={reload} />
        </SettingsSection>
      )}

      {section === "compliance" && (
        <SettingsSection title="Compliance" flat>
          <ProjectCompliance project={project} data={data} mutable={mutable} reload={reload} />
        </SettingsSection>
      )}

      {section === "tokens" && (
        <ApiTokens title="Tokens" scope="project" project={project} projects={[project]} mutable={mutable} />
      )}

      {section === "integrations" && (
        <SettingsSection title="GitHub" flat>
          <SettingsPanel className="rw-integration-card">
            <GitBranch size={20} aria-hidden="true" />
            <div className="rw-integration-copy">
              <strong>GitHub</strong>
              <span>{githubLinked ? "Connected." : githubReady ? "Not connected." : "Not set up yet."}</span>
            </div>
            {githubLinked ? (
              <Button variant="outline" disabled={!mutable || busy} onClick={disconnectGitHub}>Disconnect</Button>
            ) : githubReady ? (
              <Button disabled={!mutable || busy} onClick={connectGitHub}>Connect to GitHub</Button>
            ) : (
              <Button variant="outline" component={Link} to="/settings/connectors">Set up GitHub</Button>
            )}
          </SettingsPanel>
          {githubLinked ? (
            <SettingsPanel className="rw-integration-card">
              <GitBranch size={20} aria-hidden="true" />
              <div className="rw-integration-copy">
                <strong>Report to GitHub</strong>
                <span>Commit statuses, deployments and a pull request comment.</span>
              </div>
              <Switch
                checked={githubReporting}
                disabled={!mutable || busy}
                onChange={(event) => setGitHubReporting(event.currentTarget.checked)}
                aria-label="Report builds and deploys to GitHub"
              />
            </SettingsPanel>
          ) : null}
        </SettingsSection>
      )}

      {section === "danger" && (
        <>
        <SettingsSection title="Delete a resource" flat>
          {serviceRows.length ? (
            <div className="rw-rail-stack">
              {serviceRows.map((row) => {
                const RowIcon = row.icon;
                return (
                  <div className="rw-rail-list-row" key={`${row.segment}-${resourceName(row.item)}`}>
                    <RowIcon size={16} aria-hidden="true" />
                    <span className="rw-rail-list-title">{resourceDisplayName(row.item)}</span>
                    <Muted size="sm">{row.item.spec?.environment}</Muted>
                    <button type="button" className="rw-settings-text-btn is-danger rw-list-row-end" disabled={!mutable} onClick={() => setRemoveTarget(row)}>
                      Delete
                    </button>
                  </div>
                );
              })}
            </div>
          ) : (
            <p className="rw-settings-empty-inline">This project has no resources.</p>
          )}
        </SettingsSection>
        <SettingsDivider />
        <SettingsSection title="Delete project" flat>
          <SettingsAlert tone="danger">
            Deletes the project and its {resourceTotal} {resourceTotal === 1 ? "resource" : "resources"}, with all data. This cannot be undone.
          </SettingsAlert>
          <Field
            label={`Type ${deleteConfirmLabel} to delete`}
          >
            <Input
              value={confirmDelete}
              onChange={(event) => setConfirmDelete(event.currentTarget.value)}
              autoComplete="off"
              placeholder={deleteConfirmLabel}
              aria-label="Confirm project name"
              disabled={!mutable || deleting}
            />
          </Field>
          <SettingsFormActions>
            <Button
              variant="danger"
              disabled={!mutable || !deleteConfirmed || deleting}
              onClick={() => setDeleteModalOpen(true)}
            >
              Delete project
            </Button>
          </SettingsFormActions>
          <Modal
            opened={deleteModalOpen}
            onClose={() => { if (!deleting) setDeleteModalOpen(false); }}
            title="Delete project permanently?"
            centered
          >
            <Text size="sm" mb="md">
              This permanently deletes <strong>{deleteConfirmLabel}</strong> and its {resourceTotal}{" "}
              {resourceTotal === 1 ? "resource" : "resources"} in {environmentCount}{" "}
              {environmentCount === 1 ? "environment" : "environments"}, with all data. This cannot be undone.
            </Text>
            <Group justify="flex-end" gap="sm">
              <Button type="button" variant="outline" disabled={deleting} onClick={() => setDeleteModalOpen(false)}>
                Cancel
              </Button>
              <Button type="button" variant="danger" loading={deleting} onClick={deleteProject}>
                Delete permanently
              </Button>
            </Group>
          </Modal>
        </SettingsSection>
        </>
      )}

      <Modal opened={Boolean(archiveTarget)} onClose={() => { if (!busy) setArchiveTarget(""); }} title="Delete environment?" centered>
        <Text size="sm" mb="md">
          This permanently deletes the <strong>{archiveTarget}</strong> environment
          {archiveResourceCount ? ` and its ${archiveResourceCount} ${archiveResourceCount === 1 ? "resource" : "resources"}` : ""}
          , including their running workloads and the environment&apos;s shared variables. This cannot be undone.
        </Text>
        <Group justify="flex-end" gap="sm">
          <Button type="button" variant="outline" disabled={busy} onClick={() => setArchiveTarget("")}>Cancel</Button>
          <Button type="button" variant="danger" loading={busy} onClick={archiveEnvironment}>Delete environment</Button>
        </Group>
      </Modal>

      <Modal opened={Boolean(removeTarget)} onClose={() => { if (!busy) setRemoveTarget(null); }} title="Delete resource permanently?" centered>
        <Text size="sm" mb="md">
          This will permanently delete <strong>{removeTarget ? resourceDisplayName(removeTarget.item) : ""}</strong> and its data.
          This action cannot be undone.
        </Text>
        <Group justify="flex-end" gap="sm">
          <Button type="button" variant="outline" disabled={busy} onClick={() => setRemoveTarget(null)}>Cancel</Button>
          <Button type="button" variant="danger" loading={busy} onClick={removeResource}>Delete permanently</Button>
        </Group>
      </Modal>
    </SettingsShell>
  );
}
