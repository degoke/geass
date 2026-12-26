package dashboard

import (
	"context"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/degoke/geass/pkg/platform"
)

func readyNode(name string) *corev1.Node {
	node := hostnameNode(name)
	node.Status.Conditions = []corev1.NodeCondition{{Type: corev1.NodeReady, Status: corev1.ConditionTrue}}
	return node
}

func TestAServerThatJoinedWithACommandIsRemoved(t *testing.T) {
	f := newComputeFixture(t)
	require.NoError(t, f.srv.Client.Create(context.Background(), readyNode("laptop")))

	status, out := f.call(t, f.admin, http.MethodDelete, "/api/v1/servers/laptop", nil)
	require.Equal(t, http.StatusBadRequest, status, "removing a server needs its name typed")
	require.Contains(t, out["error"], "to confirm")

	status, _ = f.call(t, f.viewer, http.MethodDelete, "/api/v1/servers/laptop?confirmName=laptop", nil)
	require.Equal(t, http.StatusForbidden, status)

	node := &corev1.Node{}
	require.NoError(t, f.srv.Client.Get(context.Background(), client.ObjectKey{Name: "laptop"}, node))
	require.False(t, platform.NodeBeingRemoved(node), "a refused removal leaves no mark")

	status, out = f.call(t, f.admin, http.MethodDelete, "/api/v1/servers/laptop?confirmName=laptop", nil)
	require.Equal(t, http.StatusOK, status, "%v", out)
	require.Equal(t, platform.UninstallAgentCommand, out["uninstall"])
	require.NoError(t, f.srv.Client.Get(context.Background(), client.ObjectKey{Name: "laptop"}, node), "the operator deletes the node, once its work has moved")
	asked := node.Annotations[platform.AnnotationRemoveNode]
	_, err := time.Parse(time.RFC3339, asked)
	require.NoError(t, err)

	node.Annotations[platform.AnnotationRemoveNode] = "2026-01-01T00:00:00Z"
	require.NoError(t, f.srv.Client.Update(context.Background(), node))
	status, _ = f.call(t, f.admin, http.MethodDelete, "/api/v1/servers/laptop?confirmName=laptop", nil)
	require.Equal(t, http.StatusOK, status)
	require.NoError(t, f.srv.Client.Get(context.Background(), client.ObjectKey{Name: "laptop"}, node))
	require.Equal(t, "2026-01-01T00:00:00Z", node.Annotations[platform.AnnotationRemoveNode], "asking again does not start the wait over")
}

func TestANodeThatIsNotAJoinedServerIsNotRemovedAsOne(t *testing.T) {
	f := newComputeFixture(t)
	controlPlane := readyNode("cp-node")
	controlPlane.Labels["node-role.kubernetes.io/control-plane"] = "true"
	pooled := readyNode("burst-node")
	pooled.Labels[platform.LabelPool] = "burst"
	owned := serverNamed("edge")
	owned.Status.NodeName = "edge-host"
	for _, object := range []client.Object{controlPlane, pooled, owned, readyNode("edge-host")} {
		require.NoError(t, f.srv.Client.Create(context.Background(), object))
	}
	for name, want := range map[string]string{
		"cp-node":    "never the control plane",
		"burst-node": "belongs to the pool burst",
		"edge-host":  "remove it by that name",
	} {
		status, out := f.call(t, f.admin, http.MethodDelete, "/api/v1/servers/"+name+"?confirmName="+name, nil)
		require.Equal(t, http.StatusBadRequest, status, name)
		require.Contains(t, out["error"], want, name)
		node := &corev1.Node{}
		require.NoError(t, f.srv.Client.Get(context.Background(), client.ObjectKey{Name: name}, node))
		require.False(t, platform.NodeBeingRemoved(node), name)
	}
	status, _ := f.call(t, f.admin, http.MethodDelete, "/api/v1/servers/nobody?confirmName=nobody", nil)
	require.Equal(t, http.StatusNotFound, status)
}

func TestTheImpactOfRemovingAJoinedServerNamesItsDataAndWhetherItIsTheLast(t *testing.T) {
	data := volumeOnHost("laptop", "orders-1", "shop", pgClaim("orders", "orders-1"))
	alone := &Server{Client: newFakeClient(slices.Concat([]client.Object{readyNode("laptop"), hostnameNode("dead")}, data)...)}
	rec, impact := getServerImpact(t, alone, "laptop")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Equal(t, []serverVolume{{Name: "orders", Namespace: "shop", Database: true}}, impact.Volumes)
	require.True(t, impact.Only, "a server that is not ready takes no work")

	pair := &Server{Client: newFakeClient(readyNode("laptop"), readyNode("other"))}
	_, impact = getServerImpact(t, pair, "laptop")
	require.False(t, impact.Only)
}
