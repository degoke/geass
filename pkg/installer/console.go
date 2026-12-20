package installer

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"os"
	"strings"
	"time"

	"sigs.k8s.io/yaml"

	"github.com/degoke/geass/pkg/platform"
	"github.com/degoke/geass/pkg/release"
)

// The sign-up service and the customers' console on a management server. The console is in the control plane host
// (internal/console), which reads the Secret consoleSecret.
const (
	authProject       = "geass"
	authEnvironment   = "production"
	authNamespace     = authProject + "-" + authEnvironment
	authApp           = "geass-auth"
	authDatabase      = "geass-auth-db"
	authEnvSecret     = "geass-auth-env"
	authBackups       = "geass-auth-backups"
	authPort          = 3000
	consoleSecret     = "console"
	smtpPasswordEnv   = "GEASS_SMTP_PASSWORD_FILE"
	mailFromEnv       = "GEASS_MAIL_FROM"
	consoleIPTimeout  = 5 * time.Minute
	authNamespaceWait = 3 * time.Minute

	fieldAPIVersion = "apiVersion"
	fieldKind       = "kind"
	fieldMetadata   = "metadata"
	fieldName       = "name"
	fieldNamespace  = "namespace"
	geassAPIVersion = "geass.geass.dev/v1alpha1"
)

// AuthImage is the image of the sign-up service in this release, embedded in the installer.
func AuthImage() string { return "geass-auth:" + release.Version }

// ConsoleDeploy sets up sign-up and the console on a management server: the geass-auth service with its PostgreSQL, and
// the settings the control plane host serves the console with.
type ConsoleDeploy struct {
	Options ManagementOptions
	// Backups is the bucket of the cluster's etcd snapshots, which the sign-up database's backups also use. Nil means
	// the database has no backups.
	Backups *EtcdSnapshotsDestination
	Skip    bool
	// URL is the console's address once the step has run.
	URL string
}

func (s *ConsoleDeploy) Name() string { return "set up sign-up and the console" }

// Skipped says the install is not of a management server.
func (s *ConsoleDeploy) Skipped() bool { return s.Skip }

func (s *ConsoleDeploy) Run() error {
	if err := importAuthImage(s.Name()); err != nil {
		return err
	}
	ip, err := publicIP(s.Name(), consoleIPTimeout)
	if err != nil {
		return err
	}
	domain := s.Options.DashboardsDomain
	if domain == "" {
		domain = strings.ReplaceAll(ip, ".", "-") + ".sslip.io"
	}
	host := "console." + domain

	// A second run keeps the secrets, so that sessions and the console's access to geass-auth go on working.
	authToken := secretValue(s.Name(), controlPlaneHostNamespace, consoleSecret, "auth-token")
	authSecret := secretValue(s.Name(), authNamespace, authEnvSecret, "BETTER_AUTH_SECRET")
	for _, v := range []*string{&authToken, &authSecret} {
		if *v == "" {
			if *v, err = randomHex(32); err != nil {
				return err
			}
		}
	}
	mail, err := smtpSettings(os.Getenv)
	if err != nil {
		return err
	}
	certPEM, keyPEM, err := authTLS(s.Name())
	if err != nil {
		return err
	}

	manifest, err := authManifests(host, s.Backups)
	if err != nil {
		return err
	}
	if _, err := kubectl(s.Name(), strings.NewReader(manifest), "apply", "-f", "-"); err != nil {
		return err
	}
	if err := waitForNamespace(s.Name(), authNamespace, authNamespaceWait); err != nil {
		return err
	}
	env := map[string]string{"BETTER_AUTH_SECRET": authSecret, "INTERNAL_TOKEN": authToken, authTLSCertKey: certPEM, authTLSKeyKey: keyPEM}
	maps.Copy(env, mail)
	if len(mail) == 0 {
		// geass-auth refuses to run in production without email unless told so.
		env["SIGNUP_WITHOUT_EMAIL"] = "true"
	}
	secrets, err := secretManifests(
		traefikClientAddresses(),
		consolePolicy(),
		secretManifest(authNamespace, authEnvSecret, env),
		secretManifest(controlPlaneHostNamespace, consoleSecret, map[string]string{
			"host": host, "domain": domain, "address": ip, "auth-token": authToken,
			consoleAuthURL: authURL(), consoleAuthCA: certPEM,
		}),
	)
	if err != nil {
		return err
	}
	if _, err := kubectl(s.Name(), strings.NewReader(secrets), "apply", "-f", "-"); err != nil {
		return err
	}
	s.URL = "https://" + host
	fmt.Printf("  Customers sign up at %s.\n", s.URL)
	if s.Options.DashboardsDomain != "" {
		fmt.Printf("  Point %s at this server's IP address.\n", host)
	}
	if s.Options.DashboardsDomain == "" {
		fmt.Println("  Use console addresses on sslip.io for tests only: a page on any other sslip.io name can set cookies for it.")
	}
	if len(mail) == 0 {
		fmt.Printf("  Without %s, sign-up does not verify email addresses and nobody can reset a password.\n", smtpPasswordEnv)
	}
	return nil
}

