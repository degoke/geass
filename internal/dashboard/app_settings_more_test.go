/*
Copyright 2026 Adegoke Adewoye. All rights reserved.
*/

package dashboard

import (
	"context"
	"net/http"
	"net/url"
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	geassv1alpha1 "github.com/degoke/geass/api/v1alpha1"
	"github.com/degoke/geass/pkg/platform"
)

func storedService(t *testing.T, srv *Server, name string) geassv1alpha1.GeassApp {
	t.Helper()
	var app geassv1alpha1.GeassApp
	require.NoError(t, srv.Client.Get(context.Background(), client.ObjectKey{Name: name, Namespace: platform.SystemNamespace}, &app))
	return app
}

func TestAStartArgumentCanHoldASpace(t *testing.T) {
	srv := &Server{Client: newFakeClient(serviceWithHost("web", ""))}

	rec := saveHostOf(t, srv, "web", url.Values{"command": {"node server.js"}, "args": {`--name "hello world" --port 80`}})

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	app := storedService(t, srv, "web")
	require.Equal(t, []string{"node", "server.js"}, app.Spec.Build.Command)
	require.Equal(t, []string{"--name", "hello world", "--port", "80"}, app.Spec.Build.Args)

	rec = saveHostOf(t, srv, "web", url.Values{"args": {`--name "open`}})
	require.Equal(t, http.StatusBadRequest, rec.Code)
	require.Equal(t, []string{"--name", "hello world", "--port", "80"}, storedService(t, srv, "web").Spec.Build.Args, "nothing was saved")
}

func TestAServiceServesMoreRoutesBesideItsHost(t *testing.T) {
	srv := &Server{Client: newFakeClient(serviceWithHost("web", "web.example.com"), serviceWithHost("api", "api.example.com"))}

	rec := saveHostOf(t, srv, "web", url.Values{formRoutes: {"www.example.com\nweb.example.com/docs\nhttps://Shop.example.com/"}})

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	app := storedService(t, srv, "web")
	require.Equal(t, []geassv1alpha1.GeassAppIngressRule{
		{Host: "web.example.com", Path: "/"},
		{Host: "www.example.com", Path: "/"},
		{Host: "web.example.com", Path: "/docs"},
		{Host: "shop.example.com", Path: "/"},
	}, app.Spec.Ingress.Rules, "the main route comes first, because the rules replace it")

	rec = saveHostOf(t, srv, "web", url.Values{"host": {"app.example.com"}})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	app = storedService(t, srv, "web")
	require.Equal(t, "app.example.com", app.Spec.Ingress.Rules[0].Host, "a new main host replaces the old one in the rules")
	require.Len(t, app.Spec.Ingress.Rules, 4)

	rec = saveHostOf(t, srv, "web", url.Values{formRoutes: {"api.example.com"}})
	require.Equal(t, http.StatusBadRequest, rec.Code, "a route is a hostname like any other")
	require.Contains(t, rec.Body.String(), errHostInUse)

	rec = saveHostOf(t, srv, "web", url.Values{formRoutes: {""}})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Empty(t, storedService(t, srv, "web").Spec.Ingress.Rules)
}

func TestAGitServiceCanBePinnedToACommit(t *testing.T) {
	app := serviceWithHost("web", "")
	app.Spec.Source = geassv1alpha1.GeassAppSource{Git: &geassv1alpha1.GeassAppGitSource{
		ConnectionRef: corev1.LocalObjectReference{Name: "github"}, Repository: "acme/web", Branch: "main",
	}}
	srv := &Server{Client: newFakeClient(app)}

	rec := saveHostOf(t, srv, "web", url.Values{formCommit: {"ABCDEF1234567"}})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Equal(t, "abcdef1234567", storedService(t, srv, "web").Spec.Source.Git.Commit)

	rec = saveHostOf(t, srv, "web", url.Values{formCommit: {"main"}})
	require.Equal(t, http.StatusBadRequest, rec.Code)

	rec = saveHostOf(t, srv, "web", url.Values{formCommit: {""}})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Empty(t, storedService(t, srv, "web").Spec.Source.Git.Commit)
}

