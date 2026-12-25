package controller

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path"
	"slices"
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/client-go/tools/clientcmd"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
	"sigs.k8s.io/yaml"

	geassv1alpha1 "github.com/degoke/geass/api/v1alpha1"
	"github.com/degoke/geass/config/crd"
	"github.com/degoke/geass/pkg/mesh"
	"github.com/degoke/geass/pkg/platform"
)

const (
	customerOperatorKubeconfigDir = "/etc/geass"
	customerClusterName           = "default"
	customerTokenSecret           = "geass-token"
	controlPlaneReasonOperator    = "OperatorStarting"
	controlPlaneFieldOwner        = "geass-control-planes"
)

var errCustomerCRDsNotReady = errors.New("the Geass CRDs are not established in the customer's cluster yet")

// managementOnlyCRDs are not installed in a customer's cluster.
var managementOnlyCRDs = map[string]bool{"geass.geass.dev_geasscontrolplanes.yaml": true}

// newCustomerClient connects to a customer's K3s server with its admin kubeconfig.
func (r *GeassControlPlaneReconciler) newCustomerClient(kubeconfig []byte) (client.Client, error) {
	if r.CustomerClient != nil {
		return r.CustomerClient(kubeconfig)
	}
	cfg, err := clientcmd.RESTConfigFromKubeConfig(kubeconfig)
	if err != nil {
		return nil, err
	}
	return client.New(cfg, client.Options{Scheme: r.Scheme})
}

// bootstrapCustomerCluster gives the customer's cluster what the installer gives a self-hosted one: the Geass CRDs, the
// system namespace, the agents' join token, and the GeassCluster. The CRDs are applied again when the operator's
// release changes, before the operator is.
func (r *GeassControlPlaneReconciler) bootstrapCustomerCluster(ctx context.Context, cp *geassv1alpha1.GeassControlPlane) error {
	kubeconfig := &corev1.Secret{}
	if err := r.Get(ctx, client.ObjectKey{Namespace: cp.Namespace, Name: controlPlaneKubeconfigName(cp)}, kubeconfig); err != nil {
		return err
	}
	token := &corev1.Secret{}
	if err := r.Get(ctx, client.ObjectKey{Namespace: cp.Namespace, Name: controlPlaneTokenName(cp)}, token); err != nil {
		return err
	}
	c, err := r.newCustomerClient(kubeconfig.Data["value"])
	if err != nil {
		return fmt.Errorf("connect to the customer's cluster: %w", err)
	}
	if cp.Status.OperatorImage != r.OperatorImage {
		if err := applyGeassCRDs(ctx, c); err != nil {
			return err
		}
	}
	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: platform.SystemNamespace}}
	if err := client.IgnoreAlreadyExists(c.Create(ctx, ns)); err != nil {
		return err
	}
	secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: customerTokenSecret, Namespace: platform.SystemNamespace}}
	if _, err := controllerutil.CreateOrUpdate(ctx, c, secret, func() error {
		secret.Data = map[string][]byte{"token": token.Data["token"]}
		return nil
	}); err != nil {
		return fmt.Errorf("store the join token in the customer's cluster: %w", err)
	}
	wireGuard := cp.Spec.ServerNetwork == geassv1alpha1.ServerNetworkWireGuard
	cluster := customerGeassCluster(cp.Status.Endpoint, wireGuard)
	if err := c.Create(ctx, cluster); err != nil && !apierrors.IsAlreadyExists(err) {
		if meta.IsNoMatchError(err) {
			return errCustomerCRDsNotReady
		}
		return fmt.Errorf("create the customer's GeassCluster: %w", err)
	}
	if err := r.applyCustomerSignIn(ctx, c, cp); err != nil {
		return err
	}
	if err := encryptExistingSecrets(ctx, c, cp); err != nil {
		return err
	}
	if cp.Status.OperatorImage == r.OperatorImage {
		return nil
	}
	agents := secretsNodeObjects(r.secretsAgentImage())
	if wireGuard {
		agents = append(agents, serverNetworkObjects(r.secretsAgentImage())...)
	}
	for _, obj := range agents {
		if err := c.Apply(ctx, client.ApplyConfigurationFromUnstructured(mustUnstructured(obj)),
			client.FieldOwner(controlPlaneFieldOwner), client.ForceOwnership); err != nil {
			return fmt.Errorf("run %s on the customer's servers: %w", obj.GetName(), err)
		}
	}
	if cp.Spec.APIHost != "" {
		relay := apiServerRelay(cp.Spec.APIHost)
		if err := c.Apply(ctx, client.ApplyConfigurationFromUnstructured(mustUnstructured(relay)),
			client.FieldOwner(controlPlaneFieldOwner), client.ForceOwnership); err != nil {
			return fmt.Errorf("run the API server relay on the customer's servers: %w", err)
		}
	}
	cp.Status.OperatorImage = r.OperatorImage
	return nil
}

