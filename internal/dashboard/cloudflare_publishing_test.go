package dashboard

import (
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	geassv1alpha1 "github.com/degoke/geass/api/v1alpha1"
	"github.com/degoke/geass/pkg/platform"
)

const (
	consoleAddress = "https://console.example.net"
	customerZone   = "example.com"
)

func hostedConfig() *geassv1alpha1.GeassPlatformConfig {
	return &geassv1alpha1.GeassPlatformConfig{
		ObjectMeta: metav1.ObjectMeta{Name: platform.HAReadinessName, Namespace: platform.SystemNamespace},
		Spec:       geassv1alpha1.GeassPlatformConfigSpec{DashboardURL: consoleAddress},
	}
}

func publicNode(name, address string) *corev1.Node {
	node := readyNode(name)
	node.Status.Addresses = []corev1.NodeAddress{{Type: corev1.NodeExternalIP, Address: address}}
	return node
}

func cloudflareForm(extra url.Values) url.Values {
	form := url.Values{"apiToken": {"token"}, "accountId": {"acct"}, "zoneId": {"zone-1"}, "zoneName": {"Example.com"}}
	maps.Copy(form, extra)
	return form
}

func storedConfig(t *testing.T, c client.Client) geassv1alpha1.GeassPlatformConfig {
	t.Helper()
	var config geassv1alpha1.GeassPlatformConfig
	require.NoError(t, c.Get(t.Context(), client.ObjectKeyFromObject(hostedConfig()), &config))
	return config
}

func TestConnectingCloudflareOnHostedGeassPublishesServices(t *testing.T) {
	c := newFakeClient(hostedConfig(), publicNode("w1", "203.0.113.10"))
	srv := &Server{Client: c, Hosted: true, HTTPClient: cloudflareAPIStub(t, true, nil)}

	rec := saveCloudflareSettings(srv, cloudflareForm(url.Values{"exposure": {"ingress"}, "address": {""}}))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	config := storedConfig(t, c)
	require.Equal(t, customerZone, config.Spec.RootDomain)
	require.Equal(t, geassv1alpha1.DashboardExposureIngress, config.Spec.DashboardExposure)
	require.Empty(t, config.Spec.ServiceAddress, "the detected address is followed, not frozen")
	require.Equal(t, consoleAddress, config.Spec.DashboardURL)

	rec = saveCloudflareSettings(srv, cloudflareForm(url.Values{"exposure": {"cloudflare-tunnel"}}))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	config = storedConfig(t, c)
	require.True(t, platform.CloudflareTunnelMode(config))
	require.Equal(t, consoleAddress, config.Spec.DashboardURL)

	config.Spec.TunnelCNAMETarget = "tunnel-1.cfargotunnel.com"
	require.NoError(t, c.Update(t.Context(), &config))
	rec = saveCloudflareSettings(srv, url.Values{"keepExisting": {"true"}, "accountId": {"acct"}, "zoneId": {"zone-1"}, "exposure": {"ingress"}, "address": {"203.0.113.99"}})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	config = storedConfig(t, c)
	require.False(t, platform.CloudflareTunnelMode(config))
	require.Empty(t, config.Spec.TunnelCNAMETarget)
	require.Equal(t, "203.0.113.99", config.Spec.ServiceAddress)

	clearReq := withOrigin(httptest.NewRequest(http.MethodPost, "/api/settings/cloudflare/clear", nil))
	clearReq.Header.Set("Accept", "application/json")
	srv.handlePlatformCloudflareClear(httptest.NewRecorder(), clearReq)
	config = storedConfig(t, c)
	require.False(t, platform.CloudflareConfigured(config))
	require.Empty(t, config.Spec.RootDomain)
	require.Empty(t, config.Spec.DashboardExposure)
	require.Empty(t, config.Spec.ServiceAddress)
	require.Equal(t, consoleAddress, config.Spec.DashboardURL)
}

func TestHostedCloudflareSettingsThatCannotWorkAreNotSaved(t *testing.T) {
	for name, tt := range map[string]struct {
		form url.Values
		want string
	}{
		"no public address is known": {url.Values{"exposure": {"ingress"}, "address": {""}}, "Enter the public IP address of a server"},
		"a private address":          {url.Values{"exposure": {"ingress"}, "address": {"192.168.1.5"}}, "public IPv4 address"},
		"a zone that is no domain":   {url.Values{"exposure": {"cloudflare-tunnel"}, "zoneName": {"not a domain"}}, "not a domain"},
	} {
		t.Run(name, func(t *testing.T) {
			c := newFakeClient(hostedConfig(), publicNode("w1", "10.0.0.5"))
			srv := &Server{Client: c, Hosted: true, HTTPClient: cloudflareAPIStub(t, true, nil)}

			rec := saveCloudflareSettings(srv, cloudflareForm(tt.form))

			require.Equal(t, http.StatusBadRequest, rec.Code)
			require.Contains(t, rec.Body.String(), tt.want)
			require.False(t, platform.CloudflareConfigured(storedConfig(t, c)))
			err := c.Get(t.Context(), client.ObjectKey{Name: platform.PlatformCloudflareSecretName, Namespace: platform.SystemNamespace}, &corev1.Secret{})
			require.True(t, client.IgnoreNotFound(err) == nil && err != nil, "the token is not saved either")
		})
	}
}

func TestConnectingCloudflareLeavesTheDomainAloneWhenTheDashboardIsInTheCluster(t *testing.T) {
	c := newFakeClient(hostedConfig())
	srv := &Server{Client: c, HTTPClient: cloudflareAPIStub(t, true, nil)}

	rec := saveCloudflareSettings(srv, cloudflareForm(url.Values{"exposure": {"cloudflare-tunnel"}}))

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	config := storedConfig(t, c)
	require.True(t, platform.CloudflareConfigured(config))
	require.Empty(t, config.Spec.RootDomain, "the Domain page sets it, with the dashboard's address")
	require.Empty(t, config.Spec.DashboardExposure)
}

func TestHostedCloudflareSettingsSayWhatTheOperatorFound(t *testing.T) {
	config := hostedConfig()
	config.Spec.RootDomain = customerZone
	config.Spec.CloudflareZoneID = "zone-1"
	config.Spec.CloudflareConnectionRef = &corev1.LocalObjectReference{Name: platform.PlatformCloudflareSecretName}
	config.Status.Conditions = []metav1.Condition{{Type: platform.ConditionCloudflareReady, Status: metav1.ConditionTrue, Reason: "Ready", Message: "fine"}}
	srv := &Server{Client: newFakeClient(config, publicNode("w1", "203.0.113.10")), Hosted: true}

	info, err := srv.cloudflareSettingsInfo(t.Context())
	require.NoError(t, err)
	require.Equal(t, "203.0.113.10", info["detectedAddress"])
	require.Equal(t, geassv1alpha1.DashboardExposureIngress, info["exposure"])
	require.NotContains(t, info, "dashboardHost", "the console is not under the customer's domain")
	require.NotContains(t, info, "message")

	config.ResourceVersion = ""
	config.Status.Conditions[0].Reason = platform.CloudflareReasonRecordExists
	config.Status.Conditions[0].Message = "shop.example.com is taken"
	srv.Client = newFakeClient(config)
	info, err = srv.cloudflareSettingsInfo(t.Context())
	require.NoError(t, err)
	require.Equal(t, "shop.example.com is taken", info["message"])
}
