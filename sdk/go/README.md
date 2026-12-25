# Geass Go SDK

Create projects, deploy templates, and manage services on [Geass](https://rungeass.com) from Go.

```bash
go get github.com/degoke/geass-go
```

```go
client, err := geass.New("https://geass.example.com", os.Getenv("GEASS_TOKEN"))
if err != nil {
	return err
}
project, err := client.Projects.Create(ctx, &geass.ProjectCreateParams{DisplayName: geass.Ptr("Customer 42")})
```

Make the token in the dashboard, in **Settings** > **Tokens**, with only the scopes that the program needs. The comment of
each call says its scope.

The package has no dependencies. It needs Go 1.24 or later. Read the
[guide](https://rungeass.com/docs/guides/sdks/).

Each release of Geass publishes this repository again, with the same version number. A change that is made only here is
lost at the next release.
