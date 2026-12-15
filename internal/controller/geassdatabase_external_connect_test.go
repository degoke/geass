package controller

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	geassv1alpha1 "github.com/degoke/geass/api/v1alpha1"
	"github.com/degoke/geass/pkg/platform"
)

// An existing AWS database is connected to with what the dashboard stored: no cloud connection is needed, and a password with
// characters that mean something in an address still gives an address that reads back to it.
func TestExternalConnectDatabaseWritesItsConnectionWithoutACloudConnection(t *testing.T) {
	password := strings.Join([]string{"p@ss", "w/rd#1?"}, ":")
	cases := []struct {
		engine     geassv1alpha1.GeassDatabaseEngine
		port       int32
		wantScheme string
		wantPort   string
	}{
		{engine: geassv1alpha1.DatabaseEnginePostgres, wantScheme: "postgresql", wantPort: platform.PostgresDefaultPort},
		{engine: geassv1alpha1.DatabaseEngineMySQL, port: 3307, wantScheme: "mysql", wantPort: "3307"},
	}
	for _, tc := range cases {
		t.Run(string(tc.engine), func(t *testing.T) {
			db := &geassv1alpha1.GeassDatabase{
				ObjectMeta: metav1.ObjectMeta{Name: testDBName, Namespace: platform.SystemNamespace, Finalizers: []string{databaseFinalizer}},
				Spec: geassv1alpha1.GeassDatabaseSpec{
					Project:      testProjectName,
					Environment:  testEnvDev,
					Engine:       tc.engine,
					Placement:    geassv1alpha1.DatabasePlacementExternal,
					Provider:     geassv1alpha1.DatabaseProviderAWS,
					Mode:         geassv1alpha1.DatabaseModeConnect,
					ExternalHost: "orders.abc123.eu-north-1.rds.amazonaws.com",
					ExternalPort: tc.port,
					DatabaseName: "orders",
					Username:     "app",
					PasswordSecretRef: &corev1.SecretKeySelector{
						LocalObjectReference: corev1.LocalObjectReference{Name: testDBName + "-external"},
						Key:                  platform.ConnectionKeyPassword,
					},
				},
			}
			stored := &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{Name: testDBName + "-external", Namespace: platform.SystemNamespace},
				Data:       map[string][]byte{platform.ConnectionKeyPassword: []byte(password)},
			}
			project, cluster := readyProjectCluster(testProjectName, testEnvDev)
			scheme := runtime.NewScheme()
			require.NoError(t, geassv1alpha1.AddToScheme(scheme))
			require.NoError(t, corev1.AddToScheme(scheme))
			r := &GeassDatabaseReconciler{
				Client: fake.NewClientBuilder().WithScheme(scheme).WithObjects(db, stored, project, cluster).
					WithStatusSubresource(&geassv1alpha1.GeassDatabase{}, &geassv1alpha1.GeassProject{}, &geassv1alpha1.GeassCluster{}).Build(),
				Scheme: scheme,
			}

			_, err := r.Reconcile(context.Background(), requestFor(db))
			require.NoError(t, err)
			var updated geassv1alpha1.GeassDatabase
			require.NoError(t, r.Get(context.Background(), client.ObjectKeyFromObject(db), &updated))
			require.True(t, platform.IsConditionTrue(updated.Status.Conditions, platform.ConditionReady), readyConditionMessage(updated.Status.Conditions))

			secret := &corev1.Secret{}
			require.NoError(t, r.Get(context.Background(), client.ObjectKey{Name: testDBName + "-connection", Namespace: testDevTargetNS}, secret))
			require.Equal(t, password, string(secret.Data[platform.ConnectionKeyPassword]))
			require.Equal(t, tc.wantPort, string(secret.Data[platform.ConnectionKeyPort]))
			parsed, err := url.Parse(string(secret.Data[platform.ConnectionKeyURI]))
			require.NoError(t, err)
			require.Equal(t, tc.wantScheme, parsed.Scheme)
			got, _ := parsed.User.Password()
			require.Equal(t, password, got)
			require.Equal(t, "app", parsed.User.Username())
			require.Equal(t, "orders.abc123.eu-north-1.rds.amazonaws.com:"+tc.wantPort, parsed.Host)
			require.Equal(t, "/orders", parsed.Path)
		})
	}
}
