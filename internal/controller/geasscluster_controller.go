/*
Copyright 2026 Adegoke Adewoye. All rights reserved.
*/

package controller

import (
	"context"
	"net/netip"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/source"

	geassv1alpha1 "github.com/degoke/geass/api/v1alpha1"
	"github.com/degoke/geass/pkg/helmchart"
	helmv1 "github.com/degoke/geass/pkg/helmchart/v1"
	"github.com/degoke/geass/pkg/observability"
	"github.com/degoke/geass/pkg/platform"
)

const certManagerValues = `installCRDs: true
`

// monitoringPrometheusValues apply to both monitoring profiles.
//   - The chart's names are pinned, so the Prometheus Service is one the dashboard can find.
//   - The monitor selectors are opened up because Geass creates ServiceMonitors without the chart's
//     release label, which the chart's default selector requires; without this, app metrics are
//     never scraped.
//   - Metrics sit on a volume so history survives the pod being rescheduled (the chart default is an
//     emptyDir), and are capped by age and size so they cannot fill it.
//   - The rule selector is opened up for the same reason as the monitor selectors: Geass's PrometheusRules carry
//     no release label either, and the chart's default selects only rules that do, so the operator's own alerts
//     and the alerts on services were never loaded.
//   - Alertmanager is on in both profiles: it is what delivers the alerts that an admin sets up channels for. Its
//     routes come from the AlertmanagerConfig Geass keeps, and the alerts they route are not made in that
//     object's namespace, so the chart's habit of adding a namespace matcher to every route would drop all of them.
//     Silences and the record of what was already notified sit on a small volume, so that a restart neither loses
//     one nor notifies again.
//   - The chart's own inhibit rules are kept, except that Geass's alerts are never what they silence. Their rule is
//     "a critical alert silences the warnings that have the same namespace and the same name", and an alert with no
//     namespace label (every Geass alert but the ones about a pod or a volume) has the same one as every other: so a
//     critical failure in production silenced the warning about the same failure in staging, and in every other project.
const monitoringPrometheusValues = `fullnameOverride: ` + platform.MonitoringFullName + `
alertmanager:
  enabled: true
  config:
    inhibit_rules:
      - source_matchers: ['severity = critical']
        target_matchers: ['severity =~ warning|info', 'geass_kind = ""']
        equal: ['namespace', 'alertname']
      - source_matchers: ['severity = warning']
        target_matchers: ['severity = info', 'geass_kind = ""']
        equal: ['namespace', 'alertname']
      - source_matchers: ['alertname = InfoInhibitor']
        target_matchers: ['severity = info', 'geass_kind = ""']
        equal: ['namespace']
      - target_matchers: ['alertname = InfoInhibitor']
  alertmanagerSpec:
    alertmanagerConfigMatcherStrategy:
      type: None
    storage:
      volumeClaimTemplate:
        spec:
          accessModes: ["ReadWriteOnce"]
          resources:
            requests:
              storage: 1Gi
prometheus:
  prometheusSpec:
    serviceMonitorSelectorNilUsesHelmValues: false
    podMonitorSelectorNilUsesHelmValues: false
    ruleSelectorNilUsesHelmValues: false
    retention: 15d
    retentionSize: 4GB
    storageSpec:
      volumeClaimTemplate:
        spec:
          accessModes: ["ReadWriteOnce"]
          resources:
            requests:
              storage: 5Gi
`

const monitoringLiteValues = `grafana:
  enabled: false
  defaultDashboardsEnabled: false
defaultRules:
  create: false
defaultDashboards:
  enabled: false
kubeStateMetrics:
  enabled: true
nodeExporter:
  enabled: true
prometheusOperator:
  enabled: true
` + monitoringPrometheusValues

