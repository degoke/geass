/*
Copyright 2026 Adegoke Adewoye. All rights reserved.
*/

package controller

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	autoscalingv2 "k8s.io/api/autoscaling/v2"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	nodev1 "k8s.io/api/node/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/client-go/tools/events"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	ctrlsource "sigs.k8s.io/controller-runtime/pkg/source"

	geassv1alpha1 "github.com/degoke/geass/api/v1alpha1"
	"github.com/degoke/geass/pkg/githubapp"
	"github.com/degoke/geass/pkg/platform"
	"github.com/degoke/geass/pkg/webhooks"
	monitoringv1 "github.com/prometheus-operator/prometheus-operator/pkg/apis/monitoring/v1"
)

const appFinalizer = platform.FinalizerApp

const (
	appContainerName = "app"
	portNameHTTP     = "http"
	schemeHTTP       = "http"
	schemeHTTPS      = "https"
)

// GeassAppReconciler reconciles a GeassApp object.
type GeassAppReconciler struct {
	client.Client
	Scheme *runtime.Scheme
	// Webhooks receives deployment outcomes; nil disables webhook notifications.
	Webhooks webhooks.Emitter
	// PodUsage is what the cluster's pods ask of its nodes, for the check that a new service fits. Nil reads the pods.
	PodUsage *platform.PodUsageIndex
	// HTTPClient makes the requests that report deploys to GitHub; nil uses one with a timeout.
	HTTPClient *http.Client
	// GitHubGuard holds back reports to GitHub that it refused; nil uses the guard the whole operator shares.
	GitHubGuard *githubapp.Guard
	// AsyncReports runs reports to GitHub on their own instead of inside the reconcile, so that a slow GitHub does not
	// hold the controller's worker. The operator sets it; without it a report runs inside the reconcile.
	AsyncReports bool
	// Recorder records the events of a service, such as a wait for the sandboxed runtime or one the registry policy holds
	// back. Nil records none.
	Recorder events.EventRecorder
	// ImageStart reads an image's start command, for a service whose sealed secrets are set as variables. Nil reads the
	// image's registry.
	ImageStart ImageStartReader
	// DashboardElsewhere is true when the dashboard does not run in this cluster, as on GeassPlatformConfigReconciler:
	// Cloudflare then publishes services only.
	DashboardElsewhere bool

	retries reportRetries
	reports reportDispatcher
}

// +kubebuilder:rbac:groups=geass.geass.dev,resources=geassapps,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=geass.geass.dev,resources=geassapps/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=geass.geass.dev,resources=geassapps/finalizers,verbs=update
// +kubebuilder:rbac:groups=geass.geass.dev,resources=geassdeployments,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=geass.geass.dev,resources=geassdeployments/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=apps,resources=deployments,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=autoscaling,resources=horizontalpodautoscalers,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups="",resources=services,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups="",resources=configmaps,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups="",resources=secrets,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups="",resources=pods,verbs=get;list;watch
// +kubebuilder:rbac:groups="",resources=pods/log,verbs=get
// +kubebuilder:rbac:groups="",resources=pods/exec,verbs=create
// +kubebuilder:rbac:groups=networking.k8s.io,resources=ingresses,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=monitoring.coreos.com,resources=servicemonitors,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups="",resources=nodes,verbs=get;list;watch
// +kubebuilder:rbac:groups=geass.geass.dev,resources=geassprojects;geassbuilds,verbs=get;list;watch
// +kubebuilder:rbac:groups=geass.geass.dev,resources=geassgithubconnections,verbs=get
// +kubebuilder:rbac:groups=geass.geass.dev,resources=geassgithubconnections/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=geass.geass.dev,resources=geassplatformconfigs;geassorganizations,verbs=get;list;watch
// +kubebuilder:rbac:groups=node.k8s.io,resources=runtimeclasses,verbs=get;list;watch
// +kubebuilder:rbac:groups=events.k8s.io,resources=events,verbs=create;patch

func (r *GeassAppReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	result, err := r.reconcileApp(ctx, req)
	// A report to GitHub that failed for a reason that may pass is tried again soon, even when the service has
	// nothing more to do.
	return r.retries.apply(req.NamespacedName, result), err
}

