package dashboard

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"

	geassv1alpha1 "github.com/degoke/geass/api/v1alpha1"
	"github.com/degoke/geass/pkg/platform"
)

// removeJoinedNode removes a server that Geass did not add, such as one that joined with the console's command: the
// cluster has a node for it, and there is no GeassNode. It only asks for the removal, by marking the node. The operator
// moves the work away and deletes the node, which can take minutes. Geass cannot reach the machine, so the answer has
// the command that a person runs on it.
func (s *Server) removeJoinedNode(w http.ResponseWriter, r *http.Request, name string) {
	ctx := r.Context()
	node := &corev1.Node{}
	if err := s.Client.Get(asSystem(ctx), client.ObjectKey{Name: name}, node); err != nil {
		if apierrors.IsNotFound(err) {
			http.NotFound(w, r)
			return
		}
		redirectFormInternalError(w, r, computeFallback)
		return
	}
	var servers geassv1alpha1.GeassNodeList
	if err := s.Client.List(asSystem(ctx), &servers, client.InNamespace(systemNamespace)); err != nil {
		redirectFormInternalError(w, r, computeFallback)
		return
	}
	if refusal := nodeRemovalRefusal(node, servers.Items); refusal != "" {
		redirectFormError(w, r, computeFallback, refusal)
		return
	}
	if r.FormValue("confirmName") != name {
		redirectFormError(w, r, computeFallback, "Type the server's name to confirm. Removing it moves its services elsewhere")
		return
	}
	if !platform.NodeBeingRemoved(node) {
		base := node.DeepCopy()
		if node.Annotations == nil {
			node.Annotations = map[string]string{}
		}
		node.Annotations[platform.AnnotationRemoveNode] = time.Now().UTC().Format(time.RFC3339)
		if err := s.Client.Patch(asSystem(ctx), node, client.MergeFrom(base)); client.IgnoreNotFound(err) != nil {
			redirectFormInternalError(w, r, computeFallback)
			return
		}
	}
	if isJSONRequest(r) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, pathNameParam: name, "uninstall": platform.UninstallAgentCommand})
		return
	}
	redirect(w, r, computeFallback)
}

// nodeRemovalRefusal says why a node without a GeassNode of its name cannot be removed here, or returns "".
func nodeRemovalRefusal(node *corev1.Node, servers []geassv1alpha1.GeassNode) string {
	owner := slices.IndexFunc(servers, func(server geassv1alpha1.GeassNode) bool { return server.Status.NodeName == node.Name })
	pool := strings.TrimSpace(node.Labels[platform.LabelPool])
	switch {
	case platform.IsControlPlaneNode(node):
		return "Only worker servers can be removed here, never the control plane"
	case owner >= 0:
		return fmt.Sprintf("Geass knows this server as %s: remove it by that name", servers[owner].Name)
	case pool != "":
		return fmt.Sprintf("This server belongs to the pool %s: change the pool's size instead", pool)
	}
	return ""
}
