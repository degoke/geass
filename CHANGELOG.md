# Changelog

All notable changes to Geass are written here. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and releases are numbered as described in [docs/releasing.md](docs/releasing.md): one version for the installer, the
operator, the command line and its MCP server, which always ship together.

Geass is before 1.0. The custom resources are `v1alpha1`, and until 1.0 a minor release (`0.x`) may change behaviour
that a patch release (`0.x.y`) does not. What a release does to an existing cluster is always stated here, and the
installer refuses a downgrade.

Add your change under **Unreleased** in the pull request that makes it. The release process moves those notes under the
new version.

## [Unreleased]

### Added

- **Build runners.** Build images on servers that you keep for builds, with GitHub Actions, on your own BuildKit server, or
  with Depot. Add a runner in **Settings** → **Connectors** → **Build runners**. Then select it for your organization, a
  project, or a service. `geass runners`, the REST API, the SDKs, and the MCP server can also select a runner. Without a
  selection, builds run as before.
- **A new GitHub App permission.** An app that Geass registers now asks for **Actions: Read and write**. Only the GitHub
  Actions runner uses it. To use this runner with an app that exists, set the permission on GitHub, and accept it on the
  installation. Other builds need no change.
- **Servers keep memory for their operating system.** Each server keeps the memory that its system needs (about 1.1 GB
  of 4 GB), and stops a service before all of the memory is used. A busy service can no longer make a server stop
  answering. Geass changes the servers that you already connected one at a time, and only when their workloads still
  fit. The **Usage** page names each server that it cannot change.
- **Low memory alert.** Geass sends a warning when a server has less than 10% of its memory free for 10 minutes. The Geass
  team gets alerts for the management server.
- **No backup storage alert.** Geass sends a warning when a database has backups on, but has no backup storage for one hour.
- **Backups in any S3-compatible storage.** **Settings** → **Connectors** has a new card, **S3-compatible storage**. Use it
  to keep backups in Cloudflare R2, Backblaze B2, or other storage that has a public HTTPS address. Geass writes, reads,
  and deletes a test file before it saves the storage. It shows a warning when the storage is on one of your own servers.
- **The size and cost of backups.** The **Backups** tab of a database shows the size of its backups. For Amazon S3 and
  Cloudflare R2, it also shows an estimate of the cost for each month.
- **Clear words about what is not backed up.** Geass says so for Redis and for shared database servers. When you add a
  database to a project that has no backup storage, a link opens the setting.
- **Audit log.** On hosted Geass, **Settings** > **Audit log** shows an admin who changed what, when, from where, and with
  what result. It covers the dashboard, the API, the command line, AI agents, sign-ins, and people. Filter it, or export it
  as CSV. A record never has a value that someone sent. Geass keeps the records for 90 days. The command `geass audit-log`
  and the operations `/api/v1/audit-records` read it too. A cluster without hosted sign-in writes the records to the
  operator's log.
- **API tokens with scopes.** In **Settings** > **Tokens**, select **Selected scopes** to limit a token to what a program
  needs, for example `templates:deploy`. You can also limit the token to projects, to environments, or to the projects that
  it creates. Tokens that you made before work as they did.
- **A Go SDK.** `github.com/degoke/geass-go` manages projects, services, databases, buckets, and templates from your own
  program.
- **A stable REST API.** The OpenAPI document describes each field of each answer. A patch release does not break the API.
  Before 1.0, a break comes only in a new minor release, and this file says what breaks.
- **More operations in the REST API.** You can change and deploy a bucket, save and delete a template, and send more settings
  of a service, such as its probes and TLS.
- **Management servers for hosted Geass.** `geass install --management` installs the control plane host. The host runs
  each customer's K3s server as a pod, and each customer's Geass operator beside it.
- **Move a management server.** `geass move export` stops a management server and packs its state in one file.
  `geass move import` starts it on a new machine, which can be at another cloud. Customers' apps keep running, and
  customers change nothing. See [docs/moving-the-management-server.md](docs/moving-the-management-server.md).
- **Rebuild a lost management server.** `geass rebuild` builds a management server again on a new machine from the backup
  bucket, the key of the bucket, and the server token. Customers' servers connect again, and customers change nothing. A
  customer who joined after the last snapshot does not come back. See
  [docs/rebuilding-the-management-server.md](docs/rebuilding-the-management-server.md).
- **Hourly snapshots on management servers.** A management server sends a snapshot of its state to the bucket each hour,
  and keeps 72. Geass reports a problem when the newest copy is more than 3 hours old. On a server that you installed
  before, run `geass etcd-snapshots enable`.
- **A private network between an organization's servers.** On hosted Geass, WireGuard encrypts the traffic between the
  servers of a new organization. The servers can be at different clouds, or behind a router in your own building. An
  agent on each server finds an address that works for each other server, and the page of your servers names two servers
  that cannot reach each other. Open 51820/udp instead of 8472/udp. A GeassControlPlane has the new field
  `spec.serverNetwork`.
- **Servers with the same host name.** The command that adds a server adds a short ID to the name of the server, for example
  `ubuntu-6c806c46`. Before, a second server with the same host name did not join. Servers that you added before keep their
  names.
- **One port for all control planes.** A GeassControlPlane with `spec.apiHost` is served on port 443 by name, with TLS
  SNI. Customer servers join with `--disable-apiserver-lb`, and a relay on each server carries pod traffic to the API
  server.
- **Datastore backups.** Each customer's SQLite datastore streams to the bucket of the management server's etcd
  snapshots with Litestream. An empty volume is restored from the bucket before K3s starts.
  The copy is at most about one minute old.
- **Metrics in one store.** The management server runs VictoriaMetrics. Each customer's operator sends its cluster's
  metrics there with the label `geass_tenant`, and the customer's dashboard reads only its own.
- **Secrets that only customer servers can open.** On hosted Geass, the dashboard and the command line seal each secret
  with the public key of the customer's servers. Apps get sealed secrets as environment variables and as files in
  `/secrets`, through the Secrets Store CSI Driver. **Settings** > **Secrets key** downloads the recovery key one time, and restores the key to a new
  server.
- **Secrets are encrypted at rest.** Each hosted cluster encrypts its Secrets, such as database passwords, in its
  datastore. The key is kept apart from the datastore and its backups.
- **Limits on each hosted control plane.** Each customer's K3s server has a CPU limit and a memory limit. A network policy
  keeps it away from the management cluster's API, its internal services, and the cloud's instance credentials.
- **A disk limit for each customer.** A management server keeps customers' datastores on a disk of their own, with a quota
  for each customer. The installer reserves half of the free space for it, and needs at least 8 GiB free.
  Fleet alerts tell the Geass team when a customer's disk is more than 80% full, and again at 90%.
- **A Customers page on management servers.** The dashboard of a management server lists each customer, with the owner, the
  status, the servers, the memory, the last backup, and the alerts. Only its administrators can open the page. On a
  server that you installed before, run the new installer with `--upgrade`.
- **Pause a customer, and change their limits.** An administrator of a management server can pause a customer on the
  **Customers** page. The customer's apps keep running, but the customer cannot deploy or open the dashboard. The page also
  sets how much memory and CPU of the management server each customer can use.
- **Fleet alerts.** The management server watches every customer's control plane, operator, and datastore backups,
  and alerts the Geass team in Slack. Set the webhook with `GEASS_ALERTS_SLACK_WEBHOOK_FILE`.
- **API keys and `geass login` on Better Auth.** On Geass, API keys and deploy hooks are Better Auth API keys of the
  organization, made and revoked in **Settings** → **Tokens** as before. A person's keys are revoked when they leave or
  are removed. `geass login` signs in with OAuth device authorization at the Geass account, acts with the person's role,
  and renews itself.
- **Create the first server in your AWS account.** On **Add your first server**, click **Create on AWS**. A
  CloudFormation stack makes a role that Geass assumes with your organization's external ID, and Geass creates one EC2
  instance. Geass keeps no key of your account. An AWS connection for machines can now hold only `roleArn`. A management
  server gets Geass's own AWS key from `GEASS_AWS_ACCESS_KEY_ID`, `GEASS_AWS_SECRET_ACCESS_KEY_FILE`, and
  `GEASS_AWS_TEMPLATE_URL`.
- **Servers in Lagos and other AWS Local Zones.** **Create on AWS** offers Africa (Lagos), Local Zone, and selects it by
  default. An EC2 server or pool with the new **Zone** setting goes to that zone. Geass turns the zone on, makes a
  subnet there, and uses `gp2` disks, because Local Zones do not sell `gp3`. If the Africa (Cape Town) Region is off in
  the AWS account, **Create on AWS** turns it on and shows the progress. A key of an IAM user needs the extra policy in
  the AWS connector documentation.
- **Cloudflare publishes services on hosted Geass.** In **Settings** → **Connectors**, select a zone, and then DNS records
  or a Cloudflare Tunnel. Each service without a domain gets a hostname in the zone. Geass creates the records, and does
  not change a record that it did not make. The address of the dashboard does not change.
- **Copy the join command.** The command on **Add your first server** has a **Copy** button.
- **Sign in without a password.** Geass has no passwords. To create an account, enter a name and an email, and then
  the 6-digit code from the email. To sign in, enter your email and the code. You can also continue with Google or
  GitHub, or use a passkey. With two-factor sign-in on, Geass asks for the code from your authenticator app after the
  code by email.
- **A management server needs email.** `geass --management` stops when `GEASS_SMTP_PASSWORD_FILE` and
  `GEASS_MAIL_FROM` are not set, and `geass-auth` does not start without SMTP.
