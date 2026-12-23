package controller

import (
	"context"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/predicate"

	"github.com/degoke/geass/pkg/platform"
)

const (
	// nodeRemovalDrainTimeout is how long a node that is being removed waits for its pods to leave. Someone who removes
	// a server wants it gone, so a pod that will not leave does not hold it for ever.
	nodeRemovalDrainTimeout = cloudDrainTimeout
	nodeRemovalPoll         = 5 * time.Second
)

// NodeRemovalReconciler removes a node that has no GeassNode, such as a server that joined with the console's command,
// once somebody asks for it (platform.AnnotationRemoveNode): it moves the work away, and then deletes the node. Geass has
// no access to such a machine, so the K3s agent stays on it until a person removes it there. The request is on the node
// and not in memory, so that a removal goes on after the operator restarts.
type NodeRemovalReconciler struct {
	client.Client
	// Now is the clock. Nil means time.Now.
	Now func() time.Time
}

func (r *NodeRemovalReconciler) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

// +kubebuilder:rbac:groups="",resources=nodes,verbs=get;list;watch;patch;delete
// +kubebuilder:rbac:groups="",resources=pods/eviction,verbs=create

func (r *NodeRemovalReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	log := logf.FromContext(ctx)
	node := &corev1.Node{}
	if err := r.Get(ctx, req.NamespacedName, node); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if !platform.NodeBeingRemoved(node) || !node.DeletionTimestamp.IsZero() || platform.IsControlPlaneNode(node) {
		return ctrl.Result{}, nil
	}
	asked, err := time.Parse(time.RFC3339, node.Annotations[platform.AnnotationRemoveNode])
	if err != nil {
		base := node.DeepCopy()
		node.Annotations[platform.AnnotationRemoveNode] = r.now().UTC().Format(time.RFC3339)
		return ctrl.Result{RequeueAfter: nodeRemovalPoll}, client.IgnoreNotFound(r.Patch(ctx, node, client.MergeFrom(base)))
	}

	if err := cordonNode(ctx, r.Client, node.Name, r.now()); err != nil {
		return ctrl.Result{}, err
	}
	// Nothing can stop the pods of a node that does not answer, so there is nothing to wait for: they are started
	// elsewhere once the node is gone.
	if nodeReady(node) && r.now().Sub(asked) < nodeRemovalDrainTimeout {
		progress, err := evictFrom(ctx, r.Client, node.Name)
		if err != nil {
			log.Info("Could not evict pods from a node being removed", "node", node.Name, "error", err.Error())
		}
		if err != nil || !progress.Done() {
			return ctrl.Result{RequeueAfter: nodeRemovalPoll}, nil
		}
	}
	// The same name can be a server that joined again since this was read.
	if err := r.Delete(ctx, node, client.Preconditions{UID: &node.UID}); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	log.Info("Removed Node", "node", node.Name, "ready", nodeReady(node), "asked", metav1.NewTime(asked))
	return ctrl.Result{}, nil
}

func (r *NodeRemovalReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&corev1.Node{}, builder.WithPredicates(predicate.NewPredicateFuncs(func(o client.Object) bool {
			node, ok := o.(*corev1.Node)
			return ok && platform.NodeBeingRemoved(node)
		}))).
		Named("noderemoval").
		Complete(r)
}