func (r *GeassAppReconciler) reconcileApp(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	log := logf.FromContext(ctx)

	var app geassv1alpha1.GeassApp
	if err := r.Get(ctx, req.NamespacedName, &app); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	// Whether the service was already serving when this pass began, which is what tells a deploy that is
	// happening from one that finished before this operator started to look.
	wasReady := platform.IsConditionTrue(app.Status.Conditions, platform.ConditionReady)
	if result, paused := beginProvisionReconcileUnlessDeleting(!app.DeletionTimestamp.IsZero(), app.Status.Conditions, app.Generation, &app.Status.ReconcileRetry); paused {
		return result, nil
	}

	if !controllerutil.ContainsFinalizer(&app, appFinalizer) {
		controllerutil.AddFinalizer(&app, appFinalizer)
		return ctrl.Result{}, r.Update(ctx, &app)
	}

	if !app.DeletionTimestamp.IsZero() {
		for _, wsNS := range appDeletionNamespaces(&app) {
			r.deleteTargetResources(ctx, &app, wsNS)
		}
		// Deployment history records are not owned by the app, so remove them here; otherwise a
		// new service that reuses the name would show the old service's history.
		if err := r.DeleteAllOf(ctx, &geassv1alpha1.GeassDeployment{}, client.InNamespace(app.Namespace), client.MatchingLabels{platform.LabelApp: app.Name}); err != nil {
			log.Error(err, "Could not delete deployment history", "app", app.Name)
		}
		r.deleteSecretValues(ctx, &app)
		controllerutil.RemoveFinalizer(&app, appFinalizer)
		return ctrl.Result{}, r.Update(ctx, &app)
	}

	savedUsesOwnLogin := usesOwnImageLogin(&app)
	if !applyAppDeployedSpec(&app) {
		return r.setNotReady(ctx, &app, "Service has pending changes and no last deployed snapshot")
	}

	if err := platform.ValidateProjectPlacement(ctx, r.Client, app.Spec.Project, app.Spec.Environment); err != nil {
		return r.setNotReady(ctx, &app, err.Error())
	}
	if err := validateAppSource(&app); err != nil {
		return r.setNotReady(ctx, &app, err.Error())
	}
	if err := r.ensureCloudflarePublicHost(ctx, &app); err != nil {
		return r.setNotReady(ctx, &app, err.Error())
	}

	wsNS, err := resourceNamespace(app.Spec.Project, string(app.Spec.Environment))
	if err != nil {
		return r.setNotReady(ctx, &app, err.Error())
	}

	if result, stop, err := r.resolveImage(ctx, &app, wsNS); stop {
		return result, err
	}

	if !app.Spec.Deploy.Enabled {
		if prevNS, moved := previousTargetNamespace(app.Status.TargetNamespace, wsNS); moved {
			r.deleteTargetResources(ctx, &app, prevNS)
		}
		r.deleteTargetResources(ctx, &app, wsNS)
		return r.setNotReady(ctx, &app, "Service is configured and waiting for deployment")
	}

	if prevNS, moved := previousTargetNamespace(app.Status.TargetNamespace, wsNS); moved {
		r.deleteTargetResources(ctx, &app, prevNS)
	}
	if app.Status.RolloutPaused {
		return ctrl.Result{RequeueAfter: platform.RequeueAfterDefault}, nil
	}

	if err := r.reconcileConfigMap(ctx, &app, wsNS); err != nil {
		return r.setNotReady(ctx, &app, err.Error())
	}
	if err := r.reconcileFunctionCode(ctx, &app, wsNS); err != nil {
		return r.setNotReady(ctx, &app, err.Error())
	}
	sealedPending, err := r.reconcileSecretOrWait(ctx, &app, wsNS)
	if err != nil {
		return r.setNotReady(ctx, &app, err.Error())
	}
	plan, err := r.planScaleToZero(ctx, &app)
	if err != nil {
		return r.setNotReady(ctx, &app, err.Error())
	}
	est := platform.EstimateFromResources("service", appContainerResources(&app), deploymentReplicas(&app))
	placement, err := platform.ResolvePlacement(ctx, r.Client, app.Spec.Project, app.Spec.RunOn.Tags)
	if err != nil {
		return r.setNotReady(ctx, &app, err.Error())
	}
	if placement.Ephemeral, err = ephemeralNodesInUse(ctx, r.Client); err != nil {
		return r.setNotReady(ctx, &app, err.Error())
	}
	if ok, msg := workloadFitsPlacementUnlessCreated(ctx, r.Client, r.PodUsage, &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: app.Name, Namespace: wsNS}}, est, placement); !ok {
		return r.setNotReady(ctx, &app, msg)
	}
	pullSecret, err := r.reconcileRegistryPullSecret(ctx, &app, wsNS)
	if err != nil {
		return r.setNotReady(ctx, &app, err.Error())
	}
	r.deleteUnusedImageLogin(ctx, &app, savedUsesOwnLogin)
	// An organization's service whose sandboxed runtime is not there keeps its Deployment as it was, and waits.
	if err := r.reconcileSandboxedDeployment(ctx, &app, wsNS, withScaleToZero(plan), withRegistryPullSecret(pullSecret)); err != nil {
		return r.notReadyFor(ctx, &app, err)
	}
	if err := r.reconcileAutoscaler(ctx, &app, wsNS); err != nil {
		return r.setNotReady(ctx, &app, err.Error())
	}
	if err := r.reconcileService(ctx, &app, wsNS); err != nil {
		return r.setNotReady(ctx, &app, err.Error())
	}
	if err := r.reconcileScaleToZero(ctx, &app, wsNS, &plan); err != nil {
		return r.setNotReady(ctx, &app, err.Error())
	}
	if err := r.reconcileIngress(ctx, &app, wsNS, withScaleToZero(plan)); err != nil {
		return r.setNotReady(ctx, &app, err.Error())
	}
	if err := r.reconcileFunctionTriggers(ctx, &app, wsNS, plan); err != nil {
		return r.notReadyFor(ctx, &app, err)
	}
	if err := r.reconcileServiceMonitor(ctx, &app, wsNS); err != nil {
		return r.setNotReady(ctx, &app, err.Error())
	}

	deploy := &appsv1.Deployment{}
	if err := r.Get(ctx, client.ObjectKey{Name: app.Name, Namespace: wsNS}, deploy); err != nil {
		return r.setNotReady(ctx, &app, "Deployment was not created")
	}
	// A service that sleeps when idle is at zero copies when nobody is using it, which is ready and not starting.
	replicas := effectiveReplicas(&app, deploy, plan)
	if err := r.reconcileOperationalDeployment(ctx, &app, deploy, replicas); err != nil {
		return r.setNotReady(ctx, &app, err.Error())
	}
	if settled, result, err := r.startGate(ctx, &app, wsNS, deploy, plan, replicas); settled || err != nil {
		return result, err
	}
	if !deploymentReady(deploy, replicas) {
		if app.Spec.Deploy.FailureThreshold > 0 {
			latest := &geassv1alpha1.GeassApp{}
			if err := r.Get(ctx, client.ObjectKeyFromObject(&app), latest); err == nil {
				failed := false
				if _, err := platform.PatchStatus(ctx, r.Client, latest, func() {
					latest.Status.HealthCheckFailures++
					if latest.Status.HealthCheckFailures >= app.Spec.Deploy.FailureThreshold {
						failed = true
						latest.Status.RolloutPaused = app.Spec.Deploy.PauseOnFailure
						latest.Status.Conditions = platform.SetCondition(latest.Status.Conditions, platform.ConditionReady, metav1.ConditionFalse, "RolloutFailed", "Deployment failed the configured health-check threshold")
						if app.Spec.Deploy.RollbackOnFailure {
							latest.Status.Conditions = platform.SetCondition(latest.Status.Conditions, "RollbackReady", metav1.ConditionTrue, "RollbackRequested", "Rollback was requested after rollout failure")
						}
					}
				}); err != nil {
					return ctrl.Result{}, err
				}
				if failed {
					return ctrl.Result{RequeueAfter: platform.RequeueAfterDefault}, nil
				}
			}
		}
		r.reportToGitHub(ctx, &app, githubapp.DeploymentInProgress, "", wasReady)
		if problem := quotaProblem(deploy); problem != "" {
			return r.setNotReady(ctx, &app, problem)
		}
		// A copy that keeps being stopped for memory never gets ready, and "starting" would be all anyone saw.
		if kill, found := r.recentOOMKill(ctx, &app, wsNS); found {
			return r.setNotReady(ctx, &app, kill.Message())
		}
		return r.setNotReady(ctx, &app, messageServiceStarting)
	}
	if app.Status.HealthCheckFailures != 0 {
		latest := &geassv1alpha1.GeassApp{}
		if err := r.Get(ctx, client.ObjectKeyFromObject(&app), latest); err == nil {
			_, _ = platform.PatchStatus(ctx, r.Client, latest, func() {
				latest.Status.HealthCheckFailures = 0
				latest.Status.RolloutPaused = false
			})
		}
	}

	url := appPublicURL(&app)

	latest := &geassv1alpha1.GeassApp{}
	if err := r.Get(ctx, client.ObjectKeyFromObject(&app), latest); err != nil {
		return ctrl.Result{}, err
	}
	// Work out what the status should say first, so the DNS lookup and the ingress read happen once and
	// the write is skipped when it would say what it already says.
	traefikTarget := latest.Status.TraefikTarget
	if ingress := new(networkingv1.Ingress); r.Get(ctx, client.ObjectKey{Name: app.Name, Namespace: wsNS}, ingress) == nil && len(ingress.Status.LoadBalancer.Ingress) > 0 {
		traefikTarget = ingress.Status.LoadBalancer.Ingress[0].Hostname
		if traefikTarget == "" {
			traefikTarget = ingress.Status.LoadBalancer.Ingress[0].IP
		}
	}
	dnsVerified := true
	if app.Spec.Ingress.DNSVerification {
		dnsVerified = app.Spec.Ingress.Host != ""
		if dnsVerified {
			lookupCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
			_, lookupErr := net.DefaultResolver.LookupHost(lookupCtx, app.Spec.Ingress.Host)
			cancel()
			dnsVerified = lookupErr == nil
		}
	}
	oomKill, oomFound := r.recentOOMKill(ctx, &app, wsNS)
	if _, err := platform.PatchStatus(ctx, r.Client, latest, func() {
		if app.Status.ResolvedImage != "" {
			latest.Status.ResolvedImage = app.Status.ResolvedImage
			latest.Status.ActiveBuild = app.Status.ActiveBuild
		}
		if app.Status.CurrentBuild != "" {
			latest.Status.CurrentBuild = app.Status.CurrentBuild
		}
		latest.Status.TargetNamespace = wsNS
		latest.Status.URL = url
		latest.Status.DNSName = app.Spec.Ingress.Host
		latest.Status.TraefikTarget = traefikTarget
		latest.Status.DNSVerified = dnsVerified
		if app.Spec.Ingress.DNSVerification {
			if dnsVerified {
				latest.Status.DNSMessage = "DNS hostname is configured for verification"
			} else {
				latest.Status.DNSMessage = "DNS hostname is required"
			}
		}
		retryState := reconcileRetryFromAPI(&latest.Status.ReconcileRetry)
		platform.ClearReconcileRetry(&retryState)
		writeReconcileRetryToAPI(&latest.Status.ReconcileRetry, retryState)
		completeProvisionSuccess(&latest.Status.Provision)
		latest.Status.Conditions = platform.SetCondition(latest.Status.Conditions, platform.ConditionReady, metav1.ConditionTrue, "AppReady", "Application is ready")
		latest.Status.Conditions = scaleToZeroCondition(plan, latest.Status.Conditions)
		latest.Status.Conditions = outOfMemoryCondition(latest.Status.Conditions, oomKill, oomFound)
	}); err != nil {
		return ctrl.Result{}, err
	}
	app.Status = latest.Status
	r.notifyDeployOutcome(ctx, &app, webhooks.EventDeploymentSucceeded, "")
	r.reportToGitHub(ctx, &app, githubapp.DeploymentSuccess, "", wasReady)

	log.Info("Reconciled GeassApp", "environment", app.Spec.Environment, "namespace", wsNS)
	if oomFound {
		// The condition goes when the kill is no longer recent, and nothing else will wake the service then.
		return ctrl.Result{RequeueAfter: oomKillExpiry(oomKill, time.Now())}, nil
	}
	return ctrl.Result{RequeueAfter: addonRequeue(plan.reason, sealedPending)}, nil
}

// addonRequeue is when to look again at a service that waits for an add-on to be installed.
func addonRequeue(scaleToZeroReason string, sealedPending bool) time.Duration {
	if scaleToZeroReason == reasonScaleToZeroInstalling {
		return serverlessRetry
	}
	if sealedPending {
		return sealedSecretsRetry
	}
	return 0
}

// reconcileSecretOrWait says whether the service waits for the Secrets Store CSI Driver. That is not a failure.
func (r *GeassAppReconciler) reconcileSecretOrWait(ctx context.Context, app *geassv1alpha1.GeassApp, wsNS string) (bool, error) {
	err := r.reconcileSecret(ctx, app, wsNS)
	if errors.Is(err, errSecretsDriverPending) {
		return true, nil
	}
	return false, err
}

// appPublicURL is the address a service answers on from outside the cluster, or "" when it has no host.
func appPublicURL(app *geassv1alpha1.GeassApp) string {
	if app.Spec.Ingress.Host == "" {
		return ""
	}
	scheme := schemeHTTP
	if app.Spec.Ingress.TLSEnabled {
		scheme = schemeHTTPS
	}
	path := app.Spec.Ingress.Path
	if path == "" {
		path = "/"
	}
	return fmt.Sprintf("%s://%s%s", scheme, app.Spec.Ingress.Host, path)
}

func appPendingUpdates(app *geassv1alpha1.GeassApp) int {
	count, err := strconv.Atoi(app.Annotations[platform.AppPendingUpdatesAnnotation])
	if err != nil || count < 0 {
		return 0
	}
	return count
}

func (r *GeassAppReconciler) appLabels(app *geassv1alpha1.GeassApp) map[string]string {
	return map[string]string{
		platform.K8sLabelAppName:   app.Name,
		platform.K8sLabelManagedBy: platform.ManagedByValue,
		platform.LabelProject:      app.Spec.Project,
		platform.LabelEnvironment:  string(app.Spec.Environment),
	}
}

