package dashboard

import (
	"context"
	"net/http"
	"strings"

	"k8s.io/apimachinery/pkg/api/meta"
	"sigs.k8s.io/controller-runtime/pkg/client"

	geassv1alpha1 "github.com/degoke/geass/api/v1alpha1"
	"github.com/degoke/geass/pkg/platform"
)

// servicePublishing is how a customer of hosted Geass publishes services through Cloudflare. A dashboard that runs in
// its own cluster has the Domain page for this, which also moves the dashboard. Here the console has its own address,
// so only the part about services is chosen, with the connection.
type servicePublishing struct {
	rootDomain string
	exposure   geassv1alpha1.DashboardExposure
	address    string
}

func (p *servicePublishing) applyTo(spec *geassv1alpha1.GeassPlatformConfigSpec) {
	spec.RootDomain = p.rootDomain
	spec.DashboardExposure = p.exposure
	spec.ServiceAddress = p.address
	if p.exposure != geassv1alpha1.DashboardExposureCloudflareTunnel {
		spec.TunnelCNAMETarget = ""
	}
}

// servicePublishingFromForm reads the choice from the connector's form. A field the form leaves out keeps its value.
// The message says what a person has to correct. It returns nil when the dashboard is not hosted.
func (s *Server) servicePublishingFromForm(r *http.Request, zoneName string) (publish *servicePublishing, message string, err error) {
	if !s.Hosted {
		return nil, "", nil
	}
	config, err := s.platformConfig(r.Context())
	if err != nil {
		return nil, "", err
	}
	publish = &servicePublishing{
		rootDomain: strings.ToLower(zoneName),
		exposure:   platform.DashboardExposureFromConfig(config),
		address:    config.Spec.ServiceAddress,
	}
	if !platform.IsDomain(publish.rootDomain) {
		return nil, "The DNS zone's name is not a domain", nil
	}
	if r.Form.Has("exposure") {
		publish.exposure = normalizeDashboardExposure(r.FormValue("exposure"))
	}
	if r.Form.Has("address") {
		entered := strings.TrimSpace(r.FormValue("address"))
		publish.address = platform.PublicIPv4(entered)
		if entered != "" && publish.address == "" {
			return nil, "Enter a public IPv4 address, such as 203.0.113.10", nil
		}
	}
	if publish.exposure == geassv1alpha1.DashboardExposureCloudflareTunnel || publish.address != "" {
		return publish, "", nil
	}
	detected, err := s.detectedServiceAddress(r.Context())
	if err != nil {
		return nil, "", err
	}
	if detected == "" {
		return nil, "Enter the public IP address of a server", nil
	}
	return publish, "", nil
}

// detectedServiceAddress is the address that services get when nobody entered one, or "".
func (s *Server) detectedServiceAddress(ctx context.Context) (string, error) {
	nodes, err := s.listNodes(ctx)
	if err != nil {
		return "", err
	}
	var servers geassv1alpha1.GeassNodeList
	if err := s.Client.List(asSystem(ctx), &servers, client.InNamespace(systemNamespace)); err != nil {
		return "", err
	}
	return platform.ServiceAddress(geassv1alpha1.GeassPlatformConfig{}, nodes, servers.Items), nil
}

// addServicePublishing adds what the connector's page shows of the choice, and what the operator says about it.
func (s *Server) addServicePublishing(ctx context.Context, info map[string]any, config geassv1alpha1.GeassPlatformConfig) error {
	detected, err := s.detectedServiceAddress(ctx)
	if err != nil {
		return err
	}
	info["exposure"] = platform.DashboardExposureFromConfig(config)
	info["address"] = config.Spec.ServiceAddress
	info["detectedAddress"] = detected
	condition := meta.FindStatusCondition(config.Status.Conditions, platform.ConditionCloudflareReady)
	if condition != nil && platform.CloudflareConfigured(config) &&
		(!platform.IsConditionTrue(config.Status.Conditions, platform.ConditionCloudflareReady) || condition.Reason == platform.CloudflareReasonRecordExists) {
		info["message"] = condition.Message
	}
	return nil
}