- **The sign-in pages look like the console.** They use the console's theme, fonts, and light or dark setting.
- **Emails in the Geass design.** The sign-in code and the invitation emails have an HTML part, in light or dark, and a
  plain-text part.
- **Two-factor sign-in and passkeys.** On **Sign-in security** in the account menu, each person can turn on a code
  from an authenticator app, with backup codes, and add passkeys. To turn two-factor sign-in on or off, the person must
  have signed in during the last 10 minutes.
- **Delete an organization.** An owner deletes the organization on the **People** page. Geass deletes its cluster and
  its API tokens, and shows the command that removes Geass from each server.
- **Invitations and roles.** Owners and admins invite people by email, change roles, and remove people on the
  **People** page of the console. A change applies within 15 seconds.
- **Sign-up and the console.** `geass install --management` sets up `geass-auth`, a Better Auth service with its own
  PostgreSQL, and a console at `console.<domain>`. Customers sign up, name an organization, and get the command that
  connects their first server. That server's first join makes the organization's control plane. For email checks and password resets, give a ZeptoMail SMTP token in `GEASS_SMTP_PASSWORD_FILE`
  and the sender in `GEASS_MAIL_FROM`.
- **One app for customers.** Customers use only `console.<domain>`. The console shows the dashboard of the active
  organization, and the organization menu switches between organizations. **Show the command** is on the empty
  **Servers** page. `geass login --url https://console.<domain>` signs in the command line, and `--org` or
  `GEASS_ORGANIZATION` selects the organization. Each organization also gets `<slug>.<domain>`, which its GitHub App
  sends webhooks to.
- **A small image for the secrets agent.** Customer servers pull `ghcr.io/degoke/geass-secrets`, a public image of the
  agent alone, and not the operator image. `--secrets-agent-image` sets another image on the management server.
- **Events and runs.** The **Events** tab of a service, a database, or a bucket shows what the cluster reported about
  it in the last hour. The **Runs** tab lists the scheduled runs of a function, the backups of a database, and the steps
  of a logical database, with the output of each run. The commands are `geass apps|databases|stores events` and
  `geass apps|databases runs`. The MCP tools are `resource_events`, `list_runs`, and `run_logs`. Viewers cannot read
  them.
- **More routes for a service.** **More routes** under **Networking** adds hostnames and paths to one service. The
  command is `geass apps update web --route www.example.com`.
- **Pin a commit.** **Pin a commit** under **Source** builds one commit of a repository service and ignores pushes.
- **Private images.** **Registry login** under **Source** pulls an image from a private registry. Your servers read
  the login to pull the image, so it is not sealed. Use a read-only token.
- **`geass apps update`** and the MCP tool `update_app` change the routes, the start command, and the pinned commit.
- **Replace a PlanetScale token.** Click **Edit** on a PlanetScale connection under **Connectors**, or run
  `geass connections update NAME --credential-file token=-`.

### Changed

- **Shorter dashboard screens.** Labels, badges, and lines that repeated a fact are gone. A badge now shows only what needs
  your attention. The dashboard uses the word "servers" in place of "nodes" on the **Usage** pages.
- **New names for some controls.** In the settings of a project: **Create environment**, **Save as template**, **Save**, and
  **Delete a resource**. On a service: **Raw editor**, **New variable**, and **Add reference**. On a database, the
  **Monitor** tab is now **Metrics**.
- **Links to a section or a filter.** The address in the browser holds the open section of the project settings and the
  filters of the project logs. So you can share the link.
- **Plain sign-in pages and emails.** The slogan is gone, and each button names its action.
- **Builds have limits.** A build can use up to half of the memory and CPU of your largest server, from 1 to 4 GiB and from
  1 to 4 CPUs. Each server runs one build, and a large server can run more. Other builds wait, and the service shows the
  reason.
- **Hourly backups for MySQL, MariaDB, and SQLite.** Geass made one copy each day. Now it makes one each hour, keeps the
  last 24, and then keeps one for each day. Replicated MariaDB keeps its continuous backups.
- **`spec` and `status` in the REST API have fixed fields.** Before, they held the internal settings of a resource. If a
  script reads a field that is gone, use the fields in `GET /api/v1/openapi.json`. To delete a project, `confirmName` can now
  also be the ID of the project.
- **Support is by email.** The **Support** link in the dashboard opens a message to `support@rungeass.com`. It opened the GitHub
  issues of the Geass repository, which is now private.
- **The documentation uses plain words.** It says what you can do with your servers, apps, and databases, and it describes
  the steps of hosted Geass.
- **The Usage page shows charts.** **Usage** in the left rail shows how much CPU, memory, and storage is reserved and in
  use, for the cluster and for each project, with charts. Point to a chart to read a value. **Settings** → **Usage** keeps
  the servers, network isolation, regions, database recovery, and HA readiness.
- **A card for each server cloud.** **Settings** → **Connectors** shows each cloud as a card, the same as the other
  connectors.
- **Object storage links to the comparison.** The comparison of SeaweedFS and Garage is now in the documentation.
- **A wider panel.** The panel of a service or database on the canvas is up to 880 pixels wide.
- **HTTPS needs no certificate email.** Geass creates its Let's Encrypt issuer without a contact email when none is set.
  **Certificate email** under **Settings** → **Domain** is now optional.
- **Start arguments with spaces.** **Command** and **Arguments** are split as a shell splits words. To keep a space
  in one argument, put the argument in quotes.
- **Proprietary license.** Geass is no longer open source. Versions published earlier under the Apache License 2.0 stay
  under that license.
- **The command line downloads from rungeass.com.** Run `curl -sfL https://rungeass.com/install-cli.sh | sh`. The
  binaries are at `https://rungeass.com/cli/<version>/`.

- **Add-ons on first use.** A hosted customer cluster installs cert-manager when the first ingress asks for a
  certificate, and KEDA when the first app asks to scale to zero. Its Traefik Hub CRDs have open schemas, which
  use less memory.
- **Hosted dashboards hide Domain and Organizations.** rungeass sets a customer's dashboard address and organizations,
  so the dashboard does not ask for a domain.
- **Delete removes the shared database.** When a control plane with `spec.datastore` is deleted, its database is
  dropped from the shared PostgreSQL.

### Removed

- **Dashboard controls that did nothing.** The disabled **Description**, **Change visibility**, and **Restart policy**
  fields, and the empty **Network Logs** tab.
- **The public install script and the install guides.** Geass is a hosted service. Customer dashboards have no
  password sign-in, no **Settings** > **Sign-in**, and no **Settings** > **Users**.
- **A dashboard address for each customer.** The wildcard certificate, the Ingress of each dashboard, and the sign-in
  client of each dashboard are gone. `GEASS_CLOUDFLARE_TOKEN_FILE` is no longer used. `--dashboards-domain` is now
  `--domain`.
- **`kubectl` in the docs and the console.** Customers use the dashboard and the command line. The resource reference
  pages and the **Copy kubectl command** button are gone.

### Fixed

- **The form for a shared database server opens.** Before, **Set up a server** showed an error page.
- **Add reference is always available.** Before, you could not add a reference after you closed the hint on the
  **Variables** tab.
- **Delete project counts all resources.** Before, the dialog counted only the resources of one environment.
- **A page that does not exist says so.** It has a link to your projects.
- **`geass mcp --listen` stops immediately when an agent is connected.** Before, it waited 5 seconds and then reported an
  error.
- **A build that runs out of memory says so.** The reason gives the limit and what to do. Before, it was "kaniko Job failed".
- **Backup storage that stops working sends an alert.** The database shows **At risk**, and the **Backups failing** alert
  arrives after 5 minutes. Before, there was no alert.
- **A restore waits for room.** When a server was lost, its databases still counted as work on the new server. A restore
  could then fail after 30 seconds with "Provisioning failed after repeated errors". Now they do not count, and work that
  needs more room waits for it.
- **Backups larger than 5 GB.** Geass sends a large copy of MySQL, MariaDB, or SQLite in parts. Before, storage refused a
  copy that was larger than 5 GB.
- **Alerts work on hosted Geass.** A customer could add a channel in **Settings** → **Alerts**, but no alert arrived.
  Now each customer's operator sends the alerts of that customer, with no add-on on their servers. Only the alert for a
  read-only disk, and the check of disks that are not the system disk, need the **Metrics** add-on. **Send test** answers
  in a few seconds. A channel shows why its last alert was not sent. After the update, a channel gets the problems that
  exist at that moment.
- **A channel can select Storage failing.** Geass refused a channel that selected only some alerts when **Storage failing**
  was one of them.
- **No false alarm about Geass.** When a customer of hosted Geass turns on **Metrics**, the dashboard no longer reports
  that Geass is down.
- **`geass logout` removes the whole sign-in.** It left the part that renews the sign-in on the disk.
- **Remove a server that joined with the command.** **Remove** in **Settings** → **Usage** and `geass servers remove`
  answered "not found". Now Geass moves the services off, removes the server, and shows the command to run on the
  machine. This also works for a server that is **Not ready**.
- **A deleted Cloudflare tunnel is not used again.** Geass found a deleted tunnel by its name, and did not make a new one.
- **Alerts say what they need.** On a cluster that is not hosted, when the Metrics add-on is off, **Settings** → **Alerts** says so and links to
  **Add-ons**. Before, the page showed a network error.
- **Settings pages line up.** The pages use the full width, sections have even spacing, and fields in dialogs have
  borders again.
- **General settings no longer repeats the list of settings pages.**
- **Copy buttons work when the browser denies the clipboard.** Some browsers that are part of another app deny it, and it
  does not exist on a page without HTTPS. The dashboard then copies in a different way. If that fails, you see a message.
