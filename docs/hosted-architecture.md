# Hosted Geass architecture

This document records the decisions for hosted Geass, made on 2026-12-16 and 2026-12-17. Geass becomes a hosted product. Customers sign up, connect their own servers, and run their apps on those servers. Geass runs only the orchestration.

## Goals

- Customer workloads and data run only on the customer's own servers.
- Customer data does not pass through Geass machines and does not stay on them.
- A customer server runs only what its workloads need: the container runtime, the node agent, and the web entry point.
- A customer can replace any server, for example move from AWS to DigitalOcean, without changing the cluster.
- The cost to Geass for each customer stays small, because the company is bootstrapped.

## Decisions

| Area | Decision |
|---|---|
| Distribution | No self-hosted Geass, and the code is not open source. Users sign up and use Geass from the cloud. |
| Management server | A VPS that Geass installs with its own installer. It runs K3s, the control plane host, Traefik, cert-manager, and a Geass operator for its own cluster. |
| Sign-in to the management dashboard | Password admins only, so that an outage of Better Auth does not lock Geass out. |
| Sign-up and sign-in | `geass-auth`: Better Auth with its organization, OAuth provider, and JWT plugins, on the management server. Anything about authentication uses a Better Auth plugin. rungeass is not used. |
| Server connections | SSH first, then AWS accounts. |
| Kubernetes control plane | One K3s server for each customer, run as a pod on Geass machines with `--disable-agent`. The GeassControlPlane operator creates and upgrades these pods. k0smotron was tested and not chosen. |
| Free tier | No shared cluster. Every customer gets a dedicated control plane. The free tier limits the number of servers. |
| When a control plane is made | When the customer connects their first server, not at sign-up. |
| Customer servers | Join their control plane with the normal K3s agent, over the agent's outbound tunnel. They need no inbound port except 80 and 443 for their apps. |
| App traffic | DNS points straight at customer servers. Geass does not proxy app traffic. |
| App domain | A domain separate from the product domain, on the Public Suffix List. |
| Secrets, default | A key pair made on the customer's first server. The private key stays on the customer's servers. The dashboard encrypts each secret in the browser with the public key. Geass stores only the encrypted text. |
| Secrets, own store | The customer can use their own AWS Secrets Manager, Vault, or Infisical. Geass stores only the name of each secret. |
| Secrets, fallback | Encryption at rest with a key for each customer. Geass can read these secrets. |
| Secret delivery | The Secrets Store CSI Driver gives a pod its secrets as files. No Kubernetes Secret is made. |
| Metrics | Central. Each customer server runs a small agent (vmagent) that sends metrics to one VictoriaMetrics on Geass machines, with each customer kept apart. |
| Alerts | Each customer's operator sends that customer's alerts to the customer's own channels. Alerts for the Geass team run centrally. See "Customer alerts" and "Fleet alerts". |
| Logs | On the customer's servers. The dashboard reads them through the tunnel when a user opens them. |
| Replicated storage | Longhorn, in each customer's cluster, on the customer's disks. |
| Geass operator | One instance for each customer, on Geass machines, connected to that customer's control plane through its service IP. |
| Datastore | SQLite in the control plane pod by default. Shared PostgreSQL through kine is the option for high availability. |
| Operators in customer clusters | Installed when the customer first uses the feature, for example CloudNativePG with the first PostgreSQL database. |

## Why each customer has a control plane

A customer is root on their own servers. In a shared cluster, every server holds a credential for the shared API server and can read the servers and services of other customers. A separate control plane for each customer keeps customers apart: they share no network, no join token, and no credentials.

On EC2, a K3s server pod used 249 MiB with no server joined and 398 MiB with a server and Traefik. A k0smotron control plane used 289–335 MiB and 437 MiB. The sections below give the measurements.

## Secrets with a key on the customer's servers

1. The customer's first server makes a key pair. The private key does not leave the customer's servers.
2. The dashboard encrypts each secret in the browser with the public key.
3. Geass stores the encrypted text.
4. When a pod starts, the server decrypts the secret and mounts it as a file.
5. A new server gets the private key from an existing server of the same customer.
6. The customer downloads a recovery key one time. The recovery key restores the secrets if all servers are lost.

Secrets are write-only in the dashboard. A user can replace a value but cannot read it.

## Open problems

- Database operators, such as CloudNativePG, make Kubernetes Secrets for the passwords they generate. Geass needs these passwords at runtime: the SQL console, the logical database runs, backups, and HA all use them. So they are not sealed. Each control plane encrypts its Secrets at rest with secretbox, with a key in the Secret `<name>-encryption` on the management cluster. The key is not on the datastore volume and not in its Litestream copies. The management cluster's own etcd snapshots are encrypted by K3s secrets encryption. On the first start with the key, the host operator writes every Secret of the customer's cluster again, and sets the condition `SecretsEncrypted`. A control plane made before the key keeps old clear copies for some time after that rewrite. Kine deletes the old revisions when it compacts, after about 1000 more revisions. SQLite keeps the bytes of deleted rows in free pages until it uses those pages again, and the Litestream copies keep them for 168 hours. A control plane made with the key never writes a Secret in clear text.
- A customer server that is offline cannot give the private key to a new server. The recovery key covers this case.

## Spike results (2026-12-16)

The spike ran on EC2 in eu-north-1. The management server was a t3.large with K3s, cert-manager, and k0smotron v2.3.4 in standalone mode. The customer server was a t3.small with Ubuntu 24.04.

| Measurement | Result |
|---|---|
| Memory for each customer on the management server | About 400 MiB: 345 MiB for the control plane pod and 32 MiB for its etcd |
| Idle CPU for each customer | About 100 millicores |
| k0smotron and cert-manager together | 87 MiB |
| Time until a control plane is ready | About 70 seconds |
| Memory added to the customer server, with one app | About 213 MiB more than bare Ubuntu |
| Largest process in a control plane | kube-apiserver, about 290 MiB |

What the spike showed:

- The customer server joined with outbound connections only. Logs and `exec` work through the tunnel.
- An app with a host port on the customer server answered from the internet.
- A second customer's control plane showed no servers.
- The customer server's credential failed against the second customer's control plane, because each control plane has its own certificate authority.
- The default k0s version of k0smotron v2.3.4 is v1.27.9. That version crashed when 10 control planes started at the same time on a t3.large. With `spec.version: v1.36.8-k0s.0`, 10 control planes started at the same time on the same server type were all ready in about 3.5 minutes, with no restarts. Always set `spec.version`.

The measured cost is about twice the vendor benchmark. CPU limits density as much as memory does: 10 idle customers used about one core.

The customer server ran the k0s worker, kubelet, containerd, kube-router, kube-proxy, CoreDNS, metrics-server, and the Konnectivity agent. It had no ingress controller yet.

## Tuning results (2026-12-17)

The tuning ran on an m7i.xlarge with three idle control planes for each version. The figures are the control plane pod and its etcd together, after about 15 hours.

| Version | Change | Memory | CPU |
|---|---|---|---|
| V0 | None | 396 MiB | 57m |
| V1 | `--disable-components=autopilot,helm,metrics-server,windows-node` and telemetry off | 381 MiB | 55m |
| V2 | V1, and API server `watch-cache=false` and `profiling=false` | 370 MiB | 52m |
| V3 | V2, and `GOGC=50` on the controller container, set with `spec.patches` | 335 MiB | 60m |
| V4 | V3, and `control-api` disabled | `k0s api` (86 MiB) removed | Not measured idle |

Use V4. The worker joins without the k0s join API, because the join token uses the Kubernetes API port.

A V4 control plane with one joined server and Traefik used about 437 MiB. Traefik's CRDs grew the API server from about 245 MiB to 339 MiB. Every CRD in a customer cluster adds memory to the control plane, so install few CRDs in customer clusters.

The customer server, with the k0s worker, Traefik as a DaemonSet on ports 80 and 443, and one app, used 224 MiB more than bare Ubuntu. metrics-server does not run there in V1 and later.

## Management server requirements

- Raise `fs.inotify.max_user_instances`. Each control plane uses about 20 inotify instances, and the Ubuntu default of 128 stopped the 13th control plane from installing its network plugin. The spike used `fs.inotify.max_user_instances=8192` and `fs.inotify.max_user_watches=1048576`.
- Always set `spec.version` on each Cluster.

## Cost of the Geass stack (2026-12-17)

The test added the Geass stack to one V4 control plane in layers, with one t3.large customer server joined. A second idle control plane was the control. It grew from 289 MiB to 306 MiB over the test. Each layer was measured 5 minutes after it was installed.

| Layer | CRDs | Control plane and etcd | Change | Customer server, more than bare Ubuntu |
|---|---|---|---|---|
| Server joined | 1 | 298 MiB | | 187 MiB |
| Geass CRDs | 18 | 348 MiB | +50 MiB | 175 MiB |
| Traefik and cert-manager | 49 | 481 MiB | +133 MiB | 327 MiB |
| CloudNativePG, MOCO, and the MariaDB operator | 72 | 606 MiB | +125 MiB | 495 MiB |
| Longhorn, KEDA, and the KEDA HTTP add-on | 105 | 725 MiB | +119 MiB | 1,159 MiB |
| The Geass operator | 105 | 772 MiB | +47 MiB | 1,162 MiB |

The Geass operator ran on the management server, connected to the control plane through its service IP. It used 69 MiB. With every layer, a customer costs about 840 MiB on Geass machines. Longhorn also doubled the control plane CPU to about 100 millicores.

Most of the growth is in kube-apiserver, which grew from 239 MiB to 621 MiB. The cost follows the number and size of CRDs.

Largest CRD schemas by group:

| Group | CRDs | Schema size |
|---|---|---|
| postgresql.cnpg.io | 9 | 593 KiB |
| k8s.mariadb.com | 12 | 476 KiB |
| keda.sh | 4 | 374 KiB |
| cert-manager.io | 4 | 338 KiB |
| moco.cybozu.com | 2 | 313 KiB |
| geass.geass.dev | 17 | 242 KiB |
| traefik.io | 10 | 187 KiB |
| longhorn.io | 25 | 151 KiB |
| hub.traefik.io | 15 | 139 KiB |

What follows from this:

- Install an operator in a customer cluster only when the customer first uses it. For example, install CloudNativePG with the first PostgreSQL database, and KEDA with the first app that scales to zero.
- Do not install the Traefik Hub CRDs (`hub.traefik.io`). Geass does not use them.
- Think about replacing cert-manager with the ACME support in Traefik.
- Run the Geass operator on the management server, against the control plane's service IP. A management server cannot reach its own public NodePorts unless the firewall allows it.
- Geass installs add-ons with the K3s HelmChart resource. k0s does not have the K3s Helm controller, so this must change for hosted Geass.

## K3s servers as pods (2026-12-17)

This spike ran each customer's K3s server as a pod on the management server, with no k0smotron. Customer servers joined with the normal K3s agent.

The K3s server pod:

- Image `rancher/k3s:v1.36.5-k3s1`, in a StatefulSet with a 2 GiB volume.
- Arguments: `server --disable-agent --tls-san=<public IP> --advertise-address=<public IP> --advertise-port=<NodePort> --egress-selector-mode=cluster --disable=metrics-server`.
- The same tuning as k0smotron V4: `watch-cache=false`, `profiling=false`, and `GOGC=50`.
- A NodePort service on port 6443. The join token comes from a Secret.
- The datastore is SQLite in the pod, or a shared PostgreSQL through kine with `--datastore-endpoint`.

What worked:

- K3s's own HelmChart controller installed Traefik on the customer server.
- local-path storage, ServiceLB, and CoreDNS worked.
- An app answered through Traefik, and logs and `exec` worked.
- With `--egress-selector-mode=cluster`, the cert-manager webhook on the customer server worked. The K3s server reaches pods through the agent's tunnel.
- A customer server's credential failed against another customer's control plane: first at the CA check, and again with the CA check off.