// GeassClusterReconciler reconciles a GeassCluster object.
type GeassClusterReconciler struct {
	client.Client
	Scheme *runtime.Scheme
	// APIReader reads without the cache, for kinds that are not worth caching, such as CRDs.
	APIReader client.Reader

	// watchClusterIssuers starts the watch on cert-manager's ClusterIssuers, which cannot be set up with the
	// controller (see startClusterIssuerWatch). SetupWithManager sets it; without a manager it is nil.
	watchClusterIssuers func() error
	issuerWatchMu       sync.Mutex
	issuerWatchStarted  bool

	// newEtcdSnapshotLister replaces the S3 client that looks in the snapshot bucket, and etcdSnapshotsNow the clock, in
	// tests.
	newEtcdSnapshotLister etcdSnapshotListerFactory
	etcdSnapshotsNow      func() time.Time

	// LostNodeAfter is how long a node is unreachable before the databases on it are looked after (see lost_node.go):
	// DefaultLostNodeAfter when zero, and the step is off when it is negative. lostNodeClock replaces the clock in tests.
	LostNodeAfter time.Duration
	lostNodeClock func() time.Time

	// overlay is what the mesh's overlay check remembers between reconciliations (see mesh_overlay.go). overlayProber
	// replaces the connection it makes, overlayLocal the addresses of the machine it runs on, and overlayNow the clock,
	// in tests.
	overlay       overlayMemory
	overlayProber OverlayProber
	overlayLocal  func() []netip.Addr
	overlayNow    func() time.Time

	// DashboardElsewhere is true when the dashboard does not run in this cluster, as on GeassPlatformConfigReconciler: the
	// dashboard is then not served at the public IP address.
	DashboardElsewhere bool

	// OperatorElsewhere is true when the operator runs outside this cluster, as for a hosted customer. The cluster's
	// Prometheus then never sees the operator's metrics, and would report the operator as down. The operator sends the
	// alerts of the cluster itself (see HostedAlerts).
	OperatorElsewhere bool

	// dashboardAddress replaces the lookup of the cluster's public address, which can ask a service on the internet, in tests.
	dashboardAddress func(ctx context.Context, nodes []corev1.Node) (string, error)
}

// +kubebuilder:rbac:groups=geass.geass.dev,resources=geassclusters,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=geass.geass.dev,resources=geassclusters/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=geass.geass.dev,resources=geassclusters/finalizers,verbs=update
// +kubebuilder:rbac:groups=helm.cattle.io,resources=helmcharts,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=batch,resources=jobs,verbs=get;list;watch
// +kubebuilder:rbac:groups="",resources=pods,verbs=get;list;watch
// The check that the cluster enforces network policies (netpolicy_check.go) makes and removes its own pods, in its own
// namespace, from the pods it needs the operator's image on the control plane for.
// +kubebuilder:rbac:groups="",resources=pods,verbs=create;delete
// +kubebuilder:rbac:groups=apps,resources=deployments,verbs=get;list;watch
// +kubebuilder:rbac:groups=apps,resources=statefulsets,verbs=get;list;watch

