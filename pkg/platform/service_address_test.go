package platform

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	geassv1alpha1 "github.com/degoke/geass/api/v1alpha1"
)

func addressedNode(name string, age time.Duration, ready bool, kind corev1.NodeAddressType, address string) corev1.Node {
	status := corev1.ConditionFalse
	if ready {
		status = corev1.ConditionTrue
	}
	return corev1.Node{
		ObjectMeta: metav1.ObjectMeta{Name: name, CreationTimestamp: metav1.NewTime(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).Add(-age))},
		Status: corev1.NodeStatus{
			Addresses:  []corev1.NodeAddress{{Type: kind, Address: address}},
			Conditions: []corev1.NodeCondition{{Type: corev1.NodeReady, Status: status}},
		},
	}
}

func TestPublicIPv4(t *testing.T) {
	for raw, want := range map[string]string{
		" 203.0.113.10 ": "203.0.113.10",
		"10.0.0.1":       "", "192.168.1.1": "", "172.16.0.1": "", "100.100.1.1": "", "127.0.0.1": "", "169.254.1.1": "",
		"2001:db8::1": "", "example.com": "", "": "",
	} {
		require.Equal(t, want, PublicIPv4(raw), raw)
	}
}

func TestServiceAddress(t *testing.T) {
	none := geassv1alpha1.GeassPlatformConfig{}
	oldDead := addressedNode("a", 3*time.Hour, false, corev1.NodeExternalIP, "203.0.113.1")
	ready := addressedNode("b", 2*time.Hour, true, corev1.NodeInternalIP, "203.0.113.2")
	newer := addressedNode("c", time.Hour, true, corev1.NodeExternalIP, "203.0.113.3")
	require.Equal(t, "203.0.113.2", ServiceAddress(none, []corev1.Node{newer, oldDead, ready}, nil), "the oldest that is ready")
	require.Equal(t, "203.0.113.1", ServiceAddress(none, []corev1.Node{oldDead}, nil), "one that is not ready is better than none")

	leaving := ready.DeepCopy()
	leaving.Annotations = map[string]string{AnnotationRemoveNode: "2026-01-01T00:00:00Z"}
	require.Equal(t, "203.0.113.3", ServiceAddress(none, []corev1.Node{newer, *leaving}, nil), "not one that is being removed")

	chosen := geassv1alpha1.GeassPlatformConfig{Spec: geassv1alpha1.GeassPlatformConfigSpec{ServiceAddress: "203.0.113.50"}}
	require.Equal(t, "203.0.113.50", ServiceAddress(chosen, []corev1.Node{ready}, nil))

	private := addressedNode("d", time.Hour, true, corev1.NodeInternalIP, "10.0.0.4")
	require.Empty(t, ServiceAddress(none, []corev1.Node{private}, nil))
	made := geassv1alpha1.GeassNode{ObjectMeta: metav1.ObjectMeta{Name: "d"}, Spec: geassv1alpha1.GeassNodeSpec{EIP: "203.0.113.4"}}
	require.Equal(t, "203.0.113.4", ServiceAddress(none, []corev1.Node{private}, []geassv1alpha1.GeassNode{made}))
}
