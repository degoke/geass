package controller

import (
	"context"
	"strings"
	"time"

	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
)

// +kubebuilder:rbac:groups=apiextensions.k8s.io,resources=customresourcedefinitions,verbs=get;list;update

const (
	traefikHubGroupSuffix = ".hub.traefik.io"
	traefikHubCheckEvery  = 5 * time.Minute
)

var crdGVK = schema.GroupVersionKind{Group: "apiextensions.k8s.io", Version: "v1", Kind: "CustomResourceDefinition"}

// shrinkTraefikHubCRDs gives the Traefik Hub CRDs that K3s's Traefik chart always installs an open schema. Geass does
// not use them, and on a hosted control plane each large schema costs the host memory. They are not deleted: the
// Traefik chart refuses to install when one is missing. K3s puts the full schemas back when it upgrades Traefik, so the
// check repeats.
func (r *GeassClusterReconciler) shrinkTraefikHubCRDs(ctx context.Context) time.Duration {
	if r.APIReader == nil {
		return 0
	}
	if hosted, err := hostedControlPlane(ctx, r.Client); err != nil || !hosted {
		return 0
	}
	log := logf.FromContext(ctx)
	// Unstructured, because the operator's scheme has no CRD type.
	crds := &unstructured.UnstructuredList{}
	crds.SetGroupVersionKind(crdGVK.GroupVersion().WithKind(crdGVK.Kind + "List"))
	if err := r.APIReader.List(ctx, crds); err != nil {
		log.Error(err, "Could not list CRDs")
		return traefikHubCheckEvery
	}
	for i := range crds.Items {
		crd := &crds.Items[i]
		name := crd.GetName()
		if !strings.HasSuffix(name, traefikHubGroupSuffix) || crd.GetDeletionTimestamp() != nil {
			continue
		}
		if !openCRDSchemas(crd) {
			continue
		}
		if err := r.Update(ctx, crd); client.IgnoreNotFound(err) != nil && !apierrors.IsConflict(err) {
			log.Error(err, "Could not shrink Traefik Hub CRD", "name", name)
			continue
		}
		log.Info("Shrank Traefik Hub CRD", "name", name)
	}
	return traefikHubCheckEvery
}

// openCRDSchemas replaces the schema of every version of crd with one that accepts any object, and drops its printer
// columns and subresources. It reports whether anything changed.
func openCRDSchemas(crd *unstructured.Unstructured) bool {
	versions, _, _ := unstructured.NestedSlice(crd.Object, "spec", "versions")
	open := map[string]any{"type": "object", "x-kubernetes-preserve-unknown-fields": true}
	changed := false
	for i, raw := range versions {
		version, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		current, _, _ := unstructured.NestedMap(version, "schema", "openAPIV3Schema")
		if !equality.Semantic.DeepEqual(current, open) {
			version["schema"] = map[string]any{"openAPIV3Schema": open}
			changed = true
		}
		for _, field := range []string{"additionalPrinterColumns", "subresources", "selectableFields"} {
			if _, present := version[field]; present {
				delete(version, field)
				changed = true
			}
		}
		versions[i] = version
	}
	if changed {
		_ = unstructured.SetNestedSlice(crd.Object, versions, "spec", "versions")
	}
	return changed
}
