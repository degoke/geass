package controller

import (
	"context"
	"fmt"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	"github.com/degoke/geass/pkg/platform"
)

const (
	// DashboardsSecretName is the Secret in the control plane host's namespace that names the customers' dashboard
	// domain ("domain"), the Cloudflare API token for its DNS ("cloudflare-api-token"), and optionally the ACME contact
	// ("acme-email").
	DashboardsSecretName      = "dashboards"
	DashboardsDomainKey       = "domain"
	DashboardsCloudflareKey   = "cloudflare-api-token"
	DashboardsACMEEmailKey    = "acme-email"
	dashboardsCertificateName = "geass-dashboards"
	// DashboardsTLSSecretName holds the wildcard certificate for the customers' dashboard host names.
	DashboardsTLSSecretName = "geass-dashboards-tls"
	letsEncryptServer       = "https://acme-v02.api.letsencrypt.org/directory"
	nameField               = "name"
)

var issuerGVK = schema.GroupVersionKind{Group: "cert-manager.io", Version: "v1", Kind: "Issuer"}

// DashboardsCertificate keeps a wildcard certificate for the customers' dashboard host names, from Let's Encrypt over
// Cloudflare DNS. Traefik serves it to every dashboard whose host name it matches.
type DashboardsCertificate struct {
	Client    client.Client
	Namespace string
	Interval  time.Duration
}

// Start applies the certificate's objects now and then every Interval, so a changed Secret or a missing CRD heals.
func (d *DashboardsCertificate) Start(ctx context.Context) error {
	interval := d.Interval
	if interval == 0 {
		interval = time.Minute
	}
	log := logf.FromContext(ctx).WithName("dashboards-certificate")
	for {
		if err := d.Ensure(ctx); err != nil {
			log.Error(err, "Could not apply the dashboards certificate")
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(interval):
		}
	}
}

// Ensure applies the Issuer, the Certificate, and the IngressRoute that loads it into Traefik. Without the Secret, or
// without a domain in it, there is nothing to do.
func (d *DashboardsCertificate) Ensure(ctx context.Context) error {
	secret := &corev1.Secret{}
	if err := d.Client.Get(ctx, client.ObjectKey{Namespace: d.Namespace, Name: DashboardsSecretName}, secret); err != nil {
		return client.IgnoreNotFound(err)
	}
	domain := strings.TrimSpace(string(secret.Data[DashboardsDomainKey]))
	if domain == "" {
		return nil
	}
	email := strings.TrimSpace(string(secret.Data[DashboardsACMEEmailKey]))
	for _, obj := range dashboardsCertificateObjects(d.Namespace, domain, email) {
		err := d.Client.Apply(ctx, client.ApplyConfigurationFromUnstructured(obj), client.FieldOwner(controlPlaneFieldOwner), client.ForceOwnership)
		if meta.IsNoMatchError(err) {
			return fmt.Errorf("apply %s: cert-manager or Traefik is not installed yet: %w", obj.GetKind(), err)
		}
		if err != nil {
			return fmt.Errorf("apply %s: %w", obj.GetKind(), err)
		}
	}
	return nil
}

func dashboardsCertificateObjects(namespace, domain, email string) []*unstructured.Unstructured {
	acme := map[string]any{
		"server":              letsEncryptServer,
		"privateKeySecretRef": map[string]any{nameField: dashboardsCertificateName + "-acme"},
		"solvers": []any{map[string]any{"dns01": map[string]any{"cloudflare": map[string]any{
			"apiTokenSecretRef": map[string]any{nameField: DashboardsSecretName, "key": DashboardsCloudflareKey},
		}}}},
	}
	if email != "" {
		acme["email"] = email
	}
	issuer := hostObject(issuerGVK, namespace, map[string]any{"acme": acme})
	certificate := hostObject(platform.CertificateGVK, namespace, map[string]any{
		"secretName": DashboardsTLSSecretName,
		"dnsNames":   []any{"*." + domain},
		"issuerRef":  map[string]any{"kind": "Issuer", nameField: dashboardsCertificateName},
	})
	// Traefik picks a certificate by the requested host name from all that its routes name. This route only puts the
	// wildcard certificate there. It answers nothing.
	route := hostObject(platform.TraefikIngressRouteGVK, namespace, map[string]any{
		"entryPoints": []any{"websecure"},
		"routes": []any{map[string]any{
			"kind":     "Rule",
			"match":    "Host(`" + domain + "`)",
			"services": []any{map[string]any{nameField: "noop@internal", "kind": "TraefikService"}},
		}},
		"tls": map[string]any{"secretName": DashboardsTLSSecretName},
	})
	return []*unstructured.Unstructured{issuer, certificate, route}
}

func hostObject(gvk schema.GroupVersionKind, namespace string, spec map[string]any) *unstructured.Unstructured {
	obj := &unstructured.Unstructured{Object: map[string]any{"spec": spec}}
	obj.SetGroupVersionKind(gvk)
	obj.SetNamespace(namespace)
	obj.SetName(dashboardsCertificateName)
	return obj
}