func (r *GeassAppReconciler) reconcileOperationalDeployment(ctx context.Context, app *geassv1alpha1.GeassApp, deploy *appsv1.Deployment, replicas int32) error {
	name := app.Name + "-active"
	operation := &geassv1alpha1.GeassDeployment{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: app.Namespace}}
	phase := "RollingOut"
	if deploymentReady(deploy, replicas) {
		phase = "Available"
	}
	if _, err := controllerutil.CreateOrUpdate(ctx, r.Client, operation, func() error {
		applyGeassLabels(operation, app, "GeassDeployment")
		operation.Spec = geassv1alpha1.GeassDeploymentSpec{App: app.Name, Project: app.Spec.Project, Environment: app.Spec.Environment, Image: appImage(app), ImageDigest: app.Status.ResolvedImage, Replicas: app.Spec.Replicas, BuildRef: app.Status.ActiveBuild, Commit: appSourceCommit(app), Trigger: "Reconciliation", Source: "GeassApp controller"}
		return setSameNamespaceOwner(app, operation, r.Scheme)
	}); err != nil {
		return err
	}
	// The status has its own endpoint, so setting it inside the function above never saved it. It is
	// written here, and only when it changed.
	_, err := platform.PatchStatus(ctx, r.Client, operation, func() {
		operation.Status.Phase = phase
		operation.Status.AvailableReplicas = deploy.Status.AvailableReplicas
		operation.Status.HealthCheck = phase
	})
	return err
}

func deploymentReplicas(app *geassv1alpha1.GeassApp) int32 {
	if app.Spec.Replicas == nil {
		return 1
	}
	return *app.Spec.Replicas
}

func appContainerResources(app *geassv1alpha1.GeassApp) corev1.ResourceRequirements {
	if app == nil || len(app.Spec.Resources.Requests) == 0 {
		return platform.DefaultAppResources()
	}
	return app.Spec.Resources
}

func appSourceCommit(app *geassv1alpha1.GeassApp) string {
	if app.Spec.Source.Git != nil {
		return app.Spec.Source.Git.Commit
	}
	return ""
}

func (r *GeassAppReconciler) reconcileConfigMap(ctx context.Context, app *geassv1alpha1.GeassApp, wsNS string) error {
	if len(app.Spec.ConfigData) == 0 {
		return nil
	}
	cm := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: app.Name + "-config", Namespace: wsNS},
	}
	op, err := controllerutil.CreateOrUpdate(ctx, r.Client, cm, func() error {
		applyGeassLabels(cm, app, "GeassApp")
		cm.Data = app.Spec.ConfigData
		return setSameNamespaceOwner(app, cm, r.Scheme)
	})
	_ = op
	return err
}

// functionConfigMapName is the ConfigMap that holds a function's source file.
func functionConfigMapName(app *geassv1alpha1.GeassApp) string {
	return app.Name + "-function"
}

// deleteIfPresent deletes an object that exists. The read is served from the cache, so a service that never had
// the object costs no request to the API server on each reconcile.
func (r *GeassAppReconciler) deleteIfPresent(ctx context.Context, obj client.Object) error {
	if err := r.Get(ctx, client.ObjectKeyFromObject(obj), obj); err != nil {
		return client.IgnoreNotFound(err)
	}
	return client.IgnoreNotFound(r.Delete(ctx, obj))
}

// reconcileFunctionCode publishes a function's code as a ConfigMap, or removes the ConfigMap
// when the service is not a function.
func (r *GeassAppReconciler) reconcileFunctionCode(ctx context.Context, app *geassv1alpha1.GeassApp, wsNS string) error {
	cm := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: functionConfigMapName(app), Namespace: wsNS}}
	fn := app.Spec.Source.Function
	if fn == nil {
		if err := r.reconcileTriggerSecret(ctx, app, wsNS); err != nil {
			return err
		}
		return r.deleteIfPresent(ctx, cm)
	}
	files, err := platform.FunctionFiles(fn)
	if err != nil {
		return err
	}
	if err := r.reconcileTriggerSecret(ctx, app, wsNS); err != nil {
		return err
	}
	_, err = controllerutil.CreateOrUpdate(ctx, r.Client, cm, func() error {
		applyGeassLabels(cm, app, "GeassApp")
		cm.Data = files
		return setSameNamespaceOwner(app, cm, r.Scheme)
	})
	return err
}

func (r *GeassAppReconciler) reconcileSecret(ctx context.Context, app *geassv1alpha1.GeassApp, wsNS string) error {
	if len(app.Spec.SecretData) == 0 && app.Spec.SecretRef == nil {
		return client.IgnoreNotFound(r.Delete(ctx, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: app.Name + "-secret", Namespace: wsNS}}))
	}
	secretData := app.Spec.SecretData
	if app.Spec.SecretRef != nil {
		source := &corev1.Secret{}
		if err := r.Get(ctx, client.ObjectKey{Name: app.Spec.SecretRef.Name, Namespace: platform.SystemNamespace}, source); err != nil {
			return err
		}
		secretData = make(map[string]string, len(source.Data))
		for key, value := range source.Data {
			secretData[key] = string(value)
		}
	}
	plain, sealedValues := splitSealed(secretData)
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: app.Name + "-secret", Namespace: wsNS},
	}
	if len(plain) == 0 {
		if err := client.IgnoreNotFound(r.Delete(ctx, secret)); err != nil {
			return err
		}
	} else if _, err := controllerutil.CreateOrUpdate(ctx, r.Client, secret, func() error {
		applyGeassLabels(secret, app, "GeassApp")
		setSecretStrings(secret, plain)
		return setSameNamespaceOwner(app, secret, r.Scheme)
	}); err != nil {
		return err
	}
	return r.reconcileSecretProviderClass(ctx, app, wsNS, sealedValues)
}

// workloadOption changes how a service's Deployment and Ingress are made.
type workloadOption func(*workloadOptions)

type workloadOptions struct {
	scaleToZero scaleToZeroPlan
	// pullSecret is the credential the nodes pull a built image with, when the registry needs one.
	pullSecret *corev1.LocalObjectReference
	// sandbox, when set, is told how the service's pods were made to run.
	sandbox *platform.Sandbox
}

// withRegistryPullSecret has the service's pods pull their image with a credential, for an image Geass built
// and pushed to a registry that needs one. A nil secret changes nothing.
func withRegistryPullSecret(secret *corev1.LocalObjectReference) workloadOption {
	return func(o *workloadOptions) { o.pullSecret = secret }
}

// withSandboxResult has the Deployment say how its pods run under spec.tenancy.sandbox, for the service's status.
func withSandboxResult(sandbox *platform.Sandbox) workloadOption {
	return func(o *workloadOptions) { o.sandbox = sandbox }
}

// withScaleToZero carries a service's scale-to-zero plan to the pieces that depend on it.
func withScaleToZero(plan scaleToZeroPlan) workloadOption {
	return func(o *workloadOptions) { o.scaleToZero = plan }
}

func newWorkloadOptions(opts []workloadOption) workloadOptions {
	var o workloadOptions
	for _, apply := range opts {
		apply(&o)
	}
	return o
}

