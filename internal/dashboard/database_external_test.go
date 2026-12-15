package dashboard

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	geassv1alpha1 "github.com/degoke/geass/api/v1alpha1"
	"github.com/degoke/geass/pkg/platform"
)

const testRDSHost = "orders.abc123.eu-north-1.rds.amazonaws.com"

// rdsTestPassword has the characters a URI must escape. It is built at run time so that secret scanners do not take it
// for a real login.
var rdsTestPassword = strings.Join([]string{"p@ss", "w/rd#1"}, ":")

func newRDSDraft(name string) *geassv1alpha1.GeassDatabase {
	db := &geassv1alpha1.GeassDatabase{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: platform.SystemNamespace, UID: "rds-uid"},
		Spec: geassv1alpha1.GeassDatabaseSpec{
			Project:     testProjectName,
			Environment: geassv1alpha1.EnvironmentProduction,
			Engine:      geassv1alpha1.DatabaseEnginePostgres,
			Placement:   geassv1alpha1.DatabasePlacementExternal,
			Provider:    geassv1alpha1.DatabaseProviderAWS,
			Mode:        geassv1alpha1.DatabaseModeConnect,
		},
	}
	platform.InitializePendingCreated(&db.ObjectMeta)
	return db
}

func rdsForm(overrides url.Values) url.Values {
	form := url.Values{
		"engine": {"MySQL"}, "host": {testRDSHost}, "port": {"3306"},
		"databaseName": {"orders"}, "username": {"app"}, "password": {rdsTestPassword},
	}
	maps.Copy(form, overrides)
	return form
}

func rdsPasswordSecret(t *testing.T, srv *Server, name string) *corev1.Secret {
	t.Helper()
	secret := &corev1.Secret{}
	require.NoError(t, srv.Client.Get(context.Background(), client.ObjectKey{Name: name + "-external", Namespace: platform.SystemNamespace}, secret))
	return secret
}

func TestAWSDatabaseDraftConnectsWithoutACloudConnection(t *testing.T) {
	srv := &Server{Client: newFakeClient()}

	postDraftCreate(t, srv, "/databases/create", url.Values{
		"project": {testProjectName}, "environment": {"production"}, "engine": {"Postgres"},
		"placement": {"External"}, "provider": {"AWS"}, "draft": {"1"}, "name": {"rds-draft"},
	})
	stored := storedDatabase(t, srv, "rds-draft")
	require.Equal(t, geassv1alpha1.DatabaseModeConnect, stored.Spec.Mode)
	require.Nil(t, stored.Spec.ConnectionRef)
}

func TestAWSDatabaseCannotBeCreatedByGeass(t *testing.T) {
	srv := &Server{Client: newFakeClient()}
	form := url.Values{
		"project": {testProjectName}, "environment": {"production"}, "engine": {"Postgres"},
		"placement": {"External"}, "provider": {"AWS"}, "mode": {"Create"}, "draft": {"1"}, "name": {"rds-create"},
	}
	req := withOrigin(httptest.NewRequest(http.MethodPost, "/api/databases/create", strings.NewReader(form.Encode())))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	rec := httptest.NewRecorder()
	srv.handleAPI(rec, req)
	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
}

func TestExternalDatabaseSettingsSaveTheConnectionAndKeepThePasswordOutOfTheSpec(t *testing.T) {
	srv := &Server{Client: newFakeClient(newRDSDraft("orders-db"))}

	rec := updateDatabaseSettings(t, srv, "orders-db", rdsForm(nil))
	require.Less(t, rec.Code, http.StatusBadRequest, rec.Body.String())

	stored := storedDatabase(t, srv, "orders-db")
	require.Equal(t, geassv1alpha1.DatabaseEngineMySQL, stored.Spec.Engine)
	require.Equal(t, geassv1alpha1.DatabaseModeConnect, stored.Spec.Mode)
	require.Equal(t, testRDSHost, stored.Spec.ExternalHost)
	require.Equal(t, int32(3306), stored.Spec.ExternalPort)
	require.Equal(t, "orders", stored.Spec.DatabaseName)
	require.Equal(t, "app", stored.Spec.Username)
	require.Equal(t, &corev1.SecretKeySelector{LocalObjectReference: corev1.LocalObjectReference{Name: "orders-db-external"}, Key: platform.ConnectionKeyPassword}, stored.Spec.PasswordSecretRef)

	spec, err := json.Marshal(stored.Spec)
	require.NoError(t, err)
	require.NotContains(t, string(spec), rdsTestPassword)
	for key, value := range stored.Annotations {
		require.NotContains(t, value, rdsTestPassword, key)
	}

	secret := rdsPasswordSecret(t, srv, "orders-db")
	require.Equal(t, rdsTestPassword, string(secret.Data[platform.ConnectionKeyPassword]))
	require.Len(t, secret.OwnerReferences, 1)
	require.Equal(t, "orders-db", secret.OwnerReferences[0].Name)
}

