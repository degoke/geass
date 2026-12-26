/*
Copyright 2026 Adegoke Adewoye. All rights reserved.
*/

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	rbacv1 "k8s.io/api/rbac/v1"
	"sigs.k8s.io/yaml"
)

// config/dashboard-only is what a dashboard-only process is given to run with. It is written by hand, so these checks
// are what keep it from falling behind the API (a new kind the dashboard cannot read) or growing into the controllers'.
func dashboardRole(t *testing.T) rbacv1.ClusterRole {
	t.Helper()
	return clusterRole(t, filepath.Join("config", "dashboard-only", "rbac.yaml"))
}

func clusterRole(t *testing.T, path string) rbacv1.ClusterRole {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", path))
	require.NoError(t, err)
	for doc := range bytes.SplitSeq(raw, []byte("\n---\n")) {
		var meta struct {
			Kind string `json:"kind"`
		}
		require.NoError(t, yaml.Unmarshal(doc, &meta))
		if meta.Kind != "ClusterRole" {
			continue
		}
		var role rbacv1.ClusterRole
		require.NoError(t, yaml.UnmarshalStrict(doc, &role))
		return role
	}
	t.Fatal("no ClusterRole in " + path)
	return rbacv1.ClusterRole{}
}

func grants(role rbacv1.ClusterRole, group, resource, verb string) bool {
	for _, rule := range role.Rules {
		if slices.Contains(rule.APIGroups, group) && slices.Contains(rule.Resources, resource) && slices.Contains(rule.Verbs, verb) {
			return true
		}
	}
	return false
}

// managementOnlyKinds run only on a Geass management cluster, which has no dashboard.
var managementOnlyKinds = map[string]bool{"geasscontrolplanes": true}

func TestTheDashboardRoleCoversEveryKindOfTheAPI(t *testing.T) {
	role := dashboardRole(t)
	crds, err := filepath.Glob(filepath.Join("..", "config", "crd", "bases", "geass.geass.dev_*.yaml"))
	require.NoError(t, err)
	require.NotEmpty(t, crds)
	for _, path := range crds {
		raw, err := os.ReadFile(path)
		require.NoError(t, err)
		var crd struct {
			Spec struct {
				Names struct {
					Plural string `json:"plural"`
				} `json:"names"`
			} `json:"spec"`
		}
		require.NoError(t, yaml.Unmarshal(raw, &crd))
		if managementOnlyKinds[crd.Spec.Names.Plural] {
			continue
		}
		for _, verb := range []string{"get", "list", "watch"} {
			require.True(t, grants(role, "geass.geass.dev", crd.Spec.Names.Plural, verb),
				"the dashboard role cannot %s %s: add the kind to config/dashboard-only/rbac.yaml", verb, crd.Spec.Names.Plural)
		}
	}
}

func TestTheDashboardRoleIsNotTheControllersRole(t *testing.T) {
	role := dashboardRole(t)
	for _, rule := range role.Rules {
		require.NotContains(t, rule.Verbs, "*")
		require.NotContains(t, rule.Resources, "*")
		require.NotContains(t, rule.APIGroups, "*")
		require.NotContains(t, rule.Verbs, "escalate")
		require.NotContains(t, rule.Verbs, "bind")
		require.NotContains(t, rule.Verbs, "impersonate")
	}
	// What only the controllers write, or that the dashboard has no use for.
	require.False(t, grants(role, "coordination.k8s.io", "leases", "get"), "the controllers' lease is not the dashboard's to see")
	for _, resource := range []string{"deployments", "statefulsets", "daemonsets"} {
		require.False(t, grants(role, "apps", resource, "create"), resource)
		require.False(t, grants(role, "apps", resource, "update"), resource)
	}
	require.False(t, grants(role, "", "services", "create"))
	require.False(t, grants(role, "", "namespaces", "create"))
	require.False(t, grants(role, "networking.k8s.io", "networkpolicies", "create"))
	require.False(t, grants(role, "networking.k8s.io", "ingresses", "create"))
	require.False(t, grants(role, "", "pods", "delete"))

	// What the dashboard does through the API server alone.
	require.True(t, grants(role, "", "pods/exec", "create"), "terminals and the database query box")
	require.True(t, grants(role, "", "pods/log", "get"), "logs")
}

// The dashboard writes the status of a few kinds (it has no controller to do it for a record it makes itself): the check above reads, this one writes. Deploying a service
// records a deployment and then patches its status (recordDeployment), which the role did not allow: a dashboard that runs outside the cluster saved the service as a draft
// and said deploying it failed. Found by deploying a service through one, against a real API server's authorizer.
func TestTheDashboardRoleCanWriteTheStatusOfWhatTheDashboardRecords(t *testing.T) {
	role := dashboardRole(t)
	for _, resource := range []string{
		"geassapps/status",           // a retried provision, a deploy
		"geassbackuparchives/status", // a recorded backup
		"geassbuilds/status",         // a build it starts
		"geassconsolesessions/status",
		"geassdatabases/status",
		"geassdeployments/status", // the deployment recorded when a service is deployed (server.go, recordDeployment)
		"geasslogicaldatabases/status",
		"geassobjectstores/status",
		"geassplatformconfigs/status", // a domain check
		"geassprojects/status",        // a preview environment
	} {
		for _, verb := range []string{"get", "update", "patch"} {
			require.True(t, grants(role, "geass.geass.dev", resource, verb), "the dashboard role cannot %s %s: it writes it", verb, resource)
		}
	}
}

// The operator serves the same dashboard with its own role, which is generated from the kubebuilder markers. A kind whose
// controller only reads it needs the dashboard's marker too, or the dashboard of a normal installation cannot change it.
func TestTheOperatorRoleAllowsWhatTheDashboardDoes(t *testing.T) {
	operator := clusterRole(t, filepath.Join("config", "rbac", "role.yaml"))
	for _, rule := range dashboardRole(t).Rules {
		for _, group := range rule.APIGroups {
			for _, resource := range rule.Resources {
				for _, verb := range rule.Verbs {
					if group == "" && resource == "nodes" && verb == "update" {
						continue // The dashboard only patches servers.
					}
					assert.True(t, grants(operator, group, resource, verb),
						"the operator's role cannot %s %s in the group %q: add a marker to internal/dashboard/rbac.go and run make manifests", verb, resource, group)
				}
			}
		}
	}
}
