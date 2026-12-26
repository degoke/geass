import { useState } from "react";
import { Boxes, GitBranch, HardDrive, Server } from "lucide-react";
import { action } from "@/lib/api";
import { notify } from "@/lib/notify";
import { nameProblem, useBuildRunners, useNodes, useRefreshCompute } from "@/lib/compute";
import { ConnectorCard } from "@/components/ConnectorCard";
import { Badge, Button, Checkbox, Field, FormStack, Input, Muted, Select, Textarea } from "@/components/geass-ui";
import { Alert, ConfirmDelete, Optional, Required } from "@/components/compute/ComputeBits";
import { SettingsFormActions, SettingsPanel, SettingsSection, SettingsSheet } from "@/layout/SettingsShell";

const BUILT_IN = "geass";

const LIMITS = [
  { key: "maxConcurrent", label: "Builds at the same time", placeholder: "5", number: true },
  { key: "timeoutMinutes", label: "Time limit in minutes", placeholder: "60", number: true },
];

/** The types of runner, with the fields of each. A secret field is never filled in again. */
const TYPES = [
  {
    id: "Servers", label: "Build servers", icon: Server, name: "servers", platformOnly: true,
    description: "Keep some of your servers for builds.",
    fields: [
      { key: "tags", label: "Server tag", placeholder: "builds", list: true },
      { key: "maxMemory", label: "Memory limit per build", placeholder: "8Gi", clears: true },
      { key: "maxCPU", label: "CPU limit per build", placeholder: "4", clears: true },
      LIMITS[1],
    ],
  },
  {
    id: "GitHubActions", label: "GitHub Actions", icon: GitBranch, name: "github-actions",
    description: "Build with a workflow in each repository.",
    fields: [
      { key: "runsOn", label: "Runner labels", placeholder: "ubuntu-latest", list: true },
      { key: "workflow", label: "Workflow file", placeholder: "geass-build.yml", clears: true },
      ...LIMITS,
    ],
  },
  {
    id: "BuildKit", label: "BuildKit", icon: Boxes, name: "buildkit",
    description: "Build on your own BuildKit server.",
    fields: [
      { key: "address", label: "Address", placeholder: "tcp://build.example.com:1234", required: true },
      { key: "serverName", label: "Name in the server's certificate", clears: true },
      { key: "ca", label: "CA certificate", secret: true, required: true, multiline: true },
      { key: "cert", label: "Client certificate", secret: true, required: true, multiline: true },
      { key: "key", label: "Client key", secret: true, required: true, multiline: true },
      ...LIMITS,
    ],
  },
  {
    id: "Depot", label: "Depot", icon: HardDrive, name: "depot",
    description: "Build in your Depot project.",
    fields: [
      { key: "depotProject", label: "Project ID", required: true },
      { key: "token", label: "Project token", secret: true, required: true },
      ...LIMITS,
    ],
  },
];

const typeOf = (id) => TYPES.find((type) => type.id === id);

const savedText = (runner, field) => {
  const value = runner?.[field.key];
  if (field.secret || value === undefined) return "";
  return Array.isArray(value) ? value.join(", ") : String(value);
};

const splitList = (value) => value.split(",").map((item) => item.trim()).filter(Boolean);

function freeName(base, taken) {
  let name = base;
  for (let n = 2; taken.includes(name); n += 1) name = `${base}-${n}`;
  return name;
}

function ServerPicker({ chosen, onChange }) {
  const nodes = useNodes();
  const names = (nodes.data || []).map((node) => node.name);
  if (!names.length) return null;
  return (
    <Field label="Servers to keep for builds" description="Services on them stay until their next deploy, and then run on other servers.">
      <div className="cp-check">
        {names.map((name) => (
          <Checkbox
            key={name}
            label={name}
            checked={chosen.includes(name)}
            onChange={(event) => onChange(event.currentTarget.checked ? [...chosen, name] : chosen.filter((item) => item !== name))}
          />
        ))}
      </div>
    </Field>
  );
}

