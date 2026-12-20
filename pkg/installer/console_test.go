package installer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"sigs.k8s.io/yaml"
)

func manifestKinds(t *testing.T, manifest string) map[string]map[string]any {
	t.Helper()
	kinds := map[string]map[string]any{}
	for doc := range strings.SplitSeq(manifest, "---\n") {
		if strings.TrimSpace(doc) == "" {
			continue
		}
		obj := map[string]any{}
		require.NoError(t, yaml.Unmarshal([]byte(doc), &obj))
		kinds[obj["kind"].(string)] = obj
	}
	return kinds
}

func TestTheSignUpServiceIsAGeassAppWithItsOwnDatabase(t *testing.T) {
	kinds := manifestKinds(t, mustAuthManifests(t, "console.app.example.com", nil))
	require.NotContains(t, kinds, "GeassCloudConnection", "no bucket, no backups")
	project := kinds["GeassProject"]["spec"].(map[string]any)
	require.NotContains(t, project, "network", "the project keeps its isolation")
	db := kinds["GeassDatabase"]["spec"].(map[string]any)
	require.Equal(t, false, db["backup"].(map[string]any)["enabled"])
	app := kinds["GeassApp"]["spec"].(map[string]any)
	require.Equal(t, AuthImage(), app["source"].(map[string]any)["image"].(map[string]any)["image"])
	require.NotContains(t, app, "ingress", "the console is its only way in")
	require.Contains(t, mustAuthManifests(t, "console.app.example.com", nil), "https://console.app.example.com")
	require.Contains(t, mustAuthManifests(t, "console.app.example.com", nil), "geass-auth-db-connection")
}

func TestTheSignUpDatabaseBacksUpToTheSnapshotBucket(t *testing.T) {
	backups := &EtcdSnapshotsDestination{Bucket: "acme-geass", Region: "eu-north-1", AccessKey: "AK", SecretKey: "SK"}
	kinds := manifestKinds(t, mustAuthManifests(t, "console.app.example.com", backups))
	require.Equal(t, "AWS", kinds["GeassCloudConnection"]["spec"].(map[string]any)["provider"])
	storage := kinds["GeassProject"]["spec"].(map[string]any)["backupStorage"].(map[string]any)
	require.Equal(t, "acme-geass", storage["bucket"])
	require.Equal(t, true, kinds["GeassDatabase"]["spec"].(map[string]any)["backup"].(map[string]any)["enabled"])
	require.Equal(t, map[string]any{"accessKeyId": "AK", "secretAccessKey": "SK", "region": "eu-north-1"}, kinds["Secret"]["stringData"])
}

func mustAuthManifests(t *testing.T, host string, backups *EtcdSnapshotsDestination) string {
	t.Helper()
	m, err := authManifests(host, backups)
	require.NoError(t, err)
	return m
}

func TestOnlyTheConsoleIsLetInToTheSignUpService(t *testing.T) {
	spec := consolePolicy()["spec"].(map[string]any)
	require.Equal(t, map[string]any{"geass.dev/kind": "GeassApp", "geass.dev/name": "geass-auth"},
		spec["podSelector"].(map[string]any)["matchLabels"], "the labels a service's pods carry (geassResourceLabels)")
	from := spec["ingress"].([]any)[0].(map[string]any)["from"].([]any)
	require.Len(t, from, 2, "the console, and customers' operators")
	for _, p := range from {
		peer := p.(map[string]any)
		require.Contains(t, peer, "namespaceSelector", "each peer is a namespace and its pods together")
		require.Contains(t, peer, "podSelector")
	}
	operators := from[1].(map[string]any)["podSelector"].(map[string]any)["matchLabels"]
	require.Equal(t, map[string]any{"app.kubernetes.io/name": "geass-operator"}, operators, "not the customers' K3s servers")
}

func TestMailDefaultsToZeptoMail(t *testing.T) {
	none, err := smtpSettings(func(string) string { return "" })
	require.NoError(t, err)
	require.Empty(t, none, "no password file, no mail")

	file := filepath.Join(t.TempDir(), "token")
	require.NoError(t, os.WriteFile(file, []byte("Zoho-enczapikey abc+/=\n"), 0o600))
	env := map[string]string{"GEASS_SMTP_PASSWORD_FILE": file}
	_, err = smtpSettings(func(k string) string { return env[k] })
	require.ErrorContains(t, err, "GEASS_MAIL_FROM")

	env["GEASS_MAIL_FROM"] = "Geass <no-reply@example.com>"
	got, err := smtpSettings(func(k string) string { return env[k] })
	require.NoError(t, err)
	require.Equal(t, map[string]string{"SMTP_HOST": "smtp.zeptomail.com", "SMTP_PORT": "465", "SMTP_USER": "emailapikey",
		"SMTP_PASSWORD": "Zoho-enczapikey abc+/=", "MAIL_FROM": "Geass <no-reply@example.com>"}, got)

	env["GEASS_SMTP_HOST"] = "smtp.zeptomail.eu"
	got, err = smtpSettings(func(k string) string { return env[k] })
	require.NoError(t, err)
	require.Equal(t, "smtp.zeptomail.eu", got["SMTP_HOST"])
}

func TestTraefikKeepsVisitorAddressesAndTheScaleToZeroSetting(t *testing.T) {
	values := traefikClientAddresses()["spec"].(map[string]any)["valuesContent"].(string)
	parsed := map[string]any{}
	require.NoError(t, yaml.Unmarshal([]byte(values), &parsed))
	require.Equal(t, "Local", parsed["service"].(map[string]any)["spec"].(map[string]any)["externalTrafficPolicy"])
	require.Equal(t, true, parsed["providers"].(map[string]any)["kubernetesIngress"].(map[string]any)["allowExternalNameServices"])
}
