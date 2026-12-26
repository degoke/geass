import { useRouterState } from "@tanstack/react-router";
import { BarChart3, Bell, Blocks, Building2, Container, Database, Globe, HardDrive, KeyRound, LockKeyhole, LogIn, Plug, ScrollText, Settings, Users } from "lucide-react";
import { settingsLinksFor } from "@/lib/platform-nav";
import { isPlatformSession, useBootstrap, isHosted } from "@/lib/dashboard";
import { SettingsShell } from "@/layout/SettingsShell";

const SETTINGS_ICONS = {
  general: Settings,
  usage: BarChart3,
  domain: Globe,
  connectors: Plug,
  tokens: KeyRound,
  auth: LogIn,
  users: Users,
  organizations: Building2,
  alerts: Bell,
  addons: Blocks,
  secrets: LockKeyhole,
  audit: ScrollText,
  registry: Container,
  object: HardDrive,
  databases: Database,
};

export function PlatformSettingsLayout({ children }) {
  const pathname = useRouterState({ select: (state) => state.location.pathname });
  const { data } = useBootstrap();
  const nav = settingsLinksFor(isPlatformSession(data), isHosted(data)).map((item) => ({
    id: item.id,
    label: item.label,
    to: item.to,
    icon: SETTINGS_ICONS[item.id] || Settings,
    active: item.active(pathname),
  }));

  return (
    <SettingsShell title="Settings" nav={nav}>
      {children}
    </SettingsShell>
  );
}
