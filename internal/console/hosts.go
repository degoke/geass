package console

import (
	"context"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"

	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	geassv1alpha1 "github.com/degoke/geass/api/v1alpha1"
	"github.com/degoke/geass/pkg/frontdoor"
)

// AnnotationHost is the organization's own host on a control plane, <slug>.<domain>. It does not change when the
// slug does, so the GitHub App's webhook URL stays valid.
const AnnotationHost = "geass.dev/organization-host"

const githubWebhookPath = "/webhooks/github"

// reservedLabels are host labels that an organization does not get.
var reservedLabels = map[string]bool{"console": true, "auth": true, "www": true, "api": true, "mail": true}

// newOrganizationHost picks the host of a new organization from its slug.
func (c *Console) newOrganizationHost(ctx context.Context, organizationID, controlPlane string) (string, error) {
	var found struct {
		Slug string `json:"slug"`
	}
	if err := c.internalPost(ctx, "/internal/organizations/slug", map[string]string{"organizationId": organizationID}, "", &found); err != nil {
		return "", err
	}
	label := hostLabel(found.Slug)
	taken, err := c.hostsTaken(ctx)
	if err != nil {
		return "", err
	}
	if label == "" || reservedLabels[label] || strings.HasPrefix(label, "c-") || taken[label+"."+c.Config.Domain] {
		// The control plane name is unique, so its hash makes the label unique.
		label = strings.Trim(label+"-"+strings.TrimPrefix(controlPlane, "c-")[:6], "-")
	}
	return label + "." + c.Config.Domain, nil
}

func (c *Console) hostsTaken(ctx context.Context) (map[string]bool, error) {
	var all geassv1alpha1.GeassControlPlaneList
	if err := c.Client.List(ctx, &all, client.InNamespace(c.Config.Namespace)); err != nil {
		return nil, err
	}
	taken := map[string]bool{}
	for _, cp := range all.Items {
		if host := cp.Annotations[AnnotationHost]; host != "" {
			taken[host] = true
		}
	}
	return taken, nil
}

// hostLabel makes a DNS label from a slug.
func hostLabel(slug string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(slug) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case b.Len() > 0 && !strings.HasSuffix(b.String(), "-"):
			b.WriteByte('-')
		}
	}
	label := b.String()
	if len(label) > 40 {
		label = label[:40]
	}
	return strings.Trim(label, "-")
}

// tendOrganization gives a control plane its host, if it has none, and its operator its settings.
func (c *Console) tendOrganization(ctx context.Context, cp *geassv1alpha1.GeassControlPlane) error {
	org := cp.Labels[LabelOrganization]
	if cp.Name != ControlPlaneName(org) {
		return nil
	}
	if cp.Annotations[AnnotationHost] == "" {
		host, err := c.newOrganizationHost(ctx, org, cp.Name)
		if err != nil {
			return err
		}
		patch := client.MergeFrom(cp.DeepCopy())
		if cp.Annotations == nil {
			cp.Annotations = map[string]string{}
		}
		cp.Annotations[AnnotationHost] = host
		if err := c.Client.Patch(ctx, cp, patch); err != nil {
			return err
		}
	}
	return c.ensureAuthSecret(ctx, cp)
}

// organizationHosts sends a GitHub webhook on an organization's host to that organization's dashboard. The
// dashboard checks the webhook's signature. Nothing else is served on those hosts.
func (c *Console) organizationHosts(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := strings.ToLower(r.Host)
		if i := strings.LastIndex(host, ":"); i > 0 && !strings.Contains(host[i:], "]") {
			host = host[:i]
		}
		if host == c.Config.Host || !strings.HasSuffix(host, "."+c.Config.Domain) {
			next.ServeHTTP(w, r)
			return
		}
		if r.Method != http.MethodPost || r.URL.Path != githubWebhookPath {
			http.NotFound(w, r)
			return
		}
		cp, err := c.controlPlaneAt(r.Context(), host)
		if err != nil {
			c.fail(w, r, err)
			return
		}
		if cp == nil || !controlPlaneReady(cp) {
			writeError(w, http.StatusServiceUnavailable, "the organization has no running cluster")
			return
		}
		target, err := url.Parse(c.dashboardURL(cp.Name))
		if err != nil {
			c.fail(w, r, err)
			return
		}
		proxy := &httputil.ReverseProxy{
			Rewrite: func(pr *httputil.ProxyRequest) {
				pr.SetURL(target)
				pr.Out.Host = pr.In.Host
				pr.Out.Header.Set("X-Forwarded-For", clientIP(pr.In))
				pr.Out.Header.Set("X-Forwarded-Proto", "https")
				pr.Out.Header.Del("Cookie")
				pr.Out.Header.Del("Authorization")
				pr.Out.Header.Del(OrganizationHeader)
				pr.Out.Header.Del(frontdoor.Header)
			},
			ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
				logf.FromContext(r.Context()).Error(err, "Could not reach the dashboard", "controlPlane", cp.Name)
				writeError(w, http.StatusBadGateway, "the cluster's dashboard did not answer")
			},
		}
		proxy.ServeHTTP(w, r)
	})
}

// controlPlaneAt is the control plane whose organization has the host, or nil.
func (c *Console) controlPlaneAt(ctx context.Context, host string) (*geassv1alpha1.GeassControlPlane, error) {
	var all geassv1alpha1.GeassControlPlaneList
	if err := c.Client.List(ctx, &all, client.InNamespace(c.Config.Namespace)); err != nil {
		return nil, err
	}
	for i := range all.Items {
		cp := &all.Items[i]
		if cp.Annotations[AnnotationHost] == host && cp.Name == ControlPlaneName(cp.Labels[LabelOrganization]) {
			return cp, nil
		}
	}
	return nil, nil
}
