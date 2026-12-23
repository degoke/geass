package controller

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	geassv1alpha1 "github.com/degoke/geass/api/v1alpha1"
)

func controlPlaneNetworkPolicy(t *testing.T, r *GeassControlPlaneReconciler) *networkingv1.NetworkPolicy {
	t.Helper()
	policy := &networkingv1.NetworkPolicy{}
	require.NoError(t, r.Get(context.Background(), client.ObjectKey{Namespace: "customer-1", Name: "cp"}, policy))
	return policy
}

func TestAControlPlaneHasLimitsUnlessItsSpecSetsThem(t *testing.T) {
	r := controlPlaneReconciler(t, testControlPlane())
	reconcileControlPlane(t, r, testControlPlane())
	k3s := controlPlaneStatefulSet(t, r).Spec.Template.Spec.Containers[0]
	require.Equal(t, "1536Mi", k3s.Resources.Limits.Memory().String())
	require.Equal(t, "1", k3s.Resources.Limits.Cpu().String())
	require.Equal(t, "1449551457", envVar(t, k3s, "GOMEMLIMIT").Value)

	own := testControlPlane()
	own.Spec.Resources = requirements("1", "1Gi", "2", "4Gi")
	r = controlPlaneReconciler(t, own)
	reconcileControlPlane(t, r, own)
	k3s = controlPlaneStatefulSet(t, r).Spec.Template.Spec.Containers[0]
	require.Equal(t, "4Gi", k3s.Resources.Limits.Memory().String())
}

func TestAControlPlanesVolumeUsesTheHostsStorageClassUnlessItsSpecNamesOne(t *testing.T) {
	own := "fast"
	for want, class := range map[string]*string{"geass-customers": nil, own: &own} {
		cp := testControlPlane()
		cp.Spec.Storage.StorageClassName = class
		r := controlPlaneReconciler(t, cp)
		r.StorageClass = "geass-customers"
		reconcileControlPlane(t, r, cp)
		require.Equal(t, want, *controlPlaneStatefulSet(t, r).Spec.VolumeClaimTemplates[0].Spec.StorageClassName)
	}
}

func TestAControlPlaneReachesOnlyDNSItselfAndHTTPSOnTheInternet(t *testing.T) {
	r := controlPlaneReconciler(t, testControlPlane())
	reconcileControlPlane(t, r, testControlPlane())
	policy := controlPlaneNetworkPolicy(t, r)
	require.Equal(t, "cp", policy.OwnerReferences[0].Name)
	require.Equal(t, controlPlaneLabels(testControlPlane()), policy.Spec.PodSelector.MatchLabels)
	require.Len(t, policy.Spec.PolicyTypes, 2)
	require.Empty(t, policy.Spec.Ingress[0].From, "servers join on the node port, from any address")
	require.Len(t, policy.Spec.Egress, 3)
	internet := policy.Spec.Egress[2]
	require.Equal(t, int32(443), internet.Ports[0].Port.IntVal)
	require.Subset(t, internet.To[0].IPBlock.Except, []string{"169.254.0.0/16", "10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16"})
}

func TestAControlPlaneBehindAnAPIHostAcceptsOnlyTheIngressItsOperatorAndTheHost(t *testing.T) {
	cp := testControlPlane()
	cp.Spec.APIHost = "acme-api.app.example.com"
	from := controlPlanePolicy(cp, "host", nil).Spec.Ingress[0].From
	require.Len(t, from, 4)
	for _, peer := range from {
		require.NotNil(t, peer.PodSelector, "no whole namespace gets in")
	}
}

func TestAControlPlaneReachesThePortOfItsOwnStorage(t *testing.T) {
	ctx := context.Background()
	cp := testControlPlane()
	cp.Spec.Datastore = &geassv1alpha1.GeassControlPlaneDatastore{EndpointSecretRef: corev1.SecretKeySelector{
		LocalObjectReference: corev1.LocalObjectReference{Name: "pg"}, Key: "uri"}}
	for uri, want := range map[string]int32{"postgres://u:p@pg.internal/cp": 5432, "postgres://u:p@pg.internal:6432/cp": 6432} {
		r := controlPlaneReconciler(t, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "pg", Namespace: "customer-1"}, Data: map[string][]byte{"uri": []byte(uri)}})
		ports, err := r.storagePorts(ctx, cp, nil)
		require.NoError(t, err)
		require.Equal(t, []int32{want}, ports)
	}
	r := controlPlaneReconciler(t)
	bucket := func(endpoint string, insecure bool) *datastoreBackup {
		return &datastoreBackup{Spec: geassv1alpha1.GeassClusterEtcdSnapshotsSpec{Bucket: "b", Endpoint: endpoint, Insecure: insecure}}
	}
	for _, c := range []struct {
		backup *datastoreBackup
		want   []int32
	}{{nil, nil}, {bucket("", false), nil}, {bucket("minio.lan:9000", true), []int32{9000}}, {bucket("minio.lan", true), []int32{80}}} {
		ports, err := r.storagePorts(ctx, testControlPlane(), c.backup)
		require.NoError(t, err)
		require.Equal(t, c.want, ports)
	}
	egress := controlPlanePolicy(cp, "host", []int32{5432}).Spec.Egress
	require.Equal(t, []string{"169.254.0.0/16"}, egress[3].To[1].IPBlock.Except)
}
