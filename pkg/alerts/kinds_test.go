package alerts

import (
	"os"
	"testing"

	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/yaml"
)

// The API server refuses a channel that names a kind the CRD does not list, so a new kind belongs in both places.
func TestAChannelCanSelectEveryKindOfAlert(t *testing.T) {
	raw, err := os.ReadFile("../../config/crd/bases/geass.geass.dev_geassplatformconfigs.yaml")
	require.NoError(t, err)
	var crd map[string]any
	require.NoError(t, yaml.Unmarshal(raw, &crd))
	versions, _, err := unstructured.NestedSlice(crd, "spec", "versions")
	require.NoError(t, err)
	require.NotEmpty(t, versions)

	kinds := make([]string, 0, len(Kinds))
	for _, kind := range Kinds {
		kinds = append(kinds, kind.ID)
	}
	for _, version := range versions {
		allowed, found, err := unstructured.NestedStringSlice(version.(map[string]any), "schema", "openAPIV3Schema", "properties", "spec",
			"properties", "alerting", "properties", "channels", "items", "properties", "events", "items", "enum")
		require.NoError(t, err)
		require.True(t, found)
		require.ElementsMatch(t, kinds, allowed)
	}
}
