---
title: "Go and TypeScript SDKs"
description: "Create projects, deploy templates, and manage services on Geass from your own program, with the official Go and TypeScript SDKs."
---

With an SDK, your program can create and manage resources on Geass. For example, your product can deploy a template for
each new customer. There are two official SDKs, and both use the [REST API](/docs/reference/rest-api/):

| Language | Package | Needs |
| --- | --- | --- |
| Go | `github.com/degoke/geass-go` | Go 1.24 or later |
| TypeScript and JavaScript | `@geass/sdk` | Node.js 18 or later, on a server |

## Before you begin

Create a workspace token with only the scopes that your program needs. See
[Tokens with scopes](/docs/guides/users-and-tokens/#tokens-with-scopes). The example on this page needs these settings:

- **Access**: **Selected scopes**, with `projects:write`, `projects:deploy`, and `templates:deploy`.
- **Projects**: **Only projects it creates**. The token then cannot see or change your other projects.

:::caution
Use the SDK on a server only. In a browser, everyone who opens the page can read the token. The TypeScript SDK refuses to
start in a browser.
:::

## Deploy a template for a customer

A template makes drafts. Deploy the environment to start them.

```ts title="TypeScript"
import { Geass } from "@geass/sdk";

const geass = new Geass({ url: "https://geass.example.com", token: process.env.GEASS_TOKEN! });

const { project } = await geass.projects.create({ displayName: "Customer 42" });
await geass.templates.deploy("n8n", { project, environment: "production" });
await geass.projects.deploy(project, { environment: "production" });
```

```go title="Go"
client, err := geass.New("https://geass.example.com", os.Getenv("GEASS_TOKEN"))
if err != nil {
	return err
}
project, err := client.Projects.Create(ctx, &geass.ProjectCreateParams{DisplayName: geass.Ptr("Customer 42")})
if err != nil {
	return err
}
target := &geass.TemplateDeployParams{Project: project.Project, Environment: "production"}
if _, err := client.Templates.Deploy(ctx, "n8n", target); err != nil {
	return err
}
_, err = client.Projects.Deploy(ctx, project.Project, &geass.ProjectDeployParams{Environment: "production"})
```

To find the ID of a template, call `geass.templates.list()`. This call needs the scope `templates:read`.

## Find a call

Each part of the API has its own group: `projects`, `apps`, `databases`, `logicalDatabases`, `buckets`, `templates`,
`servers`, and more. The comment of each call says which scope the call needs. A service is an `app` in the API.

These calls do more than one request:

- `apps.setSecret` encrypts the value before it sends the value, if your Geass has a key for secrets.
- `apps.waitUntilReady` waits until a service runs what you deployed. If the deploy fails, the call returns an error.
- `apps.streamLogs` and `projects.streamLogs` follow the logs until you leave the loop.

## Handle errors

An error has the HTTP status, a `code` for your program, and a message for a person:

```ts title="TypeScript"
import { GeassError } from "@geass/sdk";

try {
  await geass.apps.get("storefront");
} catch (error) {
  if (error instanceof GeassError && error.isNotFound) {
    // The service does not exist, or the token cannot see it.
  }
}
```

In Go, use `geass.IsNotFound(err)`, or `errors.As` with `*geass.Error`.

The SDK sends a read again when the server is not available for a moment. It does not send a write again, because the
first one might have worked. The exception is `429`: Geass did nothing with that request, so the SDK sends it again.

## Versions

The SDKs have the same version number as Geass. An SDK works with its own release of Geass and with later ones, within
the promise in [Stability](/docs/reference/rest-api/#stability).

## Related

- [People and API tokens](/docs/guides/users-and-tokens/)
- [REST API](/docs/reference/rest-api/)
- [Command line](/docs/guides/command-line/)
