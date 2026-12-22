---
title: "Configuration"
description: "Every configuration surface of Geass that you can reach: CLI variables, platform and cluster settings, defaults, limits, live settings, and ports."
---

Geass has no single configuration file. You reach the settings in these places:

- **Settings** in the dashboard, for platform behavior and add-ons.
- The settings of each service, database, and bucket.
- Flags, variables, and a login file for the `geass` command line.

Geass runs the control plane, the operator, and the dashboard of your cluster, and sets their configuration. This page
lists the settings that you can change, with defaults. It also says which settings take effect immediately.

## Quick reference

| Surface | Where | Changes take effect |
| --- | --- | --- |
| Platform settings | **Settings** | Within seconds, no restart |
| Add-ons | **Settings** → **Add-ons** | Within seconds. Add-on installs take minutes |
| Resource settings | Each service, database, and bucket | Live, or at the next deploy |
| Command line | Flags, `GEASS_*` variables, and `config.json` on the machine that runs `geass` | The next time you run it |

## Command line

The [`geass` command line](/docs/guides/command-line/) runs on your own machine, not in the cluster. It combines a flag, an environment
variable, and the saved login, from highest to lowest precedence. Every command also takes `--json` and `--yes`. For the full list, see
the [CLI reference](/docs/reference/cli/).

| Variable | Flag | Meaning |
| --- | --- | --- |
| `GEASS_URL` | `--url` | The address of the dashboard, for example `https://geass.example.com` |
| `GEASS_TOKEN` | `--token` | An API token. `geass login` also takes the token to save from this variable |
| `GEASS_PROJECT` | `-p`, `--project` | The default project, by its `proj-...` ID |
| `GEASS_ENVIRONMENT` | `-e`, `--environment` | The default environment, for example `production` |
| `GEASS_CONTEXT` | `--context` | Which saved login to use |
| `GEASS_ORGANIZATION` | `geass login --org` | On the Geass console, the ID of the organization to work in |
| `GEASS_CONFIG` | none | The path of the login file. The default is `config.json` in the `geass` folder of your user configuration directory (`~/.config/geass/config.json` on Linux) |

`geass login` saves what it signed in to as a named login, and makes it the current login. The name of the login is the host name of the
dashboard, unless you pass `--name`. The file is JSON. The command creates the folder with mode `0700` and the file with mode `0600`. The
token is stored in plain text:

```json title="~/.config/geass/config.json"
{
  "current": "geass.example.com",
  "contexts": {
    "geass.example.com": {
      "url": "https://geass.example.com",
      "token": "gsw_1a2b3c4d_0123456789abcdef0123456789abcdef01234567",
      "user": "token:CLI: geass CLI on laptop",
      "role": "observer",
      "project": "proj-1a2b3c4d",
      "environment": "production"
    }
  }
}
```

`geass config get-contexts` lists the saved logins, without tokens. `geass config use-context NAME` switches the login. `geass config set-context
--project ... --environment ...` sets the default project and environment for a login. `geass logout` clears only the saved token.

The install script for the command line, `https://rungeass.com/install-cli.sh`, downloads `geass-cli-<os>-<arch>` (Linux
and macOS, amd64 and arm64) from `rungeass.com`, and saves it as `geass`. It reads two variables:

| Variable | Default | Meaning |
| --- | --- | --- |
| `GEASS_VERSION` | `latest` | A release tag to install |
| `GEASS_INSTALL_DIR` | `/usr/local/bin` when you can write to it, otherwise `~/.local/bin` | Where to put the binary |

On Windows, download `https://rungeass.com/cli/latest/geass-cli-windows-amd64.exe`. The MCP server (`geass mcp`) has no configuration of its own. It
uses the same login, flags, and variables, plus `--read-only`, `--allow-delete`, and `--listen`. See [MCP server](/docs/guides/mcp-server/).

## Defaults and limits