func (r *GeassAppReconciler) reconcileDeployment(ctx context.Context, app *geassv1alpha1.GeassApp, wsNS string, opts ...workloadOption) error {
	options := newWorkloadOptions(opts)
	placement, err := platform.ResolvePlacement(ctx, r.Client, app.Spec.Project, app.Spec.RunOn.Tags)
	if err != nil {
		return err
	}
	if placement.Ephemeral, err = ephemeralNodesInUse(ctx, r.Client); err != nil {
		return err
	}
	replicas := int32(1)
	if app.Spec.Replicas != nil {
		replicas = *app.Spec.Replicas
	}
	port := app.Spec.Port
	if port == 0 {
		port = 8080
	}

	spreadBySite := false
	if appRunsManyCopies(app) {
		if spreadBySite, err = r.everyNodeHasASite(ctx); err != nil {
			return err
		}
	}

	deploy := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: app.Name, Namespace: wsNS},
	}
	_, err = controllerutil.CreateOrUpdate(ctx, r.Client, deploy, func() error {
		applyGeassLabels(deploy, app, "GeassApp")
		selector := geassResourceLabels(app, "GeassApp")
		// A service that sleeps when idle has its copies counted by the scale-to-zero add-on, which stops it and
		// starts it again. Setting them here too would wake it on every reconcile.
		if !options.scaleToZero.active {
			deploy.Spec.Replicas = &replicas
		}
		deploy.Spec.Selector = &metav1.LabelSelector{MatchLabels: selector}
		podLabels := r.appLabels(app)
		maps.Copy(podLabels, selector)
		volumes := []corev1.Volume{}
		volumeMounts := []corev1.VolumeMount{}
		envFrom := append([]corev1.EnvFromSource(nil), app.Spec.EnvFrom...)
		sharedEnv := []corev1.EnvVar{}
		var project geassv1alpha1.GeassProject
		if err := r.Get(ctx, client.ObjectKey{Name: app.Spec.Project, Namespace: platform.SystemNamespace}, &project); err == nil {
			selected := make(map[string]struct{}, len(app.Spec.SharedVariableRefs))
			for _, ref := range app.Spec.SharedVariableRefs {
				selected[ref] = struct{}{}
			}
			selectAll := len(selected) == 0
			for _, variable := range project.Spec.SharedVariables {
				if variable.Environment != string(app.Spec.Environment) {
					continue
				}
				if !selectAll {
					if _, ok := selected[variable.Name]; !ok {
						continue
					}
					if variable.SecretRef != nil {
						sharedEnv = append(sharedEnv, corev1.EnvVar{Name: variable.Name, ValueFrom: &corev1.EnvVarSource{SecretKeyRef: &corev1.SecretKeySelector{LocalObjectReference: corev1.LocalObjectReference{Name: platform.ProjectSharedSecrets}, Key: variable.Name}}})
					} else {
						sharedEnv = append(sharedEnv, corev1.EnvVar{Name: variable.Name, ValueFrom: &corev1.EnvVarSource{ConfigMapKeyRef: &corev1.ConfigMapKeySelector{LocalObjectReference: corev1.LocalObjectReference{Name: platform.ProjectSharedVars}, Key: variable.Name}}})
					}
					continue
				}
				if variable.SecretRef != nil {
					envFrom = append(envFrom, corev1.EnvFromSource{SecretRef: &corev1.SecretEnvSource{LocalObjectReference: corev1.LocalObjectReference{Name: platform.ProjectSharedSecrets}}})
					break
				}
			}
			for _, variable := range project.Spec.SharedVariables {
				if variable.Environment == string(app.Spec.Environment) && variable.SecretRef == nil {
					envFrom = append(envFrom, corev1.EnvFromSource{ConfigMapRef: &corev1.ConfigMapEnvSource{LocalObjectReference: corev1.LocalObjectReference{Name: platform.ProjectSharedVars}}})
					break
				}
			}
		}
		// Service variables are environment variables. They come after the shared project variables so
		// a service can override a shared value.
		if len(app.Spec.ConfigData) > 0 {
			envFrom = append(envFrom, corev1.EnvFromSource{ConfigMapRef: &corev1.ConfigMapEnvSource{LocalObjectReference: corev1.LocalObjectReference{Name: app.Name + "-config"}}})
		}
		if len(app.Spec.SecretData) > 0 || app.Spec.SecretRef != nil {
			// Optional: with only sealed values there is no Secret.
			envFrom = append(envFrom, corev1.EnvFromSource{SecretRef: &corev1.SecretEnvSource{
				LocalObjectReference: corev1.LocalObjectReference{Name: app.Name + "-secret"}, Optional: new(true)}})
		}
		if len(app.Spec.ConfigData) > 0 {
			volumes = append(volumes, corev1.Volume{
				Name: "config",
				VolumeSource: corev1.VolumeSource{
					ConfigMap: &corev1.ConfigMapVolumeSource{
						LocalObjectReference: corev1.LocalObjectReference{Name: app.Name + "-config"},
					},
				},
			})
			volumeMounts = append(volumeMounts, corev1.VolumeMount{Name: "config", MountPath: "/config"})
		}
		if hasSealedSecrets(app) {
			volumes = append(volumes, sealedSecretsVolume(app))
			volumeMounts = append(volumeMounts, corev1.VolumeMount{Name: "secret", MountPath: "/secrets", ReadOnly: true})
		} else if len(app.Spec.SecretData) > 0 || app.Spec.SecretRef != nil {
			volumes = append(volumes, corev1.Volume{
				Name: "secret",
				VolumeSource: corev1.VolumeSource{
					Secret: &corev1.SecretVolumeSource{
						SecretName: app.Name + "-secret",
					},
				},
			})
			volumeMounts = append(volumeMounts, corev1.VolumeMount{Name: "secret", MountPath: "/secrets", ReadOnly: true})
		}
		for _, ref := range app.Spec.ConfigMapRefs {
			volName := "cm-" + ref.Name
			volumes = append(volumes, corev1.Volume{
				Name: volName,
				VolumeSource: corev1.VolumeSource{
					ConfigMap: &corev1.ConfigMapVolumeSource{
						LocalObjectReference: corev1.LocalObjectReference{Name: ref.Name},
					},
				},
			})
			volumeMounts = append(volumeMounts, corev1.VolumeMount{
				Name:      volName,
				MountPath: "/config/refs/" + ref.Name,
				ReadOnly:  true,
			})
		}
		for _, ref := range app.Spec.SecretRefs {
			volName := "sec-" + ref.Name
			volumes = append(volumes, corev1.Volume{
				Name: volName,
				VolumeSource: corev1.VolumeSource{
					Secret: &corev1.SecretVolumeSource{SecretName: ref.Name},
				},
			})
			volumeMounts = append(volumeMounts, corev1.VolumeMount{
				Name:      volName,
				MountPath: "/secrets/refs/" + ref.Name,
				ReadOnly:  true,
			})
		}
		command := app.Spec.Build.Command
		env := append(append([]corev1.EnvVar(nil), app.Spec.Env...), sharedEnv...)
		podAnnotations := map[string]string{}
		if revision := app.Annotations[platform.AppDeployRevisionAnnotation]; revision != "" {
			podAnnotations[platform.AppDeployRevisionAnnotation] = revision
		}
		var automountToken *bool
		if fn := app.Spec.Source.Function; fn != nil {
			if files, err := platform.FunctionFiles(fn); err == nil {
				if len(command) == 0 {
					command = platform.FunctionCommand(fn)
				}
				var items []corev1.KeyToPath
				for _, name := range slices.Sorted(maps.Keys(files)) {
					items = append(items, corev1.KeyToPath{Key: name, Path: name})
				}
				volumes = append(volumes, corev1.Volume{
					Name: "function",
					VolumeSource: corev1.VolumeSource{ConfigMap: &corev1.ConfigMapVolumeSource{
						LocalObjectReference: corev1.LocalObjectReference{Name: functionConfigMapName(app)},
						Items:                items,
					}},
				})
				volumeMounts = append(volumeMounts, corev1.VolumeMount{Name: "function", MountPath: platform.FunctionMountPath, ReadOnly: true})
				if !hasEnvVar(env, "PORT") {
					env = append(env, corev1.EnvVar{Name: "PORT", Value: strconv.Itoa(int(port))})
				}
				if functionHasTriggerToken(fn) && !hasEnvVar(env, platform.TriggerTokenEnv) {
					env = append(env, triggerTokenEnv(app))
					// The pods read the token once, when they start. Its fingerprint is in the pod template so a
					// token that is made again rolls them, and they and the schedules go on agreeing on it.
					if fingerprint := r.triggerTokenFingerprint(ctx, app, wsNS); fingerprint != "" {
						podAnnotations[annotationTriggerTokenFingerprint] = fingerprint
					}
				}
				// The pod template changes with the code, so a code edit rolls the pods.
				podAnnotations[platform.AnnotationFunctionHash] = platform.FunctionPodHash(fn)
				// User code does not need Kubernetes API credentials.
				noToken := false
				automountToken = &noToken
			}
		}
		deploy.Spec.Template = corev1.PodTemplateSpec{
			ObjectMeta: metav1.ObjectMeta{Labels: podLabels, Annotations: podAnnotations},
			Spec: corev1.PodSpec{
				RestartPolicy:                geassRestartPolicy(app.Spec.Deploy.RestartPolicy),
				AutomountServiceAccountToken: automountToken,
				Containers: []corev1.Container{{
					Name:           appContainerName,
					Image:          appImage(app),
					Ports:          []corev1.ContainerPort{{Name: portNameHTTP, ContainerPort: port}},
					Command:        command,
					Args:           app.Spec.Build.Args,
					WorkingDir:     app.Spec.Build.WorkingDir,
					Env:            env,
					EnvFrom:        envFrom,
					ReadinessProbe: app.Spec.Deploy.ReadinessProbe,
					LivenessProbe:  app.Spec.Deploy.LivenessProbe,
					StartupProbe:   app.Spec.Deploy.StartupProbe,
					Resources:      appContainerResources(app),
					VolumeMounts:   volumeMounts,
				}},
				Volumes: volumes,
			},
		}
		pullSecret := options.pullSecret
		if pullSecret == nil {
			pullSecret = appImagePullSecret(app)
		}
		if pullSecret != nil {
			deploy.Spec.Template.Spec.ImagePullSecrets = []corev1.LocalObjectReference{*pullSecret}
		}
		if hasSealedSecrets(app) {
			if err := r.loadSealedSecretsIntoEnv(ctx, app, wsNS, &deploy.Spec.Template.Spec); err != nil {
				return err
			}
		}
		placement.ApplyToPodSpec(&deploy.Spec.Template.Spec)
		if appRunsManyCopies(app) {
			spreadCopies(&deploy.Spec.Template.Spec, selector, spreadBySite)
		}
		// An organization's pods run under the sandboxed runtime, decided from where they may be scheduled. When the runtime
		// is not there the Deployment is not written at all, so no pod is started without it.
		sandbox, sandboxErr := platform.ResolveSandbox(ctx, r.Client, app.Spec.Project, deploy.Spec.Template.Spec.NodeSelector)
		if sandboxErr != nil {
			return sandboxErr
		}
		sandbox.Apply(&deploy.Spec.Template.Spec)
		if options.sandbox != nil {
			*options.sandbox = sandbox
		}
		if options.scaleToZero.active {
			// What the pods are made from, so a service that sleeps is known to need checking again when it changes.
			if deploy.Annotations == nil {
				deploy.Annotations = map[string]string{}
			}
			deploy.Annotations[annotationTemplateFingerprint] = fingerprintOf(&deploy.Spec.Template)
		}
		return setSameNamespaceOwner(app, deploy, r.Scheme)
	})
	return err
}