- **Launch stack opens in the Region of the role template.** Before, it always opened in US East (N. Virginia), which the
  policy of some AWS organizations denies.
- **A cloud connection that fails its first check now says why.** Before, the connection showed as not available with
  no reason, because the status could not be saved.
- **Customers can connect GitHub.** A customer's dashboard refused to register a GitHub App until it verified a domain
  of its own, which a dashboard behind the console does not have.
- **GitHub App names fit.** The default name of a new GitHub App is at most 34 characters, the most that GitHub takes.
- **New hosted control planes with backups start.** K3s did not find the folder of its database on a new volume.
- **A hosted control plane that does not start gets the next update.** Before, its pod kept the old template until
  someone deleted it.
- **The network policy check works on hosted clusters.** It runs the secrets agent image, which customer servers have.
- **A failed service starts again after you change it.** Before, a service with **Failed** stayed failed after a
  change to its settings. This also applied to databases, buckets, and projects.
- **Hosted control planes with backups do not stop writes.** After each compaction, the datastore waited 30 seconds
  for the backup stream, and blocked every write. The Geass operator then lost its lease and restarted. Now the
  datastore does not wait for the stream.
- **A burst of errors does not fail a service at once.** Five errors in one second marked a service **Failed**. Now
  the errors must also go on for 30 seconds.
- **A save right after another change is not lost.** A save could fail with "could not complete the request" when
  Geass had just updated the status of the service. For example, this happened to `geass apps update` just after
  `geass apps create`.

## [0.0.1] - 2026-12-14

The first public release, open source under the Apache License 2.0.

### Added

- **A server needs 4 GB of memory.** The installer refuses a server that reports less than 3400 MiB, and the docs say
  4 GB. On a 2 GB server, K3s restarted every one or two minutes after a database was deployed, also with metrics and
  logs off and a swap file.
- **A new cluster is built on a tested K3s.** Without `--k3s-version`, the installer installs `v1.36.5+k3s1`, the K3s
  release that this Geass release is tested on. The installer
  ignores an `INSTALL_K3S_VERSION` or `INSTALL_K3S_EXEC` that is set in its environment.
- **Settings > Registry for the platform.** An admin sets where repository builds push, and the login, in the
  dashboard. **Remove registry** takes both away. The v1 API has `GET /settings/registry`,
  `POST /settings/registry/save`, and `POST /settings/registry/clear`. A password in the address gets `400`.
- **First sign-in with a setup link.** The installer creates no user and prints no password. On a cluster whose
  dashboard has no users, it prints a setup link, `https://<public IP>/setup#<token>`. The link opens **Create your
  admin**, where you choose the username and a password of 12 characters or more. Then Geass signs you in. The link
  works one time, for 24 hours. The Secret `geass-dashboard-auth` holds only a SHA-256 hash of the token, under the key
  `setup`. The token is after the `#`, so browsers do not send it to a server. A wrong token counts toward the sign-in
  lockout of the address. An update of a cluster whose dashboard has no users also prints a link. See [Sign in to the dashboard](website/src/content/docs/docs/getting-started/sign-in.md).
- **The dashboard over HTTPS at the public IP address.** A new cluster sets `spec.dashboard.publicIP: true`. The
  operator then serves the dashboard at the public IPv4 address of the server, with a Let's Encrypt certificate for
  that address. The certificate uses the Let's Encrypt `shortlived` profile, and cert-manager renews it. You need no
  domain and no certificate email, but ports 80 and 443 must be open. The condition `DashboardPublicIP` and the field
  `status.dashboardPublicURL` report the state. When a dashboard domain is verified, the operator removes the address.
  If the server has no public IPv4 address, or the address cannot be served, the installer prints the reason, an `ssh`
  command, and a link to `http://localhost:8085`.
- **`dashboard-link` command.** Run
  `curl -sfL https://github.com/degoke/geass/releases/latest/download/install.sh | sudo sh -s -- dashboard-link` on a
  control plane server to print a new setup link. If you enter the name of an existing user, the link sets the
  password of that user and makes the user an admin. This command replaces the `kubectl` procedure for a cluster where
  nobody can sign in.
- **The install ends when Geass is ready.** The installer waits up to 15 minutes for certificates, metrics, and storage
  to run, and it prints what is left while it waits. You no longer check the cluster on the server before you deploy.
  If the time ends first, the installer says that Geass is still starting. The dashboard then shows **Geass is
  starting** at the top of each page until the cluster is ready.
- **The dashboard on the loopback address.** The installer adds the service `geass-dashboard` on the first server, as
  a systemd unit or an OpenRC script. The service keeps the dashboard on `127.0.0.1:8085` and on no other address. When
  the dashboard has no public address, run `ssh -L 8085:127.0.0.1:8085` to the server, and open `http://localhost:8085`.
  The service manager starts the forward again when the dashboard pod changes. A server that you installed with an
  earlier release does not get this service.
- **Certificate email in the dashboard.** **Settings** → **Domain** has a **Certificate email** field. It sets the
  contact address of the Let's Encrypt account, `spec.addons.certManager.acmeEmail`, and it shows the state of the
  issuer. Before, you could set the address only with `GEASS_ACME_EMAIL` or `kubectl patch`.
- **Manage dashboard users without kubectl.** An admin adds, changes, and removes users under **Settings** → **Users**.
  The same actions are in `geass users list|add|set-role|reset-password|remove`, and in `GET /api/v1/users` and the other
  `/api/v1/users` routes. A user has the role `admin` or `viewer`. When Geass makes a password, it shows the password one
  time. A password reset or a removal signs the user out. Geass refuses to remove the last admin or to make the last
  admin a viewer. **Sign out everyone** (`geass users sign-out-all`) ends every session and keeps the API tokens. The
  Secret `geass-dashboard-auth` keeps its shape. A cluster that is already installed needs no change. You can still edit
  the Secret by hand. Only the platform's administrators can use these routes. A token manages viewers only: it cannot
  make an admin or set an admin's password. The dashboard's own
  tests cover the handler chain. A real browser on the real operator against K3s (server only, 2026-10-30) did these
  actions: add, change a role, reset, remove, and sign out everyone. See
  [Users and API tokens](website/src/content/docs/docs/guides/users-and-tokens.md).
- **Turn the add-ons on and off in the dashboard and the command line.** **Settings** → **Add-ons** (admins only) lists
  **Sleep when idle** (`spec.addons.serverless`), **Replicated storage** (`spec.addons.longhorn`), **Metrics**
  (`spec.addons.monitoring`, with the `lite` or `full` footprint), and **Logs** (`spec.addons.logging`, with 1 to 90 days of
  retention). Each shows a state (`Off`, `Installing`, `Ready`, or `Failed`) with the reason, and a **Retry install** button for
  an add-on whose install job failed or was suspended, which used to need `kubectl delete job`. Replicated storage can be turned
  on and cannot be turned off, because Geass never uninstalls it. The same is in `geass addons` (`list`, `enable --wait`,
  `disable`, `set`, `retry`) and in the API: `GET /api/v1/settings/addons` and `POST /api/v1/settings/addons/{name}/save` and
  `/retry`. The operator writes the state to the new field `status.addons` of the cluster (additive: `make crd-compat` passes)
  and carries out a retry when the cluster has the annotation `geass.dev/retry-addon`. Existing clusters change when the
  operator is updated: they get `status.addons` and nothing else. The guides on sleep when idle, storage, and observability
  now use the page, and keep their `kubectl` steps under their *Under the hood* sections. Metrics and logs stores outside the
  cluster are not on the page yet.
- **Server management without `kubectl`.** The **Nodes** table on the **Usage** page, `/api/v1`, and the command line now
  do what needed `kubectl` before. The changes are additive.
  - A server that has not joined, or failed to join, has a row with its phase and its error. The phase is `Waiting`,
    `Creating machine`, `Joining`, or `Failed`. `GET /servers` and `geass servers list` list these servers.
    `geass nodes list` also lists them.
  - **Retry** starts a failed server over. Use `POST /servers/{name}/retry` or `geass servers retry NAME`.
  - **Update host keys** replaces the lines for one server in the `known_hosts` of its SSH key Secret. Use
    `POST /servers/{name}/host-keys` or `geass servers update NAME --known-hosts-file FILE`. Lines for other servers stay.
    Geass refuses a machine that it created, and keys that list no key for the address of the server.
  - **Cordon** and **Uncordon** use `POST /nodes/{name}/cordon`, `POST /nodes/{name}/uncordon`,
    `geass nodes cordon NODE`, and `geass nodes uncordon NODE`. Geass refuses to cordon the last node that can start new
    services. Geass refuses to uncordon a node that it cordoned for an upgrade or for a pool.
  - The nodes in the API now have `cordoned` and `cordonedBy`. The **Status** column is now the second column. It says
    **Cordoned** where it said **Unschedulable**. The row actions are in a menu.
  - **HA readiness** shows a table with every condition and whether it passed.
  - Geass does not remove a control plane server here. Geass has no SSH access to it, so it cannot stop K3s on the machine.