What to know:

- A K3s server opens a tunnel to each address in the `kubernetes` endpoints, its own public address included. The management server's firewall must allow traffic from its own public IP to the control plane ports.
- In the `rancher/k3s` image, run `kubectl`, not `k3s kubectl`.
- The agent's kubeconfig points to its local load balancer, `127.0.0.1:6444`.

Memory of the control plane pod, compared with k0smotron V4 (control plane and etcd):

| Layer | K3s pod, SQLite | k0smotron V4 |
|---|---|---|
| Idle, no server | 249 MiB | 289–335 MiB |
| Server joined | 398 MiB, Traefik included | 298 MiB, no Traefik |
| Server joined and Traefik | 398 MiB | 437 MiB |
| And the Geass CRDs | 432 MiB | Not measured in this order |
| And cert-manager | 482 MiB | 481 MiB, with Traefik |
| And CloudNativePG, MOCO, and the MariaDB operator | 589 MiB | 606 MiB |

The K3s server on shared PostgreSQL used 384–400 MiB with a server joined. The shared PostgreSQL used about 60 MiB, which many customers share.

The customer server with the K3s agent, Traefik, and one app used 184 MiB more than bare Ubuntu. The k0s worker used 224 MiB in the same test.

A K3s server pod costs the same as or less than a k0smotron control plane. It keeps the HelmChart controller, the bundled Traefik, and local-path, which Geass already uses. It needs no k0smotron.

## Control plane operator (2026-12-17)

The operator runs with `--control-planes` on the management cluster. In this mode, it runs only the GeassControlPlane controller. It runs no migrations and no dashboard. The manifests are in `config/control-plane-host`.

For each GeassControlPlane, the operator makes these objects:

| Object | Contents |
|---|---|
| Secret `<name>-pki` | The server CA, the client CA, and the request-header CA. An init container copies them to the volume before K3s starts for the first time. |
| Secret `<name>-token` | The server password, the agent password, the join token, the URL, and the server CA. |
| Service `<name>` | A NodePort on `spec.port`. |
| Secret `<name>-kubeconfig` | An admin kubeconfig for the service IP (`value`) and for the public address (`external`). The operator renews the certificate 30 days before it expires. |
| StatefulSet `<name>` | One K3s server with `--disable-agent` and a volume. The volume is deleted with the control plane. |

The join token is a K3s secure token: `K10<hash of the server CA>::node:<agent password>`. The agent rejects a server with a different CA. Customer servers get the agent password only. The server password stays on the management cluster.

The operator refuses a downgrade and an upgrade that skips a minor version. If the CA Secret is lost after the server started, the operator does not make new CAs, because they do not agree with the CAs on the volume.

### EC2 test

The test used one m7i.large management server and two t3.small customer servers in eu-north-1. Customer A used SQLite. Customer B used a shared PostgreSQL.

| Check | Result |
|---|---|
| Time from create to Ready | 35 s for each control plane |
| Agent join with the operator's token | Both servers joined |
| Admin kubeconfig, service IP and public address | Both work |
| Traefik from the bundled HelmChart, and an app through an Ingress | Works |
| Logs and exec, through the agent tunnel | Work |
| Delete the server pod | Ready again. The node and the app stayed. |
| Upgrade v1.36.5+k3s1 to v1.36.8+k3s1 | Ready, and the app continued to serve |
| Downgrade to v1.36.5+k3s1 | Refused, with the reason `DowngradeRefused` |
| Delete a control plane | The StatefulSet, the Service, the Secrets, and the volume are gone |
| Memory, 2 minutes after the checks | 454 MiB (SQLite, after an upgrade), 365 MiB (PostgreSQL) |
| Operator memory | 60 MiB |

The test did not check these items:

- The ClusterRole in `config/control-plane-host`. The operator ran with the admin kubeconfig of the management cluster.
- Isolation between customers. The spikes checked it. Each control plane has its own CAs.
- The rows in the shared PostgreSQL after a delete. The operator does not remove them.

## Customer's Geass operator (2026-12-18)

Each customer's Geass operator runs on the management cluster, beside the customer's K3s server. The customer's servers run only the K3s agent and the customer's workloads.

When the K3s server is ready, the control plane operator does these steps:

1. It applies the Geass CRDs to the customer's cluster. The CRDs are built into the operator binary. The operator applies them again when the release changes, before it changes the operator.
2. It creates the `geass-system` namespace, the Secret `geass-token` with the agent join token, and the GeassCluster. The customer can change the GeassCluster later. The operator does not change it after it creates it.
3. It creates the Deployment `<name>-geass` in the customer's namespace on the management cluster.

The customer's operator runs with `--outside-cluster`:

- It connects to the K3s server with the `value` kubeconfig, through the service IP.
- It holds its leader election lease in the customer's `geass-system` namespace.
- It does not publish the dashboard in the customer's cluster.
- It has no service account token. It cannot read the management cluster.
- The GeassCluster turns off the overlay network probe, because the probe connects to node addresses.

The Ready condition is True when the K3s server is ready and the customer's operator is available.

### EC2 test

The test used one m7i.large management server and two t3.small customer servers in eu-north-1. Customer A had both servers. Customer B had no servers.

| Check | Result |
|---|---|
| Time from the fixed operator start to Ready, with the customer's operator | 8 s and 11 s |
| Geass CRDs in the customer's cluster | 17, without the GeassControlPlane CRD |
| Leader election lease | In the customer's `geass-system` namespace |
| Server 1, joined with the K3s agent and the join token | Ready |
| Server 2, added as a GeassNode over SSH from the management cluster | Ready after 20 s |
| Dashboard through a port-forward: sign-in, session, and server list | Work |
| App deployed with `spec.deploy.enabled`, served through Traefik on both servers | Works |
| Logs and exec of the app, through the agent tunnel | Work |
| Customer A's admin kubeconfig against customer B's server | Refused: the certificate authority is not known |
| Errors in the customer's operator log | 0 |
| Memory of a K3s server | 478 MiB (2 servers and an app), 285 MiB (no servers) |
| Memory of a customer's operator | 22–26 MiB |
| Memory of the control plane operator | 14 MiB |

The test found one bug, which is fixed: the operator applied the stub CRDs that controller-gen writes for other projects' kinds. It now applies only the files `geass.geass.dev_*.yaml`.

The customer's servers must reach each other on the K3s ports, for example UDP 8472 for flannel. Without this, Traefik on one server cannot reach a pod on another server. New organizations use WireGuard on UDP 51820 instead. See [Network between the servers](#network-between-the-servers-2026-12-24).

The test did not check these items:

- A new release of the customer's operator. The unit tests cover the order: CRDs first, then the Deployment.
- The ClusterRole in `config/control-plane-host`. The operators ran with the management cluster's admin kubeconfig.

## Connections to the customer's Services (2026-12-18)

Some features connect to a Service in the customer's cluster by its name, for example `geass-s3.geass-system.svc`. The features are object storage, build logs, dashboard metrics, usage, alerts, log search, and function triggers. On the management cluster, these names do not resolve.

With `--outside-cluster`, the operator changes the dialer of Go's default HTTP transport (`pkg/clusterdial`):

1. A connection to `<name>.<namespace>.svc`, with or without `.cluster.local`, goes through the API server. The dialer finds a ready pod of the Service and opens a port-forward to the pod's port. The port-forward goes through the agent tunnel, like logs and exec.
2. Every other connection is a normal connection.

A port-forward carries the bytes without a change, so S3 signatures and other protocols work. User webhooks use their own transport, which refuses private addresses. They do not use this path.

### EC2 test

The test used one m7i.large management server and one t3.large customer server.

| Check | Result |
|---|---|
| Garage server and a project bucket, made through the Garage admin API | Ready after 101 s |
| Dashboard project metrics, from Prometheus | Data returned |
| Dashboard usage, from Prometheus | Data returned |
| Dashboard log search, from VictoriaLogs | The app's log line returned |
| Failed connections through the API server | 0 |
| Memory of the customer's operator, with these add-ons | 28 MiB |

The test did not check a Git build, alerts, or function triggers. They use the same path.

## Management server install (2026-12-18)

`geass install --management` makes a management server. It does what a normal install does, and also these steps:

1. Before K3s starts, it raises the inotify limits in `/etc/sysctl.d/90-geass-control-planes.conf`.
2. It makes and mounts the disk for customers' datastores. See "Limits on each control plane".
3. After the operator starts, it applies the GeassControlPlane CRD and `config/control-plane-host`, with the installer's own operator image. The build puts them in the installer as `pkg/installer/assets/control-plane-host.yaml`.
4. With `--domain`, customers use `console.<domain>`, and each organization gets `<slug>.<domain>`. Point `console.<domain>` and `*.<domain>` at the management server.

`geass upgrade` also applies the host's manifests when the server has a host. The host then gives the new image to each customer's operator, after the customer's CRDs.

### EC2 test

The test used one m7i.large server, the installers `v0.90.0` and `v0.90.1`, and no dashboards domain.

| Check | Result |
|---|---|
| `geass install --management` | Done in 99 s, with the setup link for the management dashboard |
| inotify limits | 8192 and 1048576, also in the drop-in file |
| Control plane host | Available, on the installer's image `geass-operator:v0.90.0` |
| A customer with no port | Ready after 40 s, on port 30741, with its operator on the installer's image |
| `geass upgrade` to `v0.90.1` | Done in 24 s. The host, then the customer's operator, moved to `v0.90.1`. The customer stayed Ready |
| Errors in the host's log | 0 |
| Memory of the server, one idle customer | 1.9 GiB used of 7.6 GiB |

Unit tests cover the objects that the host applies.

## Hosted steps 2–10 (2026-12-18)

### Rungeass on the management server

`deploy/geass/rungeass.yaml` in rungeass makes a project, a PostgreSQL 17 database with backups for 30 days, the API app, and the web app. `deploy/geass/deploy.sh` stores the environment and a kubeconfig for the ServiceAccount `rungeass`. That ServiceAccount can only manage GeassControlPlanes and Secrets in the namespace `geass-customers`.

Customers' control planes are in `geass-customers`, which allows privileged pods. The K3s server pod needs them. The host's own namespace, `geass-control-planes`, keeps the `restricted` level.

### Control plane on the first server

With `CELL_DRIVER=geass`, rungeass makes the GeassControlPlane when the customer asks for the first join token. Until the control plane is ready, the join script waits and tries again every 15 seconds, up to 40 times. The control plane gets the API host `<name>-api.<CONTROL_PLANE_DOMAIN>` and the dashboard `<name>.<CONTROL_PLANE_DOMAIN>`.

### One port with TLS SNI

With `spec.apiHost`, the K3s server has no NodePort. Traefik on the management server routes two names on port 443:

| Name | Route |
|---|---|
| `<apiHost>` | TLS passthrough to the K3s server |
| `<first label>-relay.<rest of apiHost>` | TLS ends at Traefik, then TCP to the K3s server |

The K3s server advertises `198.18.0.1:6443`. An init container puts that address on the pod's loopback interface. Agents join with `--disable-apiserver-lb`. A DaemonSet `geass-apiserver-relay` on each customer server holds `198.18.0.1` on a dummy interface. It sends pod traffic for the `kubernetes` Service to the relay name with TLS. A link-local address does not work: kube-proxy refuses it, and the `kubernetes` Service gets no endpoints.

### Metrics in one VictoriaMetrics