// UpgradeConsole moves the sign-up service of a management server to this release.
type UpgradeConsole struct{}

func (s *UpgradeConsole) Name() string { return "update the sign-up service" }

func (s *UpgradeConsole) Run() error {
	out, err := kubectl(s.Name(), nil, "-n", platform.SystemNamespace, "get", "geassapp", authApp, "--ignore-not-found", "-o", "name")
	if err != nil || strings.TrimSpace(string(out)) == "" {
		return err
	}
	if err := importAuthImage(s.Name()); err != nil {
		return err
	}
	policy, err := secretManifests(consolePolicy(), traefikClientAddresses())
	if err != nil {
		return err
	}
	if _, err := kubectl(s.Name(), strings.NewReader(policy), "apply", "-f", "-"); err != nil {
		return err
	}
	if err := addAuthTLS(s.Name()); err != nil {
		return err
	}
	patch := fmt.Sprintf(`{"spec":{"source":{"image":{"image":%q}}}}`, AuthImage())
	_, err = kubectl(s.Name(), nil, "-n", platform.SystemNamespace, "patch", "geassapp", authApp, "--type", "merge", "-p", patch)
	return err
}

// addAuthTLS moves geass-auth of an earlier release to HTTPS: it gets a certificate, and the console its address and a
// copy. The image patch that follows restarts geass-auth with it.
func addAuthTLS(step string) error {
	if strings.Contains(secretValue(step, authNamespace, authEnvSecret, authTLSCertKey), "CERTIFICATE") {
		return nil
	}
	certPEM, keyPEM, err := authCertificate()
	if err != nil {
		return err
	}
	patch := func(namespace, name string, data map[string]string) error {
		body, err := json.Marshal(map[string]any{"stringData": data})
		if err != nil {
			return err
		}
		_, err = kubectl(step, nil, "-n", namespace, "patch", "secret", name, "--type", "merge", "-p", string(body))
		return err
	}
	if err := patch(authNamespace, authEnvSecret, map[string]string{authTLSCertKey: certPEM, authTLSKeyKey: keyPEM}); err != nil {
		return err
	}
	return patch(controlPlaneHostNamespace, consoleSecret, map[string]string{consoleAuthURL: authURL(), consoleAuthCA: certPEM})
}

func importAuthImage(step string) error {
	if len(embeddedAuthImageTar) == 0 {
		return fmt.Errorf("the embedded sign-up image is empty; rebuild geass with make build-geass")
	}
	path, err := writeTempFile("geass-auth-", ".tar", embeddedAuthImageTar)
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(path) }()
	_, err = sh.run(step, commandOptions{}, "k3s", "ctr", "image", "import", path)
	return err
}

// publicIP is the server's public IPv4 address, from the certificate the operator gets for the dashboard at that address.
func publicIP(step string, timeout time.Duration) (string, error) {
	deadline := time.Now().Add(timeout)
	for {
		out, err := kubectl(step, nil, "-n", platform.SystemNamespace, "get", "certificate", platform.DashboardPublicIPName,
			"--ignore-not-found", "-o", "jsonpath={.spec.ipAddresses[0]}")
		ip := strings.TrimSpace(string(out))
		if err == nil && net.ParseIP(ip) != nil {
			return ip, nil
		}
		if time.Now().After(deadline) {
			return "", fmt.Errorf("could not find this server's public IP address")
		}
		time.Sleep(5 * time.Second)
	}
}

