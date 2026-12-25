package dashboard

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/client-go/util/retry"
	"sigs.k8s.io/controller-runtime/pkg/client"
	ctrllog "sigs.k8s.io/controller-runtime/pkg/log"

	geassv1alpha1 "github.com/degoke/geass/api/v1alpha1"
	"github.com/degoke/geass/pkg/platform"
)

// What an administrator can set. A K3s server with every add-on uses about 772 MiB, so less than 1 GiB would stop it.
var (
	customerLeastCPU, customerMostCPU       = resource.MustParse("500m"), resource.MustParse("16")
	customerLeastMemory, customerMostMemory = resource.MustParse("1Gi"), resource.MustParse("64Gi")
)

// handleCustomerRoutes serves an administrator's changes to one customer's control plane, named as in GET /api/customers.
func (s *Server) handleCustomerRoutes(w http.ResponseWriter, r *http.Request) {
	if !requireMutation(w, r, "/") || !parseFormOrRedirect(w, r, "/") || !requirePlatformContext(w, r) {
		return
	}
	if !s.sessionCanMutate(r) {
		writeJSON(w, http.StatusForbidden, map[string]string{dashboardLiteralError: "only administrators can change a customer"})
		return
	}
	console, err := s.consoleSecret(r.Context())
	if err != nil {
		writeDashboardUnavailable(w)
		return
	}
	if console == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{dashboardLiteralError: "this server has no customers"})
		return
	}
	name, action, _ := strings.Cut(strings.Trim(strings.TrimPrefix(r.URL.Path, "/customers/"), "/"), "/")
	var change func(*geassv1alpha1.GeassControlPlane)
	switch action {
	case "pause":
		change = func(plane *geassv1alpha1.GeassControlPlane) { plane.Spec.Paused = true }
	case "resume":
		change = func(plane *geassv1alpha1.GeassControlPlane) { plane.Spec.Paused = false }
	case "limits":
		cpu, memory, err := customerLimits(r.FormValue("cpu"), r.FormValue("memory"))
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{dashboardLiteralError: err.Error()})
			return
		}
		change = func(plane *geassv1alpha1.GeassControlPlane) { setCustomerLimits(plane, cpu, memory) }
	default:
		http.NotFound(w, r)
		return
	}
	err = retry.RetryOnConflict(writeRetry, func() error {
		ctx := asSystem(r.Context())
		plane := &geassv1alpha1.GeassControlPlane{}
		if err := s.Client.Get(ctx, client.ObjectKey{Namespace: platform.CustomersNamespace, Name: name}, plane); err != nil {
			return err
		}
		if !plane.DeletionTimestamp.IsZero() {
			return userError{http.StatusConflict, "this customer is being deleted"}
		}
		change(plane)
		return s.Client.Update(ctx, plane)
	})
	var refused userError
	switch {
	case err == nil:
		ctrllog.FromContext(r.Context()).Info("Changed customer", "controlPlane", name, "action", action, "by", s.currentSession(r).Username)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	case apierrors.IsNotFound(err):
		writeJSON(w, http.StatusNotFound, map[string]string{dashboardLiteralError: "no such customer"})
	case errors.As(err, &refused):
		writeJSON(w, refused.status, map[string]string{dashboardLiteralError: refused.text})
	default:
		ctrllog.FromContext(r.Context()).Error(err, "Could not change customer", "controlPlane", name)
		writeJSON(w, http.StatusInternalServerError, map[string]string{dashboardLiteralError: "could not change the customer"})
	}
}

func customerLimits(cpu, memory string) (cpuLimit, memoryLimit resource.Quantity, err error) {
	for _, limit := range []struct {
		name, value string
		least, most resource.Quantity
		into        *resource.Quantity
	}{
		{"CPU", cpu, customerLeastCPU, customerMostCPU, &cpuLimit},
		{customerPartMemory, memory, customerLeastMemory, customerMostMemory, &memoryLimit},
	} {
		value, parseErr := resource.ParseQuantity(strings.TrimSpace(limit.value))
		if parseErr != nil || value.Cmp(limit.least) < 0 || value.Cmp(limit.most) > 0 {
			return cpuLimit, memoryLimit, fmt.Errorf("the %s must be from %s to %s", limit.name, limit.least.String(), limit.most.String())
		}
		*limit.into = value
	}
	return cpuLimit, memoryLimit, nil
}

// setCustomerLimits changes the CPU and memory limits, and keeps the rest. The default limits are left out of the spec,
// so that a customer who has them gets those of a later release.
func setCustomerLimits(plane *geassv1alpha1.GeassControlPlane, cpu, memory resource.Quantity) {
	present, defaults := platform.ControlPlaneResources(plane.Spec.Resources), platform.ControlPlaneResources(corev1.ResourceRequirements{})
	next := *present.DeepCopy()
	if next.Limits == nil {
		next.Limits = corev1.ResourceList{}
	}
	next.Limits[corev1.ResourceCPU], next.Limits[corev1.ResourceMemory] = cpu, memory
	for name, request := range next.Requests {
		if limit, ok := next.Limits[name]; ok && request.Cmp(limit) > 0 {
			next.Requests[name] = limit
		}
	}
	if sameResources(next.Limits, defaults.Limits) && sameResources(next.Requests, defaults.Requests) {
		next = corev1.ResourceRequirements{}
	}
	plane.Spec.Resources = next
}

func sameResources(a, b corev1.ResourceList) bool {
	if len(a) != len(b) {
		return false
	}
	for name, value := range a {
		if other, ok := b[name]; !ok || value.Cmp(other) != 0 {
			return false
		}
	}
	return true
}