`config/control-plane-host` runs `geass-metrics`, a single VictoriaMetrics with 30 days of retention. Each customer's operator reads kubelet, cAdvisor, and Traefik metrics through the customer's API server every 30 seconds, and adds its own metrics. It sends them with the label `geass_tenant=<namespace>/<name>`. The customer's dashboard reads only series with its own label. When the control plane is deleted, its series are deleted.

This differs from the first plan. No metrics agent runs on customer servers, so the customer pays no memory for metrics. The operator already reaches the kubelets through the API server.

### Datastore backups

Each SQLite datastore streams to the bucket of the management server's etcd snapshots with Litestream 0.5.21, under `<folder>-control-planes/<namespace>/<name>-<UID>`. An init container restores an empty volume from the bucket before K3s starts. The UID in the path keeps a new control plane with an old name from starting with old state. When the control plane is deleted, its copies are deleted.

Litestream copies the changes every minute (`monitor-interval` and `sync-interval`). A lost disk loses about the last minute of changes. A normal stop uploads the last changes first. The exception is the first minute of a new control plane: Litestream did not open the datastore yet, so a stop uploads nothing. `sync-interval` alone does not lower the uploads, because Litestream makes and uploads one file for each monitor interval. A local test on 2026-12-23 wrote one row each second for four minutes:

| `monitor-interval` | `sync-interval` | Uploads in a minute |
|---|---|---|
| 1 s (default) | 1 s | 61 |
| 1 s (default) | 1 min | 60 |
| 1 min | 1 min | 2.4 |

### Shared PostgreSQL

With `spec.datastore`, the K3s server uses a database in a shared PostgreSQL. On delete, the host stops the K3s server and then runs `DROP DATABASE … WITH (FORCE)`. It drops the database only when the database has no tables other than those of kine.

### Secrets

The operator runs the DaemonSet `geass-secrets` on customer servers with `--secrets-node`. The first server makes a P-256 key in `/var/lib/geass/secrets`, and publishes the public key in the ConfigMap `geass-system/geass-secrets-key`. A new server asks for the key with a ConfigMap. A server that has the key answers only when the new server is a Node of the cluster. The answer is sealed to the new server's public key.

A sealed value is `gsenc1:` and base64 of the ephemeral public key, the nonce, and the AES-256-GCM text. The key is HKDF-SHA256 of the ECDH secret. `pkg/sealed` and `dashboard-ui/src/lib/sealed.js` make the same format.

The dashboard and the command line seal each secret before they send it. A hosted dashboard refuses a secret that is not sealed. The operator gives sealed values to the Secrets Store CSI Driver in a SecretProviderClass. The secrets agent is the driver's provider, and opens each value on the server. The app gets the values as files in `/secrets`. The driver is installed when the first app has a sealed secret.

**Settings** > **Secrets key** downloads the recovery key one time. The servers seal it to a key that the browser makes for that download. To give the key to a new server when no server has it, upload the recovery key there. The server checks that the key matches the published public key.

Limits:

- Sealed secrets are also environment variables. An init container copies `geass-secrets` from the agent's image into an emptyDir. The app starts as `geass-secrets exec -- <command>`, which sets each file in `/secrets` as a variable and runs the command. The operator reads the image's ENTRYPOINT and CMD from its registry with the service's pull secret, unless the service sets **Command**. A sealed secret replaces any other variable of the same name.
- Customer servers pull the secrets agent from `ghcr.io/degoke/geass-secrets`, a public image of the agent alone. The host takes its tag from the operator image. `--secrets-agent-image` sets another image, such as a mirror.

### Memory kept for the system

K3s keeps no memory for the operating system, and it stops no pod when memory runs out. Geass sets both, in `/etc/rancher/k3s/config.yaml.d/45-geass-reserve.yaml` on each server. `pkg/platform/nodereserve.go` has the sizes and the script.

| Setting | Value |
| --- | --- |
| `system-reserved` memory, on a worker | 500 MiB and 3/32 of the server, up to 2,560 MiB |
| `system-reserved` memory, on a control plane server | The same, and 1/8 of the server, from 512 MiB to 2 GiB |
| `system-reserved` CPU | 100m |
| `eviction-hard` `memory.available` | 5% of the server, from 100 MiB to 250 MiB |
| `eviction-hard` disks | 5%, as in K3s. The kubelet turns off each signal that the setting does not name |
| `eviction-pressure-transition-period` | 1 minute. After the server stops a pod, no pod can start on it for this time |

- **Why these sizes.** `system-reserved` also caps what all pods together can use. The cap protects the server only when the system uses less than what is kept. Then the pods reach their cap before the server is out of memory. In tests on 24 and 25 December 2026, an app leaked 20 MB each second on a server with 4 GB. With 383 MiB kept, the server stopped for 5 minutes, and no pod was stopped. With 639 MiB, one run of three failed, and in another run only 74 MB was left when the pod was stopped. With 859 MiB, six runs of six passed. The system of that server needs about 850 MiB with four databases. A management server with 8 GB used 1,590 MiB for its system.
- **New servers.** The join script, the SSH steps, and the installer write the file before K3s starts. They do nothing on a server that has K3s.
- **Connected servers.** A controller in the customer's operator runs a privileged Job on each worker. The Job writes the file, and systemd restarts `k3s-agent`. Containers continue to run. If the kubelet is not healthy after two minutes, the script removes the file and restarts K3s again.
- **Control plane servers.** `geass upgrade` does the same on the server that it runs on.
- **Order.** The controller changes one server at a time. It waits while a server is not ready, a volume has lost a copy, or K3s is being upgraded.
- **Full servers.** A kubelet that restarts refuses pods that no longer fit. So Geass does not change a server whose workloads reserve too much. The annotation `geass.dev/memory-reserve-off` on the node gives the reason, and the **Usage** page shows it. Geass looks again every 30 minutes.
- **Own settings.** Geass does not change a server whose K3s configuration already sets `system-reserved` or `eviction-hard`. To try a server again, remove the annotation `geass.dev/memory-reserve-tried`.

### Fleet alerts

The management server runs `geass-fleet-alerts`: vmalert, which reads `geass-metrics`, and Alertmanager. The host operator sends the state of each control plane to `geass-metrics` every 30 seconds: `geass_control_plane_ready`, `geass_control_plane_backups_on`, `geass_control_plane_secrets_encrypted`, and `geass_control_plane_backup_age_seconds`. It finds the age by listing the datastore copies in the bucket every 5 minutes.

The DaemonSet `geass-customer-disk` sends how full each customer's disk is: `geass_control_plane_disk_used_bytes` and `geass_control_plane_disk_limit_bytes`. It also sends `geass_customer_disk_used_bytes` and `geass_customer_disk_size_bytes` for the disk that all customers share, and `geass_host_memory_available_bytes` and `geass_host_memory_total_bytes` for the server's memory. It runs without root, because `statfs` of a folder with an XFS project quota gives the quota as the size. To raise a customer's limit, see "Limits on each control plane".

| Alert | When |
| --- | --- |
| `GeassFleetHostSilent` | The host operator sent nothing for 10 minutes |
| `GeassFleetControlPlaneDown` | A control plane is not ready for 10 minutes |
| `GeassFleetOperatorSilent` | A customer's operator sent no metrics for 10 minutes |
| `GeassFleetOperatorStuck` | A customer's operator runs, but does not check its cluster for 15 minutes |
| `GeassFleetDatastoreBackupStale` | The newest datastore copy is older than 30 minutes |
| `GeassFleetDatastoreBackupsOff` | A datastore has no backups for 30 minutes |
| `GeassFleetCustomerDiskFilling` | A customer's disk is more than 80% full for 10 minutes |
| `GeassFleetCustomerDiskAlmostFull` | A customer's disk is more than 90% full for 2 minutes |
| `GeassFleetAllCustomersDiskFilling` | The disk that all customers share is more than 80% full for 10 minutes |
| `GeassFleetHostMemoryLow` | The management server has less than 15% of its memory free for 10 minutes |
| `GeassFleetHostMemoryAlmostOut` | The management server has less than 8% of its memory free for 2 minutes |
| `GeassFleetDiskReporterSilent` | No server reported the use of customers' disks for 10 minutes |
| `GeassFleetSecretsNotEncrypted` | A customer's Secrets are not rewritten with the key after 1 hour |
| `GeassFleetCustomerProblem` | A customer's deploy, backup, server, or cluster problem lasts 15 minutes |
| `GeassFleetOperatorBacklog` | A customer's operator has more than 100 items waiting for 15 minutes |
| `GeassFleetAuditRecordsLost` | An operator or the console could not store an audit record in the last hour |
| `GeassFleetAuditRecordsWaiting` | Audit records wait to be stored for 15 minutes |
| `GeassFleetOperatorMemoryHigh` | A customer's operator uses more than 400 MiB for 15 minutes |

To send the alerts to Slack, put the webhook in a file, and run the installer with `GEASS_ALERTS_SLACK_WEBHOOK_FILE=<file>`, at install or with `--upgrade`. Without a webhook, the alerts stay in Alertmanager (port 9093 of the Service `geass-fleet-alerts`).

### Customers page (2026-12-24)

The management server's own dashboard has a **Customers** page at `/customers`. `GET /api/customers` (`internal/dashboard/customers.go`) puts these sources together:

| Source | What it gives |
|---|---|
| `POST /internal/customers` of `geass-auth` | The name, the owner, the number of people, and the date of sign-up |
| The GeassControlPlanes in `geass-customers` | Whether the control plane is ready, and the Geass version |
| VictoriaMetrics | The servers, the disk, and the backups |
| The fleet's Alertmanager | The alerts |
| The metrics-server of K3s | The memory of each customer's pods and of the server |

- When a source does not answer, the page names what is missing and shows the rest. Without the alerts, no customer is
  shown as healthy.
- The dashboard finds the sources from the Secret `console` in `geass-control-planes`. A customer's dashboard runs the same
  image, so it never reads this Secret. A customer could make one in their own cluster, with an address of their choice.
- Only administrators of the platform can read the page. The answer has no tokens and no keys.
- The network policy of `geass-auth` lets the dashboard's pod in. The roles in
  `config/control-plane-host/dashboard.yaml` let it read the memory.

**Pause.** `POST /api/customers/<control plane>/pause` sets `spec.paused` of the GeassControlPlane, and `resume` clears it.
The control plane host then scales the customer's operator and K3s server to zero, and keeps the volume, the
certificates, and the join token.

| During a pause | What occurs |
|---|---|
| Apps and databases on the customer's servers | They keep running |
| Deploys, the dashboard, the command line, and webhooks | They stop. The console says that the organization is paused |
| New servers | The console gives no join command |
| Scheduled backups and other scheduled jobs | They do not start |
| A customer's server that restarts | Its apps do not start again until you resume the customer |
| Fleet alerts | None, because the fleet reporter sends only `geass_control_plane_paused` |
| A move of the management server | It does not wait for a paused control plane |

An upgrade during a pause waits. The control plane gets the new release when you resume it.

A test on 2026-12-24 with K3s v1.35.5 stopped the K3s server for 7 minutes. The app answered all 40 requests, and its pod did
not restart after the resume. In a second test, the customer's server restarted during the pause. The app was down until the
resume, and it answered again 17 seconds later.

**Limits.** `POST /api/customers/<control plane>/limits` sets the memory limit (1 to 64 GiB) and the CPU limit (0.5 to 16)
in `spec.resources`. The K3s server restarts with the new limits. Limits that are the same as the defaults are not
stored, so a later release can change the defaults. The page does not change the disk limit. For the disk limit, see
"Limits on each control plane".

### Customer alerts

Each customer's operator finds what is wrong in that customer's cluster every 30 seconds, and sends the messages to the channels in **Settings** > **Alerts**. The code is `internal/controller/hosted_alerts.go` and `pkg/alerts`. There is no Prometheus and no Alertmanager in this path.

