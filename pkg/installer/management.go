package installer

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"

	"sigs.k8s.io/yaml"

	"github.com/degoke/geass/pkg/release"
)

// ManagementOptions make this machine a management server: it also runs each customer's K3s server and Geass operator.
type ManagementOptions struct {
	Enable bool
	// DashboardsDomain is the domain of the customers' dashboard host names, such as app.example.com. A wildcard
	// certificate for it comes from Let's Encrypt over Cloudflare DNS.
	DashboardsDomain string
	// CloudflareTokenFile holds a Cloudflare API token that can edit the DNS of that domain.
	CloudflareTokenFile string
	// AlertsSlackWebhookFile holds the Slack webhook that gets the fleet alerts.
	AlertsSlackWebhookFile string
}

const (
	controlPlaneHostNamespace  = "geass-control-planes"
	controlPlaneHostDeployment = "geass-control-planes"
	// The names the control plane host reads (internal/controller/dashboards_certificate.go).
	dashboardsSecret        = "dashboards"
	dashboardsDomainKey     = "domain"
	dashboardsCloudflareKey = "cloudflare-api-token"
	dashboardsACMEEmailKey  = "acme-email"
	// The fleet alerts' receiver (config/control-plane-host/alerting.yaml).
	alertsSlackWebhookEnv = "GEASS_ALERTS_SLACK_WEBHOOK_FILE"
	fleetAlertsSecret     = "fleet-alerts"
	fleetAlertsDeployment = "geass-fleet-alerts"
)

var dnsName = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$`)

// sysctlDropIn keeps the inotify limits across restarts. Each customer's K3s server uses about 20 inotify instances.
var sysctlDropIn = "/etc/sysctl.d/90-geass-control-planes.conf"

const managementSysctl = "fs.inotify.max_user_instances = 8192\nfs.inotify.max_user_watches = 1048576\n"

func (o ManagementOptions) validate(mode Mode) error {
	if !o.Enable {
		if o.DashboardsDomain != "" || o.CloudflareTokenFile != "" {
			return errors.New("--dashboards-domain and GEASS_CLOUDFLARE_TOKEN_FILE are for a management server: add --management")
		}
		return nil
	}
	switch mode {
	case "", ModeInstall, ModeReinstall:
	default:
		return fmt.Errorf("--management builds a new management server, and cannot be combined with %s. "+
			"An update keeps the control plane host of a management server up to date", mode)
	}
	if (o.DashboardsDomain == "") != (o.CloudflareTokenFile == "") {
		return errors.New("--dashboards-domain and GEASS_CLOUDFLARE_TOKEN_FILE go together: the token proves the domain to Let's Encrypt")
	}
	if o.DashboardsDomain != "" && !dnsName.MatchString(o.DashboardsDomain) {
		return fmt.Errorf("--dashboards-domain %q is not a domain name, such as app.example.com", o.DashboardsDomain)
	}
	return nil
}

// ManagementSysctl raises the inotify limits before K3s starts. With the defaults, about the 13th customer's K3s server
// cannot start.
type ManagementSysctl struct{ Skip bool }

func (s *ManagementSysctl) Name() string {
	return "raise the inotify limits for customers' K3s servers"
}

// Skipped says the install is not of a management server.
func (s *ManagementSysctl) Skipped() bool { return s.Skip }

func (s *ManagementSysctl) Run() error {
	if err := os.WriteFile(sysctlDropIn, []byte(managementSysctl), 0o644); err != nil {
		return fmt.Errorf("write %s: %w", sysctlDropIn, err)
	}
	_, err := sh.run(s.Name(), commandOptions{}, "sysctl", "-p", sysctlDropIn)
	return err
}

// ControlPlaneHostDeploy installs the control plane host, and gives it the customers' dashboard domain.
type ControlPlaneHostDeploy struct {
	Options   ManagementOptions
	ACMEEmail string
	Skip      bool
}

func (s *ControlPlaneHostDeploy) Name() string { return "deploy the control plane host" }

// Skipped says the install is not of a management server.
func (s *ControlPlaneHostDeploy) Skipped() bool { return s.Skip }

func (s *ControlPlaneHostDeploy) Run() error {
	if err := applyControlPlaneHost(s.Name(), release.Version); err != nil {
		return err
	}
	if err := applyFleetAlertsReceiver(s.Name(), s.Options.AlertsSlackWebhookFile); err != nil {
		return err
	}
	if s.Options.DashboardsDomain == "" {
		return nil
	}
	raw, err := os.ReadFile(s.Options.CloudflareTokenFile)
	if err != nil {
		return fmt.Errorf("read GEASS_CLOUDFLARE_TOKEN_FILE: %w", err)
	}
	token := strings.TrimSpace(string(raw))
	if token == "" {
		return fmt.Errorf("%s is empty", s.Options.CloudflareTokenFile)
	}
	manifest, err := dashboardsSecretManifest(s.Options.DashboardsDomain, token, s.ACMEEmail)
	if err != nil {
		return err
	}
	if _, err := kubectl(s.Name(), strings.NewReader(string(manifest)), "apply", "-f", "-"); err != nil {
		return err
	}
	fmt.Printf("  Point *.%s at this server's IP address. Customers' dashboards are served there.\n", s.Options.DashboardsDomain)
	return nil
}

// UpgradeControlPlaneHost updates the control plane host of a management server to this release. Other servers have
// none, and are left alone.
type UpgradeControlPlaneHost struct {
	Plan *UpgradePlan
}

func (s *UpgradeControlPlaneHost) Name() string { return "update the control plane host" }

func (s *UpgradeControlPlaneHost) Run() error {
	out, err := kubectl(s.Name(), nil, "-n", controlPlaneHostNamespace, "get", "deployment", controlPlaneHostDeployment,
		"--ignore-not-found", "-o", "name")
	if err != nil {
		return err
	}
	if strings.TrimSpace(string(out)) == "" {
		Logf(s.Name(), "This server has no control plane host")
		return nil
	}
	if err := applyControlPlaneHost(s.Name(), s.Plan.Target); err != nil {
		return err
	}
	// Earlier releases made an account for rungeass, which nothing uses now. Its token could write customers' Secrets.
	for _, obj := range []string{"rolebinding/rungeass", "role/rungeass"} {
		if _, err := kubectl(s.Name(), nil, "-n", "geass-customers", "delete", obj, "--ignore-not-found"); err != nil {
			return err
		}
	}
	for _, obj := range []string{"secret/rungeass-token", "serviceaccount/rungeass"} {
		if _, err := kubectl(s.Name(), nil, "-n", controlPlaneHostNamespace, "delete", obj, "--ignore-not-found"); err != nil {
			return err
		}
	}
	// Earlier releases let the host read and write Secrets in every namespace. The Roles above replace that.
	for _, obj := range []string{"clusterrolebinding/geass-control-planes", "clusterrole/geass-control-planes"} {
		if _, err := kubectl(s.Name(), nil, "delete", obj, "--ignore-not-found"); err != nil {
			return err
		}
	}
	return applyFleetAlertsReceiver(s.Name(), strings.TrimSpace(os.Getenv(alertsSlackWebhookEnv)))
}

// applyFleetAlertsReceiver sends the fleet alerts to a Slack webhook, and restarts Alertmanager to read it. Without a
// file, the receiver that is there is kept.
func applyFleetAlertsReceiver(step, webhookFile string) error {
	if webhookFile == "" {
		return nil
	}
	raw, err := os.ReadFile(webhookFile)
	if err != nil {
		return fmt.Errorf("read %s: %w", alertsSlackWebhookEnv, err)
	}
	webhook := strings.TrimSpace(string(raw))
	if !strings.HasPrefix(webhook, "https://") && !strings.HasPrefix(webhook, "http://") {
		return fmt.Errorf("%s does not hold a webhook address", webhookFile)
	}
	manifest, err := fleetAlertsSecretManifest(webhook)
	if err != nil {
		return err
	}
	if _, err := kubectl(step, strings.NewReader(string(manifest)), "apply", "-f", "-"); err != nil {
		return err
	}
	_, err = kubectl(step, nil, "-n", controlPlaneHostNamespace, "rollout", "restart", "deployment", fleetAlertsDeployment)
	return err
}

// fleetAlertsSecretManifest is Alertmanager's configuration for a Slack webhook. The webhook is a file of its own, so it
// is never in the configuration's text.
func fleetAlertsSecretManifest(webhook string) ([]byte, error) {
	config := `route:
  receiver: slack
  group_by: [alertname, geass_tenant]
  group_wait: 30s
  group_interval: 5m
  repeat_interval: 4h
