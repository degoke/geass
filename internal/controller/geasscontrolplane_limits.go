package controller

import (
	"context"
	"fmt"
	"net/url"
	"strconv"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	geassv1alpha1 "github.com/degoke/geass/api/v1alpha1"
	"github.com/degoke/geass/pkg/platform"
)

// Customers share the management server, and a customer who is root on a server can become an admin of their own control
// plane. So each K3s server has limits, and reaches only what it needs on the management server's network.

// controlPlaneResources are the K3s server's requests and limits. The largest server measured, with every add-on, used
// 772 MiB (docs/hosted-architecture.md).
func controlPlaneResources(cp *geassv1alpha1.GeassControlPlane) corev1.ResourceRequirements {
	if len(cp.Spec.Resources.Requests) > 0 || len(cp.Spec.Resources.Limits) > 0 {
		return cp.Spec.Resources
	}
	return requirements("100m", "512Mi", "1", "1536Mi")
}

func requirements(cpu, memory, maxCPU, maxMemory string) corev1.ResourceRequirements {
	return corev1.ResourceRequirements{
		Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse(cpu), corev1.ResourceMemory: resource.MustParse(memory)},
		Limits: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse(maxCPU), corev1.ResourceMemory: resource.MustParse(maxMemory),
			// Logs and files outside the volume.
			corev1.ResourceEphemeralStorage: resource.MustParse("1Gi")},
	}
}

// goMemoryLimit makes Go collect garbage harder near the container's memory limit, before the kernel kills it.
func goMemoryLimit(resources corev1.ResourceRequirements) []corev1.EnvVar {
	limit, ok := resources.Limits[corev1.ResourceMemory]
	if !ok || limit.IsZero() {
		return nil
	}
	return []corev1.EnvVar{{Name: "GOMEMLIMIT", Value: strconv.FormatInt(limit.Value()/10*9, 10)}}
}

const labelAppName = "app.kubernetes.io/name"

var privateNetworks = []string{"0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16", "172.16.0.0/12",
	"192.168.0.0/16", "198.18.0.0/15"}

// controlPlanePolicy limits the K3s server's pod to DNS, HTTPS on the internet, and the datastore or bucket it is
// configured with. The server reaches the customer's machines through the tunnels that they open, so it needs no more.
// storagePorts are the ports of a datastore or bucket that can have a private address.
func controlPlanePolicy(cp *geassv1alpha1.GeassControlPlane, hostNamespace string, storagePorts []int32) *networkingv1.NetworkPolicy {
	port := func(protocol corev1.Protocol, number int32) networkingv1.NetworkPolicyPort {
		value := intstr.FromInt32(number)
		return networkingv1.NetworkPolicyPort{Protocol: &protocol, Port: &value}
	}
	namespace := func(name string) *metav1.LabelSelector {
		return &metav1.LabelSelector{MatchLabels: map[string]string{platform.LabelNamespaceName: name}}
	}
	itself := networkingv1.NetworkPolicyPeer{PodSelector: &metav1.LabelSelector{MatchLabels: controlPlaneLabels(cp)}}
	api := []networkingv1.NetworkPolicyPort{port(corev1.ProtocolTCP, controlPlaneAPIPort)}

	ingress := networkingv1.NetworkPolicyIngressRule{Ports: api}
	// Without an API host, customers' servers connect to a node port, from any address.
	if cp.Spec.APIHost != "" {
		ingress.From = []networkingv1.NetworkPolicyPeer{
			itself,
			{PodSelector: &metav1.LabelSelector{MatchLabels: customerOperatorLabels(cp)}},
			{NamespaceSelector: namespace(metav1.NamespaceSystem), PodSelector: &metav1.LabelSelector{
				MatchLabels: map[string]string{labelAppName: "traefik"}}},
			{NamespaceSelector: namespace(hostNamespace), PodSelector: &metav1.LabelSelector{
				MatchLabels: map[string]string{"app.kubernetes.io/component": "control-plane-host"}}},
		}
	}
	egress := make([]networkingv1.NetworkPolicyEgressRule, 0, 3+len(storagePorts))
	egress = append(egress,
		networkingv1.NetworkPolicyEgressRule{To: []networkingv1.NetworkPolicyPeer{{NamespaceSelector: namespace(metav1.NamespaceSystem)}},
			Ports: []networkingv1.NetworkPolicyPort{port(corev1.ProtocolUDP, 53), port(corev1.ProtocolTCP, 53)}},
		networkingv1.NetworkPolicyEgressRule{To: []networkingv1.NetworkPolicyPeer{itself}, Ports: api},
		networkingv1.NetworkPolicyEgressRule{To: []networkingv1.NetworkPolicyPeer{{IPBlock: &networkingv1.IPBlock{CIDR: "0.0.0.0/0", Except: privateNetworks}}},
			Ports: []networkingv1.NetworkPolicyPort{port(corev1.ProtocolTCP, 443)}},
	)

	for _, number := range storagePorts {
		egress = append(egress, networkingv1.NetworkPolicyEgressRule{
			To: []networkingv1.NetworkPolicyPeer{
				{NamespaceSelector: &metav1.LabelSelector{}},
				{IPBlock: &networkingv1.IPBlock{CIDR: "0.0.0.0/0", Except: []string{"169.254.0.0/16"}}},
			},
			Ports: []networkingv1.NetworkPolicyPort{port(corev1.ProtocolTCP, number)},
		})
	}
	return &networkingv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{Name: cp.Name, Namespace: cp.Namespace, Labels: controlPlaneLabels(cp)},
		Spec: networkingv1.NetworkPolicySpec{
			PodSelector: metav1.LabelSelector{MatchLabels: controlPlaneLabels(cp)},
			PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress, networkingv1.PolicyTypeEgress},
			Ingress:     []networkingv1.NetworkPolicyIngressRule{ingress},
			Egress:      egress,
		},
	}
}