- **Isolation.** The operator has the credentials of one customer's cluster. It reads the problems, the channels, and the channels' secrets from that cluster. No component holds the channels of two customers, so no filter can send an alert to the wrong one. `TestACustomerNeverGetsAnothersAlerts` checks this.
- **One set of rules.** `alertRules()` gives the names, the waits, and the texts, on hosted Geass and elsewhere. Hosted Geass replaces only the queries. `TestEveryAlertRuleHasAHostedCounterpart` fails when a new rule has no hosted check.
- **Metrics add-on.** When a customer turns it on, the operator does not install the `geass-alerts` rules or the Alertmanager channels, so no alert arrives two times.
- **State.** The ConfigMap `geass-alert-state` in the customer's `geass-system` namespace records what was sent, so a restart sends nothing again. It holds no secrets.
- **Network.** Messages leave from the management server. Geass refuses private, loopback, and link-local addresses when it connects, and follows no redirects.

| Alert | Source |
| --- | --- |
| Builds, deploys, services, backups, servers, cluster problems | What the operator already finds for `geass_problem` |
| Crash loops | The status of the pods |
| Storage filling | The kubelet of each server, through the API server. For other disks, the Metrics add-on |
| Low memory | The kubelet of each server, through the API server |
| Volume that lost copies | The Longhorn volumes |
| Read-only disk | The Metrics add-on, because only its node exporter knows |

The alternative was vmalert and one Alertmanager on the management server, as for fleet alerts. That design puts every customer's Slack URLs and mail passwords in one place, relies on label filters to keep customers apart, and lets one bad channel stop the configuration of all.

### Add-ons on first use

A hosted customer cluster keeps the Traefik Hub CRDs with open schemas. The Traefik chart does not install when one is missing. cert-manager is installed when the first ingress asks for a certificate. KEDA is installed when the first app asks to scale to zero.

### EC2 test

The test used one t3.large management server, one t3.small customer server, an S3 bucket, and the installers `v0.91.0`, `v0.91.1`, and `v0.91.2`. All AWS resources were deleted after the test.

| Check | Result |
|---|---|
| `geass install --management` | Done in 130 s. VictoriaMetrics and the host were ready |
| Control plane with `apiHost` | Ready after 51 s, with a ClusterIP Service and two IngressRouteTCPs. The name on port 443 reached the API server |
| Server joined over SSH through port 443 | Ready after 20 s. The `kubernetes` endpoint was `198.18.0.1:6443`, and the relay was ready |
| Customer cluster CRDs | 17 Geass CRDs, 0 Traefik Hub CRDs (after the fix below) |
| Secrets key | Made on the customer server. The same fingerprint after the update to a new release |
| Sealed secret | The pod read the value from `/secrets/API_KEY`. The value was in no Secret, and not in the datastore on the management server |
| Secrets Store CSI Driver | Installed 1 s after the first app with a sealed secret |
| cert-manager | Installed when the ingress first asked for a certificate |
| Metrics | 1,607 series with the customer's label after 70 s, with Traefik requests and the operator's metrics. 0 errors |
| Datastore restore | A new, empty volume was filled from the bucket. The server, the app, and the GeassNode came back |
| Shared PostgreSQL | The database existed while the control plane ran, and was dropped on delete |
| Control plane delete | 255 backup objects and 1,755 metric series removed |
| `geass upgrade` | 35 s. The customer's operator and the secrets agent moved to the new image |
| rungeass as a Geass app | Database ready after 92 s. The web app answered. Backups reached the `Protected` state |
| Control plane on the first join token | None before the token. Ready 40 s after it. The waiting script was served until then |
| Join with rungeass's script | The server was Ready 18 s after the script ran. rungeass logged `cluster.ready`, then `server.joined` |
| Memory on the management server | 436 MiB for a control plane with one server, about 305 MiB without one, 25 MiB for its operator |
| Memory on the customer server | The secrets agent used 53 MB |

The test found these problems. All are fixed, except where the table below says otherwise.

| Problem | Fix |
|---|---|
| The Traefik Hub CRDs were not deleted: the operator's scheme has no CRD type | Delete them as unstructured objects |
| Later EC2 test: Traefik did not install on a new customer cluster, because its chart requires every Hub CRD | Keep the Hub CRDs, and give each one an open schema |
| An app with a sealed secret failed for good while the CSI driver was installed | Waiting for the driver is no longer a failure. The app deploys, and its pods wait for the mount |
| rungeass's control planes were refused: `geass-control-planes` enforces the `restricted` level | Customers' control planes are in `geass-customers` |
| The rungeass API image had no `jose`, a runtime import listed as a development dependency | Moved to the dependencies |
| The rungeass API needs `INTERNAL_PORT` in production, more than 128 MiB, and `spec.deploy.enabled` | Set in `deploy/geass/rungeass.yaml` |
| The first database backup ran 2 s after its new IAM key was made, before AWS accepted the key | Fixed after the test: Geass lists the bucket with a new key, and sets up backups after AWS knows the key |
| The secrets agent runs the whole operator binary (53 MB) | Fixed after the test: the agent has its own binary and image, `geass-secrets` |

The test did not check the wildcard certificate, a customer's dashboard sign-in through rungeass, the key handoff to a second server, or the recovery key download in a browser. Unit tests cover the key handoff and the recovery routes.

### Second EC2 test

The second test used one t3.large management server, two t3.small customer servers, and the installers `v0.92.0` to `v0.92.2`. It checked what the first test did not. All AWS resources were deleted after the test.

| Check | Result |
|---|---|
| rungeass certificate | Let's Encrypt issued it through a ClusterIssuer with no contact address |
| First server with the waiting script | The script waited, fetched itself again, and the server joined after 28 s |
| Dashboard sign-in through rungeass | Dashboard, rungeass authorize, dashboard callback, dashboard page. The session was an admin of the customer's organization |
| Command line sign-in | `geass login` showed a code. The dashboard session approved it, and the command line got an admin token |
| Secret from the command line | `geass env set --secret` sealed the value. The pod read it from `/secrets/API_KEY`. The value was not in the environment or in any Secret |
| Secrets agent image | `geass-secrets` is 44 MB, and the agent used 35 MB of memory, down from 53 MB |
| Second server | It joined after 10 s and got the key from the first server. A pod on it opened the secret |
| Recovery key in the browser | The page made `geass-recovery-<fingerprint>.txt`. It held the servers' key. The page then said that the key was downloaded |
| Restore | Both servers lost their key. The page listed both. The recovery file restored one server, and that server gave the key to the other. Both have the original key |

The test found these problems:

| Problem | Fix |
|---|---|
| The dashboard accepted a second recovery request, and the page waited for an answer that never came | The dashboard refuses the request with HTTP 409 |
| Only the server that gave the recovery key recorded that on its disk. The other servers trusted the control plane's record, which Geass can change | Each server writes the record to its disk when it sees it |
| A hosted customer's dashboard asked for a dashboard domain and showed **Domain** and **Organizations**, which rungeass manages | They are hidden on a hosted dashboard |

## VPS rehearsal (2026-12-19)

The rehearsal made our own cloud from empty machines, as production does. It used rungeass for sign-up, the join token, and the dashboard sign-in, which was a mistake: rungeass is not used. The rows that name rungeass record what ran. The Better Auth service replaces it. It used one t3.large management server, one t3.small customer server, an S3 bucket, two ECR repositories, and host names on sslip.io. It used the installers `v0.93.0` to `v0.93.4`. All AWS resources were deleted after the test.

### Runbook

1. Make the management server: Ubuntu 24.04, 2 vCPUs, and 8 GiB of memory. Open ports 80 and 443 to everyone, and port 22 to the operators only.
2. Make an S3 bucket and an IAM user with the policy in `website/src/content/docs/docs/guides/connectors/aws.md`. Geass makes its own `geass-*` users for database backups with this policy.
3. Install the management server with copies of its state in the bucket:

   ```bash
   GEASS_ETCD_SNAPSHOTS_BUCKET=<bucket> GEASS_ETCD_SNAPSHOTS_REGION=<region> \
     GEASS_ETCD_SNAPSHOTS_ACCESS_KEY=<key> GEASS_ETCD_SNAPSHOTS_SECRET_KEY=<secret> \
     geass install --management --etcd-snapshots
   ```

   K3s sends a snapshot each hour, and keeps 72 on the disk and in the bucket. Other clusters send one each 12 hours.

4. For sign-up email, add `GEASS_SMTP_PASSWORD_FILE` and `GEASS_MAIL_FROM` to the install in step 3. See "Sign-up and the console" below.
5. Point the customers' host names at the server.
6. To update Geass, copy the new installer to the server and run `geass --upgrade`.
7. To move the server to a new machine or cloud, see [moving-the-management-server.md](moving-the-management-server.md).
8. Keep the server token and the key of the bucket away from the server. If the machine is lost, see [rebuilding-the-management-server.md](rebuilding-the-management-server.md).

### Checks

| Check | Result |
|---|---|
| `geass install --management --etcd-snapshots` | Done in 172 s. 1,669 MiB of memory used |
| rungeass and its database | `deploy.sh` ran in 6 s. The database and both apps were ready after about 100 s |
| Database backups | `Protected`, with a base backup and continuous archiving |
| HTTPS for rungeass | A Let's Encrypt certificate from `letsencrypt-prod`, which has no contact email |
| `geass --upgrade` | 21 s to 29 s for each of four updates |
| Sign-up | Account, email check (from the API log), sign-in, organization, cluster, and join token through the rungeass API |
| Control plane | Made on the first join token. Datastore copies streamed to the bucket. 5 Secrets were encrypted |
| Join | The script ran in 13 s. rungeass showed the cluster as ready with one server after 45 s |
| Network policy check on the customer's cluster | Passed |
| Customer's dashboard | Its own Let's Encrypt certificate. Sign-in through rungeass gave an admin session for the organization |
| App on the customer's cluster | Ready after 66 s. cert-manager was installed on first use, and the app answered over HTTPS |
| Management server reboot | The customer's app answered all 200 requests during the reboot. The database was ready 52 s after boot, the customer's K3s server after 78 s, and its operator after 2 minutes |
| Fleet alerts | 10 rules loaded and none firing. 1,429 series with the customer's label |

### Problems found

| Problem | Fix |
|---|---|
| Geass made the `letsencrypt-prod` ClusterIssuer only with a certificate email, so HTTPS failed without one | The issuer is made without a contact email. The email is optional in the dashboard |
| A new control plane with datastore copies did not start: K3s makes the folder of its database only for its default path | The init container makes the folder |
| A control plane pod that is not ready kept its old template after an update. A StatefulSet waits for its pod to be ready before it replaces it | The host deletes a pod that is not ready and runs an old template |
| The network policy check on a customer's cluster ran the operator image, which customers' servers cannot pull | The secrets agent binary runs the check. The host gives each customer's operator the agent's image |
| The customer's dashboard had no certificate without a dashboards domain | Without a wildcard domain that covers the host, the Ingress gets a certificate for that host |
| A customer's operator stops with an error when its K3s server is not ready yet, and restarts until it is | Not fixed. It restarted 4 times after the reboot |

### Production notes

- The rehearsal imported the `geass-secrets` image on the customer's server by hand, because no release is published yet. The release workflow publishes it to ghcr.io.
- Each organization address has its own certificate, which counts against the Let's Encrypt limits of the domain.

## Sign-up and the console (2026-12-19)

`geass install --management` sets up two parts. Customers reach both at one host, `console.<domain>`. Without `--domain`, the domain is `<IP with dashes>.sslip.io`.

