package dashboard

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	geassv1alpha1 "github.com/degoke/geass/api/v1alpha1"
	"github.com/degoke/geass/pkg/platform"
)

const testPEM = "-----BEGIN CERTIFICATE-----\nMIIB\n-----END CERTIFICATE-----"

func storedRunner(name string, spec geassv1alpha1.GeassBuildRunnerSpec) *geassv1alpha1.GeassBuildRunner {
	return &geassv1alpha1.GeassBuildRunner{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: platform.SystemNamespace}, Spec: spec}
}

func githubRunnerFor(name, project, org string) *geassv1alpha1.GeassBuildRunner {
	return storedRunner(name, geassv1alpha1.GeassBuildRunnerSpec{Type: geassv1alpha1.BuildRunnerGitHubActions, Project: project, Org: org})
}

func depotRunnerFor(name, project, org string) *geassv1alpha1.GeassBuildRunner {
	return storedRunner(name, geassv1alpha1.GeassBuildRunnerSpec{Type: geassv1alpha1.BuildRunnerDepot, Project: project, Org: org,
		Depot: &geassv1alpha1.GeassDepotRunner{ProjectID: "secret-depot-project", SecretRef: corev1.LocalObjectReference{Name: platform.BuildRunnerSecretName(name)}}})
}

func (f *matrixFixture) runners(t *testing.T, who *dashboardSessionInfo, query string) (v1BuildRunners, string) {
	t.Helper()
	rec := f.do(who, http.MethodGet, "/api/v1/build-runners"+query, nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var out v1BuildRunners
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
	return out, rec.Body.String()
}

func runnerNames(list v1BuildRunners) []string {
	names := make([]string, 0, len(list.Items))
	for _, item := range list.Items {
		names = append(names, item.Name)
	}
	return names
}

func (f *matrixFixture) runner(t *testing.T, name string) *geassv1alpha1.GeassBuildRunner {
	t.Helper()
	runner := &geassv1alpha1.GeassBuildRunner{}
	require.NoError(t, f.base.Get(context.Background(), key(name), runner))
	return runner
}

func TestABuildRunnerIsMadeChangedTestedAndRemoved(t *testing.T) {
	f := newMatrixFixture(t)
	call := func(path string, pairs ...string) *httptest.ResponseRecorder {
		return f.do(platformSession, http.MethodPost, "/api/build-runners/"+path, form(pairs...))
	}
	rec := call("create", "name", "bk", "type", "BuildKit", "address", "10.0.0.5:1234", "ca", testPEM, "cert", testPEM)
	require.Equal(t, http.StatusBadRequest, rec.Code)
	require.Contains(t, rec.Body.String(), "Send the client key")

	rec = call("create", "name", "bk", "type", "BuildKit", "address", "10.0.0.5:1234", "ca", testPEM, "cert", testPEM, "key", testPEM, "maxConcurrent", "3")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	runner := f.runner(t, "bk")
	require.Equal(t, "tcp://10.0.0.5:1234", runner.Spec.BuildKit.Address)
	require.Equal(t, int32(3), runner.Spec.MaxConcurrent)
	secret := &corev1.Secret{}
	require.NoError(t, f.base.Get(context.Background(), key("bk-build-runner"), secret))
	require.Equal(t, testPEM+"\n", string(secret.Data["key.pem"]))

	list, body := f.runners(t, platformSession, "")
	require.Equal(t, []string{"bk"}, runnerNames(list))
	require.Equal(t, "Testing", list.Items[0].State)
	require.True(t, list.Items[0].CanChange)
	require.NotContains(t, body, "BEGIN CERTIFICATE", "credentials are never shown again")
	require.Equal(t, "geass", list.Inherited)

	require.Equal(t, http.StatusOK, call("bk/update", "timeoutMinutes", "20", "key", "-----BEGIN KEY-----\nnew").Code)
	runner = f.runner(t, "bk")
	require.Equal(t, int32(20), runner.Spec.TimeoutMinutes)
	require.Equal(t, int32(3), runner.Spec.MaxConcurrent, "what is not sent stays")
	require.NotEmpty(t, runner.Annotations[platform.AnnotationTestBuildRunner], "new credentials are tested")
	require.NoError(t, f.base.Get(context.Background(), key("bk-build-runner"), secret))
	require.Contains(t, string(secret.Data["key.pem"]), "new")
	require.Equal(t, testPEM+"\n", string(secret.Data["ca.pem"]))

	before := runner.Annotations[platform.AnnotationTestBuildRunner]
	require.Equal(t, http.StatusOK, call("bk/test").Code)
	require.NotEqual(t, before, f.runner(t, "bk").Annotations[platform.AnnotationTestBuildRunner])

	require.Equal(t, http.StatusOK, call("default", "runner", "bk").Code)
	list, _ = f.runners(t, platformSession, "")
	require.Equal(t, "bk", list.Selected)
	require.Equal(t, []string{"the whole platform"}, list.Items[0].UsedBy)
	rec = call("bk/delete", "confirmName", "bk")
	require.Equal(t, http.StatusConflict, rec.Code)
	require.Contains(t, rec.Body.String(), "the whole platform")

	require.Equal(t, http.StatusOK, call("default", "runner", "").Code)
	require.Equal(t, http.StatusBadRequest, call("bk/delete").Code, "the name has to be typed")
	require.Equal(t, http.StatusOK, call("bk/delete", "confirmName", "bk").Code)
	require.Error(t, f.base.Get(context.Background(), key("bk-build-runner"), secret), "and its credentials go with it")
}

func TestBuildRunnersThatAreRefused(t *testing.T) {
	f := newMatrixFixture(t)
	admin := sessionIn(orgA, "", "admin")
	bk := func(address string) []string {
		return []string{"name", "bk", "type", "BuildKit", "address", address, "ca", testPEM, "cert", testPEM, "key", testPEM}
	}
	for name, tt := range map[string]struct {
		who  *dashboardSessionInfo
		form []string
		want string
	}{
		"the built-in name":           {platformSession, []string{"name", "geass", "type", "GitHubActions"}, "cannot be the name"},
		"no type":                     {platformSession, []string{"name", "x"}, "type must be"},
		"an address with a path":      {platformSession, bk("tcp://build.example.com:1234/x"), "address must be like"},
		"another scheme":              {platformSession, bk("unix:///run/buildkit.sock"), "address must be like"},
		"the operator's own address":  {platformSession, bk("127.0.0.1:1234"), "loopback"},
		"an organization's private":   {admin, bk("10.0.0.5:1234"), "private network"},
		"servers for an organization": {admin, []string{"name", "x", "type", "Servers"}, "only the platform's administrators"},
		"the tag rule for one":        {admin, []string{"name", "x", "type", "GitHubActions", "allowRequiredTags", "true"}, "only the platform's administrators"},
		"one for a member's workspace": {sessionIn(orgA, wsA1, "admin"), []string{"name", "x", "type", "GitHubActions"},
			"only an administrator of the whole organization"},
		"another organization's project": {sessionIn(orgB, "", "admin"), []string{"name", "x", "type", "GitHubActions", "project", "pa1"}, "project was not found"},
	} {
		t.Run(name, func(t *testing.T) {
			rec := f.do(tt.who, http.MethodPost, "/api/build-runners/create", form(tt.form...))
			require.GreaterOrEqual(t, rec.Code, 400)
			require.Contains(t, rec.Body.String(), tt.want)
		})
	}
	var list geassv1alpha1.GeassBuildRunnerList
	require.NoError(t, f.base.List(context.Background(), &list))
	require.Empty(t, list.Items)
}

func TestServersAreKeptForBuilds(t *testing.T) {
	f := newMatrixFixture(t)
	node := &corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: "big", Labels: map[string]string{platform.TagKeyPrefix + "gpu": "true"}}}
	f.add(t, node)
	var nodes corev1.NodeList
	require.NoError(t, f.base.List(context.Background(), &nodes))
	all := make([]string, 0, len(nodes.Items))
	for i := range nodes.Items {
		all = append(all, nodes.Items[i].Name)
	}
	rec := f.do(platformSession, http.MethodPost, "/api/build-runners/create", form("name", "fast", "type", "Servers", "nodes", strings.Join(all, ",")))
	require.Equal(t, http.StatusBadRequest, rec.Code)
	require.Contains(t, rec.Body.String(), "at least one server for the services")
	rec = f.do(platformSession, http.MethodPost, "/api/build-runners/create", form("name", "fast", "type", "Servers", "nodes", "big", "maxMemory", "8Gi"))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.NoError(t, f.base.Get(context.Background(), client.ObjectKey{Name: "big"}, node))
	require.Equal(t, "true", node.Labels[platform.TagKeyPrefix+"builds"])
	require.Equal(t, "true", node.Labels[platform.TagKeyPrefix+"gpu"], "the tags it had stay")
	require.Len(t, node.Spec.Taints, 1, "nothing else runs there")
	list, _ := f.runners(t, platformSession, "")
	require.Equal(t, []string{"builds"}, list.Items[0].Tags)
	require.Equal(t, "8Gi", list.Items[0].MaxMemory)

	rec = f.do(platformSession, http.MethodPost, "/api/build-runners/create", form("name", "other", "type", "Servers", "nodes", "gone"))
	require.Equal(t, http.StatusNotFound, rec.Code)
}