receivers:
- name: slack
  slack_configs:
  - api_url_file: /etc/fleet-alerts/slack-webhook
    send_resolved: true
    title: '{{ .Status | toUpper }}: {{ .CommonLabels.alertname }}'
    text: '{{ range .Alerts }}{{ .Labels.severity }}: {{ .Annotations.summary }}{{ "\n" }}{{ end }}'
`
	return yaml.Marshal(map[string]any{
		"apiVersion": "v1",
		"kind":       "Secret",
		"metadata":   map[string]any{"name": fleetAlertsSecret, "namespace": controlPlaneHostNamespace},
		"type":       "Opaque",
		"stringData": map[string]string{"alertmanager.yml": config, "slack-webhook": webhook},
	})
}

func applyControlPlaneHost(step, releaseName string) error {
	if len(embeddedControlPlaneHostManifests) == 0 {
		return errors.New("the embedded control plane host manifests are empty; rebuild geass with make build-geass")
	}
	stamped, err := stampDeployment(embeddedControlPlaneHostManifests, releaseName, operatorImageDigest(), "control plane host",
		controlPlaneHostNamespace, func(name string) bool { return name == controlPlaneHostDeployment })
	if err != nil {
		return err
	}
	Logf(step, "Applying the control plane host manifests for %s (%d bytes)", releaseName, len(stamped))
	return kubectlEcho(step, strings.NewReader(string(stamped)), "apply", "--server-side", "--force-conflicts", "-f", "-")
}

func dashboardsSecretManifest(domain, token, email string) ([]byte, error) {
	data := map[string]string{dashboardsDomainKey: domain, dashboardsCloudflareKey: token}
	if email != "" {
		data[dashboardsACMEEmailKey] = email
	}
	return yaml.Marshal(map[string]any{
		"apiVersion": "v1",
		"kind":       "Secret",
		"metadata":   map[string]any{"name": dashboardsSecret, "namespace": controlPlaneHostNamespace},
		"type":       "Opaque",
		"stringData": data,
	})
}