func TestExternalDatabaseSettingsKeepTheSavedPasswordWhenNoneIsEntered(t *testing.T) {
	srv := &Server{Client: newFakeClient(newRDSDraft("orders-db"))}
	require.Less(t, updateDatabaseSettings(t, srv, "orders-db", rdsForm(nil)).Code, http.StatusBadRequest)

	rec := updateDatabaseSettings(t, srv, "orders-db", rdsForm(url.Values{"password": {""}, "username": {"reporting"}}))
	require.Less(t, rec.Code, http.StatusBadRequest, rec.Body.String())
	require.Equal(t, "reporting", storedDatabase(t, srv, "orders-db").Spec.Username)
	require.Equal(t, rdsTestPassword, string(rdsPasswordSecret(t, srv, "orders-db").Data[platform.ConnectionKeyPassword]))
}

func TestExternalDatabaseSettingsRefuseAnIncompleteOrMalformedConnection(t *testing.T) {
	cases := map[string]struct {
		form    url.Values
		message string
	}{
		"no host":          {url.Values{"host": {""}}, "Host is required"},
		"host with scheme": {url.Values{"host": {"postgres://" + testRDSHost}}, "Host must be a hostname or IP address"},
		"host with port":   {url.Values{"host": {testRDSHost + ":5432"}}, "Host must be a hostname or IP address"},
		"bad port":         {url.Values{"port": {"70000"}}, "Port must be a number from 1 to 65535"},
		"no username":      {url.Values{"username": {" "}}, "Username is required"},
		"no password":      {url.Values{"password": {""}}, "Password is required"},
		"other engine":     {url.Values{"engine": {"Redis"}}, "Engine must be Postgres or MySQL"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			srv := &Server{Client: newFakeClient(newRDSDraft("orders-db"))}

			rec := updateDatabaseSettings(t, srv, "orders-db", rdsForm(tc.form))
			require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
			require.Contains(t, rec.Body.String(), tc.message)

			stored := storedDatabase(t, srv, "orders-db")
			require.Empty(t, stored.Spec.ExternalHost)
			require.Nil(t, stored.Spec.PasswordSecretRef)
			err := srv.Client.Get(context.Background(), client.ObjectKey{Name: "orders-db-external", Namespace: platform.SystemNamespace}, &corev1.Secret{})
			require.Error(t, err, "a refused save stores no password")
		})
	}
}

func TestExternalDatabaseDeployWaitsForTheConnection(t *testing.T) {
	srv := &Server{Client: newFakeClient(newRDSDraft("orders-db"))}
	deploy := func() *httptest.ResponseRecorder {
		req := withOrigin(httptest.NewRequest(http.MethodPost, "/api/databases/orders-db/deploy", nil))
		req.Header.Set("Accept", "application/json")
		rec := httptest.NewRecorder()
		srv.handleDatabaseDeploy(rec, req, "orders-db")
		return rec
	}

	rec := deploy()
	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), "Enter the host, username, and password in settings before you deploy")
	require.False(t, storedDatabase(t, srv, "orders-db").Spec.Deploy.Enabled)

	require.Less(t, updateDatabaseSettings(t, srv, "orders-db", rdsForm(nil)).Code, http.StatusBadRequest)
	rec = deploy()
	require.Less(t, rec.Code, http.StatusBadRequest, rec.Body.String())
	require.True(t, storedDatabase(t, srv, "orders-db").Spec.Deploy.Enabled)
}
