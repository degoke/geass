import { useMemo, useState } from "react";
import { Archive, Cloud, CloudCog, Database, GitBranch } from "lucide-react";
import { list } from "@/lib/api";
import { canMutate, isHosted } from "@/lib/dashboard";
import { isDataConnection } from "@/lib/compute";
import { ConnectorCard } from "@/components/ConnectorCard";
import { BuildRunners } from "@/components/compute/BuildRunners";
import { CloudConnections } from "@/components/compute/CloudConnections";
import { SettingsDivider, SettingsSection, SettingsSheet } from "@/layout/SettingsShell";
import { GitHubConnectorPanel } from "@/pages/platform/GitHubConnectorPanel";
import { CloudflareConnectorPanel } from "@/pages/platform/CloudflareConnectorPanel";
import { CloudConnectionConnectorPanel } from "@/pages/platform/CloudConnectionConnectorPanel";

function providerConnectionStatus(connections, provider) {
  const scoped = connections.filter((item) => item.spec?.provider === provider);
  if (!scoped.length) return "disconnected";
  if (scoped.every((item) => item.status?.available)) return "connected";
  return "pending";
}

export function ConnectorsPage({ data, reload, githubInfo, cloudflareInfo }) {
  const [active, setActive] = useState(null);
  // The connections that hold buckets or databases: a project's or an organization's, or a cluster's that also creates servers.
  const projectConnections = useMemo(() => list(data, "cloudConnections").filter((item) => isDataConnection(item.spec?.purposes)), [data]);
  const githubConnected = Boolean(githubInfo?.hasGitHubApp);
  const cloudflareConnected = Boolean(cloudflareInfo?.connected);
  const cloudflareReady = Boolean(cloudflareInfo?.ready);

  const cloudflareStatus = !cloudflareConnected ? "disconnected" : cloudflareReady ? "connected" : "pending";
  const githubStatus = githubConnected ? "connected" : "disconnected";
  const awsStatus = providerConnectionStatus(projectConnections, "AWS");
  const s3Status = providerConnectionStatus(projectConnections, "S3");
  const planetScaleStatus = providerConnectionStatus(projectConnections, "PlanetScale");

  return (
    <>
      <SettingsSection title="Code and domains" flat>
        <div className="rw-settings-connectors-grid">
          <ConnectorCard
            icon={GitBranch}
            name="GitHub"
            status={githubStatus}
            description="GitHub App for repository deploys."
            actionLabel="Configure"
            onConfigure={() => setActive("github")}
          />
          <ConnectorCard
            icon={CloudCog}
            name="Cloudflare"
            status={cloudflareStatus}
            description={
              isHosted(data)
                ? "Domains for your services."
                : cloudflareConnected && !cloudflareReady ? "Setting up the tunnel." : "Tunnel routes and DNS."
            }
            actionLabel={cloudflareConnected ? "Manage" : "Configure"}
            onConfigure={() => setActive("cloudflare")}
          />
        </div>
      </SettingsSection>

      <SettingsDivider />
      <CloudConnections mutable={canMutate(data)} />

      <SettingsDivider />
      <BuildRunners mutable={canMutate(data)} hosted={isHosted(data)} />

      <SettingsDivider />
      <SettingsSection title="Storage and databases" flat>
        <div className="rw-settings-connectors-grid">
          <ConnectorCard
            icon={Cloud}
            name="AWS"
            status={awsStatus}
            description="S3 buckets, backups and RDS databases."
            actionLabel={awsStatus === "disconnected" ? "Configure" : "Manage"}
            onConfigure={() => setActive("aws")}
          />
          <ConnectorCard
            icon={Archive}
            name="S3-compatible storage"
            status={s3Status}
            description="Backups on Cloudflare R2, Backblaze B2 and others."
            actionLabel={s3Status === "disconnected" ? "Configure" : "Manage"}
            onConfigure={() => setActive("s3")}
          />
          <ConnectorCard
            icon={Database}
            name="PlanetScale"
            status={planetScaleStatus}
            description="External MySQL databases."
            actionLabel={planetScaleStatus === "disconnected" ? "Configure" : "Manage"}
            onConfigure={() => setActive("planetscale")}
          />
        </div>
      </SettingsSection>

      <SettingsSheet opened={active === "github"} onClose={() => setActive(null)} title="GitHub">
        <GitHubConnectorPanel info={githubInfo || {}} reload={reload} inSheet />
      </SettingsSheet>

      <SettingsSheet opened={active === "cloudflare"} onClose={() => setActive(null)} title="Cloudflare">
        <CloudflareConnectorPanel reload={reload} info={cloudflareInfo || {}} inSheet />
      </SettingsSheet>

      <SettingsSheet opened={active === "aws"} onClose={() => setActive(null)} title="AWS">
        <CloudConnectionConnectorPanel data={data} reload={reload} provider="AWS" inSheet />
      </SettingsSheet>

      <SettingsSheet opened={active === "s3"} onClose={() => setActive(null)} title="S3-compatible storage">
        <CloudConnectionConnectorPanel data={data} reload={reload} provider="S3" inSheet />
      </SettingsSheet>

      <SettingsSheet opened={active === "planetscale"} onClose={() => setActive(null)} title="PlanetScale">
        <CloudConnectionConnectorPanel data={data} reload={reload} provider="PlanetScale" inSheet />
      </SettingsSheet>
    </>
  );
}
