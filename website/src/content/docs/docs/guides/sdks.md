---
title: "Go SDK"
description: "Create projects, deploy templates, and manage services on Geass from your own program, with the official Go SDK."
---

With the Go SDK, your program can create and manage resources on Geass. For example, your product can deploy a template
for each new customer. The SDK uses the [REST API](/docs/reference/rest-api/). For other languages, use the REST API
directly.

## Before you begin

Install Go 1.24 or later. Then add the SDK to your program:

```bash
go get github.com/degoke/geass-go
```

Create a workspace token with only the scopes that your program needs. See
[Tokens with scopes](/docs/guides/users-and-tokens/#tokens-with-scopes). The example on this page needs these settings:

- **Access**: **Selected scopes**, with `projects:write`, `projects:deploy`, and `templates:deploy`.
- **Projects**: **Only projects it creates**. The token then cannot see or change your other projects.

## Deploy a template for a customer

A template makes drafts. Deploy the environment to start them.

```go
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

To find the ID of a template, call `client.Templates.List(ctx)`. This call needs the scope `templates:read`.

## Find a call

Each part of the API has its own group: `Projects`, `Apps`, `Databases`, `LogicalDatabases`, `Buckets`, `BuildRunners`,
`Templates`, `Servers`, and more. The comment of each call says which scope the call needs. A service is an `app` in
the API.

These calls do more than one request:

- `Apps.SetSecret` encrypts the value before it sends the value, if your Geass has a key for secrets.
- `Apps.WaitUntilReady` waits until a service runs what you deployed. If the deploy fails, the call returns an error.
- `Apps.StreamLogs` and `Projects.StreamLogs` follow the logs until you leave the loop.

## Handle errors

An error has the HTTP status, a `code` for your program, and a message for a person. To read them, use
`errors.As` with `*geass.Error`. To know that a resource does not exist, use `geass.IsNotFound(err)`.

The SDK sends a read again when the server is not available for a moment. It does not send a write again, because the
first one might have worked. The exception is `429`: Geass did nothing with that request, so the SDK sends it again.

## Versions

The SDK has the same version number as Geass. It works with its own release of Geass and with later ones, within the
promise in [Stability](/docs/reference/rest-api/#stability).

## Related

- [People and API tokens](/docs/guides/users-and-tokens/)
- [REST API](/docs/reference/rest-api/)
- [Command line](/docs/guides/command-line/)
