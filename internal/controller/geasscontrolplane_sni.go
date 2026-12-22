package controller

import (
	"context"
	"fmt"
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"

	geassv1alpha1 "github.com/degoke/geass/api/v1alpha1"
)

// A control plane with spec.apiHost is reached on port 443 of the management cluster's Traefik, by the TLS server name,
// so the management server opens one port for every customer:
//
//   - The customer's servers join at https://<apiHost>:443 with --disable-apiserver-lb, so the kubelet and the agent's
//     tunnel name the host. Traefik passes those connections through to the K3s server.
//   - A pod reaches the API server through the kubernetes Service, by IP, with no server name. The K3s server
//     advertises controlPlaneRelayAddress, and a relay on each customer server holds that address. The relay wraps each
//     connection in TLS for the "-relay" host, and Traefik unwraps it to the K3s server. The pod's own TLS to the API
//     server stays end to end inside.
//
// Kubernetes refuses a link-local address in the Service's endpoints, so the address is from the benchmarking range,
// which the internet does not route.

const (
	controlPlaneRelayAddress = "198.18.0.1"
	controlPlaneRelayImage   = "alpine/socat:1.8.0.3"
	controlPlaneRelayName    = "geass-apiserver-relay"
	controlPlaneSNIPort      = 443
)

var ingressRouteTCPGVK = schema.GroupVersionKind{Group: "traefik.io", Version: "v1alpha1", Kind: "IngressRouteTCP"}

// controlPlaneRelayHost is apiHost with "-relay" after its first label, which the same wildcard certificate covers.
func controlPlaneRelayHost(apiHost string) string {
	first, rest, _ := strings.Cut(apiHost, ".")
	return first + "-relay." + rest
}

// ensureSNIRoutes passes the customer's servers through to the K3s server, and unwraps the relay's connections to it.
func (r *GeassControlPlaneReconciler) ensureSNIRoutes(ctx context.Context, cp *geassv1alpha1.GeassControlPlane) error {
	routes := []struct {
		name, host string
		tls        map[string]any
	}{
		{cp.Name + "-api", cp.Spec.APIHost, map[string]any{"passthrough": true}},
		{cp.Name + "-relay", controlPlaneRelayHost(cp.Spec.APIHost), map[string]any{}},
	}
	for _, route := range routes {
		obj := &unstructured.Unstructured{Object: map[string]any{
			"spec": map[string]any{
				"entryPoints": []any{"websecure"},
				"routes": []any{map[string]any{
					"match":    "HostSNI(`" + route.host + "`)",
					"services": []any{map[string]any{"name": cp.Name, "port": int64(controlPlaneAPIPort)}},
				}},
				"tls": route.tls,
			},
		}}
		obj.SetGroupVersionKind(ingressRouteTCPGVK)
		obj.SetName(route.name)
		obj.SetNamespace(cp.Namespace)
		obj.SetLabels(controlPlaneLabels(cp))
		obj.SetOwnerReferences([]metav1.OwnerReference{*metav1.NewControllerRef(cp, geassv1alpha1.GroupVersion.WithKind("GeassControlPlane"))})
		if err := r.Apply(ctx, client.ApplyConfigurationFromUnstructured(obj), client.FieldOwner(controlPlaneFieldOwner), client.ForceOwnership); err != nil {
			return fmt.Errorf("route %s to the control plane: %w", route.host, err)
		}
	}
	return nil
}

// apiServerRelay is the relay on each of the customer's servers. It holds the advertised address on a dummy interface,
// and wraps each connection to it in TLS for the relay host. The outer TLS is not verified: the API server's own TLS
// inside it is.
func apiServerRelay(apiHost string) *appsv1.DaemonSet {
	labels := map[string]string{"app.kubernetes.io/name": controlPlaneRelayName}
	relay := controlPlaneRelayHost(apiHost)
	netAdmin := &corev1.SecurityContext{Capabilities: &corev1.Capabilities{Add: []corev1.Capability{"NET_ADMIN"}}}
	return &appsv1.DaemonSet{
		TypeMeta:   metav1.TypeMeta{APIVersion: "apps/v1", Kind: "DaemonSet"},
		ObjectMeta: metav1.ObjectMeta{Name: controlPlaneRelayName, Namespace: metav1.NamespaceSystem, Labels: labels},
		Spec: appsv1.DaemonSetSpec{
			Selector: &metav1.LabelSelector{MatchLabels: labels},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: labels},
				Spec: corev1.PodSpec{
					HostNetwork:                  true,
					PriorityClassName:            "system-node-critical",
					AutomountServiceAccountToken: new(bool),
					Tolerations:                  []corev1.Toleration{{Operator: corev1.TolerationOpExists}},
					InitContainers: []corev1.Container{{
						Name:            "address",
						Image:           controlPlaneRelayImage,
						Command:         []string{"sh", "-c", "ip link add geass-api type dummy 2>/dev/null; ip addr replace " + controlPlaneRelayAddress + "/32 dev geass-api && ip link set geass-api up"},
						SecurityContext: netAdmin,
					}},
					Containers: []corev1.Container{{
						Name:  "relay",
						Image: controlPlaneRelayImage,
						Args: []string{
							fmt.Sprintf("TCP-LISTEN:%d,bind=%s,fork,reuseaddr", controlPlaneAPIPort, controlPlaneRelayAddress),
							fmt.Sprintf("OPENSSL:%s:%d,verify=0,snihost=%s", relay, controlPlaneSNIPort, relay),
						},
						Resources: corev1.ResourceRequirements{Requests: corev1.ResourceList{
							corev1.ResourceCPU: resource.MustParse("5m"), corev1.ResourceMemory: resource.MustParse("8Mi"),
						}},
					}},
				},
			},
		},
	}
}

func mustUnstructured(obj any) *unstructured.Unstructured {
	fields, err := runtime.DefaultUnstructuredConverter.ToUnstructured(obj)
	if err != nil {
		panic(err)
	}
	return &unstructured.Unstructured{Object: fields}
}
