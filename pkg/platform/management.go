package platform

import (
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
)

// What a management server has and other clusters do not, besides ControlPlaneHostNamespace. The control plane host, the
// console, and the management server's own dashboard use the same names.
const (
	// CustomersNamespace holds the customers' control planes.
	CustomersNamespace = "geass-customers"
	// LabelCustomerOrganization names the sign-up service's organization that a control plane belongs to.
	LabelCustomerOrganization = "geass.dev/organization"

	// ConsoleSecretName is the Secret in ControlPlaneHostNamespace that sets the console up. The keys say where the sign-up
	// service is, which certificate it has, and the token of its internal API.
	ConsoleSecretName   = "console"
	ConsoleKeyAuthURL   = "auth-url"
	ConsoleKeyAuthCA    = "auth-ca"
	ConsoleKeyAuthToken = "auth-token"

	// FleetMetricsURL and FleetAlertsURL are the VictoriaMetrics and the Alertmanager of config/control-plane-host.
	FleetMetricsURL = "http://geass-metrics." + ControlPlaneHostNamespace + ".svc:8428"
	FleetAlertsURL  = "http://geass-fleet-alerts." + ControlPlaneHostNamespace + ".svc:9093"
)

// ControlPlaneReasonPaused is the reason of the Ready condition of a GeassControlPlane that is paused.
const ControlPlaneReasonPaused = "Paused"

// ControlPlaneResources are the requests and limits of a customer's K3s server. The largest server measured, with every
// add-on, used 772 MiB (docs/hosted-architecture.md).
func ControlPlaneResources(set corev1.ResourceRequirements) corev1.ResourceRequirements {
	if len(set.Requests) > 0 || len(set.Limits) > 0 {
		return set
	}
	return corev1.ResourceRequirements{
		Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("100m"), corev1.ResourceMemory: resource.MustParse("512Mi")},
		Limits: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("1"), corev1.ResourceMemory: resource.MustParse("1536Mi"),
			// Logs and files outside the volume.
			corev1.ResourceEphemeralStorage: resource.MustParse("1Gi")},
	}
}
