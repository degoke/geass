package controller

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/predicate"

	geassv1alpha1 "github.com/degoke/geass/api/v1alpha1"
	"github.com/degoke/geass/pkg/cloudflare"
	"github.com/degoke/geass/pkg/platform"
)

// This file publishes services through Cloudflare when the dashboard is served from somewhere else, as it is for a
// customer of hosted Geass. The dashboard's own address is then not this cluster's to manage, so nothing here reads or
// writes it: only the hostnames of services get records.

// serviceRecordsRetry is how soon records that could not be made are tried again.
const serviceRecordsRetry = time.Minute

// reconcileServiceRecords points the hostname of every service at a server.
func (r *GeassPlatformConfigReconciler) reconcileServiceRecords(ctx context.Context, config *geassv1alpha1.GeassPlatformConfig) (time.Duration, error) {
	notReady := func(reason, message string) {
		r.tunnel.forget()
		_ = r.setCloudflareReady(ctx, config, metav1.ConditionFalse, reason, message)
	}
	creds, err := r.loadCloudflareCredentials(ctx, config)
	if err != nil {
		return serviceRecordsRetry, err
	}
	if !creds.Valid() {
		notReady("CredentialsIncomplete", "Cloudflare API token, account ID, and zone ID are required")
		return serviceRecordsRetry, nil
	}
	if platform.RootDomainFromConfig(*config) == "" {
		notReady("DomainRequired", "Choose how to publish services, and save")
		return 0, nil
	}
	nodes := &corev1.NodeList{}
	if err := r.List(ctx, nodes); err != nil {
		return serviceRecordsRetry, err
	}
	servers := &geassv1alpha1.GeassNodeList{}
	if err := r.List(ctx, servers, client.InNamespace(platform.SystemNamespace)); err != nil {
		return serviceRecordsRetry, err
	}
	address := platform.ServiceAddress(*config, nodes.Items, servers.Items)
	if address == "" {
		notReady("AddressRequired", "Enter the public IP address of a server")
		return serviceRecordsRetry, nil
	}
	_, hosts, err := r.cloudflareIngressRules(ctx, config)
	if err != nil {
		return serviceRecordsRetry, err
	}
	hosts = hostsInZone(hosts, creds)

	fingerprint := tunnelFingerprint(creds, nil, append([]string{"A " + address}, hosts...))
	if wait, inSync := r.tunnel.inSync(fingerprint, r.clock()); inSync {
		return wait, nil
	}
	r.tunnel.forget()
	cf := &cloudflare.Client{AccountID: creds.AccountID, APIToken: creds.APIToken, HTTP: r.HTTPClient}
	if err := cf.Validate(ctx); err != nil {
		notReady("CredentialsInvalid", cloudflare.TokenValidationMessage(err))
		return serviceRecordsRetry, nil
	}
	taken, complete := ensureRecords(ctx, hosts, func(host string) error {
		return cf.EnsureServiceRecord(ctx, creds.ZoneID, host, address)
	})
	if err := r.setRecordsReady(ctx, config, "DNS records of services point at "+address, taken); err != nil {
		return serviceRecordsRetry, err
	}
	if !complete {
		return serviceRecordsRetry, nil
	}
	r.tunnel.synced(fingerprint, r.clock())
	return platform.RequeueAfterCloudflareResync, nil
}

// ensureRecords makes the record of every hostname. taken are those that already have a record that Geass did not make,
// which stays as it is; complete is false when a record could not be made for another reason, and is to be tried again.
func ensureRecords(ctx context.Context, hosts []string, ensure func(host string) error) (taken []string, complete bool) {
	complete = true
	for _, host := range hosts {
		err := ensure(host)
		switch {
		case err == nil:
		case errors.Is(err, cloudflare.ErrRecordNotOurs):
			taken = append(taken, host)
		default:
			log.FromContext(ctx).Info("Could not ensure Cloudflare DNS record", "host", host, "error", err)
			complete = false
		}
	}
	return taken, complete
}

// setRecordsReady says the connection works, and names the hostnames that were left alone.
func (r *GeassPlatformConfigReconciler) setRecordsReady(ctx context.Context, config *geassv1alpha1.GeassPlatformConfig, message string, taken []string) error {
	if len(taken) == 0 {
		return r.setCloudflareReady(ctx, config, metav1.ConditionTrue, "Ready", message)
	}
	named := taken[:min(len(taken), 5)]
	message = "Cloudflare already has a DNS record that Geass did not make for: " + strings.Join(named, ", ")
	if more := len(taken) - len(named); more > 0 {
		message += fmt.Sprintf(" and %d more", more)
	}
	return r.setCloudflareReady(ctx, config, metav1.ConditionTrue, platform.CloudflareReasonRecordExists, message)
}

// hostsInZone are the hostnames that can have a record in the connected zone, each once. Cloudflare would otherwise put
// the zone's domain behind a name of another domain.
func hostsInZone(hosts []string, creds platform.CloudflareCredentials) []string {
	out := make([]string, 0, len(hosts))
	for _, host := range hosts {
		if creds.HoldsHost(host) && !slices.Contains(out, host) {
			out = append(out, host)
		}
	}
	return out
}

// tunnelName is the name of the tunnel in the Cloudflare account. An account can be connected to several clusters of
// hosted Geass, and a tunnel holds the routes of one, so there the name carries the cluster's identity.
func (r *GeassPlatformConfigReconciler) tunnelName(ctx context.Context) (string, error) {
	if !r.DashboardElsewhere {
		return platform.CloudflareTunnelName, nil
	}
	namespace := &corev1.Namespace{}
	if err := r.Get(ctx, client.ObjectKey{Name: metav1.NamespaceSystem}, namespace); err != nil {
		return "", fmt.Errorf("read the cluster's identity: %w", err)
	}
	return platform.CloudflareTunnelName + "-" + string(namespace.UID), nil
}

// servingAddressChanged lets through the changes to a node that can move the records of services to another server.
func servingAddressChanged() predicate.Predicate {
	serving := func(o client.Object) string {
		node, ok := o.(*corev1.Node)
		if !ok {
			return ""
		}
		address := platform.ServiceAddress(geassv1alpha1.GeassPlatformConfig{}, []corev1.Node{*node}, nil)
		return fmt.Sprintf("%s %t %t", address, nodeReady(node), platform.NodeBeingRemoved(node))
	}
	return predicate.Funcs{
		CreateFunc:  func(event.CreateEvent) bool { return true },
		DeleteFunc:  func(event.DeleteEvent) bool { return true },
		GenericFunc: func(event.GenericEvent) bool { return false },
		UpdateFunc:  func(e event.UpdateEvent) bool { return serving(e.ObjectOld) != serving(e.ObjectNew) },
	}
}

// defaultHostsChanged lets through the changes to the platform configuration that decide whether a service without a
// hostname is given one.
func defaultHostsChanged() predicate.Predicate {
	domain := func(o client.Object) string {
		config, ok := o.(*geassv1alpha1.GeassPlatformConfig)
		if !ok || !platform.IsConditionTrue(config.Status.Conditions, platform.ConditionCloudflareReady) {
			return ""
		}
		return platform.RootDomainFromConfig(*config)
	}
	return predicate.Funcs{
		CreateFunc:  func(event.CreateEvent) bool { return false },
		DeleteFunc:  func(event.DeleteEvent) bool { return false },
		GenericFunc: func(event.GenericEvent) bool { return false },
		UpdateFunc: func(e event.UpdateEvent) bool {
			after := domain(e.ObjectNew)
			return after != "" && domain(e.ObjectOld) != after
		},
	}
}