| Part | What it does |
|---|---|
| `geass-auth` (`auth/`) | Better Auth 1.7 with email and password, organizations, and the OAuth provider plugin. It runs as the GeassApp `geass-auth` in the project `geass`, with the PostgreSQL `geass-auth-db`. The database backs up to the etcd snapshot bucket. It serves its pages and `/auth/api` under `/auth/`. Telemetry is off. |
| Console (`internal/console`) | Runs in the control plane host on port 8087, behind the Service `geass-console` and the Ingress `console`. It serves `/`, `/join-tokens`, and `/join/<token>`, and it forwards `/auth/` to `geass-auth`. It reads its settings from the Secret `geass-control-planes/console`, which the installer writes. |

The flow:

1. A person signs up and names an organization. Each new session starts in the person's first organization.
2. The console asks `geass-auth` who is signed in, with the person's cookie. An owner or admin clicks **Show the command**.
3. At that click, the console makes the dashboard's sign-in client, if the organization has none. Better Auth makes a client only for a session, so the console forwards the person's cookie on an internal request with a token. `geass-auth` checks that the person is an owner or admin. The client is stored in `<name>-dashboard-oidc`.
4. The console stores a join token as a Secret: a SHA-256 name, the organization, and an expiry of one hour.
5. The first `/join/<token>` request makes the GeassControlPlane `c-<hash of the organization ID>`, with `apiHost` and the dashboard. Until the control plane is ready, the script waits 15 seconds and asks again, up to 40 times. The real script is served once.
6. The console then shows **Open dashboard**. The dashboard signs in through `geass-auth`. Its ID token has `email`, `organization_id`, and `org_role`, from the client's organization. A person outside that organization gets no organization claim, and the dashboard refuses them.

One cluster belongs to one organization.

### People and roles

People are managed with Better Auth's organization plugin, on the page `/auth/organization`. Geass adds only the pages and the settings below. The plugin does the rest, and checks who may do what.

- Owners and admins invite people, change roles, and remove people. Only an owner changes an owner's role or makes someone an owner, and an organization always keeps one owner.
- An invitation is emailed with a link to `/auth/accept-invitation`, and expires after 48 hours. With email on, accepting it needs a confirmed address. Without email, owners and admins copy the link from the page.
- A person owns at most one organization, and can be a member of others. The page switches between them.
- Each customer's dashboard has `refreshMinutes: 5`. It asks `geass-auth` again with the person's refresh token, so a changed role or a removal ends that person's sessions within about 6 minutes.

Do not change `BETTER_AUTH_SECRET` after the install. It encrypts the key that signs ID tokens, and a new secret cannot read that key, so every sign-in fails.

Not built yet: deleting an organization and its cluster, and more than one cluster for each organization.

#### EC2 test

The test used one t3.large management server, one t3.small customer server, the installers `v0.95.0` and `v0.95.1`, and Mailpit as the SMTP server. All AWS resources were deleted after the test.

| Check | Result |
|---|---|
| Invitation | Emailed with a link to `/auth/accept-invitation`. Bob signed up, confirmed his address, and accepted |
| Bob in the dashboard as a member | `viewer` |
| Bob made an admin | His dashboard session ended after 328 to 361 s. His next sign-in was `admin` |
| Bob removed | His session ended after 295 to 328 s. A new sign-in was refused with `required_claim` |
| The owner after both changes | Still `admin` |

The test found one problem: after the removal, Bob's console answered 500, because his session still named the organization he had left. `v0.95.1` sends a person with no organization they belong to to `/auth/organization`, which opens another of their organizations, or asks them to make one.

### Email

Geass sends email through ZeptoMail, Zoho's transactional email service, over SMTP. People sign in with a code by email, so `geass --management` needs these settings:

| Setting | Value |
|---|---|
| `GEASS_SMTP_PASSWORD_FILE` | A file with the SMTP token from the ZeptoMail agent's **SMTP** tab |
| `GEASS_MAIL_FROM` | The sender, such as `Geass <no-reply@example.com>`. ZeptoMail sends only from a verified domain |
| `GEASS_SMTP_HOST` | Optional. The default is `smtp.zeptomail.com`. Use your account's regional host if it has one, such as `smtp.zeptomail.eu` |
| `GEASS_SMTP_PORT` and `GEASS_SMTP_USER` | Optional. The defaults are `465` (TLS) and `emailapikey` |
| `GEASS_SMTP_SECURITY` | Optional. `tls` for port 465, `starttls` for 587, or `none` for a test server such as Mailpit |

### Google and GitHub sign-in

The sign-in and sign-up pages always show **Continue with Google** and **Continue with GitHub**. A button is turned off until its OAuth app is set. To set one, give these to `geass install --management`, or to `geass --upgrade` to a newer release:

| Setting | Value |
|---|---|
| `GEASS_GOOGLE_CLIENT_ID` and `GEASS_GOOGLE_CLIENT_SECRET_FILE` | The client ID, and a file with the client secret, of a Google OAuth client of the type **Web application** |
| `GEASS_GITHUB_CLIENT_ID` and `GEASS_GITHUB_CLIENT_SECRET_FILE` | The client ID, and a file with the client secret, of a GitHub OAuth app |

The callback URL of each app is `https://console.<domain>/auth/api/callback/google` or `.../callback/github`. Not tested with real apps yet.

### No passwords (decided 2026-12-20)

People sign in with a 6-digit code by email (the `emailOTP` plugin), Google, GitHub, or a passkey. `emailAndPassword` is off, and the password and email-link routes are in `CLOSED_PATHS`, so they answer 404. So email is required: the installer refuses `--management` without `GEASS_SMTP_PASSWORD_FILE` and `GEASS_MAIL_FROM`, and `geass-auth` does not start without `SMTP_HOST`.

The plugin's own sign-up switch is global, so geass-auth sends a code to an email without an account only when the request has the header `X-Geass-Sign-Up: 1`, which only the create-account page sends. An account made with a code must have a name (`NAME_REQUIRED`). The code confirms the email, so only confirmed addresses make an organization or accept an invitation. Local tests use an in-memory mailer, and the invitation and mail tests send to Mailpit on ports 1025 and 8025.

Better Auth's two-factor plugin checks only its own sign-in paths (`/sign-in/email` and two others). `codeThenTwoFactor` in `auth/src/auth.js` adds `/sign-in/email-otp` to the plugin's after-hook matcher, so after an email code the plugin deletes the new session and answers `twoFactorRedirect`, as it does after a password. `geass-auth` refuses to start if the plugin no longer has one after-hook. `allowPasswordless` lets a person without a password turn two-factor sign-in on and off. Instead of the password, both need a session from the last 10 minutes (`SIGN_IN_AGAIN`). A Google or GitHub callback cannot ask for the code, so geass-auth refuses that session for a person with two-factor sign-in on (`WITHOUT_TWO_FACTOR`). A passkey signs in without the code.

### Security

An independent review on 2026-12-20 found these problems. All are fixed.

| Problem | Fix |
|---|---|
| Anyone could sign up again and again, and make a control plane for each new organization | Each person makes one organization. Only a confirmed address makes one. The console stops at 200 control planes, and at 20 new ones in an hour (`max-control-planes` and `max-new-per-hour` in the Secret `console`). An organization has at most 10 unused join commands. `geass-auth` does not start without email |
| Every visitor shared one rate-limit bucket: the console's proxy sent two addresses, and Better Auth trusts only one | The console sends one address: the visitor, as Traefik saw them. Traefik replaces any address a visitor sends. On a management server, Traefik's Service has `externalTrafficPolicy: Local`, so it sees the visitor and not K3s's load balancer |
| The routes that change an OAuth client were open, and a client belonged to the person who made it. A removed admin could redirect the organization's sign-ins | Better Auth's client routes and organization deletion are closed over HTTP (`CLOSED_PATHS` in `auth/src/auth.js`). `geass-auth` makes clients itself |
| `/auth/%2e%2e/internal/clients` reached the internal API through the console | The console refuses encoded dots, slashes, and backslashes. `geass-auth` refuses them too, and answers the internal API only with the header `X-Geass-Internal`, which the console removes from every request it forwards |
| A failed join logged the token | The log has the token's hash |
| Control plane names had 48 bits of the hash, and were not checked against the organization | 80 bits, and the console refuses a control plane whose `geass.dev/organization` label is another organization's |
| The host could create control planes and delete pods in every namespace, and an unused `rungeass` account could write customers' Secrets | Both permissions are in a Role in `geass-customers`. The `rungeass` account is gone, and `--upgrade` deletes it |
| The sign-up page showed whether an email had an account | The page shows one message for every failure but a bad field |

These also hold:

- The project `geass` keeps its network isolation, so the rest of the cluster, customers' K3s servers included, cannot reach `geass-auth` or its database. The NetworkPolicy `geass-auth-from-console` lets only the control plane host's pods reach `geass-auth`, on port 3000.
- The console sends HSTS and `Referrer-Policy: no-referrer` on every answer, and deletes join tokens that were used, or that expired a day ago.
- Join tokens have about 190 bits, are stored by their hash, work once, and expire after an hour. The join script carries only the agent token.

What is left:

- A console on sslip.io is for tests only. sslip.io is not a public suffix, so a page on any other sslip.io name can set a cookie for the console's host. Use a domain of your own in production.

Two items that were left here are fixed. The section "Organization deletion, narrower access, and two-factor sign-in" says how.

### EC2 test

The test used one t3.large management server, one t3.small customer server, an S3 bucket, and the installer `v0.94.0`. A c7i.xlarge machine built the installer with `make build-geass`, which also checked `auth/Dockerfile`. All AWS resources were deleted after the test.

| Check | Result |
|---|---|
| `geass install --management --etcd-snapshots` | Done in 169 s. `geass-auth`, its database, and the project were ready after 263 s. 1,978 MiB of memory used |
| Console address | `console.<IP>.sslip.io`, with its own Let's Encrypt certificate |
| Signed out, then with no organization | Sent to `/auth/sign-in`, then to `/auth/new-organization` |
| Sign-up and organization | Both answered 200. The console showed **Show the command** |
| Join | The script waited four times while the control plane started, then joined the server. 73 s in all |
| Console after the join | **Open dashboard**, at `c-<hash>.<domain>`, with its own certificate |
| Dashboard sign-in | Dashboard, `geass-auth` authorize, dashboard callback. The session was `admin` for the owner |
| A person of another organization | Refused with `required_claim`. Their own console showed their own empty organization |

### Second EC2 test: email and security

The second test used the same machines as the first, the installers `v0.94.1` and `v0.94.2`, and Mailpit in the management cluster as the SMTP server (`GEASS_SMTP_SECURITY=none`). All AWS resources were deleted after the test.

| Check | Result |
|---|---|
| Sign-up with email on | No session. Sign-in was refused with 403 until the address was confirmed. The mail came from `GEASS_MAIL_FROM` |
| Confirm, sign in, organization | 302, 200, 200. A second organization was refused with 403 |
| Join | The control plane was made, and the server joined after 73 s |
| `/auth/%2e%2e/internal/clients` and two other encodings | 404, 404, and 400. None reached the internal API |
| Better Auth's client routes and organization deletion | 404 |
| Five wrong sign-ins from one address | 401, 401, 401, 429, 429. A sign-in from another address at the same time got 401, not 429 |
| A pod in `geass-customers` | Could not reach `geass-auth` on port 3000 or its PostgreSQL on port 5432 |
| Join tokens in the console's and Traefik's logs | None |
| Dashboard sign-in after the changes | `admin` for the owner |

The test found one problem: `v0.94.1` selected `geass-auth` by a label its pods do not have, so the console could not reach it. `v0.94.2` selects `geass.dev/kind` and `geass.dev/name`, and `--upgrade` now applies the policy again. A test pins the labels that a service's pods carry.

