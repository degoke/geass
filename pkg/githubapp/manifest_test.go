package githubapp

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestNewGeassAppManifest(t *testing.T) {
	manifest := NewGeassAppManifest("https://geass.example.com/", "", "Geass Dev")
	require.Equal(t, "Geass Dev", manifest.Name)
	require.Equal(t, "https://geass.example.com", manifest.URL)
	require.Equal(t, "https://geass.example.com/webhooks/github", manifest.HookAttributes.URL)
	require.Equal(t, "https://geass.example.com/settings/github/manifest/callback", manifest.RedirectURL)
	require.Equal(t, []string{"https://geass.example.com/github/callback"}, manifest.CallbackURLs)
	require.Equal(t, "read", manifest.DefaultPermissions["contents"])
	require.Equal(t, "read", manifest.DefaultPermissions["checks"], "Wait for CI lists the check runs of a commit, which needs the Checks permission")
	require.Equal(t, "read", manifest.DefaultPermissions["metadata"])
	require.Equal(t, "write", manifest.DefaultPermissions["pull_requests"], "pull request environments read pull requests, and Geass comments on them")
	require.Equal(t, "write", manifest.DefaultPermissions["statuses"], "a commit status is reported for every build")
	require.Equal(t, "write", manifest.DefaultPermissions["deployments"], "a GitHub Deployment is made for every deploy")
	require.Equal(t, "write", manifest.DefaultPermissions["actions"], "a build runner on GitHub Actions starts a workflow")
	require.Len(t, manifest.DefaultPermissions, 7, "nothing is asked for that Geass does not use")
	require.Equal(t, []string{"push", "pull_request"}, manifest.DefaultEvents)

	hosted := NewGeassAppManifest("https://console.example.com", "https://acme.example.com", "Geass-acme")
	require.Equal(t, "https://acme.example.com/webhooks/github", hosted.HookAttributes.URL)
	require.Equal(t, "https://console.example.com/github/callback", hosted.CallbackURLs[0])

	raw, err := ManifestJSON(manifest)
	require.NoError(t, err)
	require.Contains(t, raw, `"name":"Geass Dev"`)
}

// The permissions the manifest asks for and the ones an existing app is checked against are the same list: a
// permission added to one and not the other would be asked of new apps and never reported missing on old ones.
func TestTheManifestAsksForExactlyWhatTheTestGitHubAppCheckLooksFor(t *testing.T) {
	asked := NewGeassAppManifest("https://geass.example.com", "", "Geass").DefaultPermissions
	// Only a build runner on GitHub Actions needs this one, so it is not reported missing on every app.
	needed := map[string]string{ActionsPermission.Key: ActionsPermission.Level}
	for _, need := range NeededPermissions {
		needed[need.Key] = need.Level
	}
	require.Equal(t, asked, needed)
}

func TestDefaultGeassAppNameIsInstanceSpecific(t *testing.T) {
	require.Equal(t, "Geass-adegoke-xyz", DefaultGeassAppName("https://geass.adegoke.xyz"))
	require.NotEqual(t, "Geass", DefaultGeassAppName("https://geass.adegoke.xyz"))
	require.Equal(t, "Geass-acme-labs-16-171-149-15-ssli", DefaultGeassAppName("https://acme-labs.16-171-149-15.sslip.io"))
	require.LessOrEqual(t, len(DefaultGeassAppName("https://"+strings.Repeat("a", 60)+".example.com")), 34)
}

func TestConvertManifestCode(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, http.MethodPost, r.Method)
		require.Equal(t, "/app-manifests/abc123/conversions", r.URL.Path)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":             99,
			"slug":           "geass",
			"name":           "Geass",
			"client_id":      "Iv1.test",
			"client_secret":  "secret",
			"webhook_secret": "hook",
			"pem":            "-----BEGIN RSA PRIVATE KEY-----\nMIIE\n-----END RSA PRIVATE KEY-----",
		})
	}))
	defer server.Close()

	client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		req.URL.Scheme = "http"
		req.URL.Host = server.Listener.Addr().String()
		return http.DefaultTransport.RoundTrip(req)
	})}

	converted, err := ConvertManifestCode(context.Background(), client, "abc123")
	require.NoError(t, err)
	require.Equal(t, int64(99), converted.ID)
	require.Equal(t, "geass", converted.Slug)
	require.Equal(t, "Iv1.test", converted.ClientID)
	require.Contains(t, converted.PEM, "BEGIN RSA PRIVATE KEY")
}

func TestConvertManifestCodeRejectsOversizedBody(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(bytes.Repeat([]byte("a"), manifestResponseLimit+1))
	}))
	defer server.Close()

	client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		req.URL.Scheme = "http"
		req.URL.Host = server.Listener.Addr().String()
		return http.DefaultTransport.RoundTrip(req)
	})}

	_, err := ConvertManifestCode(context.Background(), client, "abc123")
	require.Error(t, err)
	require.Contains(t, err.Error(), "exceeded")
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}
