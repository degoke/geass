package geass

import (
	"os"
	"testing"
)

// These run against a real Geass. `make sdk-test` starts one and sets the variables.

func live(t *testing.T, variable string) *Client {
	t.Helper()
	if os.Getenv(variable) == "" {
		t.Skip(variable + " is not set")
	}
	client, err := New(os.Getenv(variable), os.Getenv("GEASS_TEST_TOKEN"))
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func must[T any](t *testing.T) func(*T, error) *T {
	return func(value *T, err error) *T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
}

func TestLive(t *testing.T) {
	client, ctx := live(t, "GEASS_TEST_URL"), t.Context()

	me := must[Identity](t)(client.Me(ctx))
	if !me.OnlyCreated || len(me.Scopes) == 0 {
		t.Fatalf("the token is %+v", me)
	}
	project := must[ProjectCreated](t)(client.Projects.Create(ctx, &ProjectCreateParams{DisplayName: Ptr("Go customer")})).Project
	templates := must[TemplateList](t)(client.Templates.List(ctx))
	made := must[TemplateDeployed](t)(client.Templates.Deploy(ctx, templates.Items[0].ID, &TemplateDeployParams{Project: project, Environment: "production"}))
	if len(made.Created) == 0 {
		t.Fatal("the template made nothing")
	}

	app := must[Created](t)(client.Apps.Create(ctx, &AppCreateParams{Project: project, Environment: "production", Source: "image", Image: Ptr("nginx:1.27"), Name: Ptr("go-web")})).Name
	must[AppChange](t)(client.Apps.Update(ctx, app, &AppUpdateParams{Port: Ptr(8081)}))
	must[ConfigChange](t)(client.Apps.SetVariable(ctx, app, &AppSetVariableParams{Key: "MODE", Value: "live"}))
	must[SecretsChange](t)(client.Apps.SetSecret(ctx, app, "KEY", "secret"))
	variables := must[Variables](t)(client.Apps.Variables(ctx, app))
	if variables.Config["MODE"] != "live" || len(variables.Secrets) != 1 {
		t.Errorf("the variables are %+v", variables)
	}
	detail := must[AppDetail](t)(client.Apps.Get(ctx, app))
	if detail.Resource.Project != project || detail.Spec.Port != 8081 {
		t.Errorf("read %+v", detail)
	}
	must[AppStatus](t)(client.Apps.Status(ctx, app))
	listed := must[AppList](t)(client.Apps.List(ctx, &AppListParams{Project: Ptr(project)}))
	if len(listed.Items) < 1 {
		t.Error("the project has no services")
	}
	must[DeployedCount](t)(client.Projects.Deploy(ctx, project, &ProjectDeployParams{Environment: "production"}))

	if _, err := client.Users.List(ctx); !IsForbidden(err) {
		t.Errorf("the token reads users: %v", err)
	}
	if _, err := client.Projects.Get(ctx, "payments"); !IsNotFound(err) {
		t.Errorf("the token sees a project that it did not make: %v", err)
	}
	must[Done](t)(client.Apps.Delete(ctx, app))
	must[Done](t)(client.Projects.Delete(ctx, project))
}

func TestLiveSealed(t *testing.T) {
	client := live(t, "GEASS_TEST_SEALED_URL")
	must[SecretsChange](t)(client.Apps.SetSecret(t.Context(), "web", "KEY", "a sëcret"))
}