func (r *GeassClusterReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	var cluster geassv1alpha1.GeassCluster
	if err := r.Get(ctx, req.NamespacedName, &cluster); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if cluster.DeletionTimestamp.IsZero() {
		if err := r.recordRelease(ctx, &cluster); err != nil {
			logf.FromContext(ctx).Error(err, "Could not record the operator's release on the cluster")
		}
	}
	if result, paused := beginProvisionReconcileUnlessDeleting(!cluster.DeletionTimestamp.IsZero(), cluster.Status.Conditions, cluster.Generation, &cluster.Status.ReconcileRetry); paused {
		return result, nil
	}

	// A person who asked for an add-on's install to be tried again has the stuck job deleted first, so the pass below sees
	// the new one start.
	r.reconcileAddonRetry(ctx, &cluster)

	addonsReady, certManagerReady, err := r.reconcileAddons(ctx, &cluster)
	if err != nil {
		return r.updateStatus(ctx, &cluster, false, err)
	}

	result, err := r.updateStatus(ctx, &cluster, addonsReady, nil)
	if err != nil {
		return result, err
	}

	// The issuer that every ingress's certificate is requested from comes first of the background work:
	// HTTPS waits on it, it takes a moment, and the steps below can each spend their whole timeout on
	// something it does not depend on.
	result.RequeueAfter = shortestRequeue(result.RequeueAfter, r.reconcileClusterIssuer(ctx, &cluster, certManagerReady))
	// And the dashboard at the public IP address, which a new cluster is opened at before it has a domain.
	result.RequeueAfter = shortestRequeue(result.RequeueAfter, r.reconcileDashboardPublicIP(ctx, &cluster, certManagerReady))

	// The mesh that joins nodes at different sites is looked at too, when the cluster has one (spec.network.mesh): what
	// the nodes advertise, and whether the control plane is on it. A cluster that sets none has nothing looked at.
	result.RequeueAfter = shortestRequeue(result.RequeueAfter, r.reconcileMesh(ctx, &cluster))

	// Growing existing volumes is background work, so it runs after the status is
	// written and only ever shortens the requeue. It cannot affect readiness, and a
	// problem in it must not feed the failure count that pauses this reconciler.
	result.RequeueAfter = shortestRequeue(result.RequeueAfter, r.reconcileLonghornVolumeReplicas(ctx, &cluster))
	// The same goes for keeping Longhorn's regions in step with the nodes' labels.
	result.RequeueAfter = shortestRequeue(result.RequeueAfter, r.reconcileLonghornRegions(ctx, &cluster))
	// And telling Longhorn to replace the pods that were on a node that is down.
	result.RequeueAfter = shortestRequeue(result.RequeueAfter, r.reconcileLonghornNodeDownPolicy(ctx, &cluster))
	// And closing the metrics and log stores to everything but the platform.
	result.RequeueAfter = shortestRequeue(result.RequeueAfter, r.reconcileTelemetryIsolation(ctx, &cluster))
	// And measuring the ingress controller, which is where every service's request rate comes from.
	result.RequeueAfter = shortestRequeue(result.RequeueAfter, r.reconcileIngressMetrics(ctx, &cluster))
	// And Longhorn, which says whether each volume has all of its copies.
	result.RequeueAfter = shortestRequeue(result.RequeueAfter, r.reconcileLonghornMetrics(ctx, &cluster))
	// And the operator's own monitor and alert rules, so its health is measured and noticed too.
	result.RequeueAfter = shortestRequeue(result.RequeueAfter, r.reconcileOperatorMonitoring(ctx, &cluster))
	// And scale to zero, which is not needed to run workloads and comes up on the side, asking to be visited
	// again until it has.
	result.RequeueAfter = shortestRequeue(result.RequeueAfter, r.reconcileServerless(ctx, &cluster))
	result.RequeueAfter = shortestRequeue(result.RequeueAfter, r.reconcileSealedSecrets(ctx, &cluster))
	// And the copies of the cluster's own state in an S3 bucket, when they were asked for: the settings K3s reads, and
	// whether copies are arriving.
	result.RequeueAfter = shortestRequeue(result.RequeueAfter, r.reconcileEtcdSnapshots(ctx, &cluster))
	// And the databases on a node that has been gone for a long while, which Kubernetes leaves as they are.
	result.RequeueAfter = shortestRequeue(result.RequeueAfter, r.reconcileLostNodes(ctx, &cluster))
	result.RequeueAfter = shortestRequeue(result.RequeueAfter, r.shrinkTraefikHubCRDs(ctx))
	// Last, how each add-on is doing, so that it says what the passes above have just done.
	result.RequeueAfter = shortestRequeue(result.RequeueAfter, r.reconcileAddonStatus(ctx, &cluster))
	return result, nil
}