func waitForNamespace(step, name string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		out, err := kubectl(step, nil, "get", "namespace", name, "--ignore-not-found", "-o", "name")
		if err == nil && strings.TrimSpace(string(out)) != "" {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("the namespace %s was not made in time", name)
		}
		time.Sleep(3 * time.Second)
	}
}

// secretValue is one key of a Secret, or "" when there is none.
func secretValue(step, namespace, name, key string) string {
	out, err := kubectl(step, nil, "-n", namespace, "get", "secret", name, "--ignore-not-found",
		"-o", "go-template={{index .data \""+key+"\" | base64decode}}")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func randomHex(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func secretManifest(namespace, name string, data map[string]string) map[string]any {
	return map[string]any{
		fieldAPIVersion: "v1", fieldKind: "Secret",
		fieldMetadata: map[string]any{fieldName: name, fieldNamespace: namespace, "labels": map[string]any{"app.kubernetes.io/name": "geass"}},
		"stringData":  data,
	}
}

func secretManifests(objects ...map[string]any) (string, error) {
	var b strings.Builder
	for _, obj := range objects {
		out, err := yaml.Marshal(obj)
		if err != nil {
			return "", err
		}
		b.WriteString("---\n")
		b.Write(out)
	}
	return b.String(), nil
}

// authManifests are the sign-up service as a Geass project on the management server. The project keeps its network
// isolation, and consolePolicy lets the console in.
func authManifests(host string, backups *EtcdSnapshotsDestination) (string, error) {
	project := map[string]any{
		"displayName":  "Geass",
		"environments": []any{authEnvironment},
	}
	objects := []map[string]any{}
	if backups != nil {
		objects = append(objects,
			secretManifest(platform.SystemNamespace, authBackups, map[string]string{
				"accessKeyId": backups.AccessKey, "secretAccessKey": backups.SecretKey, "region": backups.Region,
			}),
			map[string]any{
				fieldAPIVersion: geassAPIVersion, fieldKind: "GeassCloudConnection",
				fieldMetadata: map[string]any{fieldName: authBackups, fieldNamespace: platform.SystemNamespace},
				"spec": map[string]any{"provider": "AWS", "secretRef": map[string]any{fieldName: authBackups},
					"project": authProject, "region": backups.Region},
			})
		project["backupStorage"] = map[string]any{"connectionRef": map[string]any{fieldName: authBackups},
			"bucket": backups.Bucket, "region": backups.Region}
	}
	geass := func(kind, name string, spec map[string]any) map[string]any {
		return map[string]any{
			fieldAPIVersion: geassAPIVersion, fieldKind: kind,
			fieldMetadata: map[string]any{fieldName: name, fieldNamespace: platform.SystemNamespace}, "spec": spec,
		}
	}
	objects = append(objects,
		geass("GeassProject", authProject, project),
		geass("GeassDatabase", authDatabase, map[string]any{
			"project": authProject, "environment": authEnvironment, "engine": "Postgres", "version": "17",
			"backup": map[string]any{"enabled": backups != nil, "retentionDays": 30},
		}),
		geass("GeassApp", authApp, map[string]any{
			"project": authProject, "environment": authEnvironment,
			"deploy": map[string]any{"enabled": true},
			"source": map[string]any{"image": map[string]any{"image": AuthImage()}},
			"port":   authPort,
			"resources": map[string]any{
				"requests": map[string]any{"cpu": "50m", "memory": "128Mi"},
				"limits":   map[string]any{"cpu": "1", "memory": "384Mi"},
			},
			"envFrom": []any{map[string]any{"secretRef": map[string]any{fieldName: authEnvSecret}}},
			"env": []any{
				map[string]any{fieldName: "NODE_ENV", "value": "production"},
				map[string]any{fieldName: "PORT", "value": fmt.Sprint(authPort)},
				map[string]any{fieldName: "BASE_URL", "value": "https://" + host},
				map[string]any{fieldName: "DATABASE_URL", "valueFrom": map[string]any{
					"secretKeyRef": map[string]any{fieldName: authDatabase + "-connection", "key": "uri"},
				}},
			},
		}),
	)
	return secretManifests(objects...)
}

// consolePolicy lets the control plane host's pods, where the console runs, and customers' operators reach geass-auth.
// The project's own isolation policy keeps out the rest of the cluster, customers' K3s servers included.
func consolePolicy() map[string]any {
	return map[string]any{
		fieldAPIVersion: "networking.k8s.io/v1", fieldKind: "NetworkPolicy",
		fieldMetadata: map[string]any{fieldName: "geass-auth-from-console", fieldNamespace: authNamespace},
		"spec": map[string]any{
			"podSelector": map[string]any{"matchLabels": map[string]any{platform.LabelKind: "GeassApp", platform.LabelName: authApp}},
			"policyTypes": []any{"Ingress"},
			"ingress": []any{map[string]any{
				"from": []any{
					map[string]any{
						"namespaceSelector": map[string]any{"matchLabels": map[string]any{"kubernetes.io/metadata.name": controlPlaneHostNamespace}},
						"podSelector":       map[string]any{"matchLabels": map[string]any{"app.kubernetes.io/component": "control-plane-host"}},
					},
					// Customers' operators check and make their organization's API keys. Their K3s servers stay out.
					map[string]any{
						"namespaceSelector": map[string]any{"matchLabels": map[string]any{"kubernetes.io/metadata.name": "geass-customers"}},
						"podSelector":       map[string]any{"matchLabels": map[string]any{"app.kubernetes.io/name": "geass-operator"}},
					},
				},
				"ports": []any{map[string]any{"port": authPort, "protocol": "TCP"}},
			}},
		},
	}
}

// smtpSettings are geass-auth's mail settings from the installer's environment. The defaults are ZeptoMail's: the user
// emailapikey, and the SMTP token as the password. Without a password file there are none.
func smtpSettings(getenv func(string) string) (map[string]string, error) {
	file := getenv(smtpPasswordEnv)
	if file == "" {
		return nil, nil
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", smtpPasswordEnv, err)
	}
	password := strings.TrimSpace(string(raw))
	if password == "" {
		return nil, fmt.Errorf("%s is empty", file)
	}
	from := strings.TrimSpace(getenv(mailFromEnv))
	if from == "" {
		return nil, errors.New(mailFromEnv + " is required with " + smtpPasswordEnv + ": an address on a domain the SMTP service sends for")
	}
	or := func(key, fallback string) string {
		if v := strings.TrimSpace(getenv(key)); v != "" {
			return v
		}
		return fallback
	}
	settings := map[string]string{
		"SMTP_HOST":     or("GEASS_SMTP_HOST", "smtp.zeptomail.com"),
		"SMTP_PORT":     or("GEASS_SMTP_PORT", "465"),
		"SMTP_USER":     or("GEASS_SMTP_USER", "emailapikey"),
		"SMTP_PASSWORD": password,
		"MAIL_FROM":     from,
	}
	// tls, starttls, or none; none is for a test server such as Mailpit.
	if security := strings.TrimSpace(getenv("GEASS_SMTP_SECURITY")); security != "" {
		settings["SMTP_SECURITY"] = security
	}
	return settings, nil
}

// traefikClientAddresses keeps the visitor's address on the way to Traefik, so that geass-auth's rate limits count each
// visitor apart. Without it, K3s's load balancer passes every request on from the same address. It keeps the setting
// that the operator writes for scale to zero.
func traefikClientAddresses() map[string]any {
	return map[string]any{
		fieldAPIVersion: "helm.cattle.io/v1", fieldKind: "HelmChartConfig",
		fieldMetadata: map[string]any{fieldName: "traefik", fieldNamespace: "kube-system"},
		"spec": map[string]any{"valuesContent": "providers:\n  kubernetesIngress:\n    allowExternalNameServices: true\n" +
			"service:\n  spec:\n    externalTrafficPolicy: Local\n"},
	}
}
