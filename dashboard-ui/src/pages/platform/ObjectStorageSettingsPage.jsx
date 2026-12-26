import { useState } from "react";
import { CLUSTER_SERVER_ENGINES, clusterObjectStoreServer } from "@/lib/object-storage";
import { DOCS_URL } from "@/lib/platform-nav";
import { Button } from "@/components/geass-ui";
import { SettingsSection, SettingsSheet } from "@/layout/SettingsShell";
import { PlatformPage } from "@/layout/PlatformPage";
import { ObjectStoragePanel } from "@/pages/platform/ObjectStoragePanel";

/** What an admin reads before choosing: one card per server. */
const PROVIDERS = {
  SeaweedFS: {
    tagline: "Broad S3 coverage.",
    strengths: [
      "Versioning, object lock, tagging and bucket policies",
      "Suits bigger or busier workloads",
      "Apache-2.0 license",
    ],
  },
  Garage: {
    tagline: "A small S3 server for small servers.",
    strengths: [
      "About 6 MB of memory when idle",
      "One small binary",
      "Plain uploads, downloads and presigned links",
    ],
  },
};

function ObjectStorageProviderCard({ engine, onSetUp }) {
  const provider = PROVIDERS[engine];
  return (
    <div className="rw-settings-integration-card rw-storage-provider" data-provider={engine}>
      <div className="rw-settings-integration-body">
        <div className="rw-settings-integration-heading">
          <h3>{engine}</h3>
        </div>
        <p>{provider.tagline}</p>
        <ul className="rw-storage-list">
          {provider.strengths.map((strength) => <li key={strength}>{strength}</li>)}
        </ul>
        <Button type="button" variant="outline" onClick={onSetUp} aria-label={`Set up ${engine}`}>
          Set up
        </Button>
      </div>
    </div>
  );
}

export function ObjectStorageSettingsPage({ data, reload, embedded = false }) {
  const [setupOpen, setSetupOpen] = useState(false);
  const [setupEngine, setSetupEngine] = useState(CLUSTER_SERVER_ENGINES[0]);
  const server = clusterObjectStoreServer(data);
  const hasClusterBackend = Boolean(server);

  const openSetup = (nextEngine) => {
    setSetupEngine(nextEngine);
    setSetupOpen(true);
  };

  const providerPicker = !hasClusterBackend ? (
    <SettingsSection title={embedded ? "Object storage" : undefined} flat={embedded}>
      <div className="rw-storage-choose">
        <div className="rw-storage-providers">
          {CLUSTER_SERVER_ENGINES.map((name) => (
            <ObjectStorageProviderCard key={name} engine={name} onSetUp={() => openSetup(name)} />
          ))}
        </div>
        <a className="rw-text-link" href={`${DOCS_URL}guides/object-storage/#choosing-seaweedfs-or-garage`} target="_blank" rel="noreferrer">
          Compare SeaweedFS and Garage
        </a>
      </div>
    </SettingsSection>
  ) : null;

  const activeBackend = hasClusterBackend ? (
    <SettingsSection
      title={embedded ? "Object storage" : undefined}
      flat={embedded && !providerPicker}
    >
      <div className="rw-storage-active">
        <ObjectStoragePanel data={data} reload={reload} />
      </div>
    </SettingsSection>
  ) : null;

  const setupSheet = (
    <SettingsSheet
      opened={setupOpen}
      onClose={() => setSetupOpen(false)}
      title={`Set up ${setupEngine}`}
    >
      <ObjectStoragePanel
        data={data}
        reload={() => { reload(); setSetupOpen(false); }}
        setupEngine={setupEngine}
      />
    </SettingsSheet>
  );

  if (embedded) {
    return (
      <>
        {providerPicker}
        {activeBackend}
        {setupSheet}
      </>
    );
  }

  return (
    <PlatformPage title="Object storage">
      {providerPicker}
      {activeBackend}
      {setupSheet}
    </PlatformPage>
  );
}