func (r *GeassClusterReconciler) reconcileAddons(ctx context.Context, cluster *geassv1alpha1.GeassCluster) (allReady, certManagerReady bool, err error) {
	log := logf.FromContext(ctx)
	allReady = true

	waitsForUse, err := r.certManagerWaitsForUse(ctx, cluster)
	if err != nil {
		return false, false, err
	}
	if waitsForUse {
		log.V(1).Info("cert-manager waits until an ingress asks for a certificate")
	} else if geassv1alpha1.AddonEnabled(cluster.Spec.Addons.CertManager.Enabled) {
		spec := helmv1.HelmChartSpec{
			Chart:           platform.CertManagerReleaseChart,
			Repo:            platform.CertManagerChartRepo,
			Version:         platform.CertManagerChartVersion,
			TargetNamespace: platform.CertManagerTargetNS,
			CreateNamespace: true,
			ValuesContent:   certManagerValues,
		}
		if err := helmchart.Ensure(ctx, r.Client, platform.CertManagerChartName, spec); err != nil {
			return false, false, err
		}
		if ready, err := r.addonReady(ctx, platform.CertManagerChartName, platform.CertManagerTargetNS); err != nil {
			return false, false, err
		} else if !ready {
			allReady = false
			log.Info("Waiting for cert-manager add-on")
		} else {
			certManagerReady = true
		}
	} else if err := helmchart.Delete(ctx, r.Client, platform.CertManagerChartName); err != nil && !apierrors.IsNotFound(err) {
		return false, false, err
	}

	if geassv1alpha1.AddonEnabled(cluster.Spec.Addons.Monitoring.Enabled) {
		values, err := monitoringChartValues(cluster)
		if err != nil {
			return false, false, err
		}
		// A metrics store outside the cluster gets every sample too. Without one the values are unchanged.
		metrics, err := r.externalMetricsSink(ctx)
		if err != nil {
			return false, false, err
		}
		if values, err = withRemoteWrite(values, metrics); err != nil {
			return false, false, err
		}
		spec := helmv1.HelmChartSpec{
			Chart:           platform.MonitoringReleaseChart,
			Repo:            platform.MonitoringChartRepo,
			Version:         platform.MonitoringChartVersion,
			TargetNamespace: platform.MonitoringTargetNS,
			CreateNamespace: true,
			ValuesContent:   values,
		}
		if err := helmchart.Ensure(ctx, r.Client, platform.MonitoringChartName, spec); err != nil {
			return false, false, err
		}
		if ready, err := r.addonReady(ctx, platform.MonitoringChartName, platform.MonitoringTargetNS); err != nil {
			return false, false, err
		} else if !ready {
			allReady = false
			log.Info("Waiting for monitoring add-on")
		}
	} else if err := helmchart.Delete(ctx, r.Client, platform.MonitoringChartName); err != nil && !apierrors.IsNotFound(err) {
		return false, false, err
	} else if err := r.removeCredentialsCopy(ctx, platform.MonitoringTargetNS, observability.MetricsCredentialsSecret); err != nil {
		return false, false, err
	}

	// Unlike the add-ons above there is deliberately no "else: uninstall" branch.
	// Longhorn holds user data, so switching the flag off must never be what
	// removes it; taking it out is an explicit, manual operation.
	if err := r.enableLonghornOnSecondNode(ctx, cluster); err != nil {
		return false, false, err
	}
	if geassv1alpha1.LonghornEnabled(cluster.Spec.Addons) {
		if ready, err := r.reconcileLonghorn(ctx); err != nil {
			return false, false, err
		} else if !ready {
			allReady = false
			log.Info("Waiting for Longhorn add-on")
		}
	}

	// Logging is not needed to run workloads, so it is installed on the side and never holds the cluster back.
	r.reconcileLogging(ctx, cluster)

	return allReady, certManagerReady, nil
}

// certManagerWaitsForUse says cert-manager is not installed yet: the control plane is hosted, so each add-on costs the
// host memory, and no ingress asks for a certificate. Once installed, it stays.
func (r *GeassClusterReconciler) certManagerWaitsForUse(ctx context.Context, cluster *geassv1alpha1.GeassCluster) (bool, error) {
	if !geassv1alpha1.AddonEnabled(cluster.Spec.Addons.CertManager.Enabled) {
		return false, nil
	}
	if hosted, err := hostedControlPlane(ctx, r.Client); err != nil || !hosted {
		return false, err
	}
	if _, err := helmchart.Get(ctx, r.Client, platform.CertManagerChartName); err == nil {
		return false, nil
	} else if !apierrors.IsNotFound(err) {
		return false, err
	}
	var ingresses networkingv1.IngressList
	if err := r.List(ctx, &ingresses); err != nil {
		return false, err
	}
	for i := range ingresses.Items {
		if asksForCertificate(&ingresses.Items[i]) {
			return false, nil
		}
	}
	return true, nil
}