func validateAppSource(app *geassv1alpha1.GeassApp) error {
	if !app.Spec.Deploy.Enabled {
		return nil
	}
	imageSource := app.Spec.Source.Image != nil
	gitSource := app.Spec.Source.Git != nil
	functionSource := app.Spec.Source.Function != nil
	configured := 0
	for _, set := range []bool{imageSource, gitSource, functionSource} {
		if set {
			configured++
		}
	}
	if configured > 1 {
		return fmt.Errorf("source.image, source.git, and source.function are mutually exclusive")
	}
	if configured == 0 {
		return fmt.Errorf("one of spec.source.image, spec.source.git, or spec.source.function is required")
	}
	if imageSource && app.Spec.Source.Image.Image == "" {
		return fmt.Errorf("source.image.image is required")
	}
	if gitSource {
		if app.Spec.Source.Git.ConnectionRef.Name == "" || app.Spec.Source.Git.Repository == "" || app.Spec.Source.Git.Branch == "" {
			return fmt.Errorf("source.git.connectionRef, repository, and branch are required")
		}
		if _, _, err := platform.BuildPaths(kanikoWorkspace, app.Spec.Source.Git.Context, app.Spec.Source.Git.Dockerfile); err != nil {
			return fmt.Errorf("source.git: %w", err)
		}
	}
	if functionSource {
		if err := platform.ValidateFunctionSource(app.Spec.Source.Function); err != nil {
			return fmt.Errorf("source.function: %w", err)
		}
	}
	return nil
}

func appImage(app *geassv1alpha1.GeassApp) string {
	if app.Status.ResolvedImage != "" {
		return app.Status.ResolvedImage
	}
	if app.Spec.Source.Image != nil {
		return app.Spec.Source.Image.Image
	}
	if fn := app.Spec.Source.Function; fn != nil {
		if fnRuntime, ok := platform.FunctionRuntimeFor(fn.Runtime); ok {
			return fnRuntime.Image
		}
	}
	return ""
}

func hasEnvVar(env []corev1.EnvVar, name string) bool {
	for _, variable := range env {
		if variable.Name == name {
			return true
		}
	}
	return false
}

func appImagePullSecret(app *geassv1alpha1.GeassApp) *corev1.LocalObjectReference {
	if app.Spec.Source.Image == nil {
		return nil
	}
	return app.Spec.Source.Image.PullSecret
}

// resolveImage decides what a service runs, before anything of it is written. An organization's service under
// spec.tenancy.registry builds only into its own registry, never with the platform's login, and runs no image of the
// platform's or of another organization's: held back, it writes nothing new. A Git service is pointed at the image of its
// build. stop is true when the reconcile pass is over for now; result and err are then what the pass returns.
func (r *GeassAppReconciler) resolveImage(ctx context.Context, app *geassv1alpha1.GeassApp, wsNS string) (result ctrl.Result, stop bool, err error) {
	if app.Spec.Deploy.Enabled {
		if result, stop, err := r.holdForRegistry(ctx, app, wsNS); stop {
			return result, true, err
		}
	}
	if app.Spec.Source.Git == nil {
		return ctrl.Result{}, false, nil
	}
	return r.resolveGitImage(ctx, app, wsNS)
}

// resolveGitImage points a Git service at the image of its build. stop is true when the reconcile pass is over
// for now, because the service is not deployed yet, or has no registry to build into, or its build has not
// succeeded; result and err are then what the pass returns.
func (r *GeassAppReconciler) resolveGitImage(ctx context.Context, app *geassv1alpha1.GeassApp, wsNS string) (result ctrl.Result, stop bool, err error) {
	if !app.Spec.Deploy.Enabled {
		if prevNS, moved := previousTargetNamespace(app.Status.TargetNamespace, wsNS); moved {
			r.deleteTargetResources(ctx, app, prevNS)
		}
		r.deleteTargetResources(ctx, app, wsNS)
		result, err = r.setNotReady(ctx, app, "Service is configured and waiting for deployment")
		return result, true, err
	}
	build, ready, err := r.ensureGitBuild(ctx, app)
	if err != nil {
		result, err = r.setNotReady(ctx, app, err.Error())
		return result, true, err
	}
	app.Status.CurrentBuild = build.Name
	if !ready {
		r.dispatchReport(ctx, app, r.syncPullRequestComment)
		message := "Git source is waiting for a successful build"
		// A build that the registry policy refused, or that is held back for the sandboxed runtime, says why, and so does
		// the service that waits for it.
		if refused := buildRegistryWait(build); refused != "" {
			message = refused
		} else if wait := buildSandboxWait(build); wait != "" {
			message = wait
		} else if wait := platform.BuildWaitsFor(build); wait != "" {
			message = wait
		}
		result, err = r.setNotReady(ctx, app, message)
		return result, true, err
	}
	image, err := builtImageReference(build)
	if err != nil {
		result, err = r.setNotReady(ctx, app, err.Error())
		return result, true, err
	}
	app.Status.ResolvedImage = image
	app.Status.ActiveBuild = build.Name
	return ctrl.Result{}, false, nil
}

// buildRegistry is where a service's builds push their image, and the credential they push with. A service's
// own registry is used when it names one, with its own credential. Otherwise the platform's is, and so is its
// credential unless the service names one. Under spec.tenancy.registry a service of an organization never falls back
// to the platform's registry or credential (see platform.RegistryIsolation.BuildRegistry).
func (r *GeassAppReconciler) buildRegistry(ctx context.Context, app *geassv1alpha1.GeassApp) (string, *corev1.LocalObjectReference, error) {
	isolation, err := platform.ResolveRegistryIsolation(ctx, r.Client, app.Spec.Project)
	if err != nil {
		return "", nil, err
	}
	if isolation != nil {
		return isolation.BuildRegistry(ctx, r.Client, app)
	}
	registry := app.Spec.Build.Registry.Repository
	credentialRef := app.Spec.Build.Registry.CredentialRef
	if registry != "" {
		return registry, credentialRef, nil
	}
	// An organization that has a registry of its own builds and pushes there, with its own login, and not with the platform's.
	var project geassv1alpha1.GeassProject
	if err := r.Get(ctx, client.ObjectKey{Name: app.Spec.Project, Namespace: platform.SystemNamespace}, &project); err == nil {
		org, err := platform.OrganizationOf(ctx, r.Client, &project)
		if err != nil {
			return "", nil, err
		}
		if org != nil && org.Spec.Registry != nil && org.Spec.Registry.Repository != "" {
			if credentialRef == nil {
				credentialRef = org.Spec.Registry.CredentialRef
			}
			return org.Spec.Registry.Repository, credentialRef, nil
		}
	}
	config := &geassv1alpha1.GeassPlatformConfig{}
	if err := r.Get(ctx, client.ObjectKey{Name: platform.HAReadinessName, Namespace: platform.SystemNamespace}, config); err != nil {
		return "", nil, client.IgnoreNotFound(err)
	}
	if credentialRef == nil {
		credentialRef = config.Spec.Registry.CredentialRef
	}
	return config.Spec.Registry.Repository, credentialRef, nil
}

func (r *GeassAppReconciler) ensureGitBuild(ctx context.Context, app *geassv1alpha1.GeassApp) (*geassv1alpha1.GeassBuild, bool, error) {
	git := app.Spec.Source.Git
	if git == nil {
		return nil, false, fmt.Errorf("git source is required")
	}
	registry, credentialRef, err := r.buildRegistry(ctx, app)
	if err != nil {
		return nil, false, err
	}
	if registry == "" {
		// There is no registry of Geass's own to push to, so a build without one would only fail on a host
		// that does not exist. Say what to set instead.
		return nil, false, errors.New(noRegistryMessage)
	}
	gitCredentialRef := &git.ConnectionRef
	connection := &geassv1alpha1.GeassGitHubConnection{}
	if err := r.Get(ctx, client.ObjectKey{Name: git.ConnectionRef.Name, Namespace: app.Namespace}, connection); err == nil {
		gitCredentialRef = &connection.Spec.SecretRef
	}
	desired := geassv1alpha1.GeassBuildSpec{App: app.Name, Project: app.Spec.Project, Environment: app.Spec.Environment, Repository: git.Repository, Branch: git.Branch, Revision: git.Commit, ConnectionRef: &git.ConnectionRef, GitCredentialRef: gitCredentialRef, Dockerfile: git.Dockerfile, Context: git.Context, WaitForCI: git.WaitForCI, Cache: app.Spec.Build.Cache, CredentialRef: credentialRef, LogStoreRef: app.Spec.Logs.ArchiveStoreRef, Registry: registry}
	name := gitBuildName(app.Name, desired)
	build := &geassv1alpha1.GeassBuild{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: app.Namespace}}
	_, err = controllerutil.CreateOrUpdate(ctx, r.Client, build, func() error {
		applyGeassLabels(build, app, "GeassBuild")
		// The label a service's builds are found by. applyGeassLabels names the build's owner with
		// geass.dev/name, which nothing that looks builds up selects on.
		maps.Copy(build.Labels, platform.GitBuildLabels(app))
		build.Spec = desired
		return setSameNamespaceOwner(app, build, r.Scheme)
	})
	return build, err == nil && build.Status.Phase == geassv1alpha1.GeassBuildSucceeded && build.Status.ImageDigest != "", err
}

