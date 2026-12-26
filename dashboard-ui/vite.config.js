import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";
import path from "node:path";
import { fileURLToPath } from "node:url";

const __dirname = path.dirname(fileURLToPath(import.meta.url));

const dashboardProxyTarget = resolveDashboardProxyTarget();

export default defineConfig({
  plugins: [react(), geassDashboardBackendPlugin(dashboardProxyTarget)],
  resolve: {
    alias: { "@": path.resolve(__dirname, "./src") },
  },
  build: {
    outDir: "../internal/dashboard/frontend/dist",
    emptyOutDir: true,
  },
  server: {
    port: 5176,
    proxy: {
      "/api": dashboardApiProxy(dashboardProxyTarget),
    },
  },
});

function resolveDashboardProxyTarget() {
  const raw = process.env.GEASS_DASHBOARD_URL || process.env.GEASS_DASHBOARD_PROXY || "http://127.0.0.1:8085";
  try {
    return new URL(raw).origin;
  } catch {
    return "http://127.0.0.1:8085";
  }
}

function dashboardApiProxy(target) {
  return {
    target,
    changeOrigin: false,
    ws: true,
    configure(proxy) {
      proxy.on("error", (_error, _req, res) => {
        if (res.writeHead) {
          res.writeHead(502, { "Content-Type": "application/json" });
          res.end(JSON.stringify({
            error: `Geass API unreachable at ${target}. Run: make dashboard-backend`,
          }));
        }
      });
    },
  };
}

function geassDashboardBackendPlugin(target) {
  return {
    name: "geass-dashboard-backend",
    configureServer(server) {
      const check = () => {
        fetch(`${target}/geass-probe`, { signal: AbortSignal.timeout(2000) })
          .then((response) => {
            if (!response.ok) {
              console.warn(
                `\n[geass] ${target} responded ${response.status} to /geass-probe — not the Geass dashboard.\n` +
                  "        Start the API: make dashboard-backend   (or: make run)\n" +
                  `        Or set GEASS_DASHBOARD_URL to your dashboard origin.\n`,
              );
            }
          })
          .catch(() => {
            console.warn(
              `\n[geass] No dashboard at ${target}.\n` +
                "        Start the API: make dashboard-backend   (or: make run)\n" +
                `        Or set GEASS_DASHBOARD_URL before pnpm dev.\n`,
            );
          });
      };
      server.httpServer?.once("listening", check);
    },
  };
}