func asksForCertificate(obj client.Object) bool {
	_, ok := obj.GetAnnotations()[certManagerIssuerAnnotation]
	return ok
}

const certManagerIssuerAnnotation = "cert-manager.io/cluster-issuer"

func (r *GeassClusterReconciler) addonReady(ctx context.Context, chartName, targetNamespace string) (bool, error) {
	chart, err := helmchart.Get(ctx, r.Client, chartName)
	if apierrors.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	installed, err := waitForHelmChart(ctx, r.Client, chart)
	if err != nil {
		return false, err
	}
	if !installed {
		return false, nil
	}
	ready, _, err := helmReleaseWorkloadReady(ctx, r.Client, targetNamespace, chartName, 1)
	return ready, err
}

func (r *GeassClusterReconciler) updateStatus(ctx context.Context, cluster *geassv1alpha1.GeassCluster, addonsReady bool, reconcileErr error) (ctrl.Result, error) {
	latest := &geassv1alpha1.GeassCluster{}
	if err := r.Get(ctx, client.ObjectKeyFromObject(cluster), latest); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}

	var failureOutcome platform.NotReadyOutcome
	overallReady := false
	if _, err := platform.PatchStatus(ctx, r.Client, latest, func() {
		conditions := latest.Status.Conditions
		if reconcileErr != nil {
			conditions = platform.SetCondition(conditions, platform.ConditionAddonsReady, metav1.ConditionFalse, platform.ConditionReasonReconcileError, reconcileErr.Error())
			failureOutcome = platform.ApplyNotReady(conditions, reconcileRetryFromAPI(&latest.Status.ReconcileRetry), latest.Generation, reconcileErr.Error())
			writeReconcileRetryToAPI(&latest.Status.ReconcileRetry, failureOutcome.Retry)
			conditions = failureOutcome.Conditions
		} else if addonsReady {
			conditions = platform.SetCondition(conditions, platform.ConditionAddonsReady, metav1.ConditionTrue, "AddonsReady", platform.ConditionMessage(platform.ConditionAddonsReady, true))
		} else {
			conditions = platform.SetCondition(conditions, platform.ConditionAddonsReady, metav1.ConditionFalse, "AddonsPending", platform.ConditionMessage(platform.ConditionAddonsReady, false))
		}

		overallReady = addonsReady && reconcileErr == nil
		if overallReady {
			retryState := reconcileRetryFromAPI(&latest.Status.ReconcileRetry)
			platform.ClearReconcileRetry(&retryState)
			writeReconcileRetryToAPI(&latest.Status.ReconcileRetry, retryState)
			conditions = platform.SetCondition(conditions, platform.ConditionReady, metav1.ConditionTrue, "ClusterReady", "Geass cluster is ready")
			latest.Status.Phase = geassv1alpha1.ClusterPhaseReady
		} else {
			if reconcileErr == nil {
				conditions = platform.SetCondition(conditions, platform.ConditionReady, metav1.ConditionFalse, "ClusterPending", "Geass cluster is not ready")
			}
			latest.Status.Phase = ""
		}

		latest.Status.Conditions = conditions
	}); err != nil {
		return ctrl.Result{}, err
	}

	if reconcileErr != nil {
		if failureOutcome.RequeueAfter == 0 {
			return ctrl.Result{}, nil
		}
		return ctrl.Result{RequeueAfter: failureOutcome.RequeueAfter}, nil
	}
	if !overallReady {
		return ctrl.Result{RequeueAfter: platform.RequeueAfterDefault}, nil
	}
	return ctrl.Result{}, nil
}

