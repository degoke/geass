---
title: "REST API"
description: "The Geass HTTP API at /api/v1: authentication, errors, every route, the OpenAPI document, and curl examples for scripts and CI."
---

Geass serves an HTTP API next to the dashboard, at `/api/v1`. The API is for scripts, CI, the
[`geass` command line](/docs/guides/command-line/), the [MCP server](/docs/guides/mcp-server/), and the
[Go SDK](/docs/guides/sdks/). It takes JSON, it gives every error in one shape, and an OpenAPI document
describes it.

To call the API, use a workspace or project [API token](/docs/guides/users-and-tokens/), or a signed-in session.

:::note
The fields of each request and each answer are documented and stable. See [Stability](#stability).
:::

## Routes outside `/api/v1`

The dashboard has its own routes under `/api`, outside `/api/v1`. These routes are internal to the dashboard. They can
change in any release, and they are not for scripts. Use only the operations of `/api/v1`.

## Conventions

**Base URL.** The address of your dashboard, for example `https://geass.example.com`. Geass serves it over HTTPS.

**Authentication.** Send `Authorization: Bearer <token>` with a workspace token (`gsw_...`) or a project token
(`gsp_...`). The session cookie of the dashboard also works. The cookie is `__Host-geass_session`, or
`geass_session` over plain http on this machine. If a request with a Bearer header fails, Geass never falls back to a
cookie. A program that cannot open a browser signs in with a [device code](#sign-in-from-a-program).

**Cookie writes need an origin.** A write that uses a session cookie must have an `Origin` or `Referer` header. The
host in that header must be the host of the dashboard. Browsers add this header. With `curl`, add `-H "Origin: https://geass.example.com"`.
Requests with a Bearer token do not need the header.

**Names and IDs.** The API identifies a resource by its name. For a project, that name is an ID, for example
`proj-1a2b3c4d`. The readable name of a project is its display name. For services, databases, and buckets, the
dashboard generates a name like `morning-beach`.

**Draft and deploy.** When you create a service, database, or bucket, Geass saves a draft. When you edit a running
resource, Geass saves a pending change. Geass applies nothing until a deploy call, except the settings that Geass treats
as live:

- The replica count, autoscaling, and sleep-when-idle settings of a service.
- The host and TLS settings of a service.
- The metrics scraping and rollout flags of a service.
- The backup settings of a database.
- The watch paths of a repository service. A push reads them immediately.

The schedules of a function are not live. They start with the next deploy. See
[Projects and environments](/docs/guides/projects-and-environments/).

**Who can call what.** There are four kinds of caller:

| Caller | Can |
| --- | --- |
| `admin` (a user, or a workspace token) | Everything, except that only a signed-in admin's session, not a token, can manage tokens and approve device codes |
| `observer` (a workspace token) | Read everything a viewer can, and also logs, replicas, deploy logs, variable names, and the other reads marked **Observer** below. Cannot change anything |
| `viewer` (a user, or a workspace token) | Read the redacted overview. Cannot read logs, variables, or other sensitive reads, and cannot change anything |
| A workspace token with scopes | The operations that its scopes name, in the projects that it reaches. See [Tokens with scopes](/docs/guides/users-and-tokens/#tokens-with-scopes) |
| Project token | The routes in [Project tokens on /api/v1](#project-tokens-on-apiv1), for services in its own environment |

Some tables have an **Access** column. In that column:

- **Admin** means admins only, including admin workspace tokens.
- **Observer** means observers and admins.
- **Viewer** means any signed-in caller: viewers, observers, and admins.
- A trailing "project token" means that a project token can also call the route.

Tables without the column are admin writes. [People and API tokens](/docs/guides/users-and-tokens/#roles) lists what
each role can see.

## Errors

On `/api/v1`, every error is a JSON object with a message and a code that a program can switch on. This shape applies
whichever layer produced the error:

```json title="Error response from /api/v1"
{ "error": "confirmation did not match the resource name", "code": "invalid_request" }
```

| Status | `code` | Meaning |
| --- | --- | --- |
| `400` | `invalid_request` | The request is invalid, a rule refused it, or your servers lack capacity. `error` says why. A body that is not a JSON object, or a verb with no mapping (`there is no PUT /api/v1/nodes/...`), also gets this code |
| `401` | `unauthenticated` | No valid session or token: `authentication required` or `invalid or expired API token` |
| `403` | `forbidden` | The role or token scope of the caller does not allow it: `viewer role cannot access this`, `this token cannot access that endpoint`, or a token limited to another project |
| `403` | `missing_scope` | The token has scopes, but not the one that this operation needs. `error` names the scope |
| `404` | `not_found` | The resource, or the route, does not exist. A project token gets `app not found` for services that it cannot see |
| `405` | `method_not_allowed` | The path does not take that method |
| `413` | `too_large` | The body is larger than 2 MiB |
| `429` | `rate_limited` | Too many sign-in requests. See [Sign in from a program](#sign-in-from-a-program) |
| `500`, `502` | `internal_error` | Geass could not read or write its data: `could not complete the request` or `could not load the resources` |

A rule that fails a write returns `400` with its plain-language message. For example:
`a project must retain at least one environment` or
`variable name must use uppercase letters, numbers, and underscores`. The device-code endpoints answer with their own
codes (`authorization_pending`, `slow_down`, `access_denied`, `expired_token`) in the same `code` field.

## Stability

Only the operations in `GET /api/v1/openapi.json` are the versioned API. Build scripts, CI, and tools on them. Geass
follows [Semantic Versioning](https://semver.org) for these operations:

- A patch release, for example `0.2.0` to `0.2.1`, does not break your program.
- Before version 1.0, a new minor release, for example `0.2` to `0.3`, can break the API. The release notes say what
  breaks and what to do.
- After version 1.0, only a new major release can break the API.

These changes can come in any release, so make sure that your program accepts them:

- A new operation, a new optional field in a request, or a new field in an answer.
- A new value in a field that names a state.
- A different text in `error`. Use `code` in your program, not the text.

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

`GET /api/v1/openapi.json` returns the API as an OpenAPI 3.0.3 document. Geass generates the document from the list of
operations that the API serves. So what the document describes and what the API serves stay together.

```bash title="List the paths, and who may call one"
curl -fsS -H "Authorization: Bearer $GEASS_TOKEN" $GEASS/api/v1/openapi.json | jq -r '.paths | keys[]'
curl -fsS -H "Authorization: Bearer $GEASS_TOKEN" $GEASS/api/v1/openapi.json | jq '.paths["/apps/{name}/scale"].post["x-access"]'
```

- `servers` is `/api/v1`, so every path in the document is relative to it. The security scheme is a Bearer token. The
  two public operations (`/auth/device` and `/auth/token`) are marked as needing none.
- Each operation has a `summary`, a tag, an `operationId` built from the method and path (`getAppsNameStatus`), and its
  path parameters. A write also has a JSON request body that lists its fields, with the required fields marked.
- `x-audit-action` gives the action that a call adds to the [audit log](/docs/guides/audit-log/).
- `x-scope` says which scope a token with scopes needs. An operation without it takes each token, or refuses all tokens
  with scopes.
- The success response of each operation has a schema with every field of the answer.
- `x-access` says who can call the operation: `public`, `viewer` (anyone signed in), `observer`, `project` (a project
  token for its own environment can also call it), or `admin`. For a few rows, that label is not the whole story. The
  route table below is more exact for those rows.
- The document describes the success, `400`, `401`, `403`, and `404` responses. The `4xx` entries say only that the body is
  `{"error": "...", "code": "..."}`.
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
| `GET /me` | Any, project token | none | `username`, `role`, `canMutate`, `canReadSensitive`, `authentication` (`session` or `token`), and for a token `scope`, `expiresAt` and, for a project token, `project` and `environment` |
| `GET /openapi.json` | Any | none | The OpenAPI document |
| `GET /events` | Any | none | A server-sent event stream that says when something changed. See [Events](#events) |
| `GET /usage` | Any | none | What each project reserves and uses. See [Usage](#usage) |
| `GET /settings/addons` | Admin | none | The add-ons that you can turn on and off, in the order `serverless`, `longhorn`, `monitoring`, `logging`: `{"addons":[{"name","title","enabled","state","reason","message","installed","canRetry","canDisable","keptWhenOff", "profile","profiles","retentionDays"}],"retryPending"}`. `state` is `Off`, `Installing`, `Ready`, or `Failed`. See [Add-ons](#add-ons) |
| `POST /settings/addons/{name}/save` | Admin | `enabled` (`true` or `false`), `profile` (`monitoring`: `lite` or `full`), `retentionDays` (`logging`: 1 to 90) | Turns an add-on on or off, or changes its options. A field that you do not send stays as it is. `400` for `longhorn` with `enabled` `false`, because Geass never removes the storage that keeps copies of volumes |
| `GET /settings/registry` | Admin | none | Where repository builds push when a service names no registry: `{"repository","configured","hasLogin"}`. The login is never returned |
| `POST /settings/registry/save` | Admin | `repository` (required), `username` and `password` (both or neither), `keepExisting` (`true` keeps the saved login) | Sets the platform registry. Send `password` in the body. A `password` in the address gets `400` |
| `POST /settings/registry/clear` | Admin | none | Removes the platform registry and the login that the dashboard saved |
| `POST /settings/addons/{name}/retry` | Admin | none | Starts the install of an add-on over. `409` when the add-on is not `Failed` with a reason that a new install can put right, or when another retry waits |

#### Sign-in and tokens

| Method and path | Who | Body | Returns |
| --- | --- | --- | --- |
| `POST /auth/device` | Public | None | Where to sign in with OAuth device authorization. See [Sign in from a program](#sign-in-from-a-program) |
| `POST /auth/token` | Public | `deviceCode`* | The token after a person approves the code, or a `400`/`429` with a device-flow `code` |
| `GET /auth/device/{code}` | Admin session | none (`{code}` is the user code, and case and the dash do not matter) | `{"userCode", "clientName", "status", "expiresIn"}`, what the approval page shows |
| `POST /auth/device/approve` | Admin session | `userCode`* (case and the dash do not matter), `role` (`admin`, `observer`, or `viewer`, default `observer`), `expiresInDays` (0 to 3650, default 30), `deny` (`true` refuses) | `{"ok": true, "item": {...}}` with the new token's record but not the token, or `{"ok": true, "denied": true}` |
| `GET /tokens` | Admin session | `?project=` | `{"items": [token, ...]}`, newest first |
| `POST /tokens` | Admin session | `name`*, `scope`* (`workspace`, `project` or `service`, a deploy hook), `role` (`admin`, `observer`, or `viewer`, workspace only, default `viewer`), `project` and `environment` (project and service), `app` (service only: the service the hook deploys), `expiresInDays` (0 to 3650, and 0 or none means never) | `{"ok": true, "token": "gsw_...", "item": {...}}`. Geass shows the token one time only. A hook's token starts with `gsh_`. You put it in a [hook URL](/docs/guides/users-and-tokens/#deploy-hooks), and a service has one (`400` otherwise) |
| `DELETE /tokens/{id}` | Admin session | none | `{"ok": true}`. `404` `token was not found` |

#### Projects

| Method and path | Who | Body | Returns |
| --- | --- | --- | --- |
| `GET /projects` | Any | none | `{"items": [summary, ...]}`. See [Resource summaries](#resource-summaries) |
| `POST /projects` | Admin | `region` | `201` `{"project": "proj-1a2b3c4d"}`. The project is isolated from other projects and kept away from the addresses of your servers, as [Network isolation](/docs/guides/network-isolation/) describes |
| `GET /projects/{name}` | Any | none | `{"resource", "spec", "status"}` |
| `PATCH /projects/{name}` | Admin | `displayName`, `environments` (list), `region` | `{"ok": true}` |
| `DELETE /projects/{name}` | Admin | `confirmName`* (the ID or the display name) | `{"ok": true}` |
| `POST /projects/{name}/deploy` | Admin | `environment`* | `{"ok": true, "deployed": 2}` |
| `POST /projects/{name}/environments` | Admin | `environment`* | `{"ok": true}`. An environment that exists is a `400` |
| `POST /projects/{name}/export` | Admin, not a project token | `?summary=true` for the summary alone | The project's bundle, `application/gzip` (`Content-Disposition: attachment`), or with `summary` the summary as JSON: what is to be entered again and what a bundle does not carry. It only reads. See [Moving a project](/docs/guides/moving-a-project/) |
| `POST /projects/import` | Admin, not a project token | The bundle as the raw body (`Content-Type: application/gzip`) with `?dryRun=`, `?name=`, `?region=`, `?keepProjectId=`. Or JSON `bundle` (base64), `dryRun`, `name`, `region`, `keepProjectId` | `200` `{"dryRun": true, "ok": ..., "plan": {...}}` for a dry run. `201` `{"project": {"id", "name"}, "created": [...], "warnings", "toReenter", "notMoved", "data", "next"}` for an import, which makes a new project and drafts and no secrets. `409` with the `plan` when a blocker stands in the way. `400` for a bundle that is not valid. `413` over 16 MiB. These two do not go through the JSON-to-form conversion, so they take a body of up to 16 MiB and not 2 MiB |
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
| `GET /projects/{name}/logs/history` | Observer | `?environment=`, `service`, `q`, `level`, `since`, `limit` | Stored history. A project that requires server tags gets `{"available": false, ...}`: its history is not kept |
| `POST /projects/{name}/github/install` | Admin | `environment` | `{"ok": true, "url": "https://github.com/apps/.../installations/new?state=..."}`. Open the URL to install the GitHub App for the project |

#### Services

`{name}` is the name of the service.

| Method and path | Who | Body | Returns |
| --- | --- | --- | --- |
| `GET /apps` | Any, project token | `?project=`, `?environment=` | `{"items": [summary, ...]}`. A project token sees only its own environment |
| `POST /apps` | Admin | `project`*, `environment`*, `source` (`image`, `git`, or `function`, an image when left out), `name`, `image`, `repository`, `branch`, `runtime`, `code`, `mode` (`http` or `event`), `functionTriggers` (list), `port`, `cpu` and `memory` (what it reserves), `cpuMax` and `memoryMax` (the most it can use while the server has room, and the same as `cpu` and `memory` when left out), or `cpuRequest`, `cpuLimit`, `memoryRequest` and `memoryLimit` for exact amounts, `draft` (`true`: save a draft), `deploy` (`true`, `on`, `1` or `yes`: deploy it as it is saved, and `draft` is read the same way), and the other fields of [Service settings](#service-settings) | `{"ok": true, "name": "storefront", "kind": "apps"}`. The service is a draft unless `deploy` is true, so call a deploy next. With `deploy` the answer also has `"deployed": true`. `draft` and `deploy` together are a `400` however they are spelled, and Geass refuses a `deploy` before anything is saved when your servers have no room |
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
| `GET /apps/{name}/logs` | Observer, project token | `?tail=` (1 to 1000, default 200: the newest lines across the service's replicas, each of which is read for that many first), `since`, `q`, `level`, `previous` (`true` also reads each replica's run before its last restart) | `{"lines": [{"t", "service", "pod", "container", "line", "level", "previous"}], "services", "truncated", "note"}`: the service's recent log lines, oldest first, one entry each. It is the project's logs narrowed to the service, so the `environment` and `service` query fields are ignored, and `services` holds only this service's name. `level` and `q` look through the `tail` newest lines of each replica |
| `GET /apps/{name}/logs/stream` | Observer, project token | `?level=`, `since`, and the other log query fields | A server-sent event stream of the service's log lines, recent ones first and then new ones, across restarts |
| `GET /apps/{name}/runtime` | Observer, project token | none | `{"pods": [{"name", "phase", "container"}]}` |
| `GET /apps/{name}/events` | Observer, project token | none | `{"items": [{"time", "type", "reason", "message", "object", "count"}]}`, newest first, at most 100. What Geass reported about the service: why a copy waits, cannot start, or was stopped. `type` is `Normal` or `Warning`. Geass keeps events for about an hour |
| `GET /apps/{name}/runs` | Observer, project token | none | `{"items": [{"name", "what", "status", "message", "startedAt", "finishedAt"}]}`, newest first, at most 50. The runs of a function's schedules. `status` is `Pending`, `Running`, `Succeeded`, or `Failed`. `message` tells why a run failed |
| `GET /apps/{name}/runs/{run}/logs` | Observer, project token | none | `{"lines": [...], "note"}`: the output of one run, oldest first, with the same line fields as the service logs. `404` `run not found` for a run that is not in the list |
| `GET /apps/{name}/metrics` | Any, project token | `?window=` | Series. See [Metrics and logs](#metrics-and-logs) |

`GET /apps/{name}/status` returns what a program needs to wait for a deploy without reading five resources. The answer
has these fields:

- `name`, `project`, and `environment`.
- `state`: `ready`, `pending`, `failed`, `draft`, or `deleting`.
- `message`, `url`, `pendingChanges` (a count), and `ready`.
- `replicas`: `desired`, `ready`, and `available`.
- `sleeping`: present, and true, for a service that sleeps when idle and has no copies running.
- `scaleToZero`: for a service that asked to sleep when idle. It has `idleSeconds` and `maxReplicas`. It also has
  `active` and `message` after Geass has checked whether the service does sleep when idle.
- `build`: `name`, `phase`, `failureReason`, `sourceRevision`, `ciState`, `runner`, `runURL`, `waitingFor`, `startedAt`,
  and `completedAt`.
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
| `PATCH /object-stores/{name}` | Admin | `bucket`, `connectionRef` | Changes the bucket or the connection of a bucket at a provider |
| `POST /object-stores/{name}/deploy` | Admin | none | `{"ok": true}`. Deploys the bucket |
| `DELETE /databases/{name}`, `/logical-databases/{name}`, `/object-stores/{name}` | Admin | `confirmName`* | `{"ok": true}` |
| `POST /databases/{name}/deploy` | Admin | none | `{"ok": true}` |
| `GET /databases/{name}/connection` | Admin (a workspace admin, not a project token or observer) | `?reveal=true` | `{"keys": [...], "host", "port", "database", "username"}`. With `reveal=true`, also `"password"`, `"uri"` and `"revealed": true`. Geass logs each reveal |
| `GET /databases/{name}/metrics` | Any | `?window=` | Series |
| `GET /databases/{name}/events`, `/logical-databases/{name}/events`, `/object-stores/{name}/events` | Observer | none | As `GET /apps/{name}/events`, for the database, logical database, or bucket |
| `GET /databases/{name}/runs`, `/logical-databases/{name}/runs` | Observer | none | As `GET /apps/{name}/runs`. For a database, the backup and restore runs. For a logical database, the runs that create and remove it |
| `GET /databases/{name}/runs/{run}/logs`, `/logical-databases/{name}/runs/{run}/logs` | Observer | none | As `GET /apps/{name}/runs/{run}/logs` |
| `POST /databases/restore` | Admin | `archive`*, `restorePoint` | A new database restored from backups. See [Backups and restore](/docs/guides/backups-and-restore/) |
| `POST /logical-databases` | Admin | `name`, `project`, `environment`, `server`, `database`, `connectionLimit` | `{"ok": true}`. Needs no deploy |
| `GET /logical-databases/{name}/connection` | Admin (workspace admin) | `?reveal=true` | As for a database |
| `POST /object-stores` | Admin | `project`, `environment`, `name`, `placement`, `engine`, `region`, `createBucket`, `connectionRef`, `bucket`, `draft` | A draft bucket. See [Object storage](/docs/guides/object-storage/) |

#### Servers and metrics

| Method and path | Who | Body | Returns |
| --- | --- | --- | --- |
| `GET /nodes` | Any (not a project token) | none | `{"items": [{"name", "ready", "schedulable", "controlPlane", "region", "zone", "tags": [{"name", "reserved", "compliance"}], "cpu", "memory", "pool", "ephemeral", "cordoned", "cordonedBy"}]}`. Your servers. `pool` is the pool the server belongs to, and `ephemeral` is `true` for a server that keeps no data. Both are left out when they do not apply |
| `POST /nodes/{name}/placement` | Admin | `region`, `zone`, `tags` (list), `reserved` (list), `compliance` (list) | `{"ok": true, "warnings": [...]}`. Sets the [region, zone, and tags](/docs/guides/scaling-and-placement/) of a server. A compliance tag must be one of the `tags` of the server, and is always reserved. A server has at most 16 tags |
| `POST /nodes/{name}/cordon` | Admin | none | `{"ok": true, "name": "worker-2", "cordoned": true}`. Stops new work on the server. What runs there stays. `400` for the last server that can start new services |
| `POST /nodes/{name}/uncordon` | Admin | none | `{"ok": true, "name": "worker-2", "cordoned": false}`. Allows new work again. `400` for a server that Geass cordoned itself, to upgrade it (`cordonedBy` is `upgrade`) or to empty it (`pool`) |
| `GET /cluster/metrics` | Any (not a project token) | `?window=` | Series for all your servers together |
| `GET /operator/metrics` | Any (not a project token) | `?window=` | Series for Geass itself: `reconcileErrors`, `reconcileTime`, `apiLatency`, `apiRequests`, `queueDepth`, `statusWrites`, `statusSkipped` |

#### Machines: clouds, pools and servers

Geass creates machines at clouds for [server pools](/docs/guides/node-pools/) and single servers. A connection that
creates machines belongs to your organization, never to a project. None of these routes is open to a project token. These
routes are experimental, like the clouds behind them. A write answers `{"ok": true}`, and a create also has the `name`.
An error is a `400` with the reason.

| Method and path | Who | Body | Returns |
| --- | --- | --- | --- |
| `GET /compute/providers` | Any (not a project token) | none | `{"items": [{"id", "label", "summary", "fields": [{"key", "label", "help", "secret", "optional", "multiline"}], "settings": [{"key", "label", "help", "required"}], "freeSettings", "regionHelp"}]}`: the clouds, the credentials each takes and the settings a pool can give it. Never a credential value |
| `GET /compute/sizes` | Admin (not a project token) | `?connection=`* , `?region=` | `{"items": [{"id", "description", "vcpus", "memoryMiB", "diskGB", "hourlyPrice", "currency", "arch"}]}`, cheapest first. It calls the cloud with the connection's credentials, so `403` for anyone but an admin, `502` when the cloud cannot list its sizes, and `503` when the server cannot reach clouds |
| `GET /connections` | Any (not a project token) | none | `{"items": [connection, ...]}` of every cloud connection, sorted by name. A connection has `name`, `provider`, `purposes`, `project`, `region`, `available`, `account`, `message`, `warnings`, `verifiedAt`, `expiresAt`, `usedBy` (pools), `machines` and `createdAt`, and never a credential |
| `GET /connections/{name}` | Any (not a project token) | none | One connection. `404` `no such connection` |
| `POST /connections` | Admin | `name`* (lowercase letters, numbers and hyphens, at most 50 characters), `provider`* (an ID from `/compute/providers`), `purposes` (list: `Compute`, and for AWS `Storage` and `Database`, and `Compute` when left out), `region`, and each credential the cloud names, as a field of its own key (`token`, `accessKeyId`, ...) | `{"ok": true, "name": "hetzner"}`. Geass stores the credentials and never shows them again. `400` when a required credential is missing or `project` is sent |
| `PATCH /connections/{name}` | Admin | `purposes`, `region`, and the credentials to replace (send only the ones that change. For temporary AWS credentials, send `accessKeyId`, `secretAccessKey` and `sessionToken` together, and `expiresAt`. For a PlanetScale connection, send `token`). A credential that is left out or empty keeps its value | `{"ok": true}`. The credentials are used by the next machine made or deleted. Geass checks replaced credentials again immediately. `POST /connections/{name}/verify` also refreshes the connection's status immediately |
| `DELETE /connections/{name}` | Admin | `confirmName`* | `{"ok": true}`. Removes the connection and its credentials. Refused while a pool or a machine uses it |
| `POST /connections/{name}/verify` | Admin | none | `{"ok": true}`. Asks the cloud again whether it accepts the credentials. Read `GET /connections/{name}` for the answer |
| `GET /pools` | Any (not a project token) | none | `{"items": [pool, ...]}` without servers |
| `GET /pools/{name}` | Any (not a project token) | none | One pool, with its servers under `members` |
| `POST /pools` | Admin | `name`*, `maxNodes`* (the cost cap), `connection` or `inventory` (a list of `{name, address, sshUser, sshPort?, sshKeySecret?}`) with `inventoryKey`, `region`, `size`, `fallbackSizes`, `fallbackRegions`, `image`, `spot`, `addressType` (`Public` or `Private`), `settings` (a JSON object), `placementRegion`, `placementZone`, `tags`, `reservedTags`, `storage` (`None` or `Allow`), `minNodes`, `autoscaling`, `scaleUpDelaySeconds`, `maxScaleUp`, `scaleDownUtilizationPercent`, `scaleDownAfterMinutes`, `scaleDownDelayAfterAddMinutes`, `minNodeLifetimeMinutes`, `spareNodes`, `orphanPolicy` (`Report` or `Delete`) | `{"ok": true, "name": "burst"}`. `400` without `maxNodes`, for a connection that is not for Compute or belongs to a project, and for a setting the cloud does not read |
| `PATCH /pools/{name}` | Admin | Any of the fields of `POST /pools`. A change to the placement replaces the region, site and tags together | `{"ok": true}`. `400` when it would change a pool from a cloud to servers or the other way |
| `DELETE /pools/{name}` | Admin | `confirmName`* | `{"ok": true}`. Deletes the pool, its servers and their machines |
| `POST /pools/{name}/resume` | Admin | none | `{"ok": true}`. Ends the pause of a pool that kept failing, and forgets the failures |
| `POST /servers` | Admin | `name` (made up for a machine at a cloud), `source` (`cloud` or `existing`, and `existing` when `address` is sent). For a cloud: `connection`*, `region`, `size`*, `image`, `settings`. For a server that you have: `address`*, `sshUser`*, `sshPort`, and `sshPrivateKey` or `sshKeySecret`*, `knownHosts`. Also `placementRegion`, `placementZone`, `tags`, `storage` (`None` or `Allow`, `Allow` by default) | `{"ok": true, "name": "server-x7k2m"}`. A machine at a cloud costs money until the server is removed |
| `GET /servers` | Any (not a project token) | none | `{"items": [{"name", "role", "phase", "message", "address", "source", "pool", "node", "joined", "cordoned", "cordonedBy", "canRetry", "canUpdateHostKeys", "canRemove"}]}`. `phase` is `Pending`, `Creating`, `Joining`, `Ready`, `Failed`, or `Deleting`. `message` is the error of a server that failed, and only an admin or an observer gets it |
| `POST /servers/{name}/retry` | Admin | none | `{"ok": true}`. `400` for a server whose `phase` is not `Failed` |
| `POST /servers/{name}/host-keys` | Admin | `knownHosts`* | `{"ok": true, "failed": false}`. `failed` says that the server is still `Failed`, so a retry is next. `400` for a machine that Geass created, and for lines that list no key for the address of the server |
| `DELETE /servers/{name}` | Admin | `confirmName`* | `{"ok": true}`. For a server that joined with the command from the console, also `name` and `uninstall`, the command to run on the machine. Refused for a server whose `role` is `control-plane`, and for a server that belongs to a pool |

A pool in a response has these fields:

- The settings of the pool: `name`, `cluster`, `connection`, `provider`, `inventory`, `region`, `size`,
  `fallbackSizes`, `fallbackRegions`, `image`, and `spot`. Also `addressType`, `settings`, `placement`, `storage`,
  `minNodes`, `maxNodes`, `autoscaling` (with every setting, defaults filled in), `orphanPolicy`, and `suspended`.
- The state of the pool: `phase`, `message`, `desiredNodes`, `nodes`, `readyNodes`, `pendingPods`, `activeSize`,
  `estimatedHourlyCost`, `consecutiveFailures`, `lastFailure`, `lastFailureAt`, `pausedUntil`, `lastScaleUp`,
  `lastScaleDown`, `orphans`, `fallbackStep`, and `createdAt`.

A server under `members` has `name`, `phase`, `message`, `ready`, `deleting`, `instanceId`, `address`, `size`, `region`,
`createdAt`, and `readyAt`.

#### Build runners

A [build runner](/docs/guides/build-runners/) is a place where Geass builds images. None of these routes is open to a
project token.

| Method and path | Who | Body | Returns |
| --- | --- | --- | --- |
| `GET /build-runners` | Any (not a project token) | `?project=`, `?org=` | `{"items": [runner, ...], "selected", "inherited"}`. `selected` is the selection at that level, and `inherited` is the runner without it |
| `GET /build-runners/{name}` | Any (not a project token) | none | One runner |
| `POST /build-runners` | Admin | `name`*, `type`* (`Servers`, `GitHubActions`, `BuildKit`, or `Depot`), `project`, and the fields of the type | `{"ok": true, "name": "depot"}`. Starts a test |
| `PATCH /build-runners/{name}` | Admin | The fields to change. A credential that is left out keeps its value | `{"ok": true}` |
| `POST /build-runners/{name}/test` | Admin | none | `{"ok": true}`. Read `state` for the result |
| `POST /build-runners/default` | Admin | `runner`*, `project` | `{"ok": true}`. Selects the runner of a project, or of your organization. `geass` is the built-in runner, and an empty string removes the selection |
| `DELETE /build-runners/{name}` | Admin | `confirmName`* | `{"ok": true}`. `409` while the runner is selected somewhere |

These are the fields of each type:

- All types: `timeoutMinutes` and `allowRequiredTags`. All types except `Servers`: `maxConcurrent`.
- `Servers`: `nodes`, `tags`, `maxMemory`, and `maxCPU`.
- `GitHubActions`: `runsOn` and `workflow`.
- `BuildKit`: `address`, `serverName`, `ca`, `cert`, and `key`.
- `Depot`: `depotProject` and `token`.

A response also has `state` (`Ready`, `Failed`, `Testing`, or `NotUsed`), `message`, `usedBy`, and `repositories`. It
never has a credential. To select the runner of a service, send `buildRunner` to `PATCH /apps/{name}`.

#### Templates and project tokens

| Method and path | Who | Body | Returns |
| --- | --- | --- | --- |
| `GET /templates` | Observer | none | `{"items": [template, ...]}` |
| `POST /templates` | Admin | `project`*, `environment`*, `name`*, `description` | Saves an environment as a template, without the values of secrets |
| `DELETE /templates/{id}` | Admin | none | `{"ok": true}`. Deletes a saved template |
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

`GET /api/v1/settings/addons` says which add-ons are on, and how each is doing. An add-on that is on and that has not
reported its state yet is `Installing` with the message "Waiting for the operator to report." Only an admin can call it.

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
`false` for `longhorn` after it is on. `retryPending` names the add-on whose retry Geass has not carried out yet.

To turn on sleep when idle and wait for it, send `POST /api/v1/settings/addons/serverless/save` with `{"enabled": true}`.
Then read `GET /api/v1/settings/addons` until its `state` is `Ready` or `Failed`.

### Service settings

`POST /api/v1/apps` and `PATCH /api/v1/apps/{name}` take the fields in the route table. They also take these fields:

- `repository`, `branch`, `connectionRef`, `dockerfile`, `context`, `waitForCI`, and `watchPatterns`, for a service
  built from a repository.
- `host`, `tls`, `dnsVerification`, `metrics`, `command`, `args`, `workingDir`, and `buildCache`.
- `routes`, the routes beside the main host. Send one `host` or `host/path` on each line. An empty string removes all
  of the routes.
- `buildRunner`, the [build runner](/docs/guides/build-runners/) of a service built from a repository. It applies from the
  next build. An empty string removes the selection.
- `commit`, for a service built from a repository. Geass builds only this commit and ignores later pushes. An empty
  string follows the branch again.
- `registryUsername` and `registryPassword`, a login to the registry of a service that runs an image. Send the two
  fields together. Geass never returns the password. `removeRegistryLogin` (`true`) removes the login.
- `autoscaling`, `minReplicas`, `maxReplicas`, and `targetCPU`.
- `readinessPath`, `readinessPort`, `readinessPeriod`, `readinessTimeout`, `readinessFailureThreshold`, and the same
  fields with a `liveness` prefix.
- `runOnTags`. Only an admin session can send this field. Geass refuses it from tokens.
- `project` and `environment` on a `PATCH`, which move the service.

A field that you leave out keeps its value. A switch is on when you send `true` or `"on"`. `cpu` must be one of `100m`,
`250m`, `500m`, `1`, or `2`. `memory` must be one of `128Mi`, `256Mi`, `512Mi`, `1Gi`, `2Gi`, or `4Gi`.

Geass splits `command` and `args` as a shell splits words. To keep a space inside an argument, quote that argument.
`host` and `routes` take effect immediately. `command`, `args`, `commit`, and the registry login apply at the next
deploy, or now with `"deploy": true`.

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
`connectionRef`. Geass stores `password` as a secret, apart from the other settings of the database. See
[Connect PlanetScale](/docs/guides/connectors/planetscale/).

### Events

`GET /api/v1/events` is a server-sent event stream. The stream sends `event: connected` first. Then it sends
`event: change` with `{"type":"change","resource":"apps","name":"storefront","op":"update"}`, and a `ping` every 25
seconds.

- `resource` is one of `projects`, `apps`, `databases`, `logical-databases`, `object-stores`, `deployments`,
  `builds`, `cloud-connections`, `clusters`, `platform-config`, `ha-readiness`, or `backup-archives`. It is
  `resources` for an object that the stream does not name.
- `op` is `add`, `update`, `delete`, `deploy`, `create`, or `retry-provision`.

Geass coalesces bursts for 250 milliseconds. So treat an event as "something changed, reload".

### Audit records

These routes read the [audit log](/docs/guides/audit-log/). Only an admin can call them. They refuse tokens with scopes.

| Route | Does |
| --- | --- |
| `GET /audit-records` | Returns `{"items": [...], "cursor": "..."}`, newest first. |
| `GET /audit-records/export` | Returns every record that matches, as a file. `format` is `csv` (the default) or `jsonl`. |

Both routes take these query parameters:

| Parameter | Meaning |
| --- | --- |
| `from`, `to` | A time, for example `2026-01-31T15:04:05Z`. `from` is included, and `to` is not. |
| `actor` | A part of the email of the person or of the name of the token, or the full ID. |
| `action` | An action, for example `apps.deploy`. `apps` matches every action that starts with `apps.`. |
| `project` | The ID of a project. |
| `result` | `succeeded`, `failed`, or `refused`. |

The list also takes `limit`, from 1 to 500, and `cursor`. The default `limit` is 100. To read the next page, send the `cursor` of the last page.
An empty `cursor` means that there are no older records.

```json title="A record"
{
  "id": "5f0c1d3e9a7b4c21",
  "time": "2026-12-24T10:15:04.120Z",
  "actorType": "user",
  "actorId": "usr_1a2b3c",
  "actor": "ada@example.com",
  "channel": "dashboard",
  "action": "apps.config.set",
  "targetKind": "apps",
  "target": "storefront",
  "project": "proj-1a2b3c4d",
  "environment": "production",
  "result": "succeeded",
  "status": 200,
  "sourceIp": "203.0.113.5",
  "fields": ["key", "value"]
}
```

If the connection of an export closes before the end, the file is not complete. Send the request again. In a CSV file, Geass puts `'` before a cell that a
spreadsheet could run as a formula.

### Usage

`GET /api/v1/usage` returns these fields:

- `cpuAllocatableMillis`, `memoryAllocatableBytes`, `nodes`, and `actualAvailable`.
- A `projects` list and a `platform` total.
- `regions`, when servers have regions.

Each project has `pods`, `cpuReservedMillis`, `memoryReservedBytes`, and `storageReservedBytes`. When metrics
are available, each project also has `cpuUsingMillis`, `memoryUsingBytes`, and `storageUsingBytes`, plus `shareOfCpu` and
`shareOfMemory` from 0 to 1. See [Usage and capacity](/docs/guides/usage-and-capacity/).

### Metrics and logs

Log history needs the logging add-on. See [Observability](/docs/guides/observability/).

`window` is `15m` (default), `1h`, `6h`, or `24h`. A response is `{"window","step","available","series":{...}}`. Each
series is a list of `{"t": unixSeconds, "v": number}` points. The series are:

- `cpu` (cores).
- `memory` (bytes, the total of every replica).
- `network` and `networkIn` (bytes per second).
- `memoryPerReplica` (bytes, services: the busiest replica).
- `requests` (per second, services).
- `storage` (bytes, databases).
- `nodeCpu` and `nodeMemory` (all your servers together).

When the metrics store cannot be reached or refuses the credentials of Geass,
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
- The project requires server tags. The shared log store never receives the logs of such a project, so only live logs
  work.

### Sign in from a program

A program that has no browser, for example the command line, signs in with OAuth device authorization (RFC 8628) at your
Geass account. The program shows a code, and a person approves the code in their Geass account. The program never gets
the person's password.

1. Ask the console where to sign in:

   ```bash title="Find the sign-in"
   provider=$(curl -fsS -X POST $GEASS/api/v1/auth/device -H "Content-Type: application/json" -d '{}' | jq .provider)
   ```

   ```json title="Response"
   {
     "provider": {
       "issuer": "https://console.app.example.com/auth/api",
       "clientId": "aBcD1234",
       "resource": "https://console.app.example.com",
       "deviceAuthorizationEndpoint": "https://console.app.example.com/auth/api/device/code",
       "tokenEndpoint": "https://console.app.example.com/auth/api/oauth2/token"
     }
   }
   ```

2. Start the sign-in. Send `client_id`, `resource`, and the scope `openid email profile offline_access` as a form to
   `deviceAuthorizationEndpoint`. The answer has `device_code`, `user_code`, `verification_uri`, `expires_in` (1800
   seconds), and `interval` (5 seconds).
3. Show the person `verification_uri` and `user_code`. The person signs in to their Geass account, checks that the code
   is the one that your program shows, and clicks **Approve**.
4. Poll `tokenEndpoint` with a form: `grant_type` `urn:ietf:params:oauth:grant-type:device_code`, `device_code`, and
   `client_id`. Wait at least `interval` seconds between polls.

   | Answer | Status | Body | Do |
   | --- | --- | --- | --- |
   | Waiting | `400` | `"error": "authorization_pending"` | Poll again after `interval` seconds |
   | Too fast | `400` | `"error": "slow_down"` | Wait 5 seconds longer between polls |
   | Approved | `200` | `access_token`, `refresh_token`, and `expires_in` | Keep both tokens |
   | Refused | `400` | `"error": "access_denied"` | Stop |
   | Expired | `400` | `"error": "expired_token"` | Start again |

5. Call the API at the console with `Authorization: Bearer <access_token>`. The token acts as the person, with their
   role in their first organization. To work in another organization, add the header `X-Geass-Organization` with its
   ID. Before it expires, renew it: send `grant_type` `refresh_token`, `refresh_token`, `client_id`, and
   `resource` to `tokenEndpoint`.

The access token works only for that organization's dashboard. When the person leaves the organization, or someone
removes them, renewing it fails.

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

```bash title="Require a server tag for a project, then see what is left to move"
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
| `POST /hooks/deploy/{token}` | The `gsh_` token in the path | `{"ok":true,"action":"build","service":"web"}` for a service built from a repository (its build starts over), or `"action":"deploy"` for any other (its pending changes are deployed). `404` `hook not found` for a token that is wrong, revoked, expired, or of another kind, or whose service is gone. `405` for any method but `POST`. `409` for a repository service with no build yet, never deployed, or pinned to a commit. `400` when your servers have no room. `429` (with `Retry-After`) when the hook ran less than 30 seconds ago, or after too many wrong URLs from one client |

A hook needs no cookie, no `Origin`, and no `Authorization` header. The secret in the path is the credential, and it is
good for that service only. Geass refuses a hook token as a Bearer token. See
[Deploy hooks](/docs/guides/users-and-tokens/#deploy-hooks).

## Writes and the dashboard

Each write of `/api/v1` runs the same handler as the dashboard. Geass turns the JSON body into the form that the
handler reads, and puts any error in the `{"error","code"}` shape. So the access rules, the validation messages, and
the shape of a success answer are the same as in the dashboard.

## Troubleshooting

**`400` `request origin could not be verified` on a cookie request.** Add an `Origin` header with the address of the
dashboard, or use a token.

**`401` on every call.** Make sure that the header is `Authorization: Bearer <token>` with no extra quotes, and that
the token has not expired. `GET /api/v1/me` is the quickest test.

**`403` `viewer role cannot access this` with an observer token.** An observer can read, including logs, but Geass
refuses any write with this message. Use an `admin` token or a project token.

**`403` `this token cannot access that endpoint`.** A project token called something outside its list. See
[Project tokens on /api/v1](#project-tokens-on-apiv1).

**`404` `not_found` for a path that looks right.** The resource name is wrong, or the path has a typo. Use the name or ID
of the resource, not its display name.

**`400` `there is no PUT /api/v1/...`.** The verb has no mapping. Use `PATCH` on `/apps/{name}`, `/databases/{name}`,
`/object-stores/{name}`, and `/projects/{name}`. Use `POST` for actions.

**A write returns `{"ok":true}` but nothing changed.** The change is pending. Deploy it. For a service, check `pending`
and `applied` in the response.

**A switch does not turn off.** On `/api/v1`, `false` leaves the field out, which keeps its value. Send the string that
the handler expects, for example `"scaleToZero": "off"`.

**`400` with a capacity message on deploy.** Your servers do not have room for the CPU and memory that the change
requests. See [Usage and capacity](/docs/guides/usage-and-capacity/).

## Related

- [People and API tokens](/docs/guides/users-and-tokens/)
- [Command line](/docs/guides/command-line/) and [CLI reference](/docs/reference/cli/)
- [MCP server](/docs/guides/mcp-server/) and [MCP tools](/docs/reference/mcp-tools/)
- [Projects and environments](/docs/guides/projects-and-environments/)
- [Observability](/docs/guides/observability/)
- [Security](/docs/operations/security/)