## API keys and command line sign-in on Better Auth (2026-12-20)

Anything about authentication uses a Better Auth plugin. A customer's dashboard used to make its own credentials: API tokens (`gsw_` for a workspace, `gsp_` for one project environment, and `gsh_` deploy hooks, in `pkg/apitokens`), and the device code that signs in the command line (`internal/dashboard/api_v1_device.go`). On a hosted cluster both are now `geass-auth`'s. The management server's own dashboard, and any cluster without the console's settings, keep Geass's tokens.

Built as planned below, with these differences:

- The dashboard names the person who makes a key by their email, which `geass-auth` keeps unique. The session holds only a hash of the issuer and subject, not the Better Auth user ID.
- `/internal/api-keys/` has `verify`, `list`, `create`, and `delete`. The credential is an HMAC of the internal token and the organization ID (`KeyCredential` in `internal/console`, `keyCredential` in `auth/src/server.js`), so `geass-auth` keeps no list of credentials.
- A sign-out does not revoke a hosted cluster's keys. `geass-auth` deletes a person's keys when they leave or are removed, through the plugin's `afterRemoveMember` hook and a hook on the leave route, which the plugin does not count as a removal.
- The device page is `/auth/device`. The person looks the code up first, which claims it for them, and then approves it. `enforcePerClientResources` ties each organization's command-line client to its own dashboard, so it cannot ask for a token for another cluster.
- The dashboard's device start (`POST /api/v1/auth/device`) answers with `provider` on a hosted cluster. `geass login` then runs the device flow at `geass-auth`, keeps the refresh token in the login, and renews the access token a minute before it expires.

### What each credential becomes

| Credential today | On Better Auth | Checked by the dashboard |
|---|---|---|
| Workspace token `gsw_`, role admin, viewer, or observer | An API key of `@better-auth/api-key`, config `workspace`, prefix `gsw_`. The role is the key's permission | Through `geass-auth` (below) |
| Project token `gsp_` | Config `project`, prefix `gsp_`. The project and environment are in the key's metadata | Through `geass-auth` |
| Deploy hook `gsh_` | Config `deploy-hook`, prefix `gsh_`. The service is in the metadata. It works only on the hook URL, as today | Through `geass-auth` |
| `geass login` and the MCP server | OAuth device authorization of the OAuth provider plugin (`oauthDeviceAuthorization`), with one public client `geass-cli`. The command line keeps an access token and a refresh token | Offline. The dashboard already verifies a provider's signed access token against the JWKS, with an audience (`spec.auth.oidc.accessTokens`) |

### How it works

1. `geass-auth` adds `@better-auth/api-key` 1.7.31 with `references: "organization"`. A key belongs to the organization. The organization plugin's roles decide who makes and deletes keys: owners, and admins with an `apiKey` permission. Keys are stored hashed, with an expiry (most 3650 days) and the plugin's rate limit for each key.
2. Better Auth verifies a key only on the server (`auth.api.verifyApiKey`). So `geass-auth` adds an internal route, `/internal/api-keys/verify`. It answers with the key's config, permissions, and metadata, and only for a key of the caller's organization.
3. Each control plane gets its own credential for that route, which the host copies into the customer's operator. `geass-auth` maps the credential to one organization, so one customer's operator cannot check another organization's keys.
4. The NetworkPolicy `geass-auth-from-console` also lets in the customers' operator pods, selected by their own labels, on port 3000. Customers' K3s server pods stay out.
5. The dashboard keeps a good answer for 30 seconds, so a revoked key stops working within 30 seconds, and `geass-auth` is not asked on every request.
6. For the command line, `geass login` runs the device flow against `geass-auth`. The person approves the code on a `geass-auth` page. The control plane's dashboard settings turn on `accessTokens`, with the audience of that control plane. The dashboard reads the role from the token's `org_role`, as it does for a sign-in.

### What changes in Geass

- `geass-auth`: the API key plugin and its configs, the verify route, the device flow, and an **API keys** section on the organization page.
- `internal/console` and the host: a credential for each control plane, `accessTokens` and its audience in the control plane's settings, and the wider NetworkPolicy.
- The dashboard: a hosted dashboard checks `gsw_`, `gsp_`, and `gsh_` through `geass-auth` instead of `geass-api-tokens`, and **Settings** > **Tokens** and the deploy hook page call `geass-auth`. The device code routes are not used on a hosted dashboard.
- The command line: `geass login` uses the device flow, and refreshes its access token.
- The management server's own dashboard keeps Geass's tokens and password sign-in, so an outage of `geass-auth` does not lock us out.

### Decisions

1. Decided 2026-12-20: when a person leaves the organization or is removed, the keys they made are revoked, as today. `geass-auth` records who made each key in its metadata, and deletes their keys when they leave or are removed.
2. Decided 2026-12-20: people make and revoke keys in the dashboard, in **Settings** > **Tokens** and on each service's deploy hook, as today. The dashboard calls `geass-auth` with the control plane's credential and the signed-in person, and `geass-auth` checks that person's role before it makes or deletes a key.
3. Decided 2026-12-20: the management server's own dashboard keeps Geass's tokens and password sign-in, so that an outage of `geass-auth` does not lock the operators out.

### Tests

- `geass-auth`: making, listing, and deleting keys by role. Verify for the right organization, and a refusal for another. Expiry and the rate limit. The device flow to an access token.
- The dashboard: each kind of key with its permissions. A revoked key refused within 30 seconds. An access token from the device flow.
- EC2: `geass login`, a CI deploy with a `gsp_` key, a deploy hook, revoking a key, and removing the person who made one.

### EC2 test

The test used one t3.large management server, one t3.small customer server, the installers `v0.96.0` and `v0.96.1`, and a command line built from the same commit. All AWS resources were deleted after the test.

| Check | Result |
|---|---|
| Key made in the dashboard | `gsw_`, stored in `geass-auth`. Nothing in the cluster's Secrets |
| The key calls `/api/v1/me` | 200. A made-up key got 401 |
| Revoked in the dashboard | 401 at once |
| Bob, an admin, made a key, then was removed | His key worked, then got 401 within 20 s of the removal |
| `geass login` | The code was approved on `/auth/device`. Signed in as the owner, `admin` |
| The access token marked as expired | The next command renewed it and saved the new one |

The test found two problems:

- `v0.96.0`: the dashboard could not reach `geass-auth`. A customer's operator sends the `*.svc` names of Go's default HTTP transport through the customer's API server. `v0.96.1` dials `geass-auth` with its own transport.
- The first `geass login` failed with a plain HTTP 429 from Better Auth's rate limiter while it polled. The second one passed, and the cause was not found. The command line now takes a 429 as `slow_down`, and polls less often.

## Organization deletion, narrower access, and two-factor sign-in (2026-12-20)

### Delete an organization

An owner deletes the organization on the **People** page, and types its name to confirm. The console (`POST /console/delete-organization`) does it in this order:

1. It checks the session, the `Origin`, the owner role, and the name.
2. It deletes the control plane, and the Secrets it made with the organization's label: join tokens, the dashboard's sign-in client, and the operator's `geass-auth` settings. The host deletes the rest with the control plane, which owns it.
3. It asks `geass-auth` (`/internal/organizations/delete`) to delete the organization. `geass-auth` checks the owner and the name again, deletes the organization's OAuth clients, its OAuth resource, and its API keys, and then calls Better Auth's `deleteOrganization`, which deletes the members and invitations.
4. It shows the command that removes the K3s agent from each server.

Better Auth's own `/organization/delete` stays closed over HTTP, because it would leave the cluster behind.

### The host reads only three namespaces

The ClusterRole of the control plane host is gone. Roles give it what it needs in three namespaces: its own, `geass-customers`, and `geass-system`, where it reads the etcd snapshot settings. Its cache watches only those three, so it no longer reads or keeps every Secret of the cluster. `geass --upgrade` deletes the old ClusterRole and its binding after it applies the Roles.

### TLS between the console and `geass-auth`

`geass-auth` serves HTTPS inside the cluster. Before, the console sent session cookies and the internal token to it over plain HTTP, and a customer's operator sent its key credential.

- The installer makes a self-signed P-256 certificate for the Service names, valid for 20 years. It puts the certificate and key in `geass-auth-env` (`TLS_CERT`, `TLS_KEY`) and a copy of the certificate in the console Secret (`auth-ca`). A `GeassApp` takes env from Secrets but cannot mount files, so the certificate is in env, and a renewal would need a restart. That is why it does not expire for 20 years.
- The console and each customer's operator trust only that certificate (`GEASS_AUTH_CA`). A certificate that does not parse makes every call fail, and does not fall back to the cluster's own tokens.
- On an upgrade, the installer adds the certificate, the console updates each organization's `geass-auth` settings, and the host restarts an operator when a hash of its settings changes (the `geass.dev/auth-settings` annotation).

### Two-factor sign-in and passkeys

Both are Better Auth plugins: `twoFactor` (TOTP with backup codes) and `@better-auth/passkey` 1.7.31. A person turns them on at `/auth/security`. The front door reads the `geass-auth` session, so a session made by a code or a passkey opens the app with no other step. The OAuth provider continues an authorize request after any request that sets the session cookie and carries `oauth_query`, so the sign-in page still sends `oauth_query` with the code and with the passkey. The pages load SimpleWebAuthn and a QR code library from `geass-auth` itself, under the same CSP.

### Tests

- `geass-auth`: deleting an organization and its keys, the removal of the per-organization clients and resources of older releases, and the shared command line client, which stays. A two-factor sign-in, a backup code that works once, and a trusted device. The passkey options for the console's host. HTTPS with `TLS_CERT`, and no plain HTTP.
- Go: the console's delete checks and what it deletes, the console over TLS to a fake `geass-auth`, a refused certificate, the settings refresh in `tend`, the operator restart on changed settings, the certificate of a deleted organization's webhook Ingress, and a TLS handshake with the installer's certificate. A test reads `config/control-plane-host/rbac.yaml` and checks that the Roles allow every watch of the host's cache.
- Browser, against a local `geass-auth`: the security page shows the QR code and key, a code turns two-factor sign-in on, the sign-in page asks for the code, a wrong code shows its error, and the passkey button loads SimpleWebAuthn under the CSP.

### EC2 test

The test used one t3.large management server and one t3.small customer server. The management server was installed with `v0.96.1`, the last release, and then upgraded to `v0.97.0` and `v0.97.1`. All AWS resources were deleted after the test.

| Check | Result |
|---|---|
| Upgrade | The ClusterRole and its binding were deleted. The host can list Secrets in `geass-customers`, and not in `kube-system` or across the cluster |
| `geass-auth` after the upgrade | Plain HTTP got an empty reply. HTTPS without the certificate failed. The console and the customer's operator use HTTPS |
| Customer's operator | Restarted with the new settings and the `geass.dev/auth-settings` annotation |
| API key made on `v0.96.1` | Still worked after the upgrade. A made-up key got 401. A new key worked |
| Two-factor sign-in | Turned on with the code of a standard TOTP. The password alone set no session. A wrong code got 401. The right code signed in, and the dashboard took that session as admin |
| Passkey options | The relying party is the console's host |
| Organization deletion | A wrong ID, a wrong name, and a request without `Origin` were refused. The delete removed the control plane, its pods and Secrets, and in `geass-auth` the organization, members, OAuth clients, resource, and keys. The person's account stayed. The uninstall command removed K3s from the customer server |
| Release rehearsal | The manual run of the release workflow built every file for amd64 and arm64, made the draft release, and deleted it |

The test found three problems:

- The release rehearsal failed: the arm64 `geass-auth` image ran `npm ci` in an arm64 container on an amd64 runner. npm now runs on the build platform, because the packages are JavaScript only.
- `v0.97.0`: the host's cache watched every kind in all three namespaces. The Roles refuse most of those watches, so the cache never synced, and the host stopped reconciling. The customer's operator kept the old release. `v0.97.1` watches each kind only where the Roles allow it.
- The dashboard's TLS Secret stayed after the deletion, because cert-manager does not delete it. The console now deletes every Secret whose name starts with the control plane's name.

Not checked live: a real passkey ceremony, which needs an authenticator, and the third fix, which only the unit test covers.

## Limits on each control plane (2026-12-23)

Customers share the management server. A customer is root on their own servers, and can become an admin of their own control plane. So treat each control plane as untrusted.

**CPU and memory.** A K3s server requests 100m CPU and 512 MiB, and is limited to 1 CPU and 1536 MiB. `GOMEMLIMIT` is 90% of the memory limit. `spec.resources` of the GeassControlPlane replaces all these values. The Litestream container is limited to 500m CPU and 512 MiB.

**Disk.** Customers' datastores are on a disk of their own. The installer makes the image file `/var/lib/geass/customers.xfs` with half of the free space of the management server, and mounts it at `/var/lib/geass/customers`. The storage class `geass-customers` makes one folder for each volume, with an XFS project quota of the volume's size (2 GiB by default). So a customer can fill neither the disk of the management server nor the volume of another customer. The quotas can add up to more than the disk. A control plane whose volume is full refuses changes, but still answers reads. Logs and files outside the volume are limited to 1 GiB.

To raise the limit of one customer, run these commands on the management server:

```bash
folder=$(ls -d /var/lib/geass/customers/*_geass-customers_data-<control plane>-0)
sudo xfs_quota -x -c "limit -p bhard=4g $(stat -c %i "$folder")" /var/lib/geass/customers
```

An update makes the disk on a management server that has none. Control planes that exist keep their old volume, which has no limit. When the disk is not mounted, control planes wait for it. They do not start empty.

**Network.** Each control plane has a NetworkPolicy with its name.

| Direction | Allowed |
|---|---|
| Out | DNS in `kube-system`, its own API, and port 443 on public addresses |
| Out, with `spec.datastore` or a bucket that is not on AWS | Also the port of that datastore or bucket, on every address except `169.254.0.0/16` |
| In, with `apiHost` | Port 6443, from Traefik, the customer's own operator, and the control plane host |
| In, without `apiHost` | Port 6443, from every address |

A private S3 interface endpoint is not allowed. Use the public endpoint or a gateway endpoint of AWS.

The update to a release with these limits restarts each customer's K3s server one time.

A local test ran K3s v1.35.5 in Docker as the management cluster, with one customer control plane without `apiHost` and one joined server. The pod specification and the policies came from the operator's code.

| Check | Unrestricted pod | Customer's K3s server |
|---|---|---|
| Internal service, management API, and kubelet | Open | Blocked |
| Port 80 on the internet | Open | Blocked |
| DNS and port 443 on the internet | Open | Open |

- The server joined, and its kubelet answered through the tunnel.
- With the `apiHost` policy, pods with the labels of Traefik, the customer's operator, and the host got in. Another customer's operator and an unlabeled pod did not.
- A 40-second flood of large ConfigMaps and lists peaked at 1,358 MiB. The kernel killed nothing, the CPU was throttled, and the management API answered in 1 to 3 seconds.

The disk test used K3s in Docker, the installer's script, and two control planes with volumes of 300 MiB:

- When customer A's volume was full, A's writes failed with `database or disk is full`, and A's reads worked. Customer B and the management cluster could still write.
- After the limit was raised, A's writes worked with no restart. Deleting B removed its folder.

A later test on EC2 restarted a management server. The disk was mounted again with its quotas. See [moving-the-management-server.md](moving-the-management-server.md).

The alert test used K3s in Docker and two volumes with a limit of 300 MiB. The reporter sent 280 MiB and 30 MiB, which was the data in them, and used 22 MiB of memory. The condition of `GeassFleetCustomerDiskAlmostFull` was true only for the first volume. The rules also passed in `vmalert-tool` with simulated time. The test did not send a message to Slack.

What is left:

- A control plane from before the disk limit has no alert, because its volume has no limit.
- The customer's operator has no network policy for outgoing connections.
- The test did not cover a real management server, Traefik, a bucket, or a shared PostgreSQL.

## Network between the servers (2026-12-24)

Each organization has one private network. The console sets `spec.serverNetwork: WireGuard` on each new
GeassControlPlane. The K3s server then runs with `--flannel-backend=wireguard-native --flannel-external-ip`, and the join
command gives the server `--node-external-ip` with the address that its request came from. The control plane does not
join this network. It reaches the servers through the agent tunnels.

Flannel gives each server one address for all other servers. That does not work for two servers behind one router, because
they have the same public address. The DaemonSet `geass-network` (`pkg/servernet`, in the image of the secrets agent)
changes the endpoint of a peer that does not answer:

1. The private address first, when the two servers are likely at one site. They are when they have the same public
   address, or private addresses in one /20.
2. The public address.
3. The endpoints that other servers use for the peer. These come from the ConfigMap `geass-server-network`, where each
   agent writes a report.
4. The private address, for all other servers.

A wrong address is safe, because WireGuard accepts a peer by its key. The dashboard reads the same reports to name the
servers that cannot reach each other.

The join command runs K3s with `--with-node-id`, because K3s refuses a second server with a name that is taken. A server that
joined without an ID keeps its name, because its volumes are bound to the name.

An existing control plane keeps the VXLAN network. To change it, set the field and join each server again.

### Test

`hack/server-network-test.sh` runs the agent's logic on real WireGuard interfaces in one container. It has a cloud server,
two servers behind an office router, and one behind a clinic router that changes the source port. The clinic server has
the private address of an office server.

| Check | Result |
|---|---|
| Office server to the other office server, without the agent | No connection |
| Office server to the clinic server, without the agent | No connection |
| Servers behind one router, with the agent | Connected in 3 s, on their private addresses |
| Office server to the clinic server, with the agent | Connected in 33 s |

### Test on real servers (2026-12-24)

`make test-server-network-aws` joins five EC2 machines to one organization with the console's command. Two are in separate
VPCs with public addresses, as two clouds. Two are behind an office router. One is behind a clinic router that changes the
source port, and has the private address of an office server. All AWS resources were deleted after the test.

| Check | Result |
|---|---|
| Pods on each server reach pods on each other server (20 directions) | All connected, 52 s after the test pods started |
| The two office servers | They use their private addresses |
| Download of 20 MB between servers | 811 to 1,258 Mbit/s |
| A marked request between the clouds | Readable in the tunnel, and not in what leaves the server |
| Service names, logs, terminals, and metrics on each server | They work |
| Restart of an office server | All directions work 28 s after its pod runs again |
| UDP blocked between the two clouds | The dashboard names the two servers |
| UDP open again | Connected in 9 s. The warning went away in 17 s |
| Memory of the agent | 9 MB on each server |

The test found two problems. Both are fixed:

| Problem | Fix |
|---|---|
| Flannel took the packet size of AWS's network, 9001 bytes. The packets were cut in pieces on the way, and the office got 1.3 MB/s | The agent limits the MTU of `flannel-wg` to 1380 |
| K3s found kubelets by public address, which the office servers share. Logs, terminals, and metrics of one server came from the other | The API server finds kubelets by name |

The second fix ran on the control plane as a change by hand. A unit test checks that the operator makes the same setting.

The test did not check these items:

- Two different cloud providers. The account can use one region only.
- Real routers of offices and mobile networks. Two routers that each use a new port for each destination cannot connect
  without a forwarded port.
- The test script from start to end in one run. It ran in parts, with corrections between them.

## Next steps

1. Check sign-up mail through ZeptoMail with a real SMTP token.
2. Register a real GitHub App through the manifest flow, and check a push from GitHub. The EC2 tests used manual credentials and signed pings.
3. Each organization address has its own Let's Encrypt certificate, and Let's Encrypt allows 50 new certificates for each registered domain in a week. Plan for that limit before launch.

## One app at `console.<domain>` (2026-12-20)

Customers open one host. The console is the front door for the dashboard of each organization.

| Part | What it does |
|---|---|
| Console (`internal/console`) | Finds the person and the active organization, then the control plane `c-<sha256(orgId)[:10]>`. It forwards `/api/`, `/ws/`, `/hooks/`, and the GitHub callbacks to the Service `<cp>-dashboard`. It serves `dashboard-ui` for every other GET. |
| Front door token (`pkg/frontdoor`) | The console signs the person, the organization, and the role in the header `X-Geass-Front-Door`. The token lives for 1 minute. The key is `HMAC(internal token, "front-door:"+orgId)`, so each organization has its own key. |
| Customer's dashboard | Reads the key from `GEASS_FRONT_DOOR_KEY` in the Secret `<cp>-geass-auth`. It refuses a token for another organization. Owner and admin become admin, and anything else becomes viewer. |
| `dashboard-ui` | Reads `/console/me`. With no server, it shows **Add your first server**. The organization menu, the **People** page, and **Sign out** use Better Auth's organization plugin through `/auth/`. |

How the console finds the caller:

- A browser sends the session cookie. The console asks `geass-auth` for the session and the active member, and keeps the answer for 15 seconds. A change through `/auth/` clears it.
- The command line sends a Better Auth access token. The console reads `userinfo`, then the role from `/internal/members/role`. `X-Geass-Organization` picks the organization.
- An API key or a deploy hook goes to the organization that owns the key. The dashboard checks the key itself.

The console removes cookies, `X-Geass-Organization`, and any front door header that the caller sends.

Organization addresses: when the first server joins, the console asks `geass-auth` for the organization's slug and stores `<slug>.<domain>` in the annotation `geass.dev/organization-host` of the control plane. A reserved, empty, or taken label gets six characters of the control plane's hash. The address does not change when the slug changes, so the GitHub App's webhook URL stays valid. The console writes it to `GEASS_WEBHOOK_URL` in `<cp>-geass-auth`. The dashboard's GitHub App manifest sends webhooks there, and people to the console. The Ingress `org-<cp>` serves only `POST /webhooks/github` on that host, with its own Let's Encrypt certificate. The console sends it to the organization's dashboard without cookies, an `Authorization` header, or a front door token, and the dashboard checks GitHub's signature.

There are no redirects from old dashboard hosts and no migration of control planes made before the console.


### EC2 test

The test used one t3.large management server, one t3.small customer server, and the installer `v0.98.0`, built on a temporary c7i.xlarge. It used no email and no bucket. All AWS resources were deleted after the test.

| Check | Result |
|---|---|
| `geass install --management` | Done in 170 s. `geass-auth` was ready after 295 s |
| Console signed out | 303 to `/auth/sign-in?next=/` |
| Sign-up and organization | `/console/me` showed `owner`, `cluster: none`. The page and its assets answered 200 |
| API before a server | 409, "the organization has no running cluster" |
| Join | 74 s from **Show the command** to `cluster: ready` |
| API through the console with the session | `/api/v1/me` gave admin. The server list showed the customer's server |
| API key (`gsw_`) and the command line | `geass whoami`, a new project, and `geass apps create web --image nginx:alpine --deploy`. The app was ready |
| Event stream and log stream | Both sent data through the console |
| Terminal | The WebSocket upgrade answered 101, and the shell sent data |
| A second person, invited with the link | Member: read 200, project 403, join command 403 |
| Switch organization | Their own empty organization, then back to the shared cluster |
| A forged `X-Geass-Front-Door` header | Ignored |
| Role change to admin | Applied after 15 s |
| Removal | Refused after 4 s. Setting the old organization again was refused by `geass-auth` |
| `geass login --url https://console.<domain> --org <id>` | Device approval, then `whoami`, `apps list`, and `nodes list` |
| Objects on the management server | No dashboard Ingress, no `<cp>-dashboard-oidc`, `GEASS_FRONT_DOOR_KEY` in `<cp>-geass-auth`, 0 errors in the host's log |