func TestAnOrganizationSeesItsBuildRunnersAndThePlatforms(t *testing.T) {
	f := newMatrixFixture(t)
	f.add(t, depotRunnerFor("shared", "", ""), depotRunnerFor("acme", "", orgA), githubRunnerFor("shop-gh", "pa1", ""), githubRunnerFor("beta", "", orgB))
	admin, member, other := sessionIn(orgA, "", "admin"), sessionIn(orgA, wsA1, "admin"), sessionIn(orgB, "", "admin")

	list, body := f.runners(t, admin, "")
	require.Equal(t, []string{"acme", "shared", "shop-gh"}, runnerNames(list))
	require.True(t, list.Items[0].CanChange)
	require.Equal(t, "secret-depot-project", list.Items[0].DepotProject)
	require.False(t, list.Items[1].CanChange)
	require.Empty(t, list.Items[1].DepotProject, "what the platform's runner is made of is the platform's")
	require.NotContains(t, body, "beta")
	list, _ = f.runners(t, member, "")
	require.False(t, list.Items[0].CanChange, "a member uses what the organization has, and does not decide it")
	list, _ = f.runners(t, other, "")
	require.Equal(t, []string{"beta", "shared"}, runnerNames(list))

	for _, name := range []string{"acme", "shop-gh"} {
		require.Equal(t, http.StatusNotFound, f.do(other, http.MethodGet, "/api/v1/build-runners/"+name, nil).Code)
		for _, verb := range []string{"update", "test", "delete"} {
			require.Equal(t, http.StatusNotFound, f.do(other, http.MethodPost, "/api/build-runners/"+name+"/"+verb, form("confirmName", name)).Code)
		}
	}
	require.GreaterOrEqual(t, f.do(admin, http.MethodPost, "/api/build-runners/shared/delete", form("confirmName", "shared")).Code, 400)
	require.Equal(t, http.StatusForbidden, f.do(member, http.MethodPost, "/api/build-runners/acme/update", form("maxConcurrent", "1")).Code)
	f.runner(t, "shared")
}

