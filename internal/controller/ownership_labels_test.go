package controller

import (
	"testing"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	geassv1alpha1 "github.com/degoke/geass/api/v1alpha1"
	"github.com/degoke/geass/pkg/platform"
)

// The management server's NetworkPolicy for geass-auth (pkg/installer) selects a service's pods by these labels.
func TestAServicesPodsCarryItsKindAndName(t *testing.T) {
	app := &geassv1alpha1.GeassApp{ObjectMeta: metav1.ObjectMeta{Name: "geass-auth", Namespace: "geass-system"}}
	labels := geassResourceLabels(app, "GeassApp")
	require.Equal(t, "GeassApp", labels[platform.LabelKind])
	require.Equal(t, "geass-auth", labels[platform.LabelName])
}