// customerGeassCluster is the cluster object for a customer. The customer may change it later, so it is only created.
func customerGeassCluster(endpoint string, wireGuard bool) *geassv1alpha1.GeassCluster {
	off := false
	return &geassv1alpha1.GeassCluster{
		ObjectMeta: metav1.ObjectMeta{
			Name:      customerClusterName,
			Namespace: platform.SystemNamespace,
			Annotations: map[string]string{
				platform.AnnotationLonghornOnSecondNode: "true",
				// The probe dials node addresses, which the operator outside the cluster cannot reach.
				mesh.AnnotationOverlayCheck: mesh.OverlayCheckOff,
			},
		},
		Spec: geassv1alpha1.GeassClusterSpec{
			Version:        "v1",
			ServerURL:      endpoint,
			TokenSecretRef: corev1.SecretReference{Name: customerTokenSecret, Namespace: platform.SystemNamespace},
			Network:        geassv1alpha1.GeassClusterNetworkSpec{MultiSite: wireGuard},
			Addons: geassv1alpha1.GeassClusterAddonsSpec{
				Monitoring: geassv1alpha1.GeassClusterMonitoringAddon{Enabled: &off},
			},
		},
	}
}

func applyGeassCRDs(ctx context.Context, c client.Client) error {
	files, err := fs.Glob(crd.Bases, "bases/geass.geass.dev_*.yaml")
	if err != nil {
		return err
	}
	for _, file := range files {
		if managementOnlyCRDs[path.Base(file)] {
			continue
		}
		raw, err := fs.ReadFile(crd.Bases, file)
		if err != nil {
			return err
		}
		obj := &unstructured.Unstructured{}
		if err := yaml.Unmarshal(raw, &obj.Object); err != nil {
			return fmt.Errorf("read %s: %w", file, err)
		}
		apply := client.ApplyConfigurationFromUnstructured(obj)
		if err := c.Apply(ctx, apply, client.FieldOwner(controlPlaneFieldOwner), client.ForceOwnership); err != nil {
			return fmt.Errorf("apply CRD %s to the customer's cluster: %w", obj.GetName(), err)
		}
	}
	return nil
}

func customerOperatorName(cp *geassv1alpha1.GeassControlPlane) string { return cp.Name + "-geass" }

func customerOperatorLabels(cp *geassv1alpha1.GeassControlPlane) map[string]string {
	return map[string]string{
		"app.kubernetes.io/name":       "geass-operator",
		"app.kubernetes.io/instance":   cp.Name,
		"app.kubernetes.io/managed-by": "geass",
	}
}

// ensureCustomerOperator runs the customer's Geass operator on the management cluster, connected to their K3s server
// through its service IP.
func (r *GeassControlPlaneReconciler) ensureCustomerOperator(ctx context.Context, cp *geassv1alpha1.GeassControlPlane) (*appsv1.Deployment, error) {
	authSettings, err := r.authSettingsHash(ctx, cp)
	if err != nil {
		return nil, err
	}
	deploy := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: customerOperatorName(cp), Namespace: cp.Namespace}}
	_, err = controllerutil.CreateOrUpdate(ctx, r.Client, deploy, func() error {
		labels := customerOperatorLabels(cp)
		deploy.Labels = labels
		if deploy.CreationTimestamp.IsZero() {
			deploy.Spec.Selector = &metav1.LabelSelector{MatchLabels: labels}
		}
		replicas := int32(1)
		deploy.Spec.Replicas = &replicas
		// One operator at a time: two would both migrate data when the release changes.
		deploy.Spec.Strategy = appsv1.DeploymentStrategy{Type: appsv1.RecreateDeploymentStrategyType}
		deploy.Spec.Template.Labels = labels
		// The operator reads its geass-auth settings at start, so a change restarts it.
		deploy.Spec.Template.Annotations = map[string]string{authSettingsAnnotation: authSettings}
		deploy.Spec.Template.Spec = customerOperatorPodSpec(cp, r.OperatorImage, r.secretsAgentImage())
		if r.MetricsStore != "" {
			manager := &deploy.Spec.Template.Spec.Containers[0]
			manager.Args = append(manager.Args, "--metrics-store="+r.MetricsStore, "--metrics-tenant="+controlPlaneTenant(cp))
		}
		return controllerutil.SetControllerReference(cp, deploy, r.Scheme)
	})
	return deploy, err
}

