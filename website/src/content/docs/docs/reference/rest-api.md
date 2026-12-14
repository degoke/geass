---
title: "REST API"
description: "The Geass HTTP API at /api/v1: authentication, errors, every route, the OpenAPI document, and curl examples for scripts and CI."
---

The operator serves an HTTP API next to the dashboard, at `/api/v1`. The API is for scripts, CI, the
[`geass` command line](/docs/guides/command-line/), and the [MCP server](/docs/guides/mcp-server/). It takes JSON, it
gives every error in one shape, and an OpenAPI document describes it.

To call the API, use a workspace or project [API token](/docs/guides/users-and-tokens/), or a signed-in session.

:::note
`/api/v1` is the version of the API. The resources that it returns inside `spec` and `status` are the `v1alpha1` custom
resources, so those fields can still change between releases.
:::

## Routes outside `/api/v1`

The dashboard has its own routes under `/api`, outside `/api/v1`. These routes are internal to the dashboard. They can
change in any release, and they are not for scripts. Use only the operations of `/api/v1`.

## Conventions

**Base URL.** The address of the dashboard, for example `https://geass.example.com`. The operator itself speaks plain
HTTP on port 8085. Put TLS in front of it. See [Security](/docs/operations/security/).

**Authentication.** Send `Authorization: Bearer <token>` with a workspace token (`gsw_...`) or a project token
(`gsp_...`). The session cookie of the dashboard also works. The cookie is `__Host-geass_session`, or
`geass_session` over plain http on this machine. If a request with a Bearer header fails, Geass never falls back to a
cookie. A program that cannot ask a person for a password signs in with a [device code](#sign-in-from-a-program).

**Cookie writes need an origin.** A write that uses a session cookie must have an `Origin` or `Referer` header. The
host in that header must be the host of the dashboard. Browsers add this header. With `curl`, add `-H "Origin: https://geass.example.com"`.
Requests with a Bearer token do not need the header.

**Names and IDs.** All resources are in the namespace `geass-system`, and the API identifies a resource by its
`metadata.name`. For a project, that name is an ID, for example `proj-1a2b3c4d`. The readable name of a project is
`spec.displayName`. For services, databases, and buckets, the dashboard generates a name like `morning-beach`. You can
keep a display label in the annotation `geass.dev/display-name`. See
[Resources overview](/docs/reference/resources/overview/).

**Draft and deploy.** When you create a service, database, or bucket, Geass saves a draft. When you edit a running
resource, Geass saves a pending change. Geass applies nothing until a deploy call, except the settings that Geass treats
as live:

- The replica count, autoscaling, and sleep-when-idle settings of a service.
- The host and TLS settings of a service.
- The metrics scraping and rollout flags of a service.
- The backup settings of a database.
- `source.git.watchPatterns`. A push reads it immediately.

The schedules of a function are not live. They start with the next deploy. See
[Projects and environments](/docs/guides/projects-and-environments/).

**Who can call what.** There are four kinds of caller:

| Caller | Can |
| --- | --- |
| `admin` (a user, or a workspace token) | Everything, except that only a signed-in admin's session, not a token, can manage tokens and approve device codes |
| `observer` (a workspace token) | Read everything a viewer can, and also logs, pods, deploy logs, variable names, and the other reads marked **Observer** below. Cannot change anything |
| `viewer` (a user, or a workspace token) | Read the redacted overview. Cannot read logs, variables, or other sensitive reads, and cannot change anything |
| Project token | The routes in [Project tokens on /api/v1](#project-tokens-on-apiv1), for services in its own environment |

When [organizations](/docs/guides/organizations-and-workspaces/) are on, each caller also works in one place, and
everything above applies to what is in that place. A caller that belongs to an organization sees and changes only the
projects of that organization, and what belongs to them. Such a caller is a person who signed in to the organization,
or a token that the administrator of the organization made. For such a caller:

- A resource of another organization gets a `404` answer, as if it does not exist.
- A route of the platform (for example settings, nodes, and users) gets `403`.

Platform administrators and install-wide tokens act for the platform and see everything. `GET /api/v1/me` says where
the caller works (`org`, `orgName`, `workspace`, `workspaceName`, or `platformAdmin`).

Some tables have an **Access** column. In that column:

- **Admin** means admins only, including admin workspace tokens.
- **Observer** means observers and admins.
- **Viewer** means any signed-in caller: viewers, observers, and admins.
- A trailing "project token" means that a project token can also call the route.

Tables without the column are admin writes. [Users and API tokens](/docs/guides/users-and-tokens/#roles) lists what
each role can see.

## Errors

On `/api/v1`, every error is a JSON object with a message and a code that a program can switch on. This shape applies
whichever layer produced the error:

```json title="Error response from /api/v1"
{ "error": "confirmation did not match the resource name", "code": "invalid_request" }
```

| Status | `code` | Meaning |
| --- | --- | --- |
| `400` | `invalid_request` | The request is invalid, a rule refused it, or the cluster lacks capacity. `error` says why. A body that is not a JSON object, or a verb with no mapping (`there is no PUT /api/v1/nodes/...`), also gets this code |
| `401` | `unauthenticated` | No valid session or token: `authentication required` or `invalid or expired API token` |
| `403` | `forbidden` | The role or token scope of the caller does not allow it: `viewer role cannot access this`, `this token cannot access that endpoint`, or a token limited to another project |
| `404` | `not_found` | The resource, or the route, does not exist. A project token gets `app not found` for services that it cannot see |
| `405` | `method_not_allowed` | The path does not take that method |
| `413` | `too_large` | The body is larger than 2 MiB |
| `429` | `rate_limited` | Too many sign-in requests. See [Sign in from a program](#sign-in-from-a-program) |
| `500`, `502` | `internal_error` | Geass could not read or write the cluster: `could not complete the request` or `could not load the resources` |

A rule that fails a write returns `400` with its plain-language message. For example:
`a project must retain at least one environment` or
`variable name must use uppercase letters, numbers, and underscores`. The device-code endpoints answer with their own
codes (`authorization_pending`, `slow_down`, `access_denied`, `expired_token`) in the same `code` field.

## Stability

Only the operations in `GET /api/v1/openapi.json` are the versioned API. Build scripts, CI, and tools on them.

`/api/v1` also passes other `GET` and `POST` paths to the dashboard route of the same name. Such a path is not part of
the versioned API. It can change or go away in any release.

## Quick start

```bash title="Check your token"
export GEASS=https://geass.example.com
export GEASS_TOKEN=gsw_1a2b3c4d_0123456789abcdef0123456789abcdef01234567
curl -fsS -H "Authorization: Bearer $GEASS_TOKEN" $GEASS/api/v1/me
```

```json title="Output"
{
  "username": "token:ci",
  "role": "observer",
  "canMutate": false,
  "canReadSensitive": true,
  "authentication": "token",
  "scope": "workspace",
  "expiresAt": "2027-01-10T09:00:00Z"
}
```

```bash title="List the services in an environment"
curl -fsS -H "Authorization: Bearer $GEASS_TOKEN" \
  "$GEASS/api/v1/apps?project=proj-1a2b3c4d&environment=production" \
  | jq -r '.items[] | [.name, .state, (.url // "-")] | @tsv'
```

```text title="Output"
storefront	ready	https://shop.example.com/
```

## The versioned API

### Requests

Send `Authorization: Bearer <token>`. For a write, also send a JSON object as the body, with
`Content-Type: application/json`. The verbs have their usual meanings:

| Verb | Use |
| --- | --- |
| `GET` | Read |
| `POST` on a collection (`/apps`, `/databases`, `/projects`, ...) | Create (saved as a draft where the resource has drafts) |
| `POST` on an action (`/apps/{name}/deploy`) | Do something |
| `PATCH` (or `PUT`) on `/apps/{name}`, `/databases/{name}`, `/object-stores/{name}`, `/projects/{name}` | Change settings |
| `DELETE` on `/apps/{name}` and the other collections | Delete. To confirm, add `?confirmName=<the name>` (or a body field) |

Geass turns the body into form fields before the handler sees it, so these rules apply:

- A string or a number is the value of the field. `true` is a checked box, so `"deploy": true` means deploy.
- `false` and `null` leave the field out, which keeps its value. To turn a switch off, send the string that the handler
  expects, for example `"scaleToZero": "off"`.
- A list repeats the field (`"environments": ["production", "staging"]`).
- An object nested in a field travels as its JSON text. Geass refuses a list of lists.
- Query-string parameters also become fields. A `DELETE` uses this rule to carry `confirmName`. A field in the body
  wins over the same field in the query string.
- The body must be a JSON object, at most 2 MiB. A form-encoded body is also accepted.

### The OpenAPI document

`GET /api/v1/openapi.json` returns the API as an OpenAPI 3.0.3 document. Geass generates the document from the list
`v1Operations` in `internal/dashboard/api_v1_spec.go`. So what the document describes and what the API serves stay
together. A test checks that the API answers every listed operation, and that no operation is listed twice.

```bash title="List the paths, and who may call one"
curl -fsS -H "Authorization: Bearer $GEASS_TOKEN" $GEASS/api/v1/openapi.json | jq -r '.paths | keys[]'
curl -fsS -H "Authorization: Bearer $GEASS_TOKEN" $GEASS/api/v1/openapi.json | jq '.paths["/apps/{name}/scale"].post["x-access"]'
```

- `servers` is `/api/v1`, so every path in the document is relative to it. The security scheme is a Bearer token. The
  two public operations (`/auth/device` and `/auth/token`) are marked as needing none.
- Each operation has a `summary`, a tag, an `operationId` built from the method and path (`getAppsNameStatus`), and its
  path parameters. A write also has a JSON request body that lists its fields, with the required fields marked.
- `x-access` says who can call the operation: `public`, `viewer` (anyone signed in), `observer`, `project` (a project
  token for its own environment can also call it), or `admin`. For a few rows, that label is not the whole story. The
  route table below is more exact for those rows.
- The document describes only the success, `400`, `401`, `403`, and `404` responses. The `4xx` entries say only that
  the body is `{"error": "...", "code": "..."}`. The **Returns** column below fills that gap.
- A project token cannot fetch the document.

### Route table

**Who** uses the terms from [Conventions](#conventions). In the **Who** column, "project token" after a comma means
that a project token can also call the row. "not a project token" means that a project token cannot call the row. A write answers `{"ok": true}` unless the **Returns** column says otherwise. Fields marked
`*` are required. [Service settings](#service-settings) and [Database settings](#database-settings) list more fields
that a write accepts.

#### The service itself

| Method and path | Who | Body | Returns |
| --- | --- | --- | --- |
| `GET /version` | Any, project token | none | `{"api": "v1", "name": "geass", "release": "v0.3.0"}`. `release` is the Geass release that runs the API, which the command line compares itself with |
| `GET /me` | Any, project token | none | `username`, `role`, `canMutate`, `canReadSensitive`, `authentication` (`session`, `token`, or `oidc` for the identity provider's access token, see [Access tokens as a bearer credential](/docs/guides/external-sign-in/#access-tokens-as-a-bearer-credential)), and for a token `scope`, `expiresAt` and, for a project token, `project` and `environment`. `expiresAt` is also there for an access token |
| `GET /openapi.json` | Any | none | The OpenAPI document |
| `GET /events` | Any | none | A server-sent event stream that says when something changed. See [Events](#events) |
| `GET /usage` | Any | none | What each project reserves and uses. See [Usage](#usage) |
| `GET /settings/addons` | Admin | none | The add-ons that you can turn on and off, in the order `serverless`, `longhorn`, `monitoring`, `logging`: `{"addons":[{"name","title","enabled","state","reason","message","installed","canRetry","canDisable","keptWhenOff", "profile","profiles","retentionDays"}],"retryPending"}`. `state` is `Off`, `Installing`, `Ready`, or `Failed`. See [Add-ons](#add-ons) |
| `POST /settings/addons/{name}/save` | Admin | `enabled` (`true` or `false`), `profile` (`monitoring`: `lite` or `full`), `retentionDays` (`logging`: 1 to 90) | Turns an add-on on or off, or changes its options. A field that you do not send stays as it is. `400` for `longhorn` with `enabled` `false`, because Geass never removes replicated storage |
| `GET /settings/registry` | Admin | none | Where repository builds push when a service names no registry: `{"repository","configured","hasLogin"}`. The login is never returned |
| `POST /settings/registry/save` | Admin | `repository` (required), `username` and `password` (both or neither), `keepExisting` (`true` keeps the saved login) | Sets the platform registry. Send `password` in the body. A `password` in the address gets `400` |
| `POST /settings/registry/clear` | Admin | none | Removes the platform registry and the login that the dashboard saved |
| `POST /settings/addons/{name}/retry` | Admin | none | Asks the operator to start the install of an add-on over. `409` when the add-on is not `Failed` with a reason that a new job can put right, or when another retry waits |

#### Sign-in and tokens

| Method and path | Who | Body | Returns |
| --- | --- | --- | --- |
| `POST /auth/device` | Public | `clientName` (up to 60 characters) | A device code and a user code. See [Sign in from a program](#sign-in-from-a-program) |
| `POST /auth/token` | Public | `deviceCode`* | The token after a person approves the code, or a `400`/`429` with a device-flow `code` |
| `GET /auth/device/{code}` | Admin session | none (`{code}` is the user code, and case and the dash do not matter) | `{"userCode", "clientName", "status", "expiresIn"}`, what the approval page shows |
| `POST /auth/device/approve` | Admin session | `userCode`* (case and the dash do not matter), `role` (`admin`, `observer`, or `viewer`, default `observer`), `expiresInDays` (0 to 3650, default 30), `deny` (`true` refuses) | `{"ok": true, "item": {...}}` with the new token's record but not the token, or `{"ok": true, "denied": true}` |
| `GET /tokens` | Admin session | `?project=` | `{"items": [token, ...]}`, newest first |
| `POST /tokens` | Admin session | `name`*, `scope`* (`workspace`, `project` or `service`, a deploy hook), `role` (`admin`, `observer`, or `viewer`, workspace only, default `viewer`), `project` and `environment` (project and service), `app` (service only: the service the hook deploys), `expiresInDays` (0 to 3650, and 0 or none means never) | `{"ok": true, "token": "gsw_...", "item": {...}}`. Geass shows the token one time only. A hook's token starts with `gsh_`. You put it in a [hook URL](/docs/guides/users-and-tokens/#deploy-hooks), and a service has one (`400` otherwise) |
| `DELETE /tokens/{id}` | Admin session | none | `{"ok": true}`. `404` `token was not found` |
| `GET /users` | Install-wide admin | none | `{"items": [{"username", "role", "current"}, ...], "identityProvider"}`. Never a password or a hash. `current` marks the caller |
| `POST /users` | Install-wide admin | `username`* (letters, digits, and `. _ @ + -`, up to 64 characters), `role` (`admin` or `viewer`, default `viewer`), `password` (12 to 72 characters) | `{"ok": true, "username", "role"}`. When you send no password, Geass makes one and adds `"password"` to the answer. Geass shows it one time. `409` for a name in use, in any letter case |
| `POST /users/{name}/role` | Install-wide admin | `role`* (`admin` or `viewer`) | `{"ok": true}`. `409` `this is the last admin` for the last admin. `404` `user was not found` |
| `POST /users/{name}/password` | Install-wide admin | `password` (12 to 72 characters) | `{"ok": true}`, with a made-up `"password"` when you send none. Geass signs the user out |
| `DELETE /users/{name}` | Install-wide admin | none | `{"ok": true}`. Geass signs the user out. `409` for the last admin |
| `POST /users/sign-out-all` | Install-wide admin | none | `{"ok": true}`. Geass ends every session, the session of the caller included. Tokens keep working. `400` when `GEASS_DASHBOARD_SESSION_KEY` sets the key |

An install-wide admin is a signed-in admin, or an admin workspace token that no organization owns. A token of an
organization or of a project cannot call the `/users` routes, and a viewer cannot read them. A token manages viewers
only. It cannot make an admin, make a viewer an admin, or set the password of an admin, and Geass answers `403`
`a token can manage viewers only`. Geass does not accept a password in the query string.

#### Projects

| Method and path | Who | Body | Returns |
| --- | --- | --- | --- |
| `GET /projects` | Any | none | `{"items": [summary, ...]}`. See [Resource summaries](#resource-summaries) |
| `POST /projects` | Admin | `region` | `201` `{"project": "proj-1a2b3c4d"}`. The project is isolated from other projects and kept away from the cluster's machines, as [Network isolation](/docs/guides/network-isolation/) describes |
| `GET /projects/{name}` | Any | none | `{"resource", "spec", "status"}` |
| `PATCH /projects/{name}` | Admin | `displayName`, `environments` (list), `region` | `{"ok": true}` |
| `DELETE /projects/{name}` | Admin | `confirmName`* (the display name) | `{"ok": true}` |
| `POST /projects/{name}/deploy` | Admin | `environment`* | `{"ok": true, "deployed": 2}` |
| `POST /projects/{name}/environments` | Admin | `environment`* | `{"ok": true}`. An environment that exists is a `400` |
| `POST /projects/{name}/export` | Admin, not a project token | `?summary=true` for the manifest alone | The project's bundle, `application/gzip` (`Content-Disposition: attachment`), or with `summary` the manifest as JSON: what is to be entered again and what a bundle does not carry. It only reads. See [Moving a project to another cluster](/docs/guides/moving-a-project/) |
| `POST /projects/import` | Admin, not a project token | The bundle as the raw body (`Content-Type: application/gzip`) with `?dryRun=`, `?name=`, `?region=`, `?keepProjectId=` (platform administrators). Or JSON `bundle` (base64), `dryRun`, `name`, `region`, `keepProjectId` | `200` `{"dryRun": true, "ok": ..., "plan": {...}}` for a dry run. `201` `{"project": {"id", "name"}, "created": [...], "warnings", "toReenter", "notMoved", "data", "next"}` for an import, which makes a new project and drafts and no Secret. `409` with the `plan` when a blocker stands in the way. `400` for a bundle that is not valid. `413` over 16 MiB. These two do not go through the JSON-to-form conversion, so they take a body of up to 16 MiB and not 2 MiB |
| `POST /projects/{name}/compliance` | Admin | `requiredTags` (list, up to 8, and an empty list clears them) | `{"ok": true, "requiredTags": ["hipaa"]}` |
| `GET /projects/{name}/compliance` | Any | none | `{"requiredTags", "region", "databases": [{"name", "compliant", "missing"}], "openNodes"}`: where the project falls short of its tags |
| `GET /projects/{name}/network` | Any workspace token | none | `{"isolation", "allowFromProjects", "blockNodeAddresses"}`: who can reach the project's services now |
| `POST /projects/{name}/network` | Admin | `isolation`* (`Project` or `None`), `allowFromProjects` (list, up to 20), `blockNodeAddresses` (`true` or `false`, as JSON booleans or the words, and left as it is when not sent) | `{"ok": true}` |
| `GET /projects/{name}/quota` | Any workspace token | none | `{"environment", "project", "used"}`, each an object of `cpu`, `memory`, `storage` and `pods`. A limit that is not set is left out |
| `POST /projects/{name}/quota` | Admin | Per environment: `cpu`, `memory`, `storage` (amounts above zero, such as `4`, `8Gi`, `50Gi`), `pods` (1 to 100000). For the whole project: `projectCpu`, `projectMemory`, `projectStorage`, `projectPods`. A limit that is not sent keeps its value. A limit sent empty is removed | `{"ok": true}` |
| `POST /projects/{name}/variables/save` | Admin | `name`*, `environment`*, `value`*, `secret` (`true` stores it as a secret) | `{"ok": true}` |
| `GET /projects/{name}/metrics` | Any | `?window=`, `?environment=` | Series. See [Metrics and logs](#metrics-and-logs) |
| `GET /projects/{name}/logs` | Observer | `?environment=`, `service`, `q`, `level`, `since`, `tail`, `previous` | Merged live logs |
| `GET /projects/{name}/logs/stream` | Observer | the same query | The same as server-sent events |
| `GET /projects/{name}/logs/history` | Observer | `?environment=`, `service`, `q`, `level`, `since`, `limit` | Stored history. A project that requires node tags gets `{"available": false, ...}`: its history is not kept |
| `POST /projects/{name}/github/install` | Admin | `environment` | `{"ok": true, "url": "https://github.com/apps/.../installations/new?state=..."}`. Open the URL to install the GitHub App for the project |

#### Services

A service is a `GeassApp`. `{name}` is its resource name.

| Method and path | Who | Body | Returns |
| --- | --- | --- | --- |
| `GET /apps` | Any, project token | `?project=`, `?environment=` | `{"items": [summary, ...]}`. A project token sees only its own environment |
| `POST /apps` | Admin | `project`*, `environment`*, `source` (`image`, `git`, or `function`, an image when left out), `name`, `image`, `repository`, `branch`, `runtime`, `code`, `mode` (`http` or `event`), `functionTriggers` (list), `port`, `cpu` and `memory` (what it reserves), `cpuMax` and `memoryMax` (the most it can use while the server has room, and the same as `cpu` and `memory` when left out), or `cpuRequest`, `cpuLimit`, `memoryRequest` and `memoryLimit` for exact amounts, `draft` (`true`: save a draft), `deploy` (`true`, `on`, `1` or `yes`: deploy it as it is saved, and `draft` is read the same way), and the other fields of [Service settings](#service-settings) | `{"ok": true, "name": "storefront", "kind": "apps"}`. The service is a draft unless `deploy` is true, so call a deploy next. With `deploy` the answer also has `"deployed": true`. `draft` and `deploy` together are a `400` however they are spelled, and a cluster with no room refuses a `deploy` before anything is saved |
| `GET /apps/{name}` | Any, project token | none | `{"resource", "spec", "status"}`. Callers who cannot change things get the redacted spec. Secret values are blank for everyone |
| `PATCH /apps/{name}` | Admin, project token | `image`, `port`, `cpu`, `memory` (what it reserves: one of the dashboard's sizes), `cpuMax`, `memoryMax` (the most it can use, one of the same sizes and not below what is reserved. Sent empty, the same as what is reserved. Left out, a ceiling it already has is kept), `cpuRequest`, `cpuLimit`, `memoryRequest`, `memoryLimit` (exact amounts of any size instead of the four above), `replicas`, `deploy` (`true` deploys straight away), `functionCode`, `functionRuntime`, `functionMode`, `functionTriggers` (list, and an empty string removes them all), `scaleToZero` (`"on"` or `"off"`), `idleSeconds`, `scaleToZeroMax`, and the other fields of [Service settings](#service-settings) | The pending state. See [Service settings](#service-settings) |
| `DELETE /apps/{name}` | Admin | `confirmName`* | `{"ok": true}` |
| `GET /apps/{name}/status` | Any, project token | none | One read of everything a deploy leaves behind. See below |
| `GET /apps/{name}/deployments` | Any, project token | none | `{"items": [{"id", "phase", "image", "commit", "trigger", "actor", "changeTitle", "createdAt", "startedAt", "completedAt"}]}`, newest first. The `id` is what `rollback` takes |
| `GET /apps/{name}/deployments/{id}/logs` | Observer, project token | none | `{"id", "sections": [{"id", "title", "lines"}]}` |
| `POST /apps/{name}/deploy` | Admin, project token | none | `{"ok": true, "pending": [], "deployed": true, ...}` |
| `POST /apps/{name}/scale` | Admin, project token | `replicas`* (0 to 1000) | `{"ok": true}`. Takes effect immediately |
| `POST /apps/{name}/rollback` | Admin, project token | `revision`* (a deployment `id`) | `{"ok": true}`. Functions cannot be rolled back |
| `POST /apps/{name}/build`, `/build/cancel` | Admin, project token | none | `{"ok": true}` |
| `POST /apps/{name}/retry-provision` | Admin, project token | none | `{"ok": true}` |
| `POST /apps/{name}/config/set` | Admin, project token | `key`*, `value`* | `{"ok": true, "config": {...}, "pending": ["variables"]}` |
| `POST /apps/{name}/config/delete` | Admin, project token | `key`* | The same |
| `POST /apps/{name}/secrets/set` | Admin, project token | `key`*, `value`* | `{"ok": true, "secrets": ["STRIPE_API_KEY"], "pending": ["variables"]}`. Never returns values |
| `POST /apps/{name}/secrets/delete` | Admin, project token | `key`* | The same |
| `GET /apps/{name}/variables` | Observer, project token | none | `{"secrets": [names], "sharedVariableRefs", "env": [{"name", "kind"}], "config": {...}}`. Secrets and attached references are names only. The plain `config` comes with its values, because plain configuration is not secret |
| `GET /apps/{name}/logs` | Observer, project token | `?tail=` (1 to 1000, default 200: the newest lines across the service's pods, each of which is read for that many first), `since`, `q`, `level`, `previous` (`true` also reads each pod's run before its last restart) | `{"lines": [{"t", "service", "pod", "container", "line", "level", "previous"}], "services", "truncated", "note"}`: the service's recent log lines, oldest first, one entry each. It is the project's logs narrowed to the service, so the `environment` and `service` query fields are ignored, and `services` holds only this service's name. `level` and `q` look through the `tail` newest lines of each pod |
| `GET /apps/{name}/logs/stream` | Observer, project token | `?level=`, `since`, and the other log query fields | A server-sent event stream of the service's log lines, recent ones first and then new ones, across restarts |
| `GET /apps/{name}/runtime` | Observer, project token | none | `{"pods": [{"name", "phase", "container"}]}` |
| `GET /apps/{name}/metrics` | Any, project token | `?window=` | Series. See [Metrics and logs](#metrics-and-logs) |

`GET /apps/{name}/status` returns what a program needs to wait for a deploy without reading five resources. The answer
has these fields:

- `name`, `project`, and `environment`.
- `state`: `ready`, `pending`, `failed`, `draft`, or `deleting`.
- `message`, `url`, `pendingChanges` (a count), and `ready`.
- `replicas`: `desired`, `ready`, and `available`.
- `sleeping`: present, and true, for a service that sleeps when idle and has no copies running.
- `scaleToZero`: for a service that asked to sleep when idle. It has `idleSeconds` and `maxReplicas`. It also has
  `active` and `message` after the operator has said whether the service does sleep when idle.
- `build`: `name`, `phase`, `failureReason`, `sourceRevision`, `ciState`, `startedAt`, and `completedAt`.
- `lastAttempt`: `id`, `phase`, `startedAt`, `completedAt`, `summary`, and `errors`.

`build` and `lastAttempt` are left out when there is none. Any caller can read the status, including a viewer. So the
failure reason and the source revision of the build are visible here, although the redacted overview keeps them from
viewers.

#### Databases, logical databases and buckets

| Method and path | Who | Body | Returns |
| --- | --- | --- | --- |
| `GET /databases`, `/logical-databases`, `/object-stores` | Any | `?project=`, `?environment=` | `{"items": [summary, ...]}` |
| `GET /databases/{name}`, `/logical-databases/{name}`, `/object-stores/{name}` | Any | none | `{"resource", "spec", "status"}` |
| `POST /databases` | Admin | `project`*, `environment`*, `engine` (`postgres`, `mysql`, `redis`, or `sqlite`, Postgres when left out), `name`, `highAvailability`, and the other fields of [Database settings](#database-settings) | `{"ok": true, "name": "orders-db", "kind": "databases"}` (a draft) |
| `PATCH /databases/{name}` | Admin | `version`, `storageSize`, `cpu`, `memory`, `backups` (`"on"` or `"off"`), `backupRetentionDays`, `clusterSize`, `runOnTags` | `{"ok": true, "applied": "live", "liveChanged": true}` |
| `DELETE /databases/{name}`, `/logical-databases/{name}`, `/object-stores/{name}` | Admin | `confirmName`* | `{"ok": true}` |
| `POST /databases/{name}/deploy` | Admin | none | `{"ok": true}` |
| `GET /databases/{name}/connection` | Admin (a workspace admin, not a project token or observer) | `?reveal=true` | `{"keys": [...], "host", "port", "database", "username"}`. With `reveal=true`, also `"password"`, `"uri"` and `"revealed": true`. The reveal is written to the operator log |
| `GET /databases/{name}/metrics` | Any | `?window=` | Series |
| `POST /databases/restore` | Admin | `archive`*, `restorePoint` | A new database restored from backups. See [Backups and restore](/docs/guides/backups-and-restore/) |
| `POST /logical-databases` | Admin | `name`, `project`, `environment`, `server`, `database`, `connectionLimit` | `{"ok": true}`. Needs no deploy |
| `GET /logical-databases/{name}/connection` | Admin (workspace admin) | `?reveal=true` | As for a database |
| `POST /object-stores` | Admin | `project`, `environment`, `name`, `placement`, `engine`, `region`, `createBucket`, `connectionRef`, `bucket`, `draft` | A draft bucket. See [Object storage](/docs/guides/object-storage/) |

#### Nodes and metrics

| Method and path | Who | Body | Returns |
| --- | --- | --- | --- |
| `GET /nodes` | Any (not a project token) | none | `{"items": [{"name", "ready", "schedulable", "controlPlane", "region", "zone", "tags": [{"name", "reserved", "compliance"}], "cpu", "memory", "pool", "ephemeral", "cordoned", "cordonedBy"}]}`. `pool` is the pool the node belongs to, and `ephemeral` is `true` for a node that keeps data off itself. Both are left out when they do not apply |
| `POST /nodes/{name}/placement` | Admin | `region`, `zone`, `tags` (list), `reserved` (list), `compliance` (list) | `{"ok": true, "warnings": [...]}`. Sets the [region, zone, and tags](/docs/guides/scaling-and-placement/) of a node. A compliance tag must be one of the `tags` of the node, and is always reserved. A node has at most 16 tags |
| `POST /nodes/{name}/cordon` | Admin | none | `{"ok": true, "name": "worker-2", "cordoned": true}`. Pods that run on the node stay. `400` for the last node that can start new pods |
| `POST /nodes/{name}/uncordon` | Admin | none | `{"ok": true, "name": "worker-2", "cordoned": false}`. `400` for a node that Geass cordoned itself, to upgrade it (`cordonedBy` is `upgrade`) or to empty it (`pool`) |
| `GET /cluster/metrics` | Any (not a project token) | `?window=` | Series for the whole cluster |
| `GET /operator/metrics` | Any (not a project token) | `?window=` | Series for the operator: `reconcileErrors`, `reconcileTime`, `apiLatency`, `apiRequests`, `queueDepth`, `statusWrites`, `statusSkipped` |

#### Machines: clouds, pools and servers

Geass creates machines at clouds for [node pools](/docs/guides/node-pools/) and single servers. A connection that
creates machines belongs to the cluster, never to a project. None of these routes is open to a project token. These
routes are experimental, like the clouds behind them. A write answers `{"ok": true}`, and a create also has the `name`.
An error is a `400` with the reason.

| Method and path | Who | Body | Returns |
| --- | --- | --- | --- |
| `GET /compute/providers` | Any (not a project token) | none | `{"items": [{"id", "label", "summary", "fields": [{"key", "label", "help", "secret", "optional", "multiline"}], "settings": [{"key", "label", "help", "required"}], "freeSettings", "regionHelp"}]}`: the clouds, the credentials each takes and the settings a pool can give it. Never a credential value |
| `GET /compute/sizes` | Admin (not a project token) | `?connection=`* , `?region=` | `{"items": [{"id", "description", "vcpus", "memoryMiB", "diskGB", "hourlyPrice", "currency", "arch"}]}`, cheapest first. It calls the cloud with the connection's credentials, so `403` for anyone but an admin, `502` when the cloud cannot list its sizes, and `503` when the server cannot reach clouds |
| `GET /connections` | Any (not a project token) | none | `{"items": [connection, ...]}` of every cloud connection, sorted by name. A connection has `name`, `provider`, `purposes`, `project`, `org` (the organization it belongs to, when it has no project), `region`, `available`, `account`, `message`, `warnings`, `verifiedAt`, `expiresAt`, `usedBy` (pools), `machines` and `createdAt`, and never a credential |
| `GET /connections/{name}` | Any (not a project token) | none | One connection. `404` `no such connection` |
| `POST /connections` | Admin | `name`* (lowercase letters, numbers and hyphens, at most 50 characters), `provider`* (an ID from `/compute/providers`), `purposes` (list: `Compute`, and for AWS `Storage` and `Database`, and `Compute` when left out), `region`, and each credential the cloud names, as a field of its own key (`token`, `accessKeyId`, ...) | `{"ok": true, "name": "hetzner"}`. The credentials go into the Secret `<name>-credentials` in `geass-system` and are never shown again. `400` when a required credential is missing or `project` is sent |
| `PATCH /connections/{name}` | Admin | `purposes`, `region`, and the credentials to replace (send only the ones that change. For temporary AWS credentials, send `accessKeyId`, `secretAccessKey` and `sessionToken` together, and `expiresAt`). A credential that is left out or empty keeps its value | `{"ok": true}`. The credentials are used by the next machine made or deleted. `POST /connections/{name}/verify` refreshes the connection's status immediately |
| `DELETE /connections/{name}` | Admin | `confirmName`* | `{"ok": true}`. Removes the connection and its Secret. Refused while a pool or a machine uses it |
| `POST /connections/{name}/verify` | Admin | none | `{"ok": true}`. Asks the cloud again whether it accepts the credentials. Read `GET /connections/{name}` for the answer |
| `GET /pools` | Any (not a project token) | none | `{"items": [pool, ...]}` without nodes |
| `GET /pools/{name}` | Any (not a project token) | none | One pool, with its nodes under `members` |
| `POST /pools` | Admin | `name`*, `maxNodes`* (the cost cap), `connection` or `inventory` (a list of `{name, address, sshUser, sshPort?, sshKeySecret?}`) with `inventoryKey`, `region`, `size`, `fallbackSizes`, `fallbackRegions`, `image`, `spot`, `addressType` (`Public` or `Private`), `settings` (a JSON object), `placementRegion`, `placementZone`, `tags`, `reservedTags`, `storage` (`None` or `Allow`), `minNodes`, `autoscaling`, `scaleUpDelaySeconds`, `maxScaleUp`, `scaleDownUtilizationPercent`, `scaleDownAfterMinutes`, `scaleDownDelayAfterAddMinutes`, `minNodeLifetimeMinutes`, `spareNodes`, `orphanPolicy` (`Report` or `Delete`) | `{"ok": true, "name": "burst"}`. `400` without `maxNodes`, for a connection that is not for Compute or belongs to a project, and for a setting the cloud does not read |
| `PATCH /pools/{name}` | Admin | Any of the fields of `POST /pools`. A change to the placement replaces the region, site and tags together | `{"ok": true}`. `400` when it would change a pool from a cloud to servers or the other way |
| `DELETE /pools/{name}` | Admin | `confirmName`* | `{"ok": true}`. Deletes the pool, its nodes and their machines |
| `POST /pools/{name}/resume` | Admin | none | `{"ok": true}`. Ends the pause of a pool that kept failing, and forgets the failures |
| `POST /servers` | Admin | `name` (made up for a machine at a cloud), `source` (`cloud` or `existing`, and `existing` when `address` is sent). For a cloud: `connection`*, `region`, `size`*, `image`, `settings`. For a server that you have: `address`*, `sshUser`*, `sshPort`, and `sshPrivateKey` or `sshKeySecret`*, `knownHosts`. Also `placementRegion`, `placementZone`, `tags`, `storage` (`None` or `Allow`, `Allow` by default) | `{"ok": true, "name": "server-x7k2m"}`. A machine at a cloud costs money until the server is removed |
| `GET /servers` | Any (not a project token) | none | `{"items": [{"name", "role", "phase", "message", "address", "source", "pool", "node", "joined", "cordoned", "cordonedBy", "canRetry", "canUpdateHostKeys", "canRemove"}]}`. `phase` is `Pending`, `Creating`, `Joining`, `Ready`, `Failed`, or `Deleting`. `message` is the error of a server that failed, and only an admin or an observer gets it |
| `POST /servers/{name}/retry` | Admin | none | `{"ok": true}`. `400` for a server whose `phase` is not `Failed` |
| `POST /servers/{name}/host-keys` | Admin | `knownHosts`* | `{"ok": true, "failed": false}`. `failed` says that the server is still `Failed`, so a retry is next. `400` for a machine that Geass created, and for lines that list no key for the address of the server |
| `DELETE /servers/{name}` | Admin | `confirmName`* | `{"ok": true}`. Refused for the control plane, and for a node that belongs to a pool |

A pool in a response has these fields:

- The settings of the pool: `name`, `cluster`, `connection`, `provider`, `inventory`, `region`, `size`,
  `fallbackSizes`, `fallbackRegions`, `image`, and `spot`. Also `addressType`, `settings`, `placement`, `storage`,
  `minNodes`, `maxNodes`, `autoscaling` (with every setting, defaults filled in), `orphanPolicy`, and `suspended`.
- The state of the pool: `phase`, `message`, `desiredNodes`, `nodes`, `readyNodes`, `pendingPods`, `activeSize`,
  `estimatedHourlyCost`, `consecutiveFailures`, `lastFailure`, `lastFailureAt`, `pausedUntil`, `lastScaleUp`,
  `lastScaleDown`, `orphans`, `fallbackStep`, and `createdAt`.

A node under `members` has `name`, `phase`, `message`, `ready`, `deleting`, `instanceId`, `address`, `size`, `region`,
`createdAt`, and `readyAt`.

#### Templates and project tokens

| Method and path | Who | Body | Returns |
| --- | --- | --- | --- |
| `GET /templates` | Observer | none | `{"items": [template, ...]}` |
| `POST /templates/{id}/deploy` | Admin | `project`*, `environment`* | `{"ok": true, "created": [...]}`. The template's resources as drafts |
| `GET /token/services` | Any token, project token | `?project=` and `?environment=` (workspace tokens only) | `{"project", "environment", "services": [{"id", "name", "kind", "source", "ready", "pendingChanges"}]}` |
| `POST /token/deploy` | Project token only | none | `{"ok": true, "deployed": 2}`: deploys every pending change in the token's environment |

#### Resource summaries

A list returns one summary for each resource, in the same shape for every kind, so a program can treat all summaries
the same way:

```json title="One item of GET /apps"
{
  "kind": "app",
  "name": "storefront",
  "displayName": "storefront",
  "project": "proj-1a2b3c4d",
  "environment": "production",
  "state": "ready",
  "url": "https://shop.example.com/",
  "pendingChanges": 0,
  "createdAt": "2026-10-12T09:00:00Z",
  "details": { "port": 8080, "source": "image", "image": "ghcr.io/acme/storefront:1.4.2", "replicas": 1 }
}
```

`state` is `ready`, `pending` (still being set up or rolled out), `failed`, `draft` (saved and not deployed), or
`deleting`. `message` explains a `pending` or `failed` state. `details` depends on the kind:

- A function has `runtime`, `mode`, and `triggers`.
- A service that sleeps when idle has `scaleToZero` (`idleSeconds`, `maxReplicas`, and whether it is `active`).
- A project has `environments`, `region`, and `requiredTags`.
- A database has `engine`, `highAvailability`, `placement`, and `version`.
- A logical database has `server` and `database`.

A caller who cannot change things gets the same redactions as in the dashboard, so a viewer sees an empty `engine`.

### Add-ons

`GET /api/v1/settings/addons` says which add-ons of the cluster are on, and how each is doing. It reads the state that the
operator writes to `status.addons` of the cluster. An add-on that is on and that the operator has not reported yet is
`Installing` with the message "Waiting for the operator to report." Only an admin can call it, because the add-ons name what
the cluster runs.

```json title="GET /api/v1/settings/addons"
{
  "addons": [
    {"name": "serverless", "title": "Sleep when idle", "enabled": true, "state": "Installing",
     "message": "KEDA HTTP add-on: Waiting to start the install.", "installed": true, "canRetry": false,
     "canDisable": true, "keptWhenOff": true},
    {"name": "monitoring", "title": "Metrics", "enabled": true, "state": "Failed", "reason": "InstallSuspended",
     "message": "The install job is suspended.",
     "installed": true, "canRetry": true, "canDisable": true, "keptWhenOff": false, "profile": "lite", "profiles": ["lite", "full"]}
  ],
  "retryPending": ""
}
```

`reason` is `InstallFailed`, `InstallSuspended`, or `NoHelmController`. Only the first two set `canRetry`. `canDisable` is
`false` for replicated storage once it is on. `retryPending` names the add-on whose retry the operator has not carried out yet.

To turn on sleep when idle and wait for it, send `POST /api/v1/settings/addons/serverless/save` with `{"enabled": true}`.
Then read `GET /api/v1/settings/addons` until its `state` is `Ready` or `Failed`.

### Service settings

`POST /api/v1/apps` and `PATCH /api/v1/apps/{name}` take the fields in the route table. They also take these fields:

- `repository`, `branch`, `connectionRef`, `dockerfile`, `context`, `waitForCI`, and `watchPatterns`, for a service
  built from a repository.
- `host`, `tls`, `dnsVerification`, `metrics`, `command`, `args`, `workingDir`, and `buildCache`.
- `autoscaling`, `minReplicas`, `maxReplicas`, and `targetCPU`.
- `readinessPath`, `readinessPort`, `readinessPeriod`, `readinessTimeout`, `readinessFailureThreshold`, and the same
  fields with a `liveness` prefix.
- `runOnTags`. Only an admin session can send this field. Geass refuses it from tokens.
- `project` and `environment` on a `PATCH`, which move the service.

A field that you leave out keeps its value. A switch is on when you send `true` or `"on"`. `cpu` must be one of `100m`,
`250m`, `500m`, `1`, or `2`. `memory` must be one of `128Mi`, `256Mi`, `512Mi`, `1Gi`, `2Gi`, or `4Gi`.

To set requests and limits that are not on those lists, send `cpuLimit` or `memoryLimit`, with `cpuRequest` and
`memoryRequest` as you need them. For example, send `150m` and `900Mi`. Do not send `cpu`, `memory`, `cpuMax`, or
`memoryMax` with them. If you mix them, the answer is `400`. These rules apply:

- If you send neither of the two fields of a resource, the resource keeps what it has.
- A limit sent without a request is also the request.
- A request sent without a limit is also the limit. So a resource never has only one of the two.
- A limit below its request is a `400`.
- Amounts must be more than zero.

Sleep when idle (`scaleToZero`) takes `"on"` or `"off"`. `idleSeconds` is 30 to 86400 (default 300). `scaleToZeroMax`
is 1 to 100 (default 3). You cannot combine sleep when idle with CPU autoscaling. Sleep when idle needs the serverless
add-on and a public host. See [Scale to zero](/docs/guides/scale-to-zero/).

Send the schedules of a function as `functionTriggers`. Each item is an object `{"name", "schedule", "path", "payload"}`.
An empty string removes all of the schedules. These rules apply:

- A function has at most 8 schedules.
- `name` is a lowercase DNS-style label of up to 32 characters.
- `schedule` is a cron expression in UTC.
- `path` starts with `/`.
- `payload` is the JSON body of the call.

The schedules start at the next deploy. See [Functions](/docs/guides/functions/).

`PATCH /api/v1/apps/{name}` answers with the pending state:

```json title="Response of PATCH /api/v1/apps/{name}"
{
  "ok": true,
  "pending": ["settings"],
  "deployed": true,
  "title": "You made these changes",
  "detail": "Settings. Do you want to deploy?",
  "button": "Deploy to update",
  "applied": "deploy",
  "liveChanged": false
}
```

`applied` is one of these values:

- `none`: nothing changed.
- `live`: everything took effect already.
- `deploy`: a change waits for a deploy.
- `deployed`: the save was a deploy, with `"deploy": true`.

`title`, `detail`, and `button` are the wording of the dashboard and might change. Geass refuses a `context` or
`dockerfile` that leaves the repository.

### Database settings

`POST /api/v1/databases` also takes `placement` (`InCluster` or `External`), `provider` (`PlanetScale` or `AWS`), `mode`
(`Create` or `Connect`), `databaseName`, `clusterSize` (PlanetScale only), `host`, `port`, `username`, `password`,
`version`, `storageSize`, `connectionRef`, `cpu`, `memory`, and `runOnTags`. An external database (PlanetScale or AWS
RDS) needs `"placement": "External"` and `provider`. It also needs one of these:

- `"mode": "Create"` with a connection. PlanetScale creates the database and a login itself, as a MySQL or Postgres
  database from `engine`.
- `host`, `port`, `username`, and `password`, for a database that exists. Send them when you create the database, or
  later with `PATCH /api/v1/databases/{name}`.

`"provider": "AWS"` always connects, so the API sets `mode` to `Connect` and refuses `Create`. It needs no
`connectionRef`. The API stores `password` in a Secret, not in the database spec. See
[Connect PlanetScale](/docs/guides/connectors/planetscale/).

`POST /api/v1/databases` answers `400` for a PostgreSQL or MariaDB database of a project of an organization while the
platform runs the code of organizations in a
[sandboxed runtime](/docs/operations/sandboxed-runtime/#engines-that-cannot-run-in-it).

### Events

`GET /api/v1/events` is a server-sent event stream. The stream sends `event: connected` first. Then it sends
`event: change` with `{"type":"change","resource":"apps","name":"storefront","op":"update"}`, and a `ping` every 25
seconds.

- `resource` is one of `projects`, `apps`, `databases`, `logical-databases`, `object-stores`, `deployments`,
  `builds`, `cloud-connections`, `clusters`, `platform-config`, `ha-readiness`, or `backup-archives`. It is
  `resources` for an object that the stream does not name.
- `op` is `add`, `update`, `delete`, `deploy`, `create`, or `retry-provision`.

Geass coalesces bursts for 250 milliseconds. So treat an event as "something changed, reload".

### Usage

`GET /api/v1/usage` returns these fields:

- `cpuAllocatableMillis`, `memoryAllocatableBytes`, `nodes`, and `actualAvailable`.
- A `projects` list and a `platform` total.
- `regions`, when nodes have regions.

Each project has `pods`, `cpuReservedMillis`, `memoryReservedBytes`, and `storageReservedBytes`. When Prometheus
answers, each project also has `cpuUsingMillis`, `memoryUsingBytes`, and `storageUsingBytes`, plus `shareOfCpu` and
`shareOfMemory` from 0 to 1. See [Usage and capacity](/docs/guides/usage-and-capacity/).

### Metrics and logs

The metrics routes need Prometheus. Log history needs the logging add-on. Or both need the metrics and log stores
outside the cluster that `spec.observability.external` names. See [Observability](/docs/guides/observability/).

`window` is `15m` (default), `1h`, `6h`, or `24h`. A response is `{"window","step","available","series":{...}}`. Each
series is a list of `{"t": unixSeconds, "v": number}` points. The series are:

- `cpu` (cores).
- `memory` (bytes, the total of every replica).
- `network` and `networkIn` (bytes per second).
- `memoryPerReplica` (bytes, services: the busiest replica).
- `requests` (per second, services).
- `storage` (bytes, databases).
- `nodeCpu` and `nodeMemory` (cluster).

When Prometheus, or the metrics store outside the cluster, cannot be reached or refuses the credentials of Geass,
`available` is `false`. A `message` then says why.

Log queries take these fields:

- `environment`.
- `service`: a service or database name.
- `q`: up to 200 characters.
- `level`: `error`, `warn`, `info`, or `debug`.
- `since`: a Go duration, for example `15m`. Up to 7 days live, and 90 days in history. The default is 1 hour in
  history.
- `tail`: 1 to 1000, default 200.
- `previous`: `true` for output from before the last restart of a container.
- `limit`: history only, 1 to 3000, default 500.

History also has `available` and `retentionDays`. History returns `{"available":false,"message":"..."}` in these cases:

- The logging add-on is off.
- The log store does not answer, or refuses the credentials of Geass.
- The project requires node tags. The shared log store never receives the logs of such a project, so only live logs
  work.

### Sign in from a program

A program that has no browser, for example the command line, signs in with a device code. The program asks Geass for a
code and shows the code to a person. Then the program polls until an admin approves the code in the dashboard. The
password never reaches the program, and neither endpoint that the program calls needs credentials.

1. Start the sign-in:

   ```bash title="Start a sign-in"
   login=$(curl -fsS -X POST $GEASS/api/v1/auth/device \
     -H "Content-Type: application/json" \
     -d '{"clientName": "deploy script on build-1"}')
   echo "$login"
   DEVICE_CODE=$(echo "$login" | jq -r .deviceCode)
   ```

   ```json title="Response"
   {
     "deviceCode": "0233078f58dc2fb5928b728122131649c44b7c73af43c2e0bd37340458eab8ae",
     "userCode": "BCDF-GHJK",
     "verificationUri": "https://geass.example.com/device",
     "verificationUriComplete": "https://geass.example.com/device?code=BCDF-GHJK",
     "expiresIn": 600,
     "interval": 5
   }
   ```

   `deviceCode` is 64 hexadecimal characters that only your program holds. `userCode` is eight letters from an
   alphabet with no vowels, shown as two groups of four. The approver sees `clientName`, and it becomes the name of
   the token (`CLI: deploy script on build-1`). The program can send any `clientName`, so the approver must check the
   code, not the name.

2. Show the person `verificationUri` and `userCode`. The person does these steps:

   1. Open the page. The page is **Sign in the command line**. See
      [Users and API tokens](/docs/guides/users-and-tokens/#sign-in-the-command-line).
   2. If not signed in as an admin, sign in as an admin.
   3. Check that the code on the page is the one that your program shows.
   4. Select the access and the lifetime.
   5. Approve the code.

3. Poll for the answer. Wait at least `interval` seconds between polls:

   ```bash title="Poll for the token"
   curl -sS -X POST $GEASS/api/v1/auth/token \
     -H "Content-Type: application/json" \
     -d "{\"deviceCode\": \"$DEVICE_CODE\"}"
   ```

   | Answer | Status | Body | Do |
   | --- | --- | --- | --- |
   | Waiting | `400` | `"code": "authorization_pending"` | Poll again after `interval` seconds |
   | Too fast | `429` | `"code": "slow_down"`, and the message says how long to wait | Wait longer. Each `slow_down` adds 5 seconds, up to 30 |
   | Approved | `200` | `{"token": "gsw_...", "tokenType": "Bearer", "role": "observer", "approvedBy": "admin", "expiresAt": "..."}` | Store the token. Geass gives it one time only, with `Cache-Control: no-store` |
   | Refused | `400` | `"code": "access_denied"` | Stop |
   | Expired or unknown | `400` | `"code": "expired_token"` | Start again |

These limits apply:

- A request lives 10 minutes, and Geass keeps it in memory. So an operator restart forgets pending sign-ins.
- At most 100 requests are pending at the same time.
- One address can start 10 requests a minute.

Above those limits, `POST /auth/device` answers `429` `too many sign-in requests, try again in a minute`. The limit
counts the remote address of the connection and does not read `X-Forwarded-For`. So behind an ingress, all callers
share one count.

The approval itself is `POST /api/v1/auth/device/approve`. It needs the cookie of a signed-in admin and an `Origin`
header. Approve the code on the dashboard page.

### Examples

```bash title="Create a service from an image and deploy it"
curl -fsS -X POST -H "Authorization: Bearer $GEASS_TOKEN" -H "Content-Type: application/json" $GEASS/api/v1/apps -d '{
  "project": "proj-1a2b3c4d", "environment": "production", "name": "storefront",
  "source": "image", "image": "ghcr.io/acme/storefront:1.4.2", "port": 8080
}'
curl -fsS -X POST -H "Authorization: Bearer $GEASS_TOKEN" $GEASS/api/v1/apps/storefront/deploy
```

```json title="Responses"
{ "ok": true, "name": "storefront", "kind": "apps" }
{ "ok": true, "pending": [], "deployed": true, "title": "", "detail": "", "button": "" }
```

To deploy when the service is saved, add `"deploy": true` to the body of the first call, and leave out the second
call. The answer is then `{ "ok": true, "name": "storefront", "kind": "apps", "deployed": true }`.

```bash title="Wait for a deploy to finish"
while true; do
  status=$(curl -fsS -H "Authorization: Bearer $GEASS_TOKEN" $GEASS/api/v1/apps/storefront/status) || break
  echo "$status" | jq -e '.state == "failed" or .build.phase == "Failed" or (.ready and .pendingChanges == 0 and ((.build.phase // "Succeeded") == "Succeeded"))' >/dev/null && break
  sleep 3
done
echo "$status" | jq '{state, message, build}'
```

A deploy is done when the status says `ready` with no pending changes and a successful build, or no build. A deploy
failed when `state` is `failed` or the `phase` of the build is `Failed`. `message` and `build.failureReason` give the
cause. The `--wait` flag of the command line uses the same rule.

```bash title="Change a variable, set a secret, deploy"
curl -fsS -X POST -H "Authorization: Bearer $GEASS_TOKEN" -H "Content-Type: application/json" \
  $GEASS/api/v1/apps/storefront/config/set -d '{"key": "LOG_LEVEL", "value": "debug"}'
curl -fsS -X POST -H "Authorization: Bearer $GEASS_TOKEN" -H "Content-Type: application/json" \
  $GEASS/api/v1/apps/storefront/secrets/set -d "{\"key\": \"STRIPE_API_KEY\", \"value\": \"$STRIPE_API_KEY\"}"
curl -fsS -X POST -H "Authorization: Bearer $GEASS_TOKEN" $GEASS/api/v1/apps/storefront/deploy
```

```bash title="Change settings and deploy in one call"
curl -fsS -X PATCH -H "Authorization: Bearer $GEASS_TOKEN" -H "Content-Type: application/json" \
  $GEASS/api/v1/apps/storefront -d '{"image": "ghcr.io/acme/storefront:1.4.3", "deploy": true}'
```

```bash title="Let a service sleep after 10 idle minutes"
curl -fsS -X PATCH -H "Authorization: Bearer $GEASS_TOKEN" -H "Content-Type: application/json" \
  $GEASS/api/v1/apps/storefront -d '{"scaleToZero": "on", "idleSeconds": 600}'
```

```bash title="Roll back to the previous deploy"
curl -fsS -H "Authorization: Bearer $GEASS_TOKEN" $GEASS/api/v1/apps/storefront/deployments \
  | jq -r '.items[] | [.id, .createdAt, .image] | @tsv'
curl -fsS -X POST -H "Authorization: Bearer $GEASS_TOKEN" -H "Content-Type: application/json" \
  $GEASS/api/v1/apps/storefront/rollback -d '{"revision": "storefront-x7k2p"}'
```

Geass keeps the last 12 deploy records for each service. A project token can list them on `/api/v1`, so a project
token can also roll back.

```bash title="A service's recent errors (works for a project token)"
curl -fsS -H "Authorization: Bearer $GEASS_TOKEN" "$GEASS/api/v1/apps/storefront/logs?level=error&tail=100" \
  | jq -r '.lines[] | "\(.t) \(.pod) \(.line)"'
```

```bash title="Errors in the last hour (needs an observer or admin token)"
curl -fsS -H "Authorization: Bearer $GEASS_TOKEN" \
  "$GEASS/api/v1/projects/proj-1a2b3c4d/logs?environment=production&level=error&since=1h" \
  | jq -r '.lines[] | "\(.t) \(.service) \(.line)"'
```

```bash title="Require a node tag for a project, then see what is left to move"
curl -fsS -X POST -H "Authorization: Bearer $GEASS_TOKEN" -H "Content-Type: application/json" \
  $GEASS/api/v1/projects/proj-1a2b3c4d/compliance -d '{"requiredTags": ["hipaa"]}'
curl -fsS -H "Authorization: Bearer $GEASS_TOKEN" $GEASS/api/v1/projects/proj-1a2b3c4d/compliance
```

`POST /api/v1/tokens` needs the session of a signed-in admin. To create a token, use **Settings** → **Tokens** in the
dashboard.

### Project tokens on `/api/v1`

A project token keeps its limits on `/api/v1`. It can call these routes:

- `GET /me` and `GET /version`.
- `GET /apps`, only for its own environment.
- `GET /apps/{name}`, and the app routes marked **project token** in the table above.
- `GET /token/services` and `POST /token/deploy`.

Everything else answers `403` `this token cannot access that endpoint`, including `GET /openapi.json`, `/projects`,
`/databases`, `/nodes`, and `/usage`. A service in another project or environment answers `404` `app not found`, like
a service that does not exist. Geass refuses a body field `project` or `environment` that names another environment.

## Deploy hooks

A deploy hook is a URL outside `/api`. A tool that can only call a URL can deploy one service with it.

| Method and path | Access | Response |
| --- | --- | --- |
| `POST /hooks/deploy/{token}` | The `gsh_` token in the path | `{"ok":true,"action":"build","service":"web"}` for a service built from a repository (its build starts over), or `"action":"deploy"` for any other (its pending changes are deployed). `404` `hook not found` for a token that is wrong, revoked, expired, or of another kind, or whose service is gone. `405` for any method but `POST`. `409` for a repository service with no build yet, never deployed, or pinned to a commit. `400` when the cluster has no room. `429` (with `Retry-After`) when the hook ran less than 30 seconds ago, or after too many wrong URLs from one client |

A hook needs no cookie, no `Origin`, and no `Authorization` header. The secret in the path is the credential, and it is
good for that service only. Geass refuses a hook token as a Bearer token. See
[Deploy hooks](/docs/guides/users-and-tokens/#deploy-hooks).

## What happens under the hood

The API is a thin layer over Kubernetes. A `POST` reads the resource, changes its `spec` and annotations, and writes it
back. The controllers do the rest. You can see the same objects with
`kubectl -n geass-system get geassapps,geassdatabases,geassobjectstores`. A deploy sets `spec.deploy.enabled` to true,
clears `geass.dev/pending-changes`, and records the deployed spec in `geass.dev/last-deployed`. See
[Resources overview](/docs/reference/resources/overview/).

Each write of `/api/v1` runs the same handler as the dashboard. Geass turns the JSON body into the form that the
handler reads, and puts any error in the `{"error","code"}` shape. So the access rules, the validation messages, and
the shape of a success answer are the same as in the dashboard.

The operator log records the method, path, status, and duration of each request, but not who sent it.

## Troubleshooting

**`400` `request origin could not be verified` on a cookie request.** Add an `Origin` header with the address of the
dashboard, or use a token.

**`401` on every call.** Make sure that the header is `Authorization: Bearer <token>` with no extra quotes, and that
the token has not expired. `GET /api/v1/me` is the quickest test.

**`403` `viewer role cannot access this` with an observer token.** An observer can read, including logs, but Geass
refuses any write with this message. Use an `admin` token or a project token.

**`403` `this token cannot access that endpoint`.** A project token called something outside its list. See
[Project tokens on /api/v1](#project-tokens-on-apiv1).

**`404` `not_found` for a path that looks right.** The resource name is wrong, or the path has a typo. Use the ID from
`metadata.name`, not the display name.

**`400` `there is no PUT /api/v1/...`.** The verb has no mapping. Use `PATCH` on `/apps/{name}`, `/databases/{name}`,
`/object-stores/{name}`, and `/projects/{name}`. Use `POST` for actions.

**A write returns `{"ok":true}` but nothing changed.** The change is pending. Deploy it. For a service, check `pending`
and `applied` in the response.

**A switch does not turn off.** On `/api/v1`, `false` leaves the field out, which keeps its value. Send the string that
the handler expects, for example `"scaleToZero": "off"`.

**`400` with a capacity message on deploy.** The cluster does not have room for the CPU and memory that the change
requests. See [Usage and capacity](/docs/guides/usage-and-capacity/).

## Related

- [Users and API tokens](/docs/guides/users-and-tokens/)
- [Command line](/docs/guides/command-line/) and [CLI reference](/docs/reference/cli/)
- [MCP server](/docs/guides/mcp-server/) and [MCP tools](/docs/reference/mcp-tools/)
- [Resources overview](/docs/reference/resources/overview/)
- [Projects and environments](/docs/guides/projects-and-environments/)
- [Observability](/docs/guides/observability/)
- [Security](/docs/operations/security/)