Listing your own invitations needs a verified email in Better Auth, also without email. The invitation link from **Copy link** works without it.

### Second EC2 test: organization addresses and GitHub webhooks

The test used one t3.large management server, two t3.small customer servers, and the installers `v0.98.0` and `v0.98.1`. Two people each made an organization: "Acme Labs" with the slug `acme-labs`, and "Console Club" with the reserved slug `console`. All AWS resources were deleted after the test.

| Check | Result |
|---|---|
| Organization addresses | `acme-labs.<domain>` and `console-b4d053.<domain>`. The reserved slug got six characters of the hash |
| Certificates | A Let's Encrypt certificate for each address, issued within 81 s of the join |
| Ingresses | `org-<cp>` with only `/webhooks/github`, path type `Exact` |
| GitHub drawer and manifest | Webhook URL and app URL on the organization address. Redirect and callback on the console. App name of 34 characters |
| Signed ping on each address | 200 from that organization's dashboard |
| Unsigned ping, or signed with the other organization's secret | 401 |
| Any other path on an organization address, and `POST /webhooks/github` on the console | 404 |
| `geass --upgrade` to `v0.98.1` | 46 s. Both customers' operators moved to `v0.98.1`, and the addresses kept working |
| Console flows on `v0.98.1` | API key and `geass apps create`, event stream, log stream, terminal WebSocket, invitation link, switching between two running clusters, role change, removal, and `geass login --org` |
| Errors in the host's log | 0 |

The test found two problems, fixed in `v0.98.1`:

| Problem | Fix |
|---|---|
| A customer's dashboard refused to register or save a GitHub App: "dashboard URL must be configured first". It accepted its address only after it verified the domain itself, and a dashboard behind the console has no domain of its own | A dashboard with a front door key uses the address that the management server sets |
| The default app name came from the whole host, such as `Geass-acme-labs-16-171-149-15-sslip-io`. GitHub takes at most 34 characters | The default name is cut to 34 characters |

### Merged with organization deletion and two-factor sign-in

The two pieces of work were built at the same time and merged on 2026-12-20. These changes came from the merge:

- **Delete the organization** moved from the `geass-auth` organization page to the **People** page in `dashboard-ui`. The route is now `POST /console/delete-organization`, and it answers errors as `{"error": ...}` like the other console routes. The account menu has **Sign-in security**, which opens `/auth/security`.
- The command line client and its resource are now shared by every organization, so the delete keeps them. It still deletes the per-organization clients and resources of older releases.
- `tend` already wrote each organization's `<cp>-geass-auth` Secret, so the separate refresh loop was removed. `tend` now skips a control plane that is being deleted, so it does not make that Secret again after the delete.
- When an organization's webhook Ingress is deleted, the console also deletes its certificate Secret `org-<cp>-tls`, which cert-manager keeps. The host's Role in its own namespace can now delete Secrets for this.
- Both pieces of work restarted the customer's operator when its settings changed. The merge keeps one: the annotation `geass.dev/auth-settings` and the watch on `*-geass-auth` Secrets.
- The front door forwards to dashboards with the default transport. Only calls to `geass-auth` use the pinned certificate.

### EC2 test after the merge

The test used one t3.large management server, one t3.small customer server, and the installers `v0.99.0` and `v0.99.1`, built on a temporary c7i.xlarge. Email went to Mailpit in the management cluster. All AWS resources were deleted after the test.

| Check | Result |
|---|---|
| `geass install --management` | Done in 142 s. `geass-auth` was ready after 274 s. Three Roles, no ClusterRole, and 0 `forbidden` errors |
| Sign-up | Sign-in refused until the email was confirmed. The confirmation link from Mailpit worked |
| Organization, before a server | `/console/me` showed `owner` and `cluster: none`. The API answered 409 |
| App bundle | Served by the console, with **Delete the organization** and **Sign-in security** |
| Two-factor sign-in | Turned on with a TOTP code. With the password only, the console answered 401. A wrong code got 401, and the right code gave a session that the console accepted |
| Passkey options | The relying party is the console's host |
| Join | 78 s from **Show the command** to `cluster: ready` |
| API through the console | `/api/v1/me` gave admin. The server list showed the customer's server |
| API key and command line | A `gsw_` key from the console. `geass whoami`, then `geass apps create web --image nginx:alpine --deploy`. The app was ready after 10 s, with its pod on the customer's server. `geass logs` streamed through the console |
| Management server objects | `<cp>-geass-auth` had `GEASS_AUTH_CA`, `GEASS_FRONT_DOOR_KEY`, and `GEASS_WEBHOOK_URL`. The operator had one annotation, `geass.dev/auth-settings`. The webhook Ingress `org-<cp>` and its certificate existed |
| A second person, invited | Member: viewer in the dashboard, read 200, project 403, join command 403, delete 403. Made admin: admin after 17 s, delete still 403 |
| `geass login --org` | Device approval, then `whoami`, `apps list`, and `nodes list` |
| Organization deletion | Without `Origin` 403, wrong name 400, another organization 403, Better Auth's own route 404. The delete removed the control plane and its Secrets, and in `geass-auth` the organization, members, and keys. The shared command line client and resource stayed. The old API key got 401. The uninstall command removed K3s from the customer's server |
| `geass --upgrade` to `v0.99.1` | The host removed the webhook Ingress and certificate left by the first delete, with 0 `forbidden` errors |
| A second organization on `v0.99.1` | Joined in 61 s. After the delete, `/console/me` showed no organization at once. The webhook Ingress, its certificate, the control plane, and its Secrets were gone within one minute. 0 errors in the host's log |

The test found two problems, fixed in `v0.99.1`:

| Problem | Fix |
|---|---|
| The host could not delete an organization's webhook Ingress. The Role in its own namespace did not allow `delete` on Ingresses, which the old ClusterRole had. The error stopped the console's whole `tend` pass, so the certificate also stayed | The Role allows `delete` on Ingresses. The RBAC test now also checks what the console writes |
| For up to 15 s after the delete, `/console/me` still showed the deleted organization and its cluster, from the console's cache | The delete clears the cached answer for that session |

The host logged one error at start: it sent metrics before VictoriaMetrics was ready.


## Create the first server in the customer's AWS account (2026-12-20)

Decided: a role that the customer makes with a CloudFormation stack, and one server. Geass never holds a customer's key.

- **The broker is `geass-auth`.** It holds Geass's own AWS key (`AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY`) and signs STS calls itself in `auth/src/aws.js`, without the AWS SDK. The external ID is `HMAC(INTERNAL_TOKEN, "aws-external-id:"+orgId)`, so it needs no table, and a caller can never give one.
- **Routes.** `GET /auth/aws/setup` gives an owner or admin Geass's account, the external ID, and the CloudFormation quick-create link. `POST /auth/aws/check` tries the role before the cluster starts. `GET /auth/aws/geass-role.yaml` is the template. `POST /internal/aws/assume-role` gives a customer's operator one hour of credentials for its own organization: `keyCaller` ties the credential to the organization, so an operator cannot use another organization's external ID.
- **The quick-create link needs the template in S3** (`AWS_TEMPLATE_URL`). CloudFormation reads it as the customer, so the object must be readable by anyone. Without it, the console offers the template as a download and shows the account and the external ID.
- **The driver.** An AWS connection with `roleArn` and no key builds its provider with `compute.Options.AssumeRole`. The provider asks for credentials on its first call and renews them 10 minutes before they end. `controller.AssumeRoleFromEnv` calls geass-auth with the `GEASS_AUTH_*` settings that the console gives each operator, so only a hosted operator can use a role.
- **The order.** The console's `POST /console/cluster` starts the control plane before any server exists. The dashboard keeps the choice in `sessionStorage`, and when the cluster is ready it makes the connection `aws` (with `purposes=Compute`, because a plain `aws` connection is for buckets) and the server through the organization's own API. It tries again for 3 minutes while the operator starts.
- **Geass's own IAM user** needs only `sts:AssumeRole` on `arn:aws:iam::*:role/geass-*`. The stack is named `geass`, so CloudFormation names the role `geass-GeassRole-…`.
- **Local Zones (2026-12-21).** The EC2 setting `zone` places a machine in an Availability Zone or a Local Zone (`pkg/compute/aws/zone.go`): Geass turns on the zone group, finds or makes a tagged `/20` subnet there in the default VPC, and uses `gp2` in a Local Zone. The console offers Lagos (`af-south-1-los-1a`), with the sizes that the AWS price list shows for it. geass-auth calls STS at `sts.us-east-1.amazonaws.com`, because credentials from the global endpoint do not work in a region that an account turns on, such as `af-south-1`. Not verified on AWS: the goke account does not have `af-south-1` turned on, so the facts about Lagos come from the AWS price list.
- **Turning on the Region (2026-12-21).** `POST /auth/aws/check` takes the Region. For an opt-in Region it reads `account:GetRegionOptStatus` with the customer's role and calls `account:EnableRegion` if the Region is off, then answers `region: "enabling"` until AWS reports it on. The console polls every 15 s while it starts the cluster. The role template allows both calls only with `account:TargetRegion` `af-south-1`. A refusal (an old stack, or an organization policy) answers 400 with a link to AWS Regions. Checked on AWS: the signed Account call reaches AWS and a refusal parses as `AccessDeniedException` (the goke organization refuses the call itself, so turning a Region on is not verified).

## Audit records (2026-12-24)

The audit log says who changed what in an organization. The table `geass_audit` in the PostgreSQL of `geass-auth` holds it.

| Choice | Reason |
| --- | --- |
| PostgreSQL of `geass-auth` | It is durable, it has backups, and all replicas use it. Customers and their servers cannot reach it. Each operator already has a credential there for its own organization. Kubernetes objects would fill the memory of a small control plane, and a metrics store is not for records. |
| One middleware (`withAudit` in `internal/dashboard/audit.go`) | Every request passes it, so a new route is recorded without a call in its handler. `auditRoutes` only gives the action its name. Tests read the dispatchers in the code, and fail for a route without a name. |
| Names, never values | The middleware keeps the names of the form fields, and only names that Geass knows. It reads the value of a field only when the value names a resource, such as `name`. |
| 90 days, and 50,000 records for each organization | 100,000 test records used 53 MB with the indexes. So 200 full organizations use about 5.5 GB of the 10 GiB volume. |

The dashboard and the console send records in the background (`pkg/audit`), in batches, and send again until `geass-auth` takes them. Each record has an ID, so a record that is sent twice is stored one time. These rules limit the loss of records:

- A process holds at most 5,000 records. A record above that limit goes to the log of the process, and counts in `geass_audit_records_lost_total`.
- The next record that is stored after a loss is `audit.records-lost`, with the count.
- When a process stops, it waits up to 5 seconds to send its records. It writes the rest to its log.
- When a process is killed, the records in its memory are lost without a trace. While `geass-auth` answers, that is less than one second of records.

Triggers refuse every change of a record, and refuse a deletion that the pruning of `geass-auth` did not make. They stop mistakes. They do not stop a person who owns the database.

`geass-auth` records sign-ins and changes to people itself (`auth/src/audit.js`). If it cannot store one of these records, it writes the record to its log, and no alert fires. It does not record a wrong authenticator code, a failed Google or GitHub sign-in, or a request that the rate limit stops.

A request has no ID in Geass, so a record has none either.

Update `geass-auth` before the operators and the console. An older `geass-auth` has no audit routes, so records wait in memory until it is updated.