// builtImageReference is the image to run for a build that succeeded: the repository it pushed to, at the
// digest it pushed. The digest alone is not an image a node can pull.
func builtImageReference(build *geassv1alpha1.GeassBuild) (string, error) {
	image := build.Status.Image
	if image == "" {
		image = build.Spec.Registry
	}
	reference, err := platform.ImageReferenceWithDigest(image, build.Status.ImageDigest)
	if err != nil {
		return "", fmt.Errorf("build %s: %w", build.Name, err)
	}
	return reference, nil
}

// registryPullSecretName is the Secret in a service's namespace that its pods pull a built image with.
func registryPullSecretName(app *geassv1alpha1.GeassApp) string { return app.Name + "-registry-pull" }

// reconcileRegistryPullSecret lets a service's pods pull the image Geass built for it, or the image it runs with its
// own registry login, when the registry needs a credential. The credential the build pushes with lives in geass-system, and a pod can only use a pull
// secret from its own namespace, so it is copied here. It returns nil, and removes a copy that is not wanted
// any more, for a service that has no built image or whose registry needs no credential.
func (r *GeassAppReconciler) reconcileRegistryPullSecret(ctx context.Context, app *geassv1alpha1.GeassApp, wsNS string) (*corev1.LocalObjectReference, error) {
	secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: registryPullSecretName(app), Namespace: wsNS}}
	var credentialRef *corev1.LocalObjectReference
	if app.Spec.Source.Git != nil {
		var err error
		if _, credentialRef, err = r.buildRegistry(ctx, app); err != nil {
			return nil, err
		}
	}
	if ref := appImagePullSecret(app); ref != nil && ref.Name == platform.ImagePullSecretName(app.Name) {
		credentialRef = ref
	}
	if credentialRef == nil || credentialRef.Name == "" {
		// Looked for in the cache first: a delete is a request to the API server, and this runs on every pass of
		// every service, nearly all of which have no such Secret.
		if err := r.Get(ctx, client.ObjectKeyFromObject(secret), secret); err != nil {
			return nil, client.IgnoreNotFound(err)
		}
		return nil, client.IgnoreNotFound(r.Delete(ctx, secret))
	}
	source := &corev1.Secret{}
	if err := r.Get(ctx, client.ObjectKey{Name: credentialRef.Name, Namespace: platform.SystemNamespace}, source); err != nil {
		return nil, fmt.Errorf("registry credential: %w", err)
	}
	config := source.Data[corev1.DockerConfigJsonKey]
	if len(config) == 0 {
		return nil, fmt.Errorf("registry credential %s has no %s key", credentialRef.Name, corev1.DockerConfigJsonKey)
	}
	// A Secret's type cannot be changed. One of another type under this name is replaced when Geass made it, and
	// reported when it is somebody else's, which is not Geass's to delete.
	existing := &corev1.Secret{}
	if err := r.Get(ctx, client.ObjectKeyFromObject(secret), existing); err == nil && existing.Type != corev1.SecretTypeDockerConfigJson {
		if existing.Labels[platform.LabelManagedBy] != platform.ManagedByValue {
			return nil, fmt.Errorf("secret %s in %s is not a Docker registry Secret and is not Geass's, so it cannot be used to pull the built image", existing.Name, wsNS)
		}
		if err := r.Delete(ctx, existing); client.IgnoreNotFound(err) != nil {
			return nil, err
		}
	}
	if _, err := controllerutil.CreateOrUpdate(ctx, r.Client, secret, func() error {
		applyGeassLabels(secret, app, "GeassApp")
		secret.Type = corev1.SecretTypeDockerConfigJson
		secret.Data = map[string][]byte{corev1.DockerConfigJsonKey: config}
		return nil
	}); err != nil {
		return nil, err
	}
	return &corev1.LocalObjectReference{Name: secret.Name}, nil
}

// usesOwnImageLogin reports whether the service pulls its image with the login saved for it.
func usesOwnImageLogin(app *geassv1alpha1.GeassApp) bool {
	ref := appImagePullSecret(app)
	return ref != nil && ref.Name == platform.ImagePullSecretName(app.Name)
}

// deleteUnusedImageLogin deletes the registry login saved for a service when neither its saved nor its deployed
// version (app) uses it. Only a login that Geass made for this service is deleted.
func (r *GeassAppReconciler) deleteUnusedImageLogin(ctx context.Context, app *geassv1alpha1.GeassApp, savedUsesIt bool) {
	if savedUsesIt || usesOwnImageLogin(app) {
		return
	}
	login := &corev1.Secret{}
	if err := r.Get(ctx, client.ObjectKey{Name: platform.ImagePullSecretName(app.Name), Namespace: platform.SystemNamespace}, login); err != nil {
		return
	}
	if login.Labels[platform.LabelManagedBy] != platform.ManagedByValue || !ownedByApp(login, app) {
		return
	}
	if err := r.Delete(ctx, login); client.IgnoreNotFound(err) != nil {
		logf.FromContext(ctx).Error(err, "Could not delete unused registry login", "app", app.Name)
	}
}

func ownedByApp(obj metav1.Object, app *geassv1alpha1.GeassApp) bool {
	for _, owner := range obj.GetOwnerReferences() {
		if owner.UID == app.UID {
			return true
		}
	}
	return false
}

func gitBuildName(appName string, spec geassv1alpha1.GeassBuildSpec) string {
	encoded, _ := json.Marshal(spec)
	digest := sha256.Sum256(encoded)
	suffix := hex.EncodeToString(digest[:])[:12]
	base := strings.Trim(appName, "-")
	maxBase := 63 - len("-build-") - len(suffix)
	if len(base) > maxBase {
		base = strings.Trim(base[:maxBase], "-")
	}
	return base + "-build-" + suffix
}

func geassRestartPolicy(policy corev1.RestartPolicy) corev1.RestartPolicy {
	if policy == "" {
		return corev1.RestartPolicyAlways
	}
	return policy
}

func (r *GeassAppReconciler) reconcileAutoscaler(ctx context.Context, app *geassv1alpha1.GeassApp, wsNS string) error {
	hpa := &autoscalingv2.HorizontalPodAutoscaler{ObjectMeta: metav1.ObjectMeta{Name: app.Name, Namespace: wsNS}}
	spec := app.Spec.Autoscaling
	if spec == nil || spec.MaxReplicas <= 1 || spec.TargetCPUUtilization == nil {
		if err := r.Get(ctx, client.ObjectKeyFromObject(hpa), hpa); apierrors.IsNotFound(err) {
			return nil
		} else if err != nil {
			return err
		}
		return client.IgnoreNotFound(r.Delete(ctx, hpa))
	}
	min := int32(1)
	if spec.MinReplicas != nil {
		min = *spec.MinReplicas
	}
	if min < 1 || min > spec.MaxReplicas {
		return fmt.Errorf("autoscaling minReplicas must be between 1 and maxReplicas")
	}
	_, err := controllerutil.CreateOrUpdate(ctx, r.Client, hpa, func() error {
		applyGeassLabels(hpa, app, "GeassApp")
		hpa.Spec = autoscalingv2.HorizontalPodAutoscalerSpec{
			ScaleTargetRef: autoscalingv2.CrossVersionObjectReference{APIVersion: "apps/v1", Kind: "Deployment", Name: app.Name},
			MinReplicas:    &min,
			MaxReplicas:    spec.MaxReplicas,
			Metrics:        []autoscalingv2.MetricSpec{{Type: autoscalingv2.ResourceMetricSourceType, Resource: &autoscalingv2.ResourceMetricSource{Name: corev1.ResourceCPU, Target: autoscalingv2.MetricTarget{Type: autoscalingv2.UtilizationMetricType, AverageUtilization: spec.TargetCPUUtilization}}}},
		}
		return setSameNamespaceOwner(app, hpa, r.Scheme)
	})
	return err
}

func (r *GeassAppReconciler) reconcileService(ctx context.Context, app *geassv1alpha1.GeassApp, wsNS string) error {
	port := app.Spec.Port
	if port == 0 {
		port = 8080
	}
	svc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: app.Name, Namespace: wsNS},
	}
	_, err := controllerutil.CreateOrUpdate(ctx, r.Client, svc, func() error {
		applyGeassLabels(svc, app, "GeassApp")
		svc.Spec.Selector = r.appLabels(app)
		svc.Spec.Ports = []corev1.ServicePort{{
			Name:       portNameHTTP,
			Port:       port,
			TargetPort: intstr.FromString(portNameHTTP),
		}}
		return setSameNamespaceOwner(app, svc, r.Scheme)
	})
	return err
}

