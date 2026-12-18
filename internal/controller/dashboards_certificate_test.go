package controller

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

func dashboardsCertificateClient(t *testing.T, applied map[string]map[string]any, objs ...client.Object) client.Client {
	t.Helper()
	scheme := runtime.NewScheme()
	require.NoError(t, clientgoscheme.AddToScheme(scheme))
	return fake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).WithInterceptorFuncs(interceptor.Funcs{
		Apply: func(_ context.Context, _ client.WithWatch, obj runtime.ApplyConfiguration, _ ...client.ApplyOption) error {
			raw, err := json.Marshal(obj)
			require.NoError(t, err)
			fields := map[string]any{}
			require.NoError(t, json.Unmarshal(raw, &fields))
			applied[fields["kind"].(string)] = fields
			return nil
		},
	}).Build()
}

func TestTheCustomersDashboardsGetAWildcardCertificateOverCloudflareDNS(t *testing.T) {
	applied := map[string]map[string]any{}
	secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "dashboards", Namespace: "geass-control-planes"},
		Data: map[string][]byte{"domain": []byte("app.example.com"), "cloudflare-api-token": []byte("t"), "acme-email": []byte("ops@example.com")}}
	d := &DashboardsCertificate{Client: dashboardsCertificateClient(t, applied, secret), Namespace: "geass-control-planes"}
	require.NoError(t, d.Ensure(context.Background()))

	issuer := applied["Issuer"]["spec"].(map[string]any)["acme"].(map[string]any)
	require.Equal(t, "https://acme-v02.api.letsencrypt.org/directory", issuer["server"])
	require.Equal(t, "ops@example.com", issuer["email"])
	solver := issuer["solvers"].([]any)[0].(map[string]any)["dns01"].(map[string]any)["cloudflare"].(map[string]any)
	require.Equal(t, map[string]any{"name": "dashboards", "key": "cloudflare-api-token"}, solver["apiTokenSecretRef"])

	cert := applied["Certificate"]["spec"].(map[string]any)
	require.Equal(t, []any{"*.app.example.com"}, cert["dnsNames"])
	require.Equal(t, map[string]any{"kind": "Issuer", "name": "geass-dashboards"}, cert["issuerRef"])
	require.Equal(t, "geass-dashboards-tls", cert["secretName"])

	route := applied["IngressRoute"]["spec"].(map[string]any)
	require.Equal(t, map[string]any{"secretName": "geass-dashboards-tls"}, route["tls"])
	require.Equal(t, "geass-control-planes", applied["IngressRoute"]["metadata"].(map[string]any)["namespace"])
}

func TestWithoutADashboardsDomainNoCertificateIsMade(t *testing.T) {
	applied := map[string]map[string]any{}
	d := &DashboardsCertificate{Client: dashboardsCertificateClient(t, applied), Namespace: "geass-control-planes"}
	require.NoError(t, d.Ensure(context.Background()))
	require.Empty(t, applied)
}