func (r *GeassControlPlaneReconciler) ensureNetworkPolicy(ctx context.Context, cp *geassv1alpha1.GeassControlPlane, backup *datastoreBackup) error {
	ports, err := r.storagePorts(ctx, cp, backup)
	if err != nil {
		return err
	}
	host := r.HostNamespace
	if host == "" {
		host = "geass-control-planes"
	}
	desired := controlPlanePolicy(cp, host, ports)
	policy := &networkingv1.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{Name: desired.Name, Namespace: desired.Namespace}}
	if _, err := controllerutil.CreateOrUpdate(ctx, r.Client, policy, func() error {
		policy.Labels, policy.Spec = desired.Labels, desired.Spec
		return controllerutil.SetControllerReference(cp, policy, r.Scheme)
	}); err != nil {
		return fmt.Errorf("limit the control plane's network: %w", err)
	}
	return nil
}

func (r *GeassControlPlaneReconciler) storagePorts(ctx context.Context, cp *geassv1alpha1.GeassControlPlane, backup *datastoreBackup) ([]int32, error) {
	if ds := cp.Spec.Datastore; ds != nil {
		secret := &corev1.Secret{}
		if err := r.Get(ctx, client.ObjectKey{Namespace: cp.Namespace, Name: ds.EndpointSecretRef.Name}, secret); apierrors.IsNotFound(err) {
			return nil, nil
		} else if err != nil {
			return nil, fmt.Errorf("read the datastore endpoint: %w", err)
		}
		number, err := endpointPort(string(secret.Data[ds.EndpointSecretRef.Key]), 5432)
		if err != nil {
			return nil, fmt.Errorf("the datastore endpoint in Secret %s has no valid address", secret.Name)
		}
		return []int32{number}, nil
	}
	if backup == nil || platform.EtcdSnapshotsIsAWS(&backup.Spec) {
		return nil, nil
	}
	fallback := int32(443)
	if backup.Spec.Insecure {
		fallback = 80
	}
	number, err := endpointPort(backup.endpoint(), fallback)
	if err != nil {
		return nil, fmt.Errorf("the bucket's endpoint is not valid: %w", err)
	}
	return []int32{number}, nil
}

func endpointPort(endpoint string, fallback int32) (int32, error) {
	u, err := url.Parse(endpoint)
	if err != nil {
		return 0, err
	}
	if u.Port() == "" {
		return fallback, nil
	}
	number, err := strconv.ParseInt(u.Port(), 10, 32)
	return int32(number), err
}