function RunnerForm({ type, runner, project, hosted, taken, onDone, onCancel }) {
  const editing = Boolean(runner);
  const [name, setName] = useState(() => runner?.name || freeName(project ? `${project}-${type.name}`.slice(0, 38) : type.name, taken));
  const [values, setValues] = useState(() => Object.fromEntries(type.fields.map((field) => [field.key, savedText(runner, field)])));
  const [nodes, setNodes] = useState([]);
  const [allowRequiredTags, setAllowRequiredTags] = useState(Boolean(runner?.allowRequiredTags));
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const refresh = useRefreshCompute();

  const submit = async (event) => {
    event.preventDefault();
    const body = {};
    type.fields.forEach((field) => {
      const value = values[field.key].trim();
      if (value === savedText(runner, field) || (!value && !(editing && (field.clears || field.list)))) return;
      if (field.list) body[field.key] = value ? splitList(value) : [""];
      else body[field.key] = value;
    });
    const missing = type.fields.filter((field) => field.required && !values[field.key].trim() && !(editing && field.secret));
    const problem = (editing ? "" : nameProblem(name.trim(), "runner", 40)) || (missing.length ? `Enter ${missing.map((field) => field.label).join(", ")}.` : "");
    setError(problem);
    if (problem) return;
    if (nodes.length) body.nodes = nodes;
    if (allowRequiredTags !== Boolean(runner?.allowRequiredTags)) body.allowRequiredTags = allowRequiredTags;
    setBusy(true);
    try {
      if (editing) await action(`/build-runners/${runner.name}/update`, body);
      else await action("/build-runners/create", { ...body, name: name.trim(), type: type.id, ...(project ? { project } : {}) });
      notify(editing ? "Runner saved" : `Added ${name.trim()}`, "success");
      await refresh({ again: true });
      onDone();
    } catch (failure) {
      setError(failure.message);
    } finally {
      setBusy(false);
    }
  };

  const set = (key) => (event) => setValues({ ...values, [key]: event.currentTarget.value });

  return (
    <FormStack onSubmit={submit} className="cp-form">
      {editing ? null : (
        <Field label={<>Name<Required /></>}>
          <Input value={name} onChange={(event) => setName(event.currentTarget.value)} maxLength={40} autoComplete="off" spellCheck={false} aria-label="Runner name" />
        </Field>
      )}
      {type.id === "Servers" ? <ServerPicker chosen={nodes} onChange={setNodes} /> : null}
      {type.fields.map((field) => {
        const props = {
          value: values[field.key], onChange: set(field.key), spellCheck: false, "aria-label": field.label,
          placeholder: editing && field.secret ? "Unchanged" : field.placeholder || "", autoComplete: field.secret ? "new-password" : "off",
        };
        return (
          <Field key={field.key} label={<>{field.label}{field.required && !(editing && field.secret) ? <Required /> : <Optional />}</>}>
            {field.multiline
              ? <Textarea className="cp-textarea-mono" rows={4} {...props} />
              : <Input type={field.number ? "number" : field.secret ? "password" : "text"} min={field.number ? 1 : undefined} className={field.secret ? "cp-secret-input" : undefined} {...props} />}
          </Field>
        );
      })}
      {type.id !== "Servers" && !hosted && !project ? (
        <Checkbox
          label="Allow projects that require server tags"
          description="Their source code leaves the servers that they require."
          checked={allowRequiredTags}
          onChange={(event) => setAllowRequiredTags(event.currentTarget.checked)}
        />
      ) : null}
      {error ? <Alert tone="danger">{error}</Alert> : null}
      <SettingsFormActions>
        <Button type="submit" loading={busy}>{editing ? "Save" : "Add runner"}</Button>
        <Button type="button" variant="outline" disabled={busy} onClick={onCancel}>Cancel</Button>
      </SettingsFormActions>
    </FormStack>
  );
}

function RunnerState({ runner }) {
  if (runner.state === "Ready") return <Muted size="sm">Ready</Muted>;
  if (runner.state === "Failed") return <Badge tone="danger">Not working</Badge>;
  return <Badge tone="neutral">{runner.state === "Testing" ? "Testing" : "Not used"}</Badge>;
}