func TestSelectingABuildRunner(t *testing.T) {
	f := newMatrixFixture(t)
	f.add(t, depotRunnerFor("shared", "", ""), depotRunnerFor("acme", "", orgA), githubRunnerFor("shop-gh", "pa1", ""), githubRunnerFor("beta", "", orgB))
	admin, member := sessionIn(orgA, "", "admin"), sessionIn(orgA, wsA1, "admin")
	choose := func(who *dashboardSessionInfo, pairs ...string) *httptest.ResponseRecorder {
		return f.do(who, http.MethodPost, "/api/build-runners/default", form(pairs...))
	}

	require.Equal(t, http.StatusOK, choose(platformSession, "runner", "shared").Code)
	list, _ := f.runners(t, admin, "")
	require.Equal(t, "shared", list.Inherited)
	require.Equal(t, http.StatusOK, choose(admin, "runner", "acme").Code)
	require.Equal(t, http.StatusForbidden, choose(member, "runner", "acme").Code)
	list, _ = f.runners(t, admin, "?project=pa1")
	require.Equal(t, "acme", list.Inherited)
	require.Empty(t, list.Selected)
	require.Equal(t, http.StatusOK, choose(admin, "runner", "shop-gh", "project", "pa1").Code)
	list, _ = f.runners(t, admin, "?project=pa1")
	require.Equal(t, "shop-gh", list.Selected)

	rec := choose(admin, "runner", "beta", "project", "pa1")
	require.Equal(t, http.StatusBadRequest, rec.Code)
	require.Contains(t, rec.Body.String(), "There is no build runner beta", "another organization's is not there")
	require.Equal(t, http.StatusBadRequest, choose(admin, "runner", "shop-gh").Code, "a project's runner is not for the whole organization")
	require.Equal(t, http.StatusBadRequest, choose(platformSession, "runner", "acme").Code, "nor an organization's for the platform")
	require.Equal(t, http.StatusNotFound, choose(sessionIn(orgB, "", "admin"), "runner", "shared", "project", "pa1").Code)
	require.Equal(t, http.StatusNotFound, choose(admin, "runner", "shared", "org", orgB).Code)

	// A project that requires tags stays on its servers.
	project := &geassv1alpha1.GeassProject{}
	require.NoError(t, f.base.Get(context.Background(), key("pa1"), project))
	project.Spec.RequiredTags = []string{"pci"}
	require.NoError(t, f.base.Update(context.Background(), project))
	rec = choose(admin, "runner", "acme", "project", "pa1")
	require.Contains(t, rec.Body.String(), "requires servers with the tags pci")
	list, _ = f.runners(t, admin, "?project=pa1")
	require.NotEmpty(t, list.Items[0].Problem)
	require.Equal(t, http.StatusOK, choose(admin, "runner", "geass", "project", "pa1").Code, "the built-in runner is on them")
}

