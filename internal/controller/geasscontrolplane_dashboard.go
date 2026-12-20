package controller

import (
	"context"
	"fmt"
	"strings"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	geassv1alpha1 "github.com/degoke/geass/api/v1alpha1"
	"github.com/degoke/geass/pkg/platform"
)

const (
	customerDashboardPort = 8085
	// customerSignInSecret holds the sign-in client secret in the customer's cluster.
	customerSignInSecret = "geass-sign-in"
)

func customerDashboardName(cp *geassv1alpha1.GeassControlPlane) string { return cp.Name + "-dashboard" }

// ensureDashboardRoute publishes the customer's dashboard at its host through the management cluster's ingress
// controller, or removes it when the spec has no dashboard.
func (r *GeassControlPlaneReconciler) ensureDashboardRoute(ctx context.Context, cp *geassv1alpha1.GeassControlPlane) error {
	name := metav1.ObjectMeta{Name: customerDashboardName(cp), Namespace: cp.Namespace}
	if cp.Spec.Dashboard == nil {
		cp.Status.DashboardURL = ""
		for _, obj := range []client.Object{&networkingv1.Ingress{ObjectMeta: name}, &corev1.Service{ObjectMeta: name}} {
			if err := client.IgnoreNotFound(r.Delete(ctx, obj)); err != nil {
				return err
			}
		}
		return nil
	}
	host := cp.Spec.Dashboard.Host

	svc := &corev1.Service{ObjectMeta: name}
	if _, err := controllerutil.CreateOrUpdate(ctx, r.Client, svc, func() error {
		svc.Labels = customerOperatorLabels(cp)
		svc.Spec.Selector = customerOperatorLabels(cp)
		svc.Spec.Ports = []corev1.ServicePort{{
			Name:       "http",
			Protocol:   corev1.ProtocolTCP,
			Port:       80,
			TargetPort: intstr.FromInt32(customerDashboardPort),
		}}
		return controllerutil.SetControllerReference(cp, svc, r.Scheme)
	}); err != nil {
		return fmt.Errorf("make the dashboard's Service: %w", err)
	}

	wildcard, err := r.coveredByWildcard(ctx, host)
	if err != nil {
		return err
	}
	ing := &networkingv1.Ingress{ObjectMeta: name}
	if _, err := controllerutil.CreateOrUpdate(ctx, r.Client, ing, func() error {
		prefix := networkingv1.PathTypePrefix
		ing.Labels = customerOperatorLabels(cp)
		tls := networkingv1.IngressTLS{Hosts: []string{host}}
		if wildcard {
			// No secret name: Traefik serves the wildcard certificate.
			delete(ing.Annotations, certManagerIssuerAnnotation)
		} else {
			tls.SecretName = name.Name + "-tls"
			metav1.SetMetaDataAnnotation(&ing.ObjectMeta, certManagerIssuerAnnotation, platform.ClusterIssuerName)
		}
		ing.Spec.TLS = []networkingv1.IngressTLS{tls}
		ing.Spec.Rules = []networkingv1.IngressRule{{
			Host: host,
			IngressRuleValue: networkingv1.IngressRuleValue{HTTP: &networkingv1.HTTPIngressRuleValue{
				Paths: []networkingv1.HTTPIngressPath{{
					Path:     "/",
					PathType: &prefix,
					Backend: networkingv1.IngressBackend{Service: &networkingv1.IngressServiceBackend{
						Name: svc.Name,
						Port: networkingv1.ServiceBackendPort{Number: 80},
					}},
				}},
			}},
		}}
		return controllerutil.SetControllerReference(cp, ing, r.Scheme)
	}); err != nil {
		return fmt.Errorf("make the dashboard's Ingress: %w", err)
	}
	cp.Status.DashboardURL = "https://" + host
	return nil
}

// applyCustomerSignIn gives the customer's dashboard its address and turns on sign-in through the identity provider.
// The fields are applied on every pass, so a change made in the customer's cluster does not last.
func (r *GeassControlPlaneReconciler) applyCustomerSignIn(ctx context.Context, c client.Client, cp *geassv1alpha1.GeassControlPlane) error {
	dashboard := cp.Spec.Dashboard
	if dashboard == nil {
		return nil
	}
	oidc := dashboard.OIDC.DeepCopy()
	if oidc.CredentialRef != nil {
		source := &corev1.Secret{}
		if err := r.Get(ctx, client.ObjectKey{Namespace: cp.Namespace, Name: oidc.CredentialRef.Name}, source); err != nil {
			return fmt.Errorf("read the sign-in client secret: %w", err)
		}
		target := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: customerSignInSecret, Namespace: platform.SystemNamespace}}
		if _, err := controllerutil.CreateOrUpdate(ctx, c, target, func() error {
			key := platform.PlatformAuthClientSecretKey
			target.Data = map[string][]byte{key: source.Data[key]}
			return nil
		}); err != nil {
			return fmt.Errorf("store the sign-in client secret in the customer's cluster: %w", err)
		}
		oidc.CredentialRef = &corev1.LocalObjectReference{Name: customerSignInSecret}
	}
	oidcFields, err := runtime.DefaultUnstructuredConverter.ToUnstructured(oidc)
	if err != nil {
		return err
	}
	config := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": geassv1alpha1.GroupVersion.String(),
		"kind":       "GeassPlatformConfig",
		"metadata":   map[string]any{"name": platform.HAReadinessName, "namespace": platform.SystemNamespace},
		"spec": map[string]any{
			"dashboardURL": "https://" + dashboard.Host,
			"auth":         map[string]any{"mode": "external", "oidc": oidcFields},
		},
	}}
	err = c.Apply(ctx, client.ApplyConfigurationFromUnstructured(config), client.FieldOwner(controlPlaneFieldOwner), client.ForceOwnership)
	if meta.IsNoMatchError(err) {
		return errCustomerCRDsNotReady
	}
	if err != nil {
		return fmt.Errorf("set the customer's sign-in: %w", err)
	}
	return nil
}

// coveredByWildcard says whether the dashboards wildcard certificate covers host.
func (r *GeassControlPlaneReconciler) coveredByWildcard(ctx context.Context, host string) (bool, error) {
	if r.HostNamespace == "" {
		return false, nil
	}
	secret := &corev1.Secret{}
	if err := r.Get(ctx, client.ObjectKey{Namespace: r.HostNamespace, Name: DashboardsSecretName}, secret); err != nil {
		return false, client.IgnoreNotFound(err)
	}
	domain := strings.TrimSpace(string(secret.Data[DashboardsDomainKey]))
	label, found := strings.CutSuffix(host, "."+domain)
	return domain != "" && found && label != "" && !strings.Contains(label, "."), nil
}