function RunnerCard({ runner, onEdit, onRemove }) {
  const [testing, setTesting] = useState(false);
  const refresh = useRefreshCompute();
  const test = async () => {
    setTesting(true);
    try {
      await action(`/build-runners/${runner.name}/test`);
      await refresh();
    } catch (failure) {
      notify(failure.message, "error");
    } finally {
      setTesting(false);
    }
  };
  const failing = (runner.repositories || []).filter((repository) => !repository.ready);
  return (
    <li className="cp-conn">
      <div className="cp-conn-head">
        <div className="cp-conn-title">
          <strong>{runner.name}</strong>
          {runner.project ? <span className="cp-conn-cloud">{runner.project}</span> : null}
        </div>
        <RunnerState runner={runner} />
      </div>
      {runner.address ? <p className="cp-conn-line">{runner.address}</p> : null}
      {runner.state === "Failed" && runner.message ? <p className="cp-conn-line is-problem">{runner.message}</p> : null}
      {failing.map((repository) => (
        <p key={repository.repository} className="cp-conn-line">
          {repository.repository}:{" "}
          {repository.workflowURL
            ? <a href={repository.workflowURL} target="_blank" rel="noreferrer">Add the workflow file</a>
            : <span className="is-problem">{repository.message}</span>}
        </p>
      ))}
      {runner.canChange ? (
        <div className="cp-conn-actions">
          <Button size="sm" variant="outline" loading={testing || runner.state === "Testing"} onClick={test} aria-label={`Test ${runner.name}`}>Test</Button>
          <Button size="sm" variant="outline" onClick={onEdit} aria-label={`Edit ${runner.name}`}>Edit</Button>
          <Button size="sm" variant="outline" onClick={onRemove} aria-label={`Remove ${runner.name}`}>Remove</Button>
        </div>
      ) : null}
    </li>
  );
}