func (r *GeassAppReconciler) reconcileIngress(ctx context.Context, app *geassv1alpha1.GeassApp, wsNS string, opts ...workloadOption) error {
	options := newWorkloadOptions(opts)
	if app.Spec.Ingress.Host == "" {
		ing := &networkingv1.Ingress{ObjectMeta: metav1.ObjectMeta{Name: app.Name, Namespace: wsNS}}
		if err := r.Get(ctx, client.ObjectKeyFromObject(ing), ing); apierrors.IsNotFound(err) {
			return nil
		} else if err != nil {
			return err
		}
		return client.IgnoreNotFound(r.Delete(ctx, ing))
	}

	path := app.Spec.Ingress.Path
	if path == "" {
		path = "/"
	}
	pathType := networkingv1.PathTypePrefix
	port := app.Spec.Port
	if port == 0 {
		port = 8080
	}

	// Traffic to a service that sleeps when idle goes through the add-on's proxy, which is what holds a request
	// while the service wakes.
	backendName, backendPort := app.Name, port
	if options.scaleToZero.active {
		backendName, backendPort = wakeServiceName(app), platform.ServerlessInterceptorPort
	}
	ing := &networkingv1.Ingress{
		ObjectMeta: metav1.ObjectMeta{Name: app.Name, Namespace: wsNS},
	}
	_, err := controllerutil.CreateOrUpdate(ctx, r.Client, ing, func() error {
		applyGeassLabels(ing, app, "GeassApp")
		if app.Spec.Ingress.TLSEnabled {
			ing.Annotations = map[string]string{certManagerIssuerAnnotation: platform.ClusterIssuerName, "traefik.ingress.kubernetes.io/router.entrypoints": "websecure"}
		} else {
			ing.Annotations = map[string]string{"traefik.ingress.kubernetes.io/router.entrypoints": "web"}
		}
		ing.Annotations["geass.dev/access-log-app"] = app.Name
		ing.Spec.IngressClassName = stringPtr("traefik")
		ingressRules := app.Spec.Ingress.Rules
		if len(ingressRules) == 0 {
			ingressRules = []geassv1alpha1.GeassAppIngressRule{{Host: app.Spec.Ingress.Host, Path: path}}
		}
		rules := make([]networkingv1.IngressRule, 0, len(ingressRules))
		for _, ingressRule := range ingressRules {
			rulePath := ingressRule.Path
			if rulePath == "" {
				rulePath = "/"
			}
			rules = append(rules, networkingv1.IngressRule{
				Host: ingressRule.Host,
				IngressRuleValue: networkingv1.IngressRuleValue{
					HTTP: &networkingv1.HTTPIngressRuleValue{
						Paths: []networkingv1.HTTPIngressPath{{
							Path: rulePath, PathType: &pathType,
							Backend: networkingv1.IngressBackend{Service: &networkingv1.IngressServiceBackend{Name: backendName, Port: networkingv1.ServiceBackendPort{Number: backendPort}}},
						}},
					},
				},
			})
		}
		ing.Spec.Rules = rules
		if app.Spec.Ingress.TLSEnabled {
			tlsHosts := make([]string, 0, len(ingressRules))
			for _, ingressRule := range ingressRules {
				if ingressRule.Host != "" {
					tlsHosts = append(tlsHosts, ingressRule.Host)
				}
			}
			ing.Spec.TLS = []networkingv1.IngressTLS{{
				Hosts:      tlsHosts,
				SecretName: app.Name + "-tls",
			}}
		} else {
			ing.Spec.TLS = nil
		}
		return setSameNamespaceOwner(app, ing, r.Scheme)
	})
	return err
}

func stringPtr(value string) *string { return &value }

// serviceMonitorSelector picks out the app's Service. A ServiceMonitor matches Services by the labels
// on the Service itself, which are the Geass ownership labels. appLabels are the labels on the pods
// (they are the Service's selector, not its labels), so selecting by them matches no Service at all and
// the app is never scraped.
func serviceMonitorSelector(app *geassv1alpha1.GeassApp) map[string]string {
	return map[string]string{
		labelGeassKind: "GeassApp",
		labelGeassName: app.Name,
	}
}

func (r *GeassAppReconciler) reconcileServiceMonitor(ctx context.Context, app *geassv1alpha1.GeassApp, wsNS string) error {
	name := app.Name + "-metrics"
	if !app.Spec.Metrics.Enabled {
		sm := &monitoringv1.ServiceMonitor{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: wsNS}}
		// Clusters without the Prometheus Operator have no ServiceMonitor kind at all.
		if err := r.Get(ctx, client.ObjectKeyFromObject(sm), sm); apierrors.IsNotFound(err) || meta.IsNoMatchError(err) {
			return nil
		} else if err != nil {
			return err
		}
		return client.IgnoreNotFound(r.Delete(ctx, sm))
	}

	metricsPath := app.Spec.Metrics.Path
	if metricsPath == "" {
		metricsPath = "/metrics"
	}
	metricsPort := app.Spec.Metrics.Port
	if metricsPort == "" {
		metricsPort = portNameHTTP
	}

	sm := &monitoringv1.ServiceMonitor{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: wsNS},
	}
	_, err := controllerutil.CreateOrUpdate(ctx, r.Client, sm, func() error {
		applyGeassLabels(sm, app, "GeassApp")
		sm.Spec.Selector = metav1.LabelSelector{MatchLabels: serviceMonitorSelector(app)}
		sm.Spec.Endpoints = []monitoringv1.Endpoint{{
			Port: metricsPort,
			Path: metricsPath,
		}}
		return setSameNamespaceOwner(app, sm, r.Scheme)
	})
	if meta.IsNoMatchError(err) {
		return fmt.Errorf("metrics are enabled but Prometheus Operator is not installed in this cluster")
	}
	return err
}

// appDeletionNamespaces returns every project-environment namespace that may still
// hold workloads for this app. Spec placement can be invalid while status still
// records a previous target namespace after moves or edits.
func appDeletionNamespaces(app *geassv1alpha1.GeassApp) []string {
	seen := make(map[string]struct{})
	var namespaces []string
	add := func(ns string) {
		ns = strings.TrimSpace(ns)
		if ns == "" {
			return
		}
		if _, ok := seen[ns]; ok {
			return
		}
		seen[ns] = struct{}{}
		namespaces = append(namespaces, ns)
	}
	if wsNS, err := resourceNamespace(app.Spec.Project, string(app.Spec.Environment)); err == nil {
		add(wsNS)
	}
	add(app.Status.TargetNamespace)
	return namespaces
}

func (r *GeassAppReconciler) deleteTargetResources(ctx context.Context, app *geassv1alpha1.GeassApp, wsNS string) {
	_ = r.deleteScaleToZero(ctx, app, wsNS)
	_ = r.deleteFunctionTriggers(ctx, app, wsNS, nil)
	names := []string{app.Name, app.Name + "-config", app.Name + "-secret", app.Name + "-metrics", functionConfigMapName(app), triggerSecretName(app), registryPullSecretName(app)}
	for _, name := range names {
		_ = r.Delete(ctx, &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: wsNS}})
		_ = r.Delete(ctx, &corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: wsNS}})
		_ = r.Delete(ctx, &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: wsNS}})
		_ = r.Delete(ctx, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: wsNS}})
		_ = r.Delete(ctx, &networkingv1.Ingress{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: wsNS}})
		_ = r.Delete(ctx, &monitoringv1.ServiceMonitor{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: wsNS}})
		_ = r.Delete(ctx, &autoscalingv2.HorizontalPodAutoscaler{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: wsNS}})
	}
	_ = r.Delete(ctx, &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: app.Name, Namespace: wsNS}})
	_ = r.Delete(ctx, &corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: app.Name, Namespace: wsNS}})
	_ = r.Delete(ctx, &networkingv1.Ingress{ObjectMeta: metav1.ObjectMeta{Name: app.Name, Namespace: wsNS}})
}

// deleteSecretValues removes the values the dashboard keeps for a service's secrets: <app>-secrets, and the Secret
// spec.secretRef names, in the system namespace. They have no owner reference, so they have to be removed when the
// service is, or they outlive it. This is for deleting the service and for nothing else: deleteTargetResources
// clears what a service made in a namespace, which it also does for a service that has not been deployed yet and for
// one that left the namespace for another environment, and both of those still need the values (spec.secretRef
// points at them, and the deploy copies them into the service's namespace).
func (r *GeassAppReconciler) deleteSecretValues(ctx context.Context, app *geassv1alpha1.GeassApp) {
	_ = client.IgnoreNotFound(r.Delete(ctx, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: app.Name + "-secrets", Namespace: app.Namespace}}))
	if app.Spec.SecretRef != nil && app.Spec.SecretRef.Name != "" {
		_ = client.IgnoreNotFound(r.Delete(ctx, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: app.Spec.SecretRef.Name, Namespace: platform.SystemNamespace}}))
	}
}

func (r *GeassAppReconciler) setNotReady(ctx context.Context, app *geassv1alpha1.GeassApp, message string) (ctrl.Result, error) {
	latest := &geassv1alpha1.GeassApp{}
	if err := r.Get(ctx, client.ObjectKeyFromObject(app), latest); err != nil {
		return ctrl.Result{}, err
	}
	var result ctrl.Result
	if _, err := platform.PatchStatus(ctx, r.Client, latest, func() {
		var conditions []metav1.Condition
		result, conditions = finishNotReady(latest.Status.Conditions, &latest.Status.ReconcileRetry, &latest.Status.Provision, latest.Generation, message)
		latest.Status.Conditions = conditions
		if app.Status.ResolvedImage != "" {
			latest.Status.ResolvedImage = app.Status.ResolvedImage
			latest.Status.ActiveBuild = app.Status.ActiveBuild
		}
		if app.Status.CurrentBuild != "" {
			latest.Status.CurrentBuild = app.Status.CurrentBuild
		}
	}); err != nil {
		return ctrl.Result{}, err
	}
	if platform.ReadyConditionReason(latest.Status.Conditions) == platform.ConditionReasonProvisionFailed {
		r.notifyDeployOutcome(ctx, latest, webhooks.EventDeploymentFailed, platform.TerminalMessage(message))
		r.reportToGitHub(ctx, latest, githubapp.DeploymentFailure, platform.TerminalMessage(message), false)
	}
	return result, nil
}