func (r *GeassClusterReconciler) SetupWithManager(mgr ctrl.Manager) error {
	c, err := ctrl.NewControllerManagedBy(mgr).
		For(&geassv1alpha1.GeassCluster{}).
		Watches(&corev1.Node{}, handler.EnqueueRequestsFromMapFunc(r.clustersForNodeChange), builder.WithPredicates(nodeSchedulingChanged())).
		// A replicated volume provisioned after the last pass would otherwise stay at
		// its old replica count until the next node event. The mapper enqueues every
		// cluster whatever object it is given.
		Watches(&corev1.PersistentVolume{}, handler.EnqueueRequestsFromMapFunc(r.clustersForNodeChange), builder.WithPredicates(replicatedVolumeBound())).
		// A project starting to require node tags needs a storage class for them, so its databases
		// are not left waiting for the next node event.
		Watches(&geassv1alpha1.GeassProject{}, handler.EnqueueRequestsFromMapFunc(r.clustersForNodeChange), builder.WithPredicates(predicate.GenerationChangedPredicate{})).
		// An organization requiring node tags of its projects needs a storage class for them in the same way.
		Watches(&geassv1alpha1.GeassOrganization{}, handler.EnqueueRequestsFromMapFunc(r.clustersForNodeChange), builder.WithPredicates(predicate.GenerationChangedPredicate{})).
		// The same goes for the object storage server being placed on tagged nodes.
		Watches(&geassv1alpha1.GeassObjectStore{}, handler.EnqueueRequestsFromMapFunc(r.clustersForNodeChange), builder.WithPredicates(objectStoreServerPlaced())).
		// An instance of a Postgres database that cannot start is replaced by the pass for lost nodes once it has waited
		// long enough, which is a pass that has to be run after it started waiting (see postgresInstanceTroubled).
		Watches(&corev1.Pod{}, handler.EnqueueRequestsFromMapFunc(r.clustersForNodeChange), builder.WithPredicates(postgresInstanceTroubled())).
		// The stores outside the cluster that metrics and logs are sent to are named in the platform configuration, and
		// their credentials are Secrets that are copied beside the add-ons that send.
		Watches(&geassv1alpha1.GeassPlatformConfig{}, handler.EnqueueRequestsFromMapFunc(r.clustersForNodeChange), builder.WithPredicates(externalObservabilityChanged())).
		Watches(&corev1.Secret{}, handler.EnqueueRequestsFromMapFunc(r.clustersForExternalCredentials)).
		// The first ingress that asks for a certificate installs cert-manager in a cluster with a hosted control plane.
		Watches(&networkingv1.Ingress{}, handler.EnqueueRequestsFromMapFunc(r.clustersForNodeChange),
			builder.WithPredicates(predicate.NewPredicateFuncs(asksForCertificate))).
		// And the first app that asks to scale to zero installs KEDA there.
		Watches(&geassv1alpha1.GeassApp{}, handler.EnqueueRequestsFromMapFunc(r.clustersForNodeChange),
			builder.WithPredicates(predicate.NewPredicateFuncs(func(obj client.Object) bool {
				return asksToScaleToZero(obj) || hasSealedSecrets(obj)
			}))).
		Named("geasscluster").
		Build(r)
	if err != nil {
		return err
	}
	// The issuer is watched too, so one that is deleted or edited is put back at once. Its kind belongs to
	// cert-manager, which this controller installs, so the watch is added later: startClusterIssuerWatch.
	r.watchClusterIssuers = func() error {
		issuer := &unstructured.Unstructured{}
		issuer.SetGroupVersionKind(platform.ClusterIssuerGVK)
		return c.Watch(source.Kind(mgr.GetCache(), client.Object(issuer),
			handler.EnqueueRequestsFromMapFunc(r.clustersForNodeChange), predicate.NewPredicateFuncs(isGeassClusterIssuer)))
	}
	return nil
}

// isGeassClusterIssuer picks out the one issuer that the ingresses ask for: whoever made it, a change to it
// matters, and no other issuer does.
func isGeassClusterIssuer(obj client.Object) bool {
	return obj.GetName() == platform.ClusterIssuerName
}