function RunnerPanel({ type, runners, taken, project, mutable, hosted, onClose }) {
  const [editing, setEditing] = useState(null);
  const [adding, setAdding] = useState(false);
  const [removing, setRemoving] = useState(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const refresh = useRefreshCompute();

  const remove = async () => {
    setBusy(true);
    setError("");
    try {
      await action(`/build-runners/${removing.name}/delete`, { confirmName: removing.name });
      notify(`Removed ${removing.name}`, "success");
      setRemoving(null);
      await refresh();
    } catch (failure) {
      setError(failure.message);
    } finally {
      setBusy(false);
    }
  };

  const mayAdd = mutable && !(hosted && type.platformOnly) && !(project && type.platformOnly);
  if (editing) {
    return <RunnerForm type={type} runner={editing} hosted={hosted} project={editing.project} taken={taken} onDone={() => setEditing(null)} onCancel={() => setEditing(null)} />;
  }
  return (
    <div className="rw-settings-stack">
      {runners.length ? (
        <ul className="cp-conn-list">
          {runners.map((runner) => (
            <RunnerCard key={runner.name} runner={runner} onEdit={() => setEditing(runner)} onRemove={() => { setError(""); setRemoving(runner); }} />
          ))}
        </ul>
      ) : null}
      {mayAdd && (adding || !runners.length) ? (
        <RunnerForm type={type} project={project} hosted={hosted} taken={taken} onDone={() => setAdding(false)} onCancel={runners.length ? () => setAdding(false) : onClose} />
      ) : null}
      {mayAdd && runners.length && !adding ? <Button variant="outline" onClick={() => setAdding(true)}>Add another</Button> : null}
      {!mayAdd && !runners.length ? <Muted size="sm">Only admins can add a runner.</Muted> : null}
      <ConfirmDelete
        opened={Boolean(removing)}
        title="Remove runner?"
        name={removing?.name || ""}
        confirmLabel="Remove runner"
        busy={busy}
        error={error}
        blocked={removing?.usedBy?.length ? `It is selected for ${removing.usedBy.join(", ")}. Select another runner there first.` : ""}
        onClose={() => setRemoving(null)}
        onConfirm={remove}
      >
        <p>Remove <strong>{removing?.name}</strong> and its stored credentials.</p>
      </ConfirmDelete>
    </div>
  );
}

const runnerLabel = (name) => (name === BUILT_IN ? "Built-in" : name);

function RunnerOptions({ runners, value, inherited }) {
  const known = !value || value === BUILT_IN || runners.some((runner) => runner.name === value);
  return (
    <>
      {inherited ? <option value="">{`Default (${runnerLabel(inherited)})`}</option> : null}
      <option value={BUILT_IN}>Built-in</option>
      {runners.map((runner) => (
        <option key={runner.name} value={runner.name} disabled={Boolean(runner.problem) && runner.name !== value}>
          {runner.problem ? `${runner.name} (not allowed)` : runner.name}
        </option>
      ))}
      {known ? null : <option value={value}>{value}</option>}
    </>
  );
}

/** Where a service builds. The default is what its project, organization or platform has selected. */
export function BuildRunnerSelect({ project, value, onChange }) {
  const query = useBuildRunners(project);
  const data = query.data || { items: [] };
  const problem = data.items.find((runner) => runner.name === value)?.problem;
  return (
    <>
      <Field>
        <Select value={value} onChange={(event) => onChange(event.currentTarget.value)} aria-label="Build runner">
          <RunnerOptions runners={data.items} value={value} inherited={data.selected || data.inherited || BUILT_IN} />
        </Select>
      </Field>
      {problem ? <Alert tone="danger">{problem}</Alert> : null}
    </>
  );
}

function DefaultRunner({ project, data, mutable, top }) {
  const [busy, setBusy] = useState(false);
  const refresh = useRefreshCompute();
  const choices = project ? data.items : data.items.filter((runner) => !runner.project);
  const select = async (runner) => {
    setBusy(true);
    try {
      await action("/build-runners/default", { runner, ...(project ? { project } : {}) });
      notify("Saved. The next build uses it.", "success");
      await refresh();
    } catch (failure) {
      notify(failure.message, "error");
    } finally {
      setBusy(false);
    }
  };
  return (
    <SettingsPanel>
      <Field label="Build on">
        <Select value={data.selected || (top ? BUILT_IN : "")} disabled={!mutable || busy} onChange={(event) => select(event.currentTarget.value)} aria-label="Build on">
          <RunnerOptions runners={choices} value={data.selected} inherited={top ? "" : data.inherited} />
        </Select>
      </Field>
    </SettingsPanel>
  );
}

function runnerStatus(rows) {
  if (!rows.length) return "disconnected";
  return rows.every((row) => row.state === "Ready" || row.state === "NotUsed") ? "connected" : "pending";
}

function Runners({ project = "", mutable, hosted }) {
  const query = useBuildRunners(project);
  const all = useBuildRunners("", Boolean(project));
  const [active, setActive] = useState("");
  if (query.isError) return <Alert tone="danger">{query.error.message}</Alert>;
  if (!query.data) return <Muted size="sm">Loading runners…</Muted>;
  const rows = project ? query.data.items.filter((runner) => runner.project === project) : query.data.items;
  const rowsOf = (id) => rows.filter((runner) => runner.type === id);
  const type = typeOf(active);
  const shown = TYPES.filter((item) => !item.platformOnly || (!project && (!hosted || rowsOf(item.id).length)));
  return (
    <>
      <DefaultRunner project={project} data={query.data} mutable={mutable} top={!project && !hosted} />
      <div className="rw-settings-connectors-grid cp-runner-grid">
        {shown.map((item) => {
          const status = runnerStatus(rowsOf(item.id));
          return (
            <ConnectorCard
              key={item.id}
              icon={item.icon}
              name={item.label}
              status={status}
              description={item.description}
              actionLabel={status === "disconnected" ? "Configure" : "Manage"}
              onConfigure={() => setActive(item.id)}
            />
          );
        })}
      </div>
      <SettingsSheet opened={Boolean(type)} onClose={() => setActive("")} title={type?.label || ""}>
        {type ? (
          <RunnerPanel
            key={type.id}
            type={type}
            runners={rowsOf(type.id)}
            taken={(all.data || query.data).items.map((runner) => runner.name)}
            project={project}
            mutable={mutable}
            hosted={hosted}
            onClose={() => setActive("")}
          />
        ) : null}
      </SettingsSheet>
    </>
  );
}

/** Where images are built, for all projects of the organization or of the platform. */
export function BuildRunners({ mutable, hosted }) {
  return (
    <SettingsSection title="Build runners" flat>
      <Runners mutable={mutable} hosted={hosted} />
    </SettingsSection>
  );
}

/** Where the services of one project build, and the runners that only it has. */
export function ProjectBuilds({ project, mutable, hosted }) {
  return <Runners project={project} mutable={mutable} hosted={hosted} />;
}