func customerOperatorPodSpec(cp *geassv1alpha1.GeassControlPlane, image, secretsAgentImage string) corev1.PodSpec {
	no, yes := false, true
	health := func(endpoint string) corev1.ProbeHandler {
		return corev1.ProbeHandler{HTTPGet: &corev1.HTTPGetAction{Path: endpoint, Port: intstr.FromString("health")}}
	}
	return corev1.PodSpec{
		// The operator works on the customer's cluster only. It gets no credentials for the management cluster.
		AutomountServiceAccountToken: &no,
		EnableServiceLinks:           &no,
		SecurityContext: &corev1.PodSecurityContext{
			RunAsNonRoot:   &yes,
			SeccompProfile: &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault},
		},
		Containers: []corev1.Container{{
			Name:    operatorContainerName,
			Image:   image,
			Command: []string{"/manager"},
			Args: []string{
				"--outside-cluster",
				"--operator-image=" + image,
				"--secrets-agent-image=" + secretsAgentImage,
				"--leader-elect",
				"--health-probe-bind-address=:8086",
				"--dashboard-bind-address=:8085",
			},
			Env: []corev1.EnvVar{
				{Name: "KUBECONFIG", Value: customerOperatorKubeconfigDir + "/kubeconfig"},
				{Name: "GOMEMLIMIT", Value: "400MiB"},
			},
			// Where the dashboard checks and makes the organization's API keys, when the console set it up.
			EnvFrom: []corev1.EnvFromSource{{SecretRef: &corev1.SecretEnvSource{
				LocalObjectReference: corev1.LocalObjectReference{Name: CustomerAuthSecretName(cp.Name)}, Optional: &yes,
			}}},
			Ports: []corev1.ContainerPort{
				{Name: "health", ContainerPort: 8086, Protocol: corev1.ProtocolTCP},
				{Name: "dashboard", ContainerPort: 8085, Protocol: corev1.ProtocolTCP},
			},
			// Data migrations run before the operator serves its probes.
			StartupProbe:   &corev1.Probe{ProbeHandler: health("/healthz"), PeriodSeconds: 5, FailureThreshold: 144},
			LivenessProbe:  &corev1.Probe{ProbeHandler: health("/healthz"), PeriodSeconds: 20},
			ReadinessProbe: &corev1.Probe{ProbeHandler: health("/readyz"), PeriodSeconds: 10},
			Resources: corev1.ResourceRequirements{
				Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("10m"), corev1.ResourceMemory: resource.MustParse("64Mi")},
				Limits:   corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("512Mi")},
			},
			SecurityContext: &corev1.SecurityContext{
				ReadOnlyRootFilesystem:   &yes,
				AllowPrivilegeEscalation: &no,
				Capabilities:             &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}},
			},
			VolumeMounts: []corev1.VolumeMount{{Name: "kubeconfig", MountPath: customerOperatorKubeconfigDir, ReadOnly: true}},
		}},
		Volumes: []corev1.Volume{{
			Name: "kubeconfig",
			VolumeSource: corev1.VolumeSource{Secret: &corev1.SecretVolumeSource{
				SecretName: controlPlaneKubeconfigName(cp),
				Items:      []corev1.KeyToPath{{Key: "value", Path: "kubeconfig"}},
			}},
		}},
	}
}

func deploymentAvailable(deploy *appsv1.Deployment) bool {
	if deploy.Status.ObservedGeneration < deploy.Generation || deploy.Status.UpdatedReplicas < 1 {
		return false
	}
	for _, c := range deploy.Status.Conditions {
		if c.Type == appsv1.DeploymentAvailable {
			return c.Status == corev1.ConditionTrue
		}
	}
	return false
}

// controlPlaneTenant keeps the customer's metrics apart in the management server's metrics store.
func controlPlaneTenant(cp *geassv1alpha1.GeassControlPlane) string {
	return cp.Namespace + "/" + cp.Name
}

// CustomerAuthSecretName is the Secret beside a control plane that tells its customer's operator where geass-auth keeps
// the organization's API keys. The console writes it.
func CustomerAuthSecretName(controlPlane string) string { return controlPlane + "-geass-auth" }

// CustomersNamespace is where a management server keeps customers' control planes.
const CustomersNamespace = platform.CustomersNamespace

// authSettingsAnnotation is a hash of the operator's geass-auth settings on its pod template.
const authSettingsAnnotation = "geass.dev/auth-settings"

// authSettingsHash is a hash of the control plane's geass-auth settings, or "" when it has none.
func (r *GeassControlPlaneReconciler) authSettingsHash(ctx context.Context, cp *geassv1alpha1.GeassControlPlane) (string, error) {
	secret := &corev1.Secret{}
	err := r.Get(ctx, client.ObjectKey{Namespace: cp.Namespace, Name: CustomerAuthSecretName(cp.Name)}, secret)
	if apierrors.IsNotFound(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	sum := sha256.New()
	for _, key := range slices.Sorted(maps.Keys(secret.Data)) {
		sum.Write([]byte(key + "\x00"))
		sum.Write(secret.Data[key])
		sum.Write([]byte{0})
	}
	return hex.EncodeToString(sum.Sum(nil))[:16], nil
}

// controlPlaneOfAuthSecret wakes the control plane whose geass-auth settings changed.
func controlPlaneOfAuthSecret(_ context.Context, obj client.Object) []reconcile.Request {
	name, ok := strings.CutSuffix(obj.GetName(), "-geass-auth")
	if !ok || obj.GetNamespace() != CustomersNamespace {
		return nil
	}
	return []reconcile.Request{{NamespacedName: types.NamespacedName{Namespace: obj.GetNamespace(), Name: name}}}
}