- **Mesh networking: nodes at several sites, some behind a NAT.** `spec.network.mesh` on the cluster says what joins them:
  `provider: WireGuard` (the default, K3s's own `wireguard-native` backend, which is what `multiSite` always meant) or
  `provider: Tailscale` (a Tailscale or Headscale network through K3s's `vpn-auth`, with `tailscale.authKeySecretRef` and an
  optional `controlServerURL`). The installer takes `GEASS_MESH=wireguard|tailscale`, with `GEASS_TAILSCALE_AUTH_KEY_FILE` and
  `GEASS_TAILSCALE_CONTROL_URL`; for Tailscale it writes `vpn-auth-file`, the tailnet address as `node-external-ip` and
  `tls-san` and no flannel setting, keeps the key in a mode 600 file and in the Secret `geass-mesh-auth`, and sets
  `spec.serverURL` to the control plane's tailnet address. A worker joined by the operator brings itself onto the tailnet
  first (new steps `install-tailscale` and `join-tailnet`, with the key taken out of every error) and advertises the
  address it got there; a WireGuard worker advertises its `spec.eip`. A Tailscale mesh opens no UDP 51820, in the firewalls
  Geass makes at clouds or at the control plane. With the field set, the operator refuses a join that cannot work (mesh
  settings that cannot be used, a missing or unusable auth key, a WireGuard address that is not a usable IP address, a
  control plane that was built without the mesh) and writes a `MeshReady` condition on the cluster naming what needs
  attention (a private `serverURL`, nodes that are not on the mesh, a control plane without the mesh); the installer
  refuses a WireGuard mesh address no other machine can use. Apart from the overlay check in the next entry, it never tests that traffic flows between sites, that UDP 51820
  is open, a NAT's behaviour or the path's MTU: the documentation gives the commands to check. A cluster that does not set the field gets exactly the K3s settings,
  join commands, cluster object and monitoring values it got before (tests compare them with what the code produced earlier),
  and `multiSite` alone is still joined and left alone as it was. Off by default; additive to the CRD. **Run once, on EC2, in
  two networks of one region** (2026-10-28): a WireGuard worker behind a Linux NAT that forwarded only SSH joined in 17 s and stayed joined; with randomised source
  ports and with UDP 51820 forwarded it worked too; with UDP 51820 dropped the join succeeded and every check in Geass stayed
  green while pods lost every packet. Tailscale worked against a self-hosted Headscale with exactly what Geass writes. The
  installer now warns when `GEASS_NODE_EXTERNAL_IP` is on no interface of the machine (an EC2 Elastic IP is not, and the
  WireGuard install fails without it on `lo`). **Not run:** wide-area paths, other clouds, Tailscale's own service, a pool
  at a second provider. Also tested with unit tests, tests against a real API server (the CRD's rules and defaults, the
  condition) and the worker's new shell commands run locally with a stand-in `tailscale`. See
  [Mesh networking](website/src/content/docs/docs/operations/mesh-networking.md).
- **A non-fatal overlay check for a mesh.** On the EC2 run a blocked UDP 51820 left the node, the `GeassNode`, the cluster and
  `MeshReady` green while pods lost every packet. For a cluster that sets `spec.network.mesh`, the operator now makes a TCP
  connection from its own pod (which the installer pins to a control plane node) to port 9 on the first address of each other
  node's IPv4 pod range, which on K3s is the node's `cni0` bridge. The kernel routes it by the route to that range, so it follows
  the flannel WireGuard interface or `tailscale0`. A refusal or an accepted connection is an answer; silence for 4 seconds or "no
  route to host" is not. A node that gives no answer on two probes in a row turns `MeshReady` `False` with the new reason
  `OverlayUnreachable`, a message that names the nodes, says it is one probe from one point, and says what to check (UDP 51820 and
  the NAT, or the tailnet's rules and routes, or a firewall on the node). When nodes answer, `MeshConfigured` says how many and
  what was and was not tested, or why no probe ran (the operator is not on a node's pod range, no other node is ready, or it is
  turned off with the annotation `geass.dev/mesh-overlay-check=off` on the cluster). It never refuses or fails a join, never
  changes the cluster's `Ready`, runs nothing on a node and uses no SSH, and runs only while `MeshReady` would otherwise be
  `True`. Bounded: one connection per node, at most 10 at a time, 20 nodes and 15 seconds per pass, five minutes between probes of
  a node that answers and 30 seconds doubling to five minutes after a silence. It does not test two workers against each other,
  large packets (MTU), DNS or a service, and it can be wrong (a node with no pod yet has no bridge address, a firewall on the node
  can drop the connection while pods reach each other). A cluster that does not set the field is not probed and gets no new
  condition (tested). No API change. Tested with unit tests and a fake connection (answers, silence, no route, hang; schedule,
  bounds, nothing written for a cluster without a mesh), one test against a real API server for the condition, and one connection
  to this machine's own loopback address. **Run once on EC2 (2026-10-29), in one region:** the operator's pod can open the
  connection; with WireGuard (a public worker and one behind a Linux NAT) and with Tailscale against Headscale, every dropped
  UDP 51820 and every Headscale rule that stopped allowing the pod range was named, 4:35 to 5:22 after the block (5:35 after
  `Ready` for a worker joined with UDP already dropped; about 5:40 is the worst case by the schedule) and cleared in 9 seconds
  to 4:56 after the fix; there was no false alarm over a 35 minute soak of a healthy WireGuard mesh with two workers. It also
  gave two false reports and was late: a default-deny `ufw` on a worker dropped the probe while pods reached each other, a
  worker with no pod on the pod network had no bridge address to answer, and the first probe of a node came 5:00 to 5:13 after
  `Ready`, not about two minutes (see Fixed). **Not run:** many nodes, a path between two workers, large packets, a wide-area
  path, a worker whose `ufw` was already active when Geass joined it, a `NotReady` WireGuard worker, a network policy around
  the operator's pod, a soak longer than 35 minutes, Tailscale's own service. See
  [Mesh networking](website/src/content/docs/docs/operations/mesh-networking.md#the-overlay-check).
- **Move a project between clusters: export and import.** `POST /api/v1/projects/{p}/export` gives a project's definition as a
  bundle (a gzip tar of YAML with a JSON manifest): its services, databases and buckets, their configuration, hostnames and
  schedules, and none of its secret values, credentials, tenant or data. What it leaves out is listed in the manifest,
  including every secret key and every value whose name or content looks like a secret, to be entered again.
  `POST /api/v1/projects/import` makes a new project from a bundle, on the same or another cluster: it plans first (`?dryRun=true`
  says what would be made and what the cluster lacks, and changes nothing), refuses with the plan on a taken name or id, a region
  or required node tag the cluster lacks, a hostname another service has, missing object storage or the organization's project
  limit, and otherwise makes the project, its databases, buckets and services as drafts under new names, so that nothing runs and
  no secret exists until it is deployed; a step that fails removes what was made. Both are for administrators (not a project's own
  token), run for the caller's organization, and are logged with who and how many, never what. A bundle is read as untrusted
  input: it is refused when it names a Secret, ConfigMap, login or connection of the cluster that reads it, or is over 16 MiB.
  The data of databases and buckets is not moved: the guide describes moving a database's data with the backups Geass already
  makes (the import can keep the project's id for platform administrators, which is what restoring them needs), and a
  design for restoring at import time. There is no setting: nothing changes until someone calls the two routes. Tried with
  unit tests, the routes of a fake cluster with two organizations (and added to the tenant matrix), a real API server
  (envtest) that accepts what an import makes and has the project controller make its environments, and **two real K3s
  clusters on EC2 (2026-10-28): export, dry run, import, refusals, and deploying what an import made**. Not tried: a real
  backup restored into an imported project, a dashboard page, the command line (`geass api` cannot receive the file; use
  `curl`).
- **Mantine 9 for `@geass/dashboard-ui`.** The library's peer dependencies on `@mantine/core`, `hooks`, `notifications` and
  `code-highlight` accept `^8.3.0 || ^9.0.0`, so an application on Mantine 9 can install it without an unmet-peer warning.
  The library's own tests (38) pass and its library build works with Mantine 9.7.3, and rungeass renders it under 9.7.3
  in a browser. The package itself is still developed against 8.
- **Metrics and logs in stores outside the cluster.** `spec.observability.external` on the platform configuration names a
  metrics store (Prometheus remote write, and a Prometheus-compatible query API, with a tenant header, `X-Scope-OrgID`
  unless another is named) and a log store (VictoriaLogs, with the `AccountID` and `ProjectID` tenant), each with a
  bearer token or a username and password from a Secret. Prometheus remote-writes every sample to the one, Fluent Bit
  sends every line it collects to the other as well, and the dashboard reads metrics and log history from them instead
  of the cluster's own stores, so a dashboard that runs outside the cluster (`--controllers=false`) shows them too. The
  credentials are copied beside the add-ons that send, never into their settings. A store that is named wrongly is
  logged and left out, and one that does not answer or refuses the credentials is shown as unavailable. Off unless set;
  alerts still read Alertmanager in the cluster, and Loki is not supported. Tested against fakes of the stores, and run on a
  real K3s (v1.36.4+k3s1) against single-node VictoriaMetrics v1.155.0 and VictoriaLogs v1.53.0, not a running Mimir.
  Prometheus began to write about 100 seconds after the setting changed, and three changes in about ten seconds once
  left K3s's helm controller's install Job of the monitoring chart suspended and the cluster `AddonsPending` until the
  Job was deleted: the docs say to change the setting one step at a time.
- **A sandboxed runtime for organizations' code.** With `spec.tenancy.sandbox.runtimeClassName` (such as `gvisor` or a
  Kata class), the pods Geass makes for a project that belongs to an organization run under that RuntimeClass: its
  services' copies (pull request environments included), its functions' schedules and its builds. The projects of no
  organization, Geass's own pods and object storage are left as they are (for database servers, see the entry below).
  It fails closed: while the RuntimeClass is not in the cluster, such a service writes no Deployment (one that was running is left as it was) and
  a build stays `Pending`, each with the condition `Sandboxed` `False` `RuntimeClassMissing`, a `Warning` event
  `SandboxRuntimeClassMissing` and a message naming the class, and they go on when it appears. Turning it on, off or to
  another class rolls the organizations' services through their Deployments; builds take it from their next run.
  `skipOnReservedNodes` runs without the sandbox only the pods that can certainly only run on nodes reserved for their own
  organization. The nodes need the runtime installed and the cluster the RuntimeClass; the docs give the K3s containerd
  configuration for gVisor. Run on K3s v1.36.4+k3s1 with gVisor `release-20261019.0` (services, a Kaniko build and database
  servers), never with Kata. Off by default: without it no pod template changes. The
  operator now records events and reads RuntimeClasses.
- **Organizations' database servers in the sandboxed runtime.** With `spec.tenancy.sandbox` set, an organization's MySQL
  (one server, or highly available on MOCO through its `spec.podTemplate`), Redis and SQLite (rqlite) servers run under
  the RuntimeClass, for the databases of its projects and for shared servers whose `spec.org` names it, with the Jobs that
  copy, restore and make logins and logical databases on them; the platform's own servers and the object storage server
  are left as they are. It fails closed as services do: while the RuntimeClass is missing a new server is not made and a
  running one is left as it is (`Sandboxed` `False` `RuntimeClassMissing`, one event, no failure counted). PostgreSQL
  (CloudNativePG 1.25, whose `Cluster` takes no RuntimeClass) and MariaDB (mariadb-operator, likewise) are not run outside
  the sandbox for an organization: the dashboard refuses them (`400`, "This database cannot run in the sandbox: …"), the
  operator refuses one written past it, and one made before is held, running and serving but no longer changed
  (`EngineCannotBeSandboxed`, event `SandboxEngineUnsupported`). A running server is not restarted for the setting:
  `spec.tenancy.sandbox.databaseRestarts` is `OnApproval` by default, so it moves when a platform administrator
  annotates it `geass.dev/sandbox-restart` (and says `RestartPending` until then), or `Immediate`. Restarts are the
  StatefulSet's, Deployment's or MOCO's own; a Redis server comes back empty. Tested against fake clients and envtest, and
  run on a real K3s with gVisor: MySQL 8.4.11 and Redis servers, rqlite servers (started, not queried), the Jobs, both ways of approving a restart,
  the refusal of PostgreSQL and MariaDB and the hold on a PostgreSQL made before. A MySQL server of Geass's default 512 MiB
  was killed during its first start under gVisor and left with no password for `root@localhost` and no `app` login, while
  saying `Ready`; one of 1 GiB started cleanly, and the docs say so. MOCO, and PostgreSQL or MariaDB in the sandbox, did not
  run. Nothing changes without the setting.
- **Registry isolation for organizations.** With `spec.tenancy.registry` (`policy: requireOwnRegistry`, the default), a
  build of a project that belongs to an organization is never given the platform's registry login, nor another
  organization's: one that would be fails before its Job is made, and one running with it when the setting is turned on
  is stopped. The organization's namespaces never hold a copy of it (old pull secrets and build copies are deleted). An
  organization's builds push to its own registry under `<repository>/<project>/<service>`, and an organization without
  one does not build: the platform's registry is no fallback, as Geass cannot give a login for a part of it. Parts of
  registries belong to the platform (its repository), to each organization (`<platform repository>/<organization>`, and
  its own registry), and an organization's service may not run an image, nor its build push, in a part that is not its
  own; two registries that overlap are nobody's. The dashboard refuses an organization a registry that overlaps another's
  (`409`), and `GET /api/registry` says `ownRequired`. Refusals are the condition `RegistryIsolated` `False`
  (`OwnRegistryRequired`, `PlatformCredential`, `ForeignRepository`), a `Registry isolation: …` message and a `Warning`
  event `RegistryRefused`. A registry that authorizes each organization for its own path (Harbor, zot) is how one registry
  is shared; the docs give the steps. Run on a real K3s against two `registry:2` instances with real Kaniko builds, not
  Harbor or zot; Kaniko needs a registry it can push to over HTTPS or by a name it takes as local, which the docs say. Off by default: without it the build Jobs, copies
  and pull secrets are unchanged. The operator now records events.
- **The provider's access token as a bearer credential.** With `spec.auth.oidc.accessTokens.enabled`, an application that is
  signed in at the identity provider can call the API, the event and log streams and a terminal's WebSocket with the access
  token the provider issued to the person (a JWT, RFC 9068, for the cluster's audience), as `Authorization: Bearer` or the
  `geass.bearer.<token>` subprotocol. It maps to a session exactly as an ID token does, records the person as the actor, is
  refused the routes that manage sign-in and tokens, and ends a stream when the token expires. Off by default.
- **Dashboard and controllers apart.** `--controllers=false` runs only the dashboard and API, and `--dashboard=false`
  only the controllers; both stay on by default, so installed clusters are unchanged. A dashboard-only process runs no
  reconciler, migration or check, never takes the leader election lease, and refuses to start (and stops, if the data
  moves) unless the cluster's data is at the schema level it reads. `config/dashboard-only` is the ClusterRole it
  needs, and `GEASS_PROMETHEUS_URL`, `GEASS_ALERTMANAGER_URL` and `GEASS_LOGS_URL` point it at the add-ons when it runs
  outside the cluster. The operator's `--kubeconfig` flag is now read, as it was parsed after the client configuration.
- **Hosted control plane.** A cluster whose K3s server runs outside its nodes (with `--disable-agent`, as rungeass
  runs it) has no control plane node, and Geass now works there: workers install the release the API server's
  `/version` reports, machines from node pools let the operator's SSH in from the nodes and its outbound address,
  the K3s upgrade waits for the hosted server and says who upgrades it, the network policy check runs on any node,
  and `config/external-control-plane` runs the operator on any node from `ghcr.io/degoke/geass`, which each release
  now publishes.
- **Installer.** One command installs K3s, the Geass operator and the dashboard on a fresh Linux server (amd64 or
  arm64), and running a newer installer updates the cluster in place: it keeps the data, takes an etcd snapshot first,
  checks that the custom resource definitions stay compatible with what is stored, runs data migrations, refuses a
  downgrade and rolls the operator back if the new one does not take over. `--k3s-version` upgrades K3s one minor
  version at a time, and the operator then upgrades the workers. Extra control plane servers can be joined with
  `--join-server`.
- **Projects and environments.** Services deployed from a Docker image, from a GitHub repository built in the cluster
  with Kaniko, or as a function (Bun, Node.js or Python, as a server or as an event handler that Geass serves HTTP for,
  with cron triggers). Review pending changes and deploy them together. Templates, pull request environments, signed
  deployment webhooks and deploy hooks.
- **Catalog.** Self-hosted software you can deploy in one click from the Templates page: Gatus, Infisical, ReFHIR and
  browserbay, each with its databases, generated secrets and a size measured with the real image. You can save your own
  stack as a template too. A template can carry config files, notes about what to do after deploying, and a size that
  reserves one amount and lets the service use up to a higher one (`cpuMax` and `memoryMax`), so software that needs
  more memory only for its first start does not hold it for ever. The old starter examples are in the documentation
  to copy instead of shipping as defaults.
- **Databases.** PostgreSQL, MySQL, Redis and SQLite in the cluster, shared database servers, external databases
  (AWS RDS, PlanetScale), resizable volumes on Longhorn, and backups to an S3 bucket in your own AWS account
  (Postgres and highly available MariaDB continuously, the rest daily) with restore as a new database and a 7 day grace after deletion.
  MySQL and Redis run as one pod each from the official `mysql` and `redis` images, which Geass runs itself (not
  through a Helm chart, whose Bitnami images no longer exist on Docker Hub). High availability is for PostgreSQL and
  MySQL: a MySQL database that asks for it runs three or five servers on MOCO, a MySQL operator that Geass installs the
  first time (it needs cert-manager), with writes acknowledged by a replica, a replica promoted when the primary is
  lost, a login and database made for the application, daily copies, and a minimum of 1 GB of memory for each server.
  A MySQL database is one instance or high availability for its life.
  MariaDB is an engine of its own, chosen when the database is created, on the MariaDB operator that Geass installs the
  first time (it does not need cert-manager): one server, or with high availability three or five that replicate with
  semi-synchronous replication, a replica promoted when the primary's pod is lost (about ten seconds in a test), the
  application's login made by the operator, and backups: a daily copy with `mariadb-dump` for one server, and for a
  highly available database a physical copy every night with the binary logs archived beside it, so it can be restored to any
  moment up to about 15 minutes ago, as a new highly available database (a restore in a test, of a database of a few rows, took
  80 seconds). Geass closes the log every five minutes so it is archived, removes the logs no kept copy can use, asks for a
  new copy when the primary changes, and takes a final copy when the database is deleted. The operator cannot replace a primary
  whose whole machine goes silent, so Geass does it: when that machine has not been ready for a minute it promotes the
  replica that has the most. A MariaDB database is one instance or high availability for its life. A Redis database that asks for high
  availability, or for more than one instance, is refused with the reason. A MySQL volume can be made bigger. A MySQL or
  Redis database whose server cannot pull its image says so, "Could not pull the database image redis:7.4.11-alpine
  (ImagePullBackOff)", instead of "Service is starting" for ever, and is marked failed after 10 minutes of it, which
  gives the kubelet's retries longer than other failures get.
- **Object storage.** Buckets on an in-cluster SeaweedFS or Garage server, or in AWS S3, isolated per project.
- **Domains and HTTPS.** Domains through Cloudflare (including Tunnels and DNS records) and certificates from
  Let's Encrypt through cert-manager.
- **Scaling and placement.** Replicas, CPU autoscaling, regions, sites and node tags, compliance tags that keep a
  project on chosen nodes (on Kubernetes 1.36 or later a second admission policy gives pods that database operators
  create themselves the node selector and toleration they lack, so they are not refused), project limits, and services that sleep when idle (KEDA).
- **Services that reserve less than they may use.** A service can reserve a small amount of CPU and memory and be
  allowed to use more, up to a ceiling, while its server has room (**can use up to** in its settings; `cpuMax` and
  `memoryMax` in the API). Software that needs a lot only for a while, such as on its first start, does not hold that
  much for ever. The capacity check and project limits count only what is reserved, and the **Usage** page warns when
  services may use more memory between them than the servers have. A copy that is stopped for memory says so in the
  service's status (`Ran out of memory`) and in an `OutOfMemory` condition, and the Scale settings say when a service
  typically uses more memory than it reserves, since such a service is the first to be stopped when its server runs
  short (the metrics gain a per-replica `memoryPerReplica` series for this). Databases and object storage always use
  what they reserve.
- **Network isolation.** Projects are private by default, with an allow list per project.
- **Observability.** Metrics, live logs with history, a terminal in a service and a query box for databases, and charts
  of the operator's own health.
- **Dashboard sign-in.** Local admin and viewer users, or an external OpenID Connect provider with a role claim mapped to
  admin or viewer.
- **Organizations and workspaces.** One cluster can serve several organizations that must not see each other's work.
  They are read from the identity provider's sign-in token (a list of organizations, each with the person's role and the
  teams they are in), so Geass keeps no list of people. A platform administrator sets each organization up
  (`GeassOrganization`, `/api/orgs`, **Settings** → **Organizations**) and assigns projects to it and to a workspace of it.
  A person works in one organization and workspace at a time, with a switcher, and sees and changes only what is theirs:
  every read and write of the dashboard, the API, the command line and the MCP server goes through one check, another
  organization's resource is answered as one that does not exist, and a route nobody classified is the platform's
  alone. Tokens belong to where they were made (an installation holds at most 600, an organization 100). The platform's
  own pages (nodes, add-ons, domain, registry, sign-in, alerts, shared servers) stay with the platform's administrators,
  who are the admins with a password and anyone a `platformClaim` names. It is off by default and changes nothing while
  off; turning it on needs a test sign-in that put someone in an organization that is set up, and ends everyone's
  sessions once. It is for organizations that trust each other: they share machines. See
  [Organizations and workspaces](website/src/content/docs/docs/guides/organizations-and-workspaces.md).
- **What an organization has of its own.** A platform administrator can limit an organization (most projects, a quota for
  all its projects together, a region, node tags every workload must run on, and the domains its services may take
  hostnames under). An organization has its own Slack alert channels, which hear only about its projects; its own
  registry, with builds that run in a namespace of the organization's own that holds only that build's credentials and
  reaches no private address; shared database servers and cloud connections made for it, which only its projects use;
  and, when the platform allows, its own identity provider to sign in through (a link that names the organization, a
  claim mapped to a role, tested before it is turned on). A token is scoped by where it was made, and a platform
  administrator can make one for a named organization (`org`, `workspace`); there is no organization header or flag.
  Organizations' buckets are made on the platform's object storage server.
- **Sign-in checks people again.** With `spec.auth.oidc.refreshMinutes` set, Geass asks the identity provider again, every
  so often, whether each signed-in person is still its own and says the same of them (their role, organizations and
  platform claim), and ends the sessions of one it does not, so a removal or a role change is noticed in minutes and not
  when the session ends. Refresh tokens are kept sealed. A provider that cannot be reached does not end sessions until
  `staleGraceMinutes` (120) have passed.
- **Organizations made by sign-in.** With `spec.auth.tenancy.autoProvision`, the first sign-in of an organization's
  administrator (with a verified address) makes the organization in Geass: suspended until approved, or ready at once
  for the ids on a list, up to a limit.
- **GitHub installations are proved.** With organizations on, a person who connects a project to a GitHub App
  installation has to show that GitHub lists it among the ones their account can use. An app made by Geass asks for
  that when it is installed; an app you registered yourself needs **Request user authorization (OAuth) during
  installation** turned on.
- **Light and dark themes.** The dashboard, the website and the documentation follow the system's theme, and use light
  when the system has none. The dashboard's account menu has System, Light and Dark, and the documentation's picker
  saves its choice for the whole website. The dashboard used to be dark only, so someone whose system is light now sees
  it light.
- **Command line** (`geass`), installed with `install-cli.sh` for Linux and macOS (and as a download for Windows):
  `geass login` signs in by approving a code in the dashboard, and commands print JSON with `--json` and exit with
  codes a script can act on.
- **MCP server** (`geass mcp`) so an AI agent can inspect, deploy and scale services, shown only the tools its token
  allows.
- **JSON API** under `/api/v1`, described by an OpenAPI document, with full access, read-only, read-only with logs and
  per-environment project tokens.
- **Disaster recovery.** Copies of the cluster's own state in an S3 bucket of your own, which you opt in to: the
  installer asks on a terminal (the answer is no unless it is yes), takes `--etcd-snapshots`, or turns it on later with
  `etcd-snapshots enable`, and the dashboard's **Cluster backup** sets or changes the bucket with no restart. K3s sends
  each snapshot there, and the operator says whether they are arriving and raises a **Cluster problem** alert when they
  stop. A cluster whose control plane disk is lost can be rebuilt on a new machine from the newest copy and the server
  token, which the installer asks you to store; the steps are in the documentation and the restore is tested against a
  real K3s (`make test-k3s-restore`). **Recover databases from a bucket** reads a record that each database's backups now
  have beside them and offers them for restore again on a new cluster; it never deletes what it finds. New
  **Storage failing** alerts for a disk that has gone read-only and for a volume that has lost a copy or cannot be read
  (Longhorn is scraped when monitoring is on), checked with `make test-alert-rules`. A service set to run more than one
  replica asks the scheduler to spread them over machines, and over sites when every node has one, as a preference. (Asking
  for sites on nodes that have none cancelled the preference for machines too, and put both replicas on one machine in
  eight cases of ten on three real machines; found by testing it, and fixed.) A database on a node that has been lost for 15 minutes is looked after: a database with
  one instance, or whose volume has copies on other nodes, starts on another node (Postgres, Redis and MySQL servers),
  and a lost instance of a highly available Postgres database, or one whose volume has lost its only copy, is replaced
  by a new one built from the primary, never while the primary is down. Longhorn is set to replace pods that were on a
  node that is down (only when it is still `do-nothing`). Rebuilding a control plane server is tested on real machines;
  the documentation says to run the installer with `--force` when it refuses for volumes that are short of a copy, and
  how to tell Longhorn about the new disk. `etcd-snapshots enable` on a rebuilt machine says the cluster already has its
  bucket and takes a copy. Testing it on real machines also found two faults that stopped Geass promoting a MariaDB
  replica when the primary's machine was lost, now fixed: a highly available database that already existed was held by
  the check for three healthy nodes (which a cluster of three fails the moment it loses one), and Longhorn's removal
  of the lost primary's pod left it with no machine for the promotion to look at. How long a node may be away before this
  starts is `spec.lostNodeAfter` on the GeassCluster (15 minutes; `0s` turns it off). Updating to this release rolls each
  service that runs more than one replica once, because its pods now carry the spread preference. An update is no longer
  stopped by a snapshot that K3s wrote but could not send to its bucket, the snapshot bucket is looked in under its
  folder with a slash (a folder called geass-eu is not a part of geass) and, with copies arriving, only every quarter of an
  hour, and recovering databases from a bucket skips a folder it cannot make again instead of stopping, and no longer
  gives a project that is already there a backup bucket.
- **A MariaDB replica that has to be built again is built.** The copy the operator builds a replica from was kept on the
  servers' own storage class, one copy on one machine, and the job that restores it into a replica mounts that volume and
  the replica's own: with the two on different machines it was never scheduled, and the replica stayed down. The copy is
  now kept on Longhorn's replicated class, in the database's region and tags, and a database made before has its volume,
  template and stuck rebuild replaced when the operator first looks at it. Tested on four machines: the stuck rebuild
  reproduced, and repaired by the update, with the data and replication intact. The check for three healthy nodes also
  no longer stops a new highly available database being made on a cluster whose operator is not installed yet.
- **Release files** carry a `SHA256SUMS` file that the install scripts check what they download against, and build
  provenance that can be verified with `gh attestation verify`.

- **Machines at a cloud (experimental).** Geass creates and deletes servers at Amazon EC2, DigitalOcean and Hetzner
  Cloud, and, through a webhook that follows a small HTTP contract, at any other provider: 4 drivers. A
  `GeassCloudConnection` with the purpose `Compute` holds the credentials. It belongs to the cluster, never to a
  project, and only an admin can use it. The credentials go into a Secret and are never shown again. The cloud is asked
  whether it accepts them when they are saved and every 15 minutes, and `status` carries the account, the answer,
  warnings and, where the cloud says, the expiry. An AWS connection made for buckets never creates machines: make
  another, with its own key (the IAM policy is in the docs). **Amazon EC2 has run against a live account**
  (`eu-north-1`): a real control plane, a pool that scaled up and down, a replaced machine, a quota refusal, a paused and
  resumed pool, control plane firewall sync, a single server, and the dashboard. Spot machines were not tested: the
  account's organization denied the launch. The other three drivers were written from the provider's documentation and
  tested against an in-memory simulation of its API only.
- **Amazon EC2 with temporary credentials.** An AWS connection for machines can hold what `sts:AssumeRole` returns, not
  only an IAM user's key. The optional secret `sessionToken` is sent with every EC2 and STS request and signed with it.
  The optional `expiresAt` makes the connection show when the credentials lapse, which AWS does not say; credentials with
  a session token get no "expires in N days" warning, since they are renewed every hour. Credentials that are replaced
  (through the API, or in the Secret) are used by the next machine made or deleted, with no restart, and a lapsed token
  makes a node wait and does not fail it. A connection without a `sessionToken` works as before. Run against a live AWS
  account with an assumed role's credentials: accepted, refused with a corrupted token, renewed, and machines launched and
  terminated with them.
- **Node pools and autoscaling (experimental).** A `GeassNodePool` makes machines at a cloud, joins them over SSH
  with a key and a host key that Geass makes (the join token is never put in a machine's user data), and removes them.
  `maxNodes` is required and caps the cost. A fixed pool keeps `minNodes`. An autoscaling pool adds nodes for pods that
  cannot start (after a delay, packed by size, up to `maxScaleUp`) and removes under-used nodes after emptying them
  through the eviction API, with `minNodeLifetimeMinutes` for clouds that bill each started hour, `spareNodes`, fallback
  sizes and regions, and spot machines. Safety: three machines in a row that fail to join pause the pool for 30
  minutes, a failed node's machine is deleted at once, machines are deleted only by the ID recorded for them, a
  machine the cloud took back is replaced, and machines that no node owns are reported (or deleted, with
  `orphanPolicy: Delete`).
- **Pools of servers you own.** An inventory pool joins servers from a list when it needs room, and takes K3s off
  them when it does not.
- **Add a server** from **Add server** on the **Usage** page or with `geass servers add`: a machine at a cloud, or a
  server you have, which is joined over SSH. The `GeassNode` route with `kubectl` still works.
- **Control plane firewall sync.** `spec.network.controlPlaneFirewall` on the cluster lets Geass open the control
  plane's 6443/tcp (and 51820/udp in a multi-site cluster) for each new machine in an AWS security group or a Hetzner
  firewall, and close it when the machine goes.
- **Dashboard.** A **Pools** page, **Cloud connections** under **Settings** → **Connectors** (connect, verify, edit,
  remove), and on **Usage** an **Add server** button and a **Pool** column with an **Ephemeral** badge. **Remove**
  on a connection refuses, and names what is in the way, while a pool, a machine, an object store, a database, the
  backups of a deleted database, a project's backup bucket or the control plane firewall still uses it. A viewer sees
  which clouds are connected and whether they work, but not the cloud account or the cloud's own message.
- **Command line.** `geass providers`, `sizes`, `connections`, `pools` and `servers`, and `POOL` and `EPHEMERAL`
  columns in `geass nodes list`.
- **MCP tools.** `compute_providers`, `cloud_connections`, `node_pools`, `node_pool`, `cloud_sizes`,
  `create_node_pool`, `update_node_pool`, `resume_node_pool` and, with `--allow-delete`, `delete_node_pool`. No tool takes
  a credential, makes a connection or adds a server, and what an agent may set is capped (a pool of at most 10 machines,
  3 made at once, 3 kept spare; a person sets up to 200). An admin token now sees 38 tools (40 with `--allow-delete`), an
  observer 21 and a viewer 18.
- **API.** `/api/v1/compute/providers`, `/compute/sizes`, `/connections`, `/pools` and `/servers`, and `pool` and
  `ephemeral` on `/nodes`.
- **The dashboard as a library.** `dashboard-ui` also builds as the package `@geass/dashboard-ui`, whose `GeassDashboard`
  component another React app (Mantine, TanStack Router and Query) can mount under a path of its own. The host says where
  the Geass API is (`apiBaseUrl`) and how a request signs in (`getToken`, an API token sent as `Authorization: Bearer`,
  also on the stream of changes, the log stream and the terminal), instead of the dashboard's cookie. The dashboard the operator embeds is built as before. See
  [docs/development.md](docs/development.md#the-dashboard-as-a-library).
- **Terminal with an API token from a browser.** A browser cannot set `Authorization` on a WebSocket, so the terminal's
  WebSocket also takes the token as the subprotocol `geass.bearer.<token>`, next to `geass.v1`. It is checked as the
  header is, and read for no other request.

### Changed

- **cert-manager v1.21.3.** The cert-manager add-on moves from v1.17.2 to v1.21.3. The certificate for the IP address of
  the dashboard uses an ACME profile, and cert-manager added profiles in 1.18.
- **The documentation follows the Google developer documentation style guide and the ASD-STE100 writing rules.** The
  README and every page at rungeass.com/docs use short sentences, the active voice, and one word for one meaning. The rules
  are in `docs/writing-style.md`. A check of the pages against the code also corrected about 30 statements, for example the
  highly available control plane, the token limits, MariaDB support, and the sign-in lockout.

- The first pool whose nodes hold no data (`storage: None`, the default), or the first single server added with
  `storage: None`, makes every service roll once, so that its pods tolerate the taint `geass.dev/ephemeral`. It happens
  again when the last one is deleted. A cluster that has neither sees no change.
- `GeassCloudConnection.spec.provider` accepts `DigitalOcean`, `Hetzner` and `Webhook` besides `AWS` and
  `PlanetScale`, and the resource gains
  `spec.purposes` and `status.account`, `message`, `verifiedAt`, `expiresAt` and `warnings`. Connections without
  `purposes` keep their old meaning. `GeassCluster` gains `spec.network.controlPlaneFirewall`, `GeassNode` gains
  `spec.pool`, `spec.storage` and `spec.cloud`, and there is a new `GeassNodePool` resource.
- The capacity check lets a workload in when an autoscaling pool could make room for it, and refuses it, as before,
  when the pool is at its maximum. The dashboard, the command line and the API ask the same question the operator does,
  so a full cluster with a pool that can grow no longer refuses what the pool would have made room for.
- Removing a server. The **Remove server** dialog lists the data that is on that server and nowhere else (a database
  whose only copy is there, a replica of one that has other copies, a volume with one copy). An instance of a highly
  available Postgres database whose volume was on a server that is no longer in the cluster is replaced after three
  minutes, where it waited fifteen for the lost-node limit and about twenty-four in all. The operator hears of a Postgres
  instance's pod that is made, removed or cannot be placed, so that look is made at once and not at the next regular one.
- Postgres backups. A base backup is listed as a restore point only when every log file it needs is in the bucket, and
  a restore is pinned to one that holds (a new backup is trusted for seven minutes, which a quiet database needs to archive
  its last log file, and looked at every minute until it is checked). A first backup that came before the database could
  save its log files says so and is taken again once a log file has reached the bucket, up to three times, and a restore that cannot start says
  what the restore reported instead of staying on "Restoring database from backup". The jobs that dump and load MySQL,
  MariaDB and SQLite databases wait until the server accepts a connection, which they did not on K3s: the first
  connection from a new pod is refused for a moment, so the first backup and the final backup on delete failed.
- A database shows the version it runs. Every database carried a version field that started as a Postgres version, so
  Redis showed 16; MySQL, MariaDB, Redis and SQLite now show the version Geass runs, and only a Postgres database has a
  **Version** setting.
- A service whose image cannot be pulled says which image, and a service or database that is given up on keeps saying
  why it cannot start instead of "Provisioning failed after repeated errors". A service hears of a pod that cannot start
  when it happens. A database whose volume Longhorn has no disk for says so and what to do, and does not count that
  as a failure.
- The dashboard says less. Intro paragraphs, hints that repeat a label, footnotes and toasts that give instructions are gone
  from every page, and the notes on the catalog templates are shorter. A success toast reads "Saved" or "Added gatus".
- Settings, Connectors is grouped by what each connects: **Code and domains** (GitHub, Cloudflare), **Server clouds** (the
  connections that create servers, which belong to the cluster) and **Storage and databases** (AWS and PlanetScale, each
  saved for one project or an organization). A project's connections are listed, with Verify, Edit and Remove, in the AWS
  and PlanetScale drawers. A connection is shown as for Servers, Buckets or Databases, and its project by name.
  The project's **Integrations** page is now **GitHub**: it held only the project's link to GitHub and a pointer to
  Connectors.
- The alert channel and mail server forms open in the side drawer, like the other settings forms.
- Adding a database asks first whether it is a **Database server** or a **Logical database**. The servers a database
  can go on, the project's own and the shared ones, are listed together instead of below the engines.
- The projects allowed to reach a project are shown by name, not by id.
- `GET /api/v1/connections` says which organization a connection belongs to (`org`), and the AWS and PlanetScale drawers list the
  connections of that provider that hold buckets or databases, including a cluster one that also creates servers.
- The first etcd copy is looked for every minute for the first quarter of an hour, so the **Usage** panel stops saying
  "Waiting for the first copy" soon after the installer has taken it.
- A deploy made by a deploy hook is recorded as the hook's, and one made with an API token as the token's, where both
  said "Dashboard". `kubectl get geassbackuparchive` shows **Delete after** as the time, where it showed `<invalid>`.
  The cloud connection form has one default region box. A failed restore shows the cluster's reason in the dialog.
  `geass rollback` says that only the image and the number of copies go back: variables and other settings stay.
- Nodes that hold no data are not counted by high availability readiness, are never used for volume replicas
  (Longhorn is told not to schedule on them), and DNS never points at a node of a pool.
- The operator's pod cache keeps the volumes that hold data on a node (claims, host paths and on-disk `emptyDir`s), which
  the autoscaler needs to know before it removes a node.
- The operator may now create `pods/eviction`, to drain a node before removing it.
- A machine Geass creates is joined only after its SSH host key has been checked against the one Geass put on it, and
  only once the control plane's addresses are known for its firewall: either missing makes the node wait. A node's cloud
  connection, region and pool cannot be edited after it is made. A rule opened in the control plane's firewall is closed
  on the firewall it was opened on, even if the cluster's `controlPlaneFirewall` was changed. The dashboard no longer
  shows a viewer what the cloud said about a pool or its nodes. A webhook service is never connected to at a link-local
  address, however it is reached. DNS never points at a server added with `storage: None`.

### Fixed

- **A terminal that reaches its time limit is always recorded as expired.** Before this fix, the dashboard and the operator
  both ended the session, and the record depended on which one wrote first. The dashboard wrote `Closed` with the reason
  `Terminal closed`, and the operator wrote `Expired` with the reason `Session timeout`. Now both write `Expired` and
  `Session timeout`.
- **The message that refuses high availability for Redis now names MariaDB.** The message said "requires PostgreSQL or
  MySQL", but MariaDB also supports high availability. It now says "requires PostgreSQL, MySQL, or MariaDB".
- **The CRD description of `githubConnectionRef` on a project is correct.** It said that the field names a Secret. The field
  names a `GeassGitHubConnection` in `geass-system`. Only the description changed.
- **What the first run of the mesh overlay check on EC2 found.** (1) The first probe of a node waited for the five-minute look
  of the cluster (5:00 to 5:13 after `Ready` in seven of seven cases, 6:00 for a worker with no pod): nothing remembered nodes
  that were still in their two minutes, so nothing asked for the cluster to be looked at when the two minutes ended. The check
  now looks at the cluster again at the moment the first such node has been `Ready` for two minutes (never sooner than 5
  seconds, never later than the five-minute look), so the first probe is meant to come about two minutes after `Ready`; the
  five-minute cadence after an answer, the two silent probes and the back-off are as they were. (2) A worker with no pod on the
  pod network (a `storage: None` taint keeping `svclb` off it, or only host-network pods) has no `cni0` bridge address, and was
  named `OverlayUnreachable` with a healthy tunnel and a message that sent the reader to UDP 51820. The operator now reads the
  pods it already caches (no new permission: `pods` was already `get`, `list` and `watch`, and `config/rbac/role.yaml` is
  unchanged), and probes only a node that runs a `Running` pod that is not on the host network. Any other node is left out
  and named in the message with the reason, and the cluster is looked at again every two minutes while a node is in that state.
  The rule is one-sided: a pod that runs proves the bridge exists, so a node with one is probed as before, and a node that
  once had pods and has none now (its bridge may still exist) is left out as well, so a real block there is not reported
  until a pod runs. (3) With no node to probe, the message said "none is Ready for more than 2m0s", which did not say a node
  was not `Ready` (a stopped `tailscaled` turns a node `NotReady`); it now lists the nodes left out and why ("not Ready",
  "Ready for less than 2m0s", "no pod is running on the pod network yet", "no IPv4 pod range"). (4) The message for an
  unreachable node now says that a firewall that denies incoming traffic by default, as `ufw` does, drops the probe while pods
  reach each other, and names `ufw allow from 10.42.0.0/16` (K3s's default pod range), which made the node answer on EC2.
  The docs give the measured numbers (named in about five to six minutes, cleared in 9 seconds to 4:56) and say what the run
  found and what it did not cover. **Tested with fakes only** (a fake clock and connection, fake pods, one test against a real
  API server); **not run on any real machine.** A real run has to show the first probe about two minutes after `Ready`, no
  report for a worker with no pod, and the `ufw` text.
- **The first deploy of a service that carried a secret could fail with `Secret "<service>-secrets" not found`.** A secret set on a
  service that is still a draft (`POST /api/apps/{name}/secrets/set`) is written to the Secret `<service>-secrets` in the system
  namespace, and `spec.secretRef` points at it. The operator's pass over a service that is waiting to be deployed cleared what it
  had made for it, and that clearing also deleted the Secret `spec.secretRef` names. The values were gone before the deploy, which
  read a Secret that was not there and ended as "Provisioning failed after repeated errors". It depends on whether the operator
  looks at the draft between setting the secret and deploying, which fits what was seen (a first deploy long after the secret
  failed; a second service, a service already deployed and a draft with no secret all worked). The same clearing ran for a Git
  service waiting for its build and when a deployed service was moved to another environment. The values are now removed only when
  the service is deleted. A service that already lost its secret is not repaired by the upgrade: set the secret again, then deploy
  or retry the provisioning. The bug is older than the mesh and project-move changes of this release. Found on two
  real K3s clusters (2026-10-28). **Tested** with five new unit tests on a fake client: a draft, a Git draft and a service moved
  to another environment keep the Secret, and a draft's secret reaches the service's namespace when it is deployed (these four
  fail on the code before this change); deleting a service still removes the Secret `spec.secretRef` names (passes before and
  after). **Not run** on a real cluster, against a real API server (envtest) or through the dashboard and the operator together:
  the timing above is read from the code and the two runs, not reproduced.
- **A service could not be deployed from a dashboard that runs outside the cluster.** Deploying records a deployment and then writes
  its status, which the `--controllers=false` dashboard's role (`config/dashboard-only`) did not allow, so the service was saved as a
  draft and "deploying it failed". The role can now update the status of a `GeassDeployment`.
- **Making and deploying a service in one request could fail with "saved as a draft" although it was made.** The service is saved a
  second time with its deploy marked; the controller has by then added its finalizer, so that save conflicts, and the latest copy was
  read through a cache that had not seen the new object yet and found nothing. A copy that is not found yet is now asked for again.
- **The console of a SQLite database never worked on rqlite 8.** It ran `rqlite -e <statement>`, which rqlite v8.36.16 does
  not have (its shell only reads a prompt), so every statement answered `ERR! undefined option -e`. The statement now goes
  to rqlite's HTTP API as one argument of `wget`, with no shell. Found on a real K3s.
- **A SQLite server was lost when its pod was replaced.** Geass started rqlite without `-node-id`, so rqlite named the node
  after the pod's host name, which a Deployment changes with every pod (a drain, a rollout, a restart into the sandbox). The new
  node was not in the raft configuration kept on the volume, and the server answered `503` ("not part of a stable
  configuration") for good. A server made from now on is started with `-node-id <database name>`. One made before is left as
  it is, because a different ID at its next rollout would strand its data the same way: it still has the problem, and needs its
  raft configuration recovered or its data moved. Found on a real K3s, with and without the sandbox; a fixed `-node-id` on the same image survived a pod replacement there.

### Security

- Report vulnerabilities privately, as described in [SECURITY.md](SECURITY.md).
- The password of an in-cluster database that Geass makes is random (it was the resource name and `-password`). A
  database that already exists keeps the password it has, because everything that connects to it would have to change
  with it. The backup folder's `geass-archive.json` of a highly available MariaDB database holds the password of the
  server its physical copies came from, which a restored copy needs and which the copies hold anyway.
- A project's environment namespace that already exists is used only if it is that project's: a project no longer takes
  over another project's namespace, or one Geass did not create, and deleting a project or an environment deletes only
  namespaces that are its own.
- A service's hostname is lowercased and checked, and cannot be one another service serves or the dashboard's. Geass no
  longer overwrites a CNAME record in your Cloudflare zone that it did not create. Moving a service to another project
  or environment needs one that exists.
- A cloud connection is saved after its project is checked, so a failed save no longer leaves its credentials Secret
  behind.
- The check that a hostname is free of another service's is made against every service, not only the caller's, so an
  organization can no longer take a hostname another organization's service serves.
- Builds no longer mount the operator's service account token, and an organization's builds run apart from the
  platform's namespace and secrets (see above).
- **A shared database server holds the databases of one organization.** While organizations are on, the platform's
  shared server is for the projects of no organization, as an organization's server already was for its own projects.
  The dashboard refuses a logical database, a project's move (`POST /api/projects/{p}/assign`) and a server given to an
  organization (the new `POST /api/shared-databases/{name}/org`) that would put two owners' data on one server, and the
  operator does not make such a database however its objects were written. One that was already on its server is kept
  and served, and reported: the condition `OrganizationIsolated` (`False`, `MixedOrganizations`), a Warning event, and
  `GET /api/shared-databases/mixed` for the platform's administrators, which also shows, before organizations are turned
  on, what they will report. The operator may now create `events.k8s.io` events. With organizations off nothing changes.
  Run on a real K3s with single MySQL servers, not PostgreSQL or MariaDB.
- **Secrets are encrypted at rest.** The installer turns on K3s secrets encryption (`secrets-encryption: true`) on every
  cluster it builds, so the dashboard users, API token hashes, cloud keys, app secrets and database passwords are encrypted
  in K3s's datastore and in the etcd snapshots, including the one taken before an upgrade. A control plane server joined
  with `--join-server` gets the same setting. The key stays on the server's disk, and anyone the API lets read Secrets still
  reads them. Only the Secret resource is encrypted: a value written into a service's `spec.secretData`, and plain
  variables, stay readable in the datastore. A restore on another machine needs the cluster's server token and the same
  setting; the Upgrading page of the documentation says how.

[Unreleased]: https://github.com/degoke/geass/compare/v0.0.1...HEAD
[0.0.1]: https://github.com/degoke/geass/releases/tag/v0.0.1