| What | Value |
| --- | --- |
| Console session | Set when you sign in with your Geass account |
| API tokens and deploy hooks | At most 600 together. Names up to 60 characters. Lifetime 1 to 3650 days, or none |
| Deploy hooks | A hook answers one time every 30 seconds. At most one hook for each service |
| Command-line sign-in | A request lives 10 minutes. The CLI polls every 5 seconds. At most 100 pending, and 10 started each minute from each address. The token that it gives lasts 30 days, unless the admin selects 7 or 90 |
| `/api/v1` request body | At most 2 MiB |
| Webhooks | At most 20 for each project. 3 delivery attempts. 10 second timeout. Geass keeps the last 20 deliveries |
| Pull request environments | At most 25 open. Default 5 |
| New service size | 0.1 CPU and 128 MB. Allowed CPU: 100m, 250m, 500m, 1, and 2. Allowed memory: 128Mi to 4Gi |
| New database size | 250m CPU and 512Mi memory. 10Gi volume (1Gi for SQLite) |
| New object storage server size | 250m CPU and 512Mi memory for SeaweedFS, 100m and 256Mi for Garage. 10Gi volume, at least 1Gi. The volume can be raised later, and is never lowered |
| Autoscaling | Target CPU 50 percent by default |
| Replica count | 0 to 1000 |
| Sleep when idle | Idle time 30 seconds to 24 hours, 300 seconds by default. 1 to 100 copies when awake, 3 by default |
| Function schedules | At most 8 for each function, in UTC cron syntax. A run times out after 120 seconds. A run is skipped if it cannot start within 5 minutes. A run never overlaps the previous run |
| Function code | At most 256 KiB |
| Compliance | At most 8 required tags for each project. At most 16 tags for each node |
| Environments | At most 100 for each project |
| Backup retention | 7 days by default, 1 to 365. The backups of a deleted database stay for 7 days |
| Deploy history | The last 12 deploys for each service |
| Stored logs | 7 days by default (1 to 90) |
| Terminal session | 5 minutes |
| Domain verification | 15 minutes of polling every 5 seconds |

## Live settings and settings that need a deploy

For a service, database, or bucket, Geass applies some edits immediately, and holds the rest until you deploy.

| Applied immediately | Waits for a deploy |
| --- | --- |
| The replica count, autoscaling, and sleep-when-idle settings of a service. Host, path, and TLS. Metrics scraping. Failure threshold, and the pause and rollback flags. Repository watch patterns | The source of a service (including the code, mode, and schedules of a function), port, variables and secrets, command and arguments, resources, probes, and build settings |
| The backup settings of a database | The version, volume size, CPU, and memory of a database |
| None for buckets | Every bucket setting |

Variables and secrets always need a deploy. See [Projects and environments](/docs/guides/projects-and-environments/).

## Versions Geass pins

Geass installs these add-ons and images at fixed versions. You cannot select other versions from the dashboard.

| Component | Version |
| --- | --- |
| cert-manager (chart) | v1.21.3 |
| kube-prometheus-stack (chart) | 69.8.2 |
| Longhorn (chart) | 1.12.1 |
| CloudNativePG operator (chart) | 0.23.2 |
| MOCO, the MySQL operator for high availability (chart) | 0.27.0 |
| mariadb-operator, which runs MariaDB databases | 26.10.1 |
| MOCO's MySQL, for high availability MySQL (image) | 8.4.10 |
| Victoria Logs (chart) | 0.13.10 |
| Fluent Bit (chart) | 0.58.3 |
| MySQL (image) | 8.4.11 |
| Redis (image) | 7.4.11-alpine |
| SeaweedFS (image), for in-cluster object storage | 4.48 |
| Garage (image), for in-cluster object storage | v2.4.1 |
| alpine/socat (image), the port forwarder next to SeaweedFS | 1.8.1.1 |
| rqlite for SQLite databases | 8.36.16 |
| KEDA (chart), for sleep when idle | 2.21.0 |
| KEDA HTTP add-on (chart), for sleep when idle | 0.16.0 |
| Kaniko for repository builds | v1.23.2 |
| cloudflared | 2024.10.0 |

Postgres runs the `ghcr.io/cloudnative-pg/postgresql` image at the major version in the `version` field of the database (default 16).

## Ports

These ports are on your servers:

| Port | Component | Protocol |
| --- | --- | --- |
| 80, 443 | Traefik: your services | HTTP, HTTPS |
| 8080 | The scale-to-zero proxy, in the cluster only, when that add-on is on | HTTP |
| 10250 | kubelet | HTTPS |
| 8472 | Overlay network (VXLAN) | UDP |

## Troubleshooting

**Metrics are empty.** Make sure that the monitoring add-on is turned on in **Settings** → **Add-ons**. See [Observability](/docs/guides/observability/).

**Log history says "not set up".** The logging add-on is off. Turn on **Logs** in **Settings** → **Add-ons**.

**A service never sleeps after you turn on sleep when idle.** The message under the **Sleep when idle** switch of the service says why. The usual causes are these:

- The Sleep when idle add-on is off. Turn it on in **Settings** → **Add-ons**.
- The add-on is still coming up.
- The service has no public host, or it still has CPU autoscaling on.

See [Scale to zero](/docs/guides/scale-to-zero/).

**`geass` says "not signed in".** Geass found no saved login, `GEASS_URL`, or `GEASS_TOKEN`. Run `geass login --url https://console.example.com`, or make sure that
`GEASS_CONFIG` points at the file that you expect.

## Related

- [People and API tokens](/docs/guides/users-and-tokens/)
- [Command line](/docs/guides/command-line/) and [CLI reference](/docs/reference/cli/)
- [Security](/docs/operations/security/)
