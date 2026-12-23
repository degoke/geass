package platform

import (
	"strings"

	corev1 "k8s.io/api/core/v1"

	geassv1alpha1 "github.com/degoke/geass/api/v1alpha1"
)

const (
	ConditionCloudflareReady     = "CloudflareReady"
	PlatformCloudflareSecretName = "platform-cloudflare"
	CloudflaredDeploymentName    = "geass-cloudflared"
	CloudflaredTokenSecretName   = "geass-cloudflared-token"
	CloudflareTunnelName         = "geass"
	// CloudflareReasonRecordExists is the reason of a connection that works and left some hostnames alone, because
	// their DNS records are not Geass's.
	CloudflareReasonRecordExists = "RecordExists"

	SecretKeyCloudflareAPIToken  = "apiToken"
	SecretKeyCloudflareAccountID = "accountId"
	SecretKeyCloudflareZoneName  = "zoneName"
	SecretKeyCloudflareZones     = "zones"
)

type CloudflareCredentials struct {
	APIToken  string
	AccountID string
	ZoneID    string
	// ZoneName is the zone's domain, or "" when the zone is not in the list saved with the token.
	ZoneName string
}

func CloudflareCredentialsFromSecret(secret *corev1.Secret, zoneID string) CloudflareCredentials {
	if secret == nil {
		return CloudflareCredentials{}
	}
	creds := CloudflareCredentials{
		APIToken:  secretValue(secret, SecretKeyCloudflareAPIToken),
		AccountID: secretValue(secret, SecretKeyCloudflareAccountID),
		ZoneID:    strings.TrimSpace(zoneID),
	}
	for _, zone := range CloudflareZonesFromSecret(secret) {
		if zone.ID == creds.ZoneID {
			creds.ZoneName = strings.ToLower(zone.Name)
		}
	}
	return creds
}

// HoldsHost says whether a hostname can have a record in the zone. A zone whose domain is not known holds every one.
func (c CloudflareCredentials) HoldsHost(host string) bool {
	host = strings.TrimPrefix(strings.ToLower(host), "*.")
	return c.ZoneName == "" || host == c.ZoneName || strings.HasSuffix(host, "."+c.ZoneName)
}

func (c CloudflareCredentials) Valid() bool {
	return c.APIToken != "" && c.AccountID != "" && c.ZoneID != ""
}

func CloudflareConfigured(config geassv1alpha1.GeassPlatformConfig) bool {
	return config.Spec.CloudflareConnectionRef != nil && config.Spec.CloudflareConnectionRef.Name != ""
}

func CloudflareTunnelMode(config geassv1alpha1.GeassPlatformConfig) bool {
	return DashboardExposureFromConfig(config) == geassv1alpha1.DashboardExposureCloudflareTunnel
}

// AppPublicHostname builds a default public hostname for a service under the platform root domain.
func AppPublicHostname(appName, project, environment, rootDomain string) string {
	rootDomain = strings.TrimSpace(strings.ToLower(rootDomain))
	if rootDomain == "" {
		return ""
	}
	label := dnsLabel(appName)
	project = dnsLabel(project)
	env := dnsLabel(environment)
	if label == "" || project == "" {
		return ""
	}
	if env != "" && env != "production" {
		return label + "-" + project + "-" + env + "." + rootDomain
	}
	return label + "-" + project + "." + rootDomain
}

func dnsLabel(raw string) string {
	raw = strings.TrimSpace(strings.ToLower(raw))
	raw = strings.ReplaceAll(raw, "_", "-")
	var b strings.Builder
	for _, r := range raw {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' {
			b.WriteRune(r)
		}
	}
	out := strings.Trim(b.String(), "-")
	if len(out) > 63 {
		out = out[:63]
		out = strings.TrimRight(out, "-")
	}
	return out
}

func secretValue(secret *corev1.Secret, key string) string {
	if secret == nil || secret.Data == nil {
		return ""
	}
	return strings.TrimSpace(string(secret.Data[key]))
}
