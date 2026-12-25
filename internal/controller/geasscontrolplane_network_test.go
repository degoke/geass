package controller

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
	"sigs.k8s.io/controller-runtime/pkg/client"

	geassv1alpha1 "github.com/degoke/geass/api/v1alpha1"
	"github.com/degoke/geass/pkg/servernet"
)

func TestAControlPlaneWithAServerNetworkEncryptsTheServersTraffic(t *testing.T) {
	for _, network := range []geassv1alpha1.GeassServerNetwork{"", geassv1alpha1.ServerNetworkWireGuard} {
		t.Run(string(network), func(t *testing.T) {
			on := network != ""
			want := testControlPlane()
			want.Spec.ServerNetwork = network
			r := controlPlaneReconciler(t, want)
			cc := newCustomerCluster(t, r.Scheme, nil)
			withCustomerCluster(r, cc)
			reconcileControlPlane(t, r, want)
			rollOutControlPlane(t, r)
			reconcileControlPlane(t, r, want)

			args := controlPlaneStatefulSet(t, r).Spec.Template.Spec.Containers[0].Args
			require.Equal(t, on, slices.Contains(args, "--flannel-backend=wireguard-native"))
			require.Equal(t, on, slices.Contains(args, "--kube-apiserver-arg=kubelet-preferred-address-types=Hostname,InternalIP,ExternalIP"))
			require.Equal(t, on, slices.Contains(args, "--flannel-external-ip"))

			cluster := &geassv1alpha1.GeassCluster{}
			require.NoError(t, cc.Get(context.Background(), client.ObjectKey{Namespace: "geass-system", Name: "default"}, cluster))
			require.Equal(t, on, cluster.Spec.Network.MultiSite, "servers that Geass makes join the same network")
			require.Nil(t, cluster.Spec.Network.Mesh)

			require.Equal(t, on, slices.Contains(cc.applied, servernet.ReportName))
			agent := cc.appliedObjects[serverNetworkName]
			if !on {
				require.Nil(t, agent)
				return
			}
			require.Equal(t, "DaemonSet", agent["kind"])
			require.Contains(t, fmt.Sprint(agent), "hostNetwork:true")
			require.Contains(t, fmt.Sprint(agent), "args:["+servernet.AgentCommand+"]")
		})
	}
}
