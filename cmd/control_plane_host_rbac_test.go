/*
Copyright 2026 Adegoke Adewoye. All rights reserved.
*/

package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/degoke/geass/internal/controller"
	rbacv1 "k8s.io/api/rbac/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/yaml"
)

// The host's cache watches each kind in some namespaces. A watch the Roles do not allow never syncs, and the host stops
// reconciling, which only a live management server shows. This keeps controlPlaneHostCache and the Roles together.
func TestTheControlPlaneHostsRolesAllowWhatItDoes(t *testing.T) {
	const own, customers = "geass-control-planes", controller.CustomersNamespace
	raw, err := os.ReadFile(filepath.Join("..", "config", "control-plane-host", "rbac.yaml"))
	require.NoError(t, err)
	rules := map[string][]rbacv1.PolicyRule{}
	for doc := range bytes.SplitSeq(raw, []byte("\n---\n")) {
		var meta struct {
			Kind string `json:"kind"`
		}
		require.NoError(t, yaml.Unmarshal(doc, &meta))
		switch meta.Kind {
		case "ClusterRole":
			t.Fatal("the host has no ClusterRole: it reads only its three namespaces")
		case "Role":
			var role rbacv1.Role
			require.NoError(t, yaml.UnmarshalStrict(doc, &role))
			ns := role.Namespace
			if ns == "" {
				ns = own
			}
			rules[ns] = append(rules[ns], role.Rules...)
		}
	}
	allows := func(ns, group, resource, verb string) bool {
		for _, r := range rules[ns] {
			if slices.Contains(r.APIGroups, group) && slices.Contains(r.Resources, resource) && slices.Contains(r.Verbs, verb) {
				return true
			}
		}
		return false
	}

	resources := map[string][2]string{
		"*v1.Secret": {"", "secrets"}, "*v1.Service": {"", "services"}, "*v1.Ingress": {"networking.k8s.io", "ingresses"},
		"*v1.NetworkPolicy": {"networking.k8s.io", "networkpolicies"},
		"*v1.StatefulSet":   {"apps", "statefulsets"}, "*v1.Deployment": {"apps", "deployments"},
		"*v1alpha1.GeassCluster": {"geass.geass.dev", "geassclusters"}, "*v1alpha1.GeassControlPlane": {"geass.geass.dev", "geasscontrolplanes"},
	}
	options := controlPlaneHostCache(own)
	for obj, by := range options.ByObject {
		kind := typeName(obj)
		resource, ok := resources[kind]
		require.True(t, ok, "add %s to this test", kind)
		require.NotEmpty(t, by.Namespaces, kind)
		for ns := range by.Namespaces {
			for _, verb := range []string{"list", "watch"} {
				require.True(t, allows(ns, resource[0], resource[1], verb), "the host watches %s in %s, which its Roles do not allow", kind, ns)
			}
		}
	}

	// What the console writes: its own and each organization's webhook Ingress and certificate, join tokens, the
	// customers' geass-auth settings, and the control planes it makes, labels, and deletes.
	writes := []struct{ ns, group, resource, verb string }{
		{own, "networking.k8s.io", "ingresses", "create"}, {own, "networking.k8s.io", "ingresses", "update"},
		{own, "networking.k8s.io", "ingresses", "delete"}, {own, "", "secrets", "delete"},
		{customers, "", "secrets", "create"}, {customers, "", "secrets", "update"}, {customers, "", "secrets", "delete"},
		{customers, "geass.geass.dev", "geasscontrolplanes", "create"}, {customers, "geass.geass.dev", "geasscontrolplanes", "patch"},
		{customers, "geass.geass.dev", "geasscontrolplanes", "delete"},
		{customers, "networking.k8s.io", "networkpolicies", "create"}, {customers, "networking.k8s.io", "networkpolicies", "update"},
	}
	for _, w := range writes {
		require.True(t, allows(w.ns, w.group, w.resource, w.verb), "the console needs to %s %s in %s", w.verb, w.resource, w.ns)
	}
}

func typeName(obj client.Object) string { return fmt.Sprintf("%T", obj) }