func TestAPrivateImageIsPulledWithTheLoginSavedForTheService(t *testing.T) {
	app := serviceWithHost("web", "")
	app.Spec.Source = imageAppSource("ghcr.io/acme/web:1")
	srv := &Server{Client: newFakeClient(app)}
	ctx := context.Background()

	rec := saveHostOf(t, srv, "web", url.Values{formRegistryUsername: {"bot"}})
	require.Equal(t, http.StatusBadRequest, rec.Code, "a username needs a password")

	rec = saveHostOf(t, srv, "web", url.Values{formRegistryUsername: {"bot"}, formRegistryPassword: {"s3cret"}})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	stored := storedService(t, srv, "web")
	require.Equal(t, &corev1.LocalObjectReference{Name: "web-image-pull"}, stored.Spec.Source.Image.PullSecret)
	require.NotContains(t, rec.Body.String(), "s3cret")
	var login corev1.Secret
	require.NoError(t, srv.Client.Get(ctx, client.ObjectKey{Name: "web-image-pull", Namespace: platform.SystemNamespace}, &login))
	require.Equal(t, corev1.SecretTypeDockerConfigJson, login.Type)
	require.Contains(t, string(login.Data[corev1.DockerConfigJsonKey]), `"ghcr.io"`, "the login is for the registry of the image")

	rec = saveHostOf(t, srv, "web", url.Values{"image": {"ghcr.io/acme/web:2"}})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.NotNil(t, storedService(t, srv, "web").Spec.Source.Image.PullSecret, "a new tag keeps the login")

	rec = saveHostOf(t, srv, "web", url.Values{formRemoveRegistryLogin: {"on"}})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Nil(t, storedService(t, srv, "web").Spec.Source.Image.PullSecret)
	require.NoError(t, srv.Client.Get(ctx, client.ObjectKey{Name: "web-image-pull", Namespace: platform.SystemNamespace}, &corev1.Secret{}),
		"the running version still pulls with it: the operator deletes it once nothing deployed uses it")
}

// operatorWritesFirst is a dashboard whose first write of a service loses a race: just before it, another writer
// changes the stored service with change.
func operatorWritesFirst(t *testing.T, change func(*geassv1alpha1.GeassApp, client.Client)) *Server {
	t.Helper()
	raced := false
	srv, _ := serverIntercepting(t, interceptor.Funcs{
		Update: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.UpdateOption) error {
			if _, isApp := obj.(*geassv1alpha1.GeassApp); isApp && !raced {
				raced = true
				stored := &geassv1alpha1.GeassApp{}
				require.NoError(t, c.Get(ctx, client.ObjectKeyFromObject(obj), stored))
				change(stored, c)
			}
			return c.Update(ctx, obj, opts...)
		},
	}, serviceWithHost("web", "web.example.com"))
	return srv
}

func TestASaveIsNotLostWhenTheOperatorWritesTheStatusFirst(t *testing.T) {
	srv := operatorWritesFirst(t, func(stored *geassv1alpha1.GeassApp, c client.Client) {
		stored.Status.URL = "http://web.example.com"
		require.NoError(t, c.Status().Update(context.Background(), stored))
	})

	rec := saveHostOf(t, srv, "web", url.Values{"args": {`-text "hello world"`}, formRoutes: {"www.example.com"}})

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	app := storedService(t, srv, "web")
	require.Equal(t, []string{"-text", "hello world"}, app.Spec.Build.Args)
	require.Equal(t, "www.example.com", app.Spec.Ingress.Rules[1].Host)
	require.Equal(t, "http://web.example.com", app.Status.URL, "the operator's write is kept")
}

func TestASaveDoesNotOverwriteASpecSomebodyElseChanged(t *testing.T) {
	srv := operatorWritesFirst(t, func(stored *geassv1alpha1.GeassApp, c client.Client) {
		stored.Spec.Replicas = ptr.To(int32(4))
		require.NoError(t, c.Update(context.Background(), stored))
	})

	rec := saveHostOf(t, srv, "web", url.Values{"args": {"--fast"}})

	require.Equal(t, http.StatusBadRequest, rec.Code)
	app := storedService(t, srv, "web")
	require.Equal(t, int32(4), *app.Spec.Replicas, "the other change is kept")
	require.Empty(t, app.Spec.Build.Args)
}
