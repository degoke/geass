package controller

import (
	"context"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	geassv1alpha1 "github.com/degoke/geass/api/v1alpha1"
	"github.com/degoke/geass/pkg/platform"
)

const customerDashboardPort = 8085

func customerDashboardName(cp *geassv1alpha1.GeassControlPlane) string { return cp.Name + "-dashboard" }

// ensureDashboardRoute gives the customer's dashboard a Service, which the console sends the organization's requests
// to, or removes it when the spec has no dashboard. The dashboard has no Ingress of its own.
func (r *GeassControlPlaneReconciler) ensureDashboardRoute(ctx context.Context, cp *geassv1alpha1.GeassControlPlane) error {
	name := metav1.ObjectMeta{Name: customerDashboardName(cp), Namespace: cp.Namespace}
	if cp.Spec.Dashboard == nil {
		cp.Status.DashboardURL = ""
		return client.IgnoreNotFound(r.Delete(ctx, &corev1.Service{ObjectMeta: name}))
	}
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
	cp.Status.DashboardURL = "https://" + cp.Spec.Dashboard.Host
	return nil
}

// applyCustomerSignIn gives the customer's dashboard its address. It is applied on every pass, so a change made in the
// customer's cluster does not last.
func (r *GeassControlPlaneReconciler) applyCustomerSignIn(ctx context.Context, c client.Client, cp *geassv1alpha1.GeassControlPlane) error {
	if cp.Spec.Dashboard == nil {
		return nil
	}
	config := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": geassv1alpha1.GroupVersion.String(),
		"kind":       "GeassPlatformConfig",
		"metadata":   map[string]any{"name": platform.HAReadinessName, "namespace": platform.SystemNamespace},
		"spec":       map[string]any{"dashboardURL": "https://" + cp.Spec.Dashboard.Host},
	}}
	err := c.Apply(ctx, client.ApplyConfigurationFromUnstructured(config), client.FieldOwner(controlPlaneFieldOwner), client.ForceOwnership)
	if meta.IsNoMatchError(err) {
		return errCustomerCRDsNotReady
	}
	if err != nil {
		return fmt.Errorf("set the customer's dashboard address: %w", err)
	}
	return nil
}