func TestAServiceSelectsItsBuildRunnerWithoutADeploy(t *testing.T) {
	f := newMatrixFixture(t)
	f.add(t, depotRunnerFor("acme", "", orgA), githubRunnerFor("beta", "", orgB))
	admin := sessionIn(orgA, "", "admin")
	update := func(runner string) *httptest.ResponseRecorder {
		return f.do(admin, http.MethodPost, "/api/apps/app-a1/update", form("buildRunner", runner))
	}
	require.Equal(t, http.StatusBadRequest, update("beta").Code)
	rec := update("acme")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), `"applied":"live"`)
	app := &geassv1alpha1.GeassApp{}
	require.NoError(t, f.base.Get(context.Background(), key("app-a1"), app))
	require.Equal(t, "acme", app.Spec.Build.Runner)
	require.Equal(t, http.StatusConflict, f.do(admin, http.MethodPost, "/api/build-runners/acme/delete", form("confirmName", "acme")).Code)
	require.Equal(t, http.StatusOK, update("").Code)
}

func TestAPlatformRunnerOnGitHubShowsOnlyTheCallersRepositories(t *testing.T) {
	runner := githubRunnerFor("gh", "", "")
	runner.Status.Repositories = []geassv1alpha1.GeassBuildRunnerRepository{
		{Repository: "acme/api", DefaultBranch: "main", MissingWorkflow: true, Message: "add the file"}, {Repository: "beta/hidden", Ready: true},
	}
	runner.Status.Conditions = []metav1.Condition{{Type: geassv1alpha1.ConditionBuildRunnerReady, Status: metav1.ConditionFalse, Message: "beta/hidden"}}
	sees := func(repository string) bool { return repository == "acme/api" }
	view := buildRunnerView(as(Tenant{Org: orgA}), runner, true, sees)
	require.Equal(t, "Failed", view.State)
	require.Len(t, view.Repositories, 1)
	require.Contains(t, view.Repositories[0].WorkflowURL, "https://github.com/acme/api/new/main?filename=")
	encoded, err := json.Marshal(view)
	require.NoError(t, err)
	require.NotContains(t, string(encoded), "hidden")
}

func TestAnOrganizationAndAProjectTakeTheirBuildRunnersWithThem(t *testing.T) {
	f := newMatrixFixture(t)
	gamma := f.createOrg(t, "Gamma", "org_gamma")
	f.add(t, depotRunnerFor("gamma-depot", "", gamma), githubRunnerFor("shop-gh", "pa1", ""))
	rec := f.do(platformSession, http.MethodPost, "/api/orgs/"+gamma+"/delete", form("confirmName", gamma))
	require.Equal(t, http.StatusConflict, rec.Code)
	require.Contains(t, rec.Body.String(), "the build runner gamma-depot")
}