func (r *GeassAppReconciler) ensureCloudflarePublicHost(ctx context.Context, app *geassv1alpha1.GeassApp) error {
	if strings.TrimSpace(app.Spec.Ingress.Host) != "" {
		return nil
	}
	config := &geassv1alpha1.GeassPlatformConfig{}
	if err := r.Get(ctx, client.ObjectKey{Name: platform.HAReadinessName, Namespace: platform.SystemNamespace}, config); err != nil {
		return client.IgnoreNotFound(err)
	}
	if !platform.IsConditionTrue(config.Status.Conditions, platform.ConditionCloudflareReady) {
		return nil
	}
	rootDomain := platform.RootDomainFromConfig(*config)
	host := platform.AppPublicHostname(app.Name, app.Spec.Project, string(app.Spec.Environment), rootDomain)
	if host == "" {
		return nil
	}
	// Reconcile may have replaced app.Spec with the last-deployed snapshot, so saving a copy of it
	// would overwrite the user's pending edits. Change only the live object.
	live := &geassv1alpha1.GeassApp{}
	if err := r.Get(ctx, client.ObjectKeyFromObject(app), live); err != nil {
		return client.IgnoreNotFound(err)
	}
	if strings.TrimSpace(live.Spec.Ingress.Host) != "" {
		return nil
	}
	live.Spec.Ingress.Host = host
	// Cloudflare serves HTTPS for a tunnel. With DNS records, visitors reach the server, which needs its own certificate.
	live.Spec.Ingress.TLSEnabled = r.DashboardElsewhere && !platform.CloudflareTunnelMode(*config)
	return r.Update(ctx, live)
}

// SetupWithManager sets up the controller with the Manager.
func (r *GeassAppReconciler) SetupWithManager(mgr ctrl.Manager) error {
	controllerBuilder := ctrl.NewControllerManagedBy(mgr)
	if r.AsyncReports {
		// What a report that runs on its own wants tried again arrives here, as the pause it asked for ends.
		controllerBuilder = controllerBuilder.WatchesRawSource(ctrlsource.Channel(r.reports.channel(), &handler.EnqueueRequestForObject{}))
	}
	return controllerBuilder.
		For(&geassv1alpha1.GeassApp{}).
		Owns(&geassv1alpha1.GeassBuild{}).
		Owns(&geassv1alpha1.GeassDeployment{}).
		// A service's Deployment is in the project's namespace, so it cannot be owned by the service. Its copies
		// are started and stopped by the scale-to-zero add-on, and the service's state follows them.
		Watches(&appsv1.Deployment{}, handler.EnqueueRequestsFromMapFunc(appForDeployment), builder.WithPredicates(deploymentScaleChanged())).
		// A copy that is stopped for memory and started again leaves the Deployment as it was, so the service has
		// to hear of it from the pod. The pod carries the same labels as the Deployment.
		Watches(&corev1.Pod{}, handler.EnqueueRequestsFromMapFunc(appForDeployment), builder.WithPredicates(predicate.Or(podOOMKilled(), podStartFailing()))).
		Watches(&geassv1alpha1.GeassProject{}, handler.EnqueueRequestsFromMapFunc(r.appsForProject), builder.WithPredicates(readyOrSpecChanged())).
		// Where an organization's services run follows its region and required node tags, and under the registry policy
		// its registry is a part of a registry that no other organization's service may use.
		Watches(&geassv1alpha1.GeassOrganization{}, handler.EnqueueRequestsFromMapFunc(r.appsForOrganization), builder.WithPredicates(predicate.GenerationChangedPredicate{})).
		// How an organization's services run follows spec.tenancy.sandbox, and what they may build into and run follows
		// spec.tenancy.registry: a change to either reaches every service (the sandbox rolls them). A RuntimeClass that
		// appears starts those that waited for it, and a change to a node's reservations can move them in or out of the
		// sandbox when reserved nodes may run without it. Connecting Cloudflare gives a service without a hostname one.
		Watches(&geassv1alpha1.GeassPlatformConfig{}, handler.EnqueueRequestsFromMapFunc(r.allApps), builder.WithPredicates(predicate.Or(tenancyChanged(), registryPolicyChanged(), defaultHostsChanged()))).
		Watches(&nodev1.RuntimeClass{}, handler.EnqueueRequestsFromMapFunc(r.appsForRuntimeClass), builder.WithPredicates(runtimeClassCreatedOrDeleted())).
		Watches(&corev1.Node{}, handler.EnqueueRequestsFromMapFunc(r.appsForReservation), builder.WithPredicates(nodeReservationChanged())).
		// A service tolerates the taint of nodes that must not hold data only while such nodes exist, so that a cluster
		// without them never restarts a service for it. The first pool or server of that kind, and the last one going,
		// reach every service so that it is rolled to match.
		Watches(&geassv1alpha1.GeassNodePool{}, handler.EnqueueRequestsFromMapFunc(r.allApps), builder.WithPredicates(poolCreatedOrDeleted())).
		Watches(&geassv1alpha1.GeassNode{}, handler.EnqueueRequestsFromMapFunc(r.allApps), builder.WithPredicates(ephemeralNodeChanged())).
		Named("geassapp").
		Complete(r)
}

// appsForProject maps a project to the services in it.
func (r *GeassAppReconciler) appsForProject(ctx context.Context, project client.Object) []ctrl.Request {
	var apps geassv1alpha1.GeassAppList
	if err := r.List(ctx, &apps, client.InNamespace(platform.SystemNamespace)); err != nil {
		return nil
	}
	requests := make([]ctrl.Request, 0)
	for i := range apps.Items {
		if apps.Items[i].Spec.Project == project.GetName() {
			requests = append(requests, ctrl.Request{NamespacedName: client.ObjectKeyFromObject(&apps.Items[i])})
		}
	}
	return requests
}

// appRunsManyCopies says whether a service is meant to run more than one copy: it is asked to, or may scale up to it. It reads what
// the service asks for and not how many copies run now, because a pod template that changed with every scale would restart them
// each time. A service that never has more than one copy has nothing to spread.
func appRunsManyCopies(app *geassv1alpha1.GeassApp) bool {
	if app.Spec.Replicas != nil && *app.Spec.Replicas > 1 {
		return true
	}
	if scaling := app.Spec.Autoscaling; scaling != nil && scaling.MaxReplicas > 1 {
		return true
	}
	if toZero := app.Spec.ScaleToZero; toZero != nil && toZero.MaxReplicas > 1 {
		return true
	}
	return false
}

// spreadCopies asks the scheduler to put a service's copies on different machines, and, when bySite, at different sites too,
// where it can. Without it the scheduler's own default tolerates two copies on one machine, so that a lost machine can take a
// service that had two copies and leave it with none. It is only ever a preference: a cluster with one machine, or too few of
// them, still runs every copy, which is why a hard rule is not used.
//
// The site is only asked for when every node has one (see everyNodeHasASite). The scheduler scores no node for a preference
// whose label the node lacks, and a cluster whose nodes have no sites (the usual case: K3s sets no zone) would then be given
// a constraint that cancels the preference for machines as well, and replaces the scheduler's own defaults: on a cluster of
// three machines that put both copies of a service on one machine in eight cases of ten.
func spreadCopies(spec *corev1.PodSpec, selector map[string]string, bySite bool) {
	constraint := func(key string) corev1.TopologySpreadConstraint {
		return corev1.TopologySpreadConstraint{
			MaxSkew: 1, TopologyKey: key, WhenUnsatisfiable: corev1.ScheduleAnyway,
			LabelSelector: &metav1.LabelSelector{MatchLabels: selector},
		}
	}
	spec.TopologySpreadConstraints = []corev1.TopologySpreadConstraint{constraint(corev1.LabelHostname)}
	if bySite {
		spec.TopologySpreadConstraints = append(spec.TopologySpreadConstraints, constraint(platform.LabelZone))
	}
}

// everyNodeHasASite says whether every node a service can run on has a site, which a node gets as the standard zone label.
func (r *GeassAppReconciler) everyNodeHasASite(ctx context.Context) (bool, error) {
	var nodes corev1.NodeList
	// Only read, and for every service that runs more than one copy: not copied for each.
	if err := r.List(ctx, &nodes, client.UnsafeDisableDeepCopy); err != nil {
		return false, err
	}
	usable := 0
	for i := range nodes.Items {
		if !nodeSchedulable(&nodes.Items[i]) {
			continue
		}
		if nodes.Items[i].Labels[platform.LabelZone] == "" {
			return false, nil
		}
		usable++
	}
	return usable > 0, nil
}

// allApps asks for every service to be reconciled, whatever object changed.
func (r *GeassAppReconciler) allApps(ctx context.Context, _ client.Object) []ctrl.Request {
	var apps geassv1alpha1.GeassAppList
	if err := r.List(ctx, &apps, client.InNamespace(platform.SystemNamespace)); err != nil {
		return nil
	}
	requests := make([]ctrl.Request, 0, len(apps.Items))
	for i := range apps.Items {
		requests = append(requests, ctrl.Request{NamespacedName: client.ObjectKeyFromObject(&apps.Items[i])})
	}
	return requests
}
