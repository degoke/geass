package installer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"sigs.k8s.io/yaml"
)

const testHostManifests = `apiVersion: v1
kind: Namespace
metadata:
  name: geass-control-planes
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: geass-control-planes
  namespace: geass-control-planes
spec:
  template:
    spec:
      containers:
      - name: manager
        image: geass-operator:v0.3.0
`

func useHostManifests(t *testing.T) {
	t.Helper()
	old := embeddedControlPlaneHostManifests
	embeddedControlPlaneHostManifests = []byte(testHostManifests)
	t.Cleanup(func() { embeddedControlPlaneHostManifests = old })
}

func TestTheManagementOptionsGoTogether(t *testing.T) {
	env := func(vars map[string]string) func(string) string { return func(k string) string { return vars[k] } }

	opts, err := ParseOptions([]string{"--management", "--dashboards-domain", "app.example.com"},
		env(map[string]string{"GEASS_CLOUDFLARE_TOKEN_FILE": "/root/cf-token"}))
	require.NoError(t, err)
	require.Equal(t, ManagementOptions{Enable: true, DashboardsDomain: "app.example.com", CloudflareTokenFile: "/root/cf-token"}, opts.Management)

	opts, err = ParseOptions(nil, env(map[string]string{"GEASS_MANAGEMENT": "1"}))
	require.NoError(t, err)
	require.True(t, opts.Management.Enable, "a management server needs no dashboards domain")

	for name, c := range map[string]struct {
		args []string
		env  map[string]string
		want string
	}{
		"a domain without --management": {[]string{"--dashboards-domain", "app.example.com"}, map[string]string{"GEASS_CLOUDFLARE_TOKEN_FILE": "/t"}, "add --management"},
		"a domain without a token":      {[]string{"--management", "--dashboards-domain", "app.example.com"}, nil, "go together"},
		"a token without a domain":      {[]string{"--management"}, map[string]string{"GEASS_CLOUDFLARE_TOKEN_FILE": "/t"}, "go together"},
		"not a domain":                  {[]string{"--management", "--dashboards-domain", "https://app.example.com"}, map[string]string{"GEASS_CLOUDFLARE_TOKEN_FILE": "/t"}, "not a domain name"},
		"with an update":                {[]string{"--management", "upgrade"}, nil, "cannot be combined"},
		"with a server that joins":      {[]string{"--management", "--join-server", "https://10.0.0.1:6443"}, map[string]string{"GEASS_JOIN_TOKEN": "K10abc::server:x"}, "cannot be combined"},
	} {
		_, err := ParseOptions(c.args, env(c.env))
		require.Error(t, err, name)
		require.Contains(t, err.Error(), c.want, name)
	}
}

func TestAManagementServerGetsTheControlPlaneHostAndTheDashboardsDomain(t *testing.T) {
	f := &fakeHost{}
	useHost(t, f)
	useHostManifests(t)
	useManifests(t, testManifests, "image")
	useRelease(t, "v0.3.0")
	tokenFile := filepath.Join(t.TempDir(), "cf-token")
	require.NoError(t, os.WriteFile(tokenFile, []byte("cf-secret-token\n"), 0o600))

	step := &ControlPlaneHostDeploy{Options: ManagementOptions{Enable: true, DashboardsDomain: "app.example.com", CloudflareTokenFile: tokenFile},
		ACMEEmail: "ops@example.com"}
	require.NoError(t, step.Run())

	apply := f.index("apply", "--server-side", "name: geass-control-planes")
	require.GreaterOrEqual(t, apply, 0, f.commands())
	require.Contains(t, f.calls[apply].Stdin, "geass.dev/release: v0.3.0", "the host's Deployment rolls out with each release")
	secret := f.index("apply", "kind: Secret")
	require.Greater(t, secret, apply, "the domain is given after the host is installed")
	stdin := f.calls[secret].Stdin
	for _, want := range []string{"name: dashboards", "namespace: geass-control-planes", "domain: app.example.com",
		"cloudflare-api-token: cf-secret-token", "acme-email: ops@example.com"} {
		require.Contains(t, stdin, want)
	}
	for _, c := range f.calls {
		require.NotContains(t, c.String(), "cf-secret-token", "the token is never on a command line")
	}
}

func TestAManagementServerWithNoDashboardsDomainGetsOnlyTheHost(t *testing.T) {
	f := &fakeHost{}
	useHost(t, f)
	useHostManifests(t)
	require.NoError(t, (&ControlPlaneHostDeploy{Options: ManagementOptions{Enable: true}}).Run())
	require.Len(t, f.calls, 1)
	require.False(t, f.ran("kind: Secret"))
}

func TestAnUpdateUpdatesTheControlPlaneHostOnlyWhereThereIsOne(t *testing.T) {
	useHostManifests(t)
	useManifests(t, testManifests, "image")
	for name, present := range map[string]bool{"management server": true, "other server": false} {
		f := &fakeHost{answer: func(c fakeCall) ([]byte, error) {
			if present && strings.Contains(c.String(), "get deployment geass-control-planes") {
				return []byte("deployment.apps/geass-control-planes\n"), nil
			}
			return nil, nil
		}}
		useHost(t, f)
		require.NoError(t, (&UpgradeControlPlaneHost{Plan: &UpgradePlan{Target: "v0.4.0"}}).Run(), name)
		require.Equal(t, present, f.ran("apply", "geass.dev/release: v0.4.0"), name)
	}
}

func TestAManagementServerRaisesTheInotifyLimits(t *testing.T) {
	f := &fakeHost{}
	useHost(t, f)
	old := sysctlDropIn
	sysctlDropIn = filepath.Join(t.TempDir(), "90-geass-control-planes.conf")
	t.Cleanup(func() { sysctlDropIn = old })

	require.NoError(t, (&ManagementSysctl{}).Run())
	written, err := os.ReadFile(sysctlDropIn)
	require.NoError(t, err)
	require.Contains(t, string(written), "fs.inotify.max_user_instances = 8192")
	require.True(t, f.ran("sysctl -p "+sysctlDropIn))
	require.True(t, (&ManagementSysctl{Skip: true}).Skipped())
}

func TestTheFleetAlertsReceiverKeepsTheWebhookOutOfTheConfig(t *testing.T) {
	raw, err := fleetAlertsSecretManifest("https://hooks.slack.com/services/T/B/x")
	if err != nil {
		t.Fatal(err)
	}
	var secret struct {
		StringData map[string]string `json:"stringData"`
	}
	if err := yaml.Unmarshal(raw, &secret); err != nil {
		t.Fatal(err)
	}
	if secret.StringData["slack-webhook"] != "https://hooks.slack.com/services/T/B/x" {
		t.Fatalf("webhook not stored: %v", secret.StringData)
	}
	if strings.Contains(secret.StringData["alertmanager.yml"], "hooks.slack.com") {
		t.Fatal("the webhook is in the configuration's text")
	}
}
