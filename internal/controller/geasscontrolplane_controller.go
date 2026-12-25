/*
Copyright 2026 Adegoke Adewoye. All rights reserved.
*/

package controller

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/intstr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	geassv1alpha1 "github.com/degoke/geass/api/v1alpha1"
	"github.com/degoke/geass/pkg/platform"
	"github.com/degoke/geass/pkg/release"
)

const (
	controlPlaneAPIPort     = 6443
	controlPlaneDataDir     = "/var/lib/rancher/k3s"
	controlPlanePKIMount    = "/pki"
	controlPlaneDefaultSize = "2Gi"

	controlPlaneReady = "Ready"

	controlPlaneReasonRunning          = "Running"
	controlPlaneReasonStarting         = "Starting"
	controlPlaneReasonDowngradeRefused = "DowngradeRefused"
	controlPlaneReasonUpgradeTooLarge  = "UpgradeTooLarge"
	controlPlaneReasonPKILost          = "PKILost"
	controlPlaneReasonFailed           = "ReconcileFailed"

	controlPlaneServerPassword = "server-password"
	controlPlaneAgentPassword  = "agent-password"
)

// GeassControlPlaneReconciler runs each customer's K3s server as a StatefulSet on the management cluster.
type GeassControlPlaneReconciler struct {
	client.Client
	Scheme *runtime.Scheme
	// Now is the clock for certificates. Nil means time.Now.
	Now func() time.Time
	// OperatorImage is the image of each customer's Geass operator. Empty runs only the K3s servers.
	OperatorImage string
	// SecretsAgentImage is the image of the secrets agent on customers' servers. Empty takes it from OperatorImage.
	SecretsAgentImage string
	// MetricsStore is the VictoriaMetrics that customers' operators send their metrics to. Empty sends none.
	MetricsStore string
	MetricsHTTP  *http.Client
	// CustomerClient connects to a customer's cluster with its admin kubeconfig. Nil connects for real.
	CustomerClient func(kubeconfig []byte) (client.Client, error)
	// DropDatastore drops a deleted control plane's database from the shared PostgreSQL. Nil connects for real.
	DropDatastore DropDatastoreFunc
	// NewS3 connects to the bucket of the datastore copies. Nil connects for real.
	NewS3 func(region, endpoint, accessKey, secretKey string) S3ObjectDeleter
	// HostNamespace is the control plane host's own namespace.
	HostNamespace string
	// StorageClass is for control planes whose spec names none. Empty means the cluster's default.
	StorageClass string
}

// +kubebuilder:rbac:groups=geass.geass.dev,resources=geasscontrolplanes,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=geass.geass.dev,resources=geasscontrolplanes/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=geass.geass.dev,resources=geasscontrolplanes/finalizers,verbs=update
// +kubebuilder:rbac:groups="",resources=secrets;services,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups="",resources=pods,verbs=delete
// +kubebuilder:rbac:groups=apps,resources=statefulsets;deployments,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=networking.k8s.io,resources=ingresses,verbs=get;list;watch;create;update;patch;delete

func (r *GeassControlPlaneReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	cp := &geassv1alpha1.GeassControlPlane{}
	if err := r.Get(ctx, req.NamespacedName, cp); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if !cp.DeletionTimestamp.IsZero() {
		result, err := r.finalizeDatastore(ctx, cp)
		if apierrors.IsConflict(err) {
			return ctrl.Result{RequeueAfter: time.Second}, nil
		}
		return result, err
	}
	if err := r.ensureDatastoreFinalizers(ctx, cp); apierrors.IsConflict(err) {
		return ctrl.Result{RequeueAfter: time.Second}, nil
	} else if err != nil {
		return ctrl.Result{}, err
	}
	result, reason, err := r.reconcile(ctx, cp)
	if apierrors.IsConflict(err) {
		return ctrl.Result{RequeueAfter: time.Second}, nil
	}
	if err != nil {
		if reason == "" {
			reason = controlPlaneReasonFailed
		}
		r.setReady(cp, metav1.ConditionFalse, reason, err.Error())
		if statusErr := r.Status().Update(ctx, cp); statusErr != nil {
			return ctrl.Result{}, errors.Join(err, statusErr)
		}
		if reason == controlPlaneReasonDowngradeRefused || reason == controlPlaneReasonUpgradeTooLarge ||
			reason == controlPlaneReasonPKILost {
			return ctrl.Result{}, nil
		}
		return ctrl.Result{}, err
	}
	if err := r.Status().Update(ctx, cp); apierrors.IsConflict(err) {
		return ctrl.Result{RequeueAfter: time.Second}, nil
	} else if err != nil {
		return ctrl.Result{}, err
	}
	return result, nil
}

func (r *GeassControlPlaneReconciler) reconcile(ctx context.Context, cp *geassv1alpha1.GeassControlPlane) (ctrl.Result, string, error) {
	log := logf.FromContext(ctx)

	if cp.Spec.Paused {
		if err := r.pause(ctx, cp); err != nil {
			return ctrl.Result{}, "", err
		}
		r.setReady(cp, metav1.ConditionFalse, platform.ControlPlaneReasonPaused, "The control plane is paused")
		return ctrl.Result{}, "", nil
	}

	pki, err := r.ensurePKI(ctx, cp)
	if err != nil {
		if errors.Is(err, errControlPlanePKILost) {
			return ctrl.Result{}, controlPlaneReasonPKILost, err
		}
		return ctrl.Result{}, "", err
	}
	svc, err := r.ensureService(ctx, cp)
	if err != nil {
		return ctrl.Result{}, "", err
	}
	port := svc.Spec.Ports[0].NodePort
	endpoint := "https://" + net.JoinHostPort(cp.Spec.Address, strconv.Itoa(int(port)))
	if cp.Spec.APIHost != "" {
		endpoint = "https://" + net.JoinHostPort(cp.Spec.APIHost, strconv.Itoa(controlPlaneSNIPort))
		if err := r.ensureSNIRoutes(ctx, cp); err != nil {
			return ctrl.Result{}, "", err
		}
	}
	if err := r.ensureTokens(ctx, cp, pki, endpoint); err != nil {
		return ctrl.Result{}, "", err
	}
	internal := "https://" + net.JoinHostPort(svc.Spec.ClusterIP, strconv.Itoa(controlPlaneAPIPort))
	renewIn, err := r.ensureKubeconfig(ctx, cp, pki, internal, endpoint)
	if err != nil {
		return ctrl.Result{}, "", err
	}

	version, reason, err := controlPlaneVersion(cp)
	if err != nil {
		return ctrl.Result{}, reason, err
	}
	if err := r.ensureEncryptionConfig(ctx, cp); err != nil {
		return ctrl.Result{}, "", err
	}
	backup, err := r.datastoreBackupFor(ctx, cp)
	if err != nil {
		return ctrl.Result{}, "", err
	}
	backupHash := ""
	if backup != nil {
		if backupHash, err = r.ensureBackupSecret(ctx, cp, backup); err != nil {
			return ctrl.Result{}, "", err
		}
	}
	setBackupsCondition(cp, backup)
	if err := r.ensureNetworkPolicy(ctx, cp, backup); err != nil {
		return ctrl.Result{}, "", err
	}
	sts, err := r.ensureStatefulSet(ctx, cp, version, svc.Spec.ClusterIP, port, backupHash)
	if err != nil {
		return ctrl.Result{}, "", err
	}
	if cp.Status.Version != version {
		log.Info("Gave K3s server its release", "version", version, "previous", cp.Status.Version)
	}

	cp.Status.Version = version
	cp.Status.Port = port
	cp.Status.Endpoint = endpoint
	cp.Status.KubeconfigSecretName = controlPlaneKubeconfigName(cp)
	cp.Status.JoinTokenSecretName = controlPlaneTokenName(cp)
	if !statefulSetRolledOut(sts) {
		if err := r.replaceStuckPod(ctx, sts); err != nil {
			return ctrl.Result{}, "", err
		}
		r.setReady(cp, metav1.ConditionFalse, controlPlaneReasonStarting, "The K3s server is starting")
		return ctrl.Result{RequeueAfter: min(renewIn, 30*time.Second)}, "", nil
	}
	if r.OperatorImage == "" {
		r.setReady(cp, metav1.ConditionTrue, controlPlaneReasonRunning, "The K3s server is ready")
		return ctrl.Result{RequeueAfter: renewIn}, "", nil
	}
	if err := r.bootstrapCustomerCluster(ctx, cp); errors.Is(err, errCustomerCRDsNotReady) {
		r.setReady(cp, metav1.ConditionFalse, controlPlaneReasonOperator, err.Error())
		return ctrl.Result{RequeueAfter: 5 * time.Second}, "", nil
	} else if err != nil {
		return ctrl.Result{}, "", err
	}
	deploy, err := r.ensureCustomerOperator(ctx, cp)
	if err != nil {
		return ctrl.Result{}, "", err
	}
	if err := r.ensureDashboardRoute(ctx, cp); err != nil {
		return ctrl.Result{}, "", err
	}
	if !deploymentAvailable(deploy) {
		r.setReady(cp, metav1.ConditionFalse, controlPlaneReasonOperator, "The Geass operator is starting")
		return ctrl.Result{RequeueAfter: min(renewIn, 15*time.Second)}, "", nil
	}
	r.setReady(cp, metav1.ConditionTrue, controlPlaneReasonRunning, "The K3s server and the Geass operator are ready")
	return ctrl.Result{RequeueAfter: renewIn}, "", nil
}

// pause stops the customer's operator and K3s server, and leaves everything else as it is. The release stays too: an
// upgrade that arrives during the pause is checked against the release that last ran.
func (r *GeassControlPlaneReconciler) pause(ctx context.Context, cp *geassv1alpha1.GeassControlPlane) error {
	none := int32(0)
	deploy := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: customerOperatorName(cp), Namespace: cp.Namespace}}
	sts := &appsv1.StatefulSet{ObjectMeta: metav1.ObjectMeta{Name: cp.Name, Namespace: cp.Namespace}}
	for obj, replicas := range map[client.Object]**int32{deploy: &deploy.Spec.Replicas, sts: &sts.Spec.Replicas} {
		if err := r.Get(ctx, client.ObjectKeyFromObject(obj), obj); apierrors.IsNotFound(err) {
			continue
		} else if err != nil {
			return err
		}
		if *replicas != nil && **replicas == 0 {
			continue
		}
		*replicas = &none
		if err := r.Update(ctx, obj); err != nil {
			return fmt.Errorf("stop %s: %w", obj.GetName(), err)
		}
		logf.FromContext(ctx).Info("Stopped workload of paused GeassControlPlane", "name", obj.GetName())
	}
	return nil
}

var errControlPlanePKILost = errors.New("the certificate authorities Secret is gone: the server keeps its old ones on its volume, " +
	"so new ones would not match. Restore the Secret, or delete the control plane and its volume")

func (r *GeassControlPlaneReconciler) ensurePKI(ctx context.Context, cp *geassv1alpha1.GeassControlPlane) (map[string]certKey, error) {
	secret := &corev1.Secret{}
	err := r.Get(ctx, client.ObjectKey{Namespace: cp.Namespace, Name: controlPlanePKIName(cp)}, secret)
	if err == nil {
		out := map[string]certKey{}
		for _, ca := range controlPlaneCAs {
			c, k := secret.Data[ca+".crt"], secret.Data[ca+".key"]
			if len(c) == 0 || len(k) == 0 {
				return nil, fmt.Errorf("the certificate authorities Secret %s has no %s", secret.Name, ca)
			}
			out[ca] = certKey{cert: c, key: k}
		}
		return out, nil
	}
	if !apierrors.IsNotFound(err) {
		return nil, err
	}
	err = r.Get(ctx, client.ObjectKey{Namespace: cp.Namespace, Name: cp.Name}, &appsv1.StatefulSet{})
	if err == nil {
		return nil, errControlPlanePKILost
	}
	if !apierrors.IsNotFound(err) {
		return nil, err
	}
	out := map[string]certKey{}
	data := map[string][]byte{}
	for _, ca := range controlPlaneCAs {
		pair, err := newControlPlaneCA(cp.Namespace+"/"+cp.Name+" "+ca, r.now())
		if err != nil {
			return nil, err
		}
		out[ca] = pair
		data[ca+".crt"], data[ca+".key"] = pair.cert, pair.key
	}
	secret = &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: controlPlanePKIName(cp), Namespace: cp.Namespace, Labels: controlPlaneLabels(cp)},
		Data:       data,
	}
	if err := controllerutil.SetControllerReference(cp, secret, r.Scheme); err != nil {
		return nil, err
	}
	return out, r.Create(ctx, secret)
}

func (r *GeassControlPlaneReconciler) ensureTokens(ctx context.Context, cp *geassv1alpha1.GeassControlPlane, pki map[string]certKey, endpoint string) error {
	secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: controlPlaneTokenName(cp), Namespace: cp.Namespace}}
	_, err := controllerutil.CreateOrUpdate(ctx, r.Client, secret, func() error {
		if secret.Data == nil {
			secret.Data = map[string][]byte{}
		}
		for _, key := range []string{controlPlaneServerPassword, controlPlaneAgentPassword} {
			if len(secret.Data[key]) == 0 {
				pw, err := randomPassword()
				if err != nil {
					return err
				}
				secret.Data[key] = []byte(pw)
			}
		}
		ca := pki["server-ca"].cert
		secret.Data["token"] = []byte(controlPlaneJoinToken(ca, string(secret.Data[controlPlaneAgentPassword])))
		secret.Data["url"] = []byte(endpoint)
		secret.Data["ca.crt"] = ca
		secret.Labels = controlPlaneLabels(cp)
		return controllerutil.SetControllerReference(cp, secret, r.Scheme)
	})
	return err
}

func (r *GeassControlPlaneReconciler) ensureService(ctx context.Context, cp *geassv1alpha1.GeassControlPlane) (*corev1.Service, error) {
	svc := &corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: cp.Name, Namespace: cp.Namespace}}
	_, err := controllerutil.CreateOrUpdate(ctx, r.Client, svc, func() error {
		// Without a port in the spec, the port Kubernetes picked is kept.
		nodePort := cp.Spec.Port
		if nodePort == 0 && len(svc.Spec.Ports) > 0 {
			nodePort = svc.Spec.Ports[0].NodePort
		}
		svc.Labels = controlPlaneLabels(cp)
		svc.Spec.Type = corev1.ServiceTypeNodePort
		if cp.Spec.APIHost != "" {
			svc.Spec.Type, nodePort = corev1.ServiceTypeClusterIP, 0
		}
		svc.Spec.Selector = controlPlaneLabels(cp)
		svc.Spec.Ports = []corev1.ServicePort{{
			Name:       "https",
			Protocol:   corev1.ProtocolTCP,
			Port:       controlPlaneAPIPort,
			TargetPort: intstr.FromInt32(controlPlaneAPIPort),
			NodePort:   nodePort,
		}}
		return controllerutil.SetControllerReference(cp, svc, r.Scheme)
	})
	if err != nil {
		return nil, fmt.Errorf("serve the control plane on a node port: %w", err)
	}
	if cp.Spec.APIHost != "" {
		if svc.Spec.ClusterIP == "" {
			return nil, errors.New("the control plane's Service has no cluster IP yet")
		}
		return svc, nil
	}
	if svc.Spec.ClusterIP == "" || len(svc.Spec.Ports) == 0 || svc.Spec.Ports[0].NodePort == 0 {
		return nil, errors.New("the control plane's Service has no cluster IP or node port yet")
	}
	return svc, nil
}

// ensureKubeconfig keeps an admin kubeconfig for both addresses, and returns how long until its certificate is renewed.
func (r *GeassControlPlaneReconciler) ensureKubeconfig(ctx context.Context, cp *geassv1alpha1.GeassControlPlane, pki map[string]certKey, internal, external string) (time.Duration, error) {
	secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: controlPlaneKubeconfigName(cp), Namespace: cp.Namespace}}
	var notAfter time.Time
	_, err := controllerutil.CreateOrUpdate(ctx, r.Client, secret, func() error {
		if secret.Data == nil {
			secret.Data = map[string][]byte{}
		}
		client := certKey{cert: secret.Data["admin.crt"], key: secret.Data["admin.key"]}
		if controlPlaneClientNeedsRenewal(client.cert, pki["client-ca"].cert, r.now()) {
			var err error
			client, err = newControlPlaneClient(pki["client-ca"], "system:admin", []string{"system:masters"}, r.now())
			if err != nil {
				return err
			}
		}
		for key, server := range map[string]string{"value": internal, "external": external} {
			kubeconfig, err := controlPlaneKubeconfig(server, pki["server-ca"].cert, client)
			if err != nil {
				return err
			}
			secret.Data[key] = kubeconfig
		}
		secret.Data["admin.crt"], secret.Data["admin.key"] = client.cert, client.key
		cert, err := parseCert(client.cert)
		if err != nil {
			return err
		}
		notAfter = cert.NotAfter
		secret.Labels = controlPlaneLabels(cp)
		return controllerutil.SetControllerReference(cp, secret, r.Scheme)
	})
	if err != nil {
		return 0, err
	}
	return max(time.Minute, notAfter.Add(-controlPlaneClientRenewBefore).Sub(r.now())), nil
}

// controlPlaneVersion is the release to run: the spec's, unless that is a downgrade or skips a minor version.
func controlPlaneVersion(cp *geassv1alpha1.GeassControlPlane) (string, string, error) {
	desired, current := cp.Spec.Version, cp.Status.Version
	if current == "" || desired == current {
		return desired, "", nil
	}
	order, err := release.CompareK3s(desired, current)
	if err != nil {
		return "", "", err
	}
	if order < 0 {
		return "", controlPlaneReasonDowngradeRefused,
			fmt.Errorf("version %s is older than the running %s: K3s cannot be downgraded", desired, current)
	}
	from, err := release.K3sMinor(current)
	if err != nil {
		return "", "", err
	}
	to, err := release.K3sMinor(desired)
	if err != nil {
		return "", "", err
	}
	if to > from+1 {
		return "", controlPlaneReasonUpgradeTooLarge,
			fmt.Errorf("version %s skips a minor version from the running %s: upgrade one minor version at a time", desired, current)
	}
	return desired, "", nil
}

func (r *GeassControlPlaneReconciler) ensureStatefulSet(ctx context.Context, cp *geassv1alpha1.GeassControlPlane, version, clusterIP string,
	port int32, backupHash string) (*appsv1.StatefulSet, error) {
	sts := &appsv1.StatefulSet{ObjectMeta: metav1.ObjectMeta{Name: cp.Name, Namespace: cp.Namespace}}
	_, err := controllerutil.CreateOrUpdate(ctx, r.Client, sts, func() error {
		labels := controlPlaneLabels(cp)
		sts.Labels = labels
		if sts.CreationTimestamp.IsZero() {
			size := resource.MustParse(controlPlaneDefaultSize)
			if cp.Spec.Storage.Size != nil {
				size = *cp.Spec.Storage.Size
			}
			class := cp.Spec.Storage.StorageClassName
			if class == nil && r.StorageClass != "" {
				class = &r.StorageClass
			}
			sts.Spec.Selector = &metav1.LabelSelector{MatchLabels: labels}
			sts.Spec.ServiceName = cp.Name
			sts.Spec.VolumeClaimTemplates = []corev1.PersistentVolumeClaim{{
				ObjectMeta: metav1.ObjectMeta{Name: "data", Labels: labels},
				Spec: corev1.PersistentVolumeClaimSpec{
					AccessModes:      []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce},
					StorageClassName: class,
					Resources:        corev1.VolumeResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceStorage: size}},
				},
			}}
			sts.Spec.PersistentVolumeClaimRetentionPolicy = &appsv1.StatefulSetPersistentVolumeClaimRetentionPolicy{
				WhenDeleted: appsv1.DeletePersistentVolumeClaimRetentionPolicyType,
				WhenScaled:  appsv1.RetainPersistentVolumeClaimRetentionPolicyType,
			}
		}
		replicas := int32(1)
		sts.Spec.Replicas = &replicas
		sts.Spec.Template.Labels = labels
		sts.Spec.Template.Spec = controlPlanePodSpec(cp, version, clusterIP, port)
		sts.Spec.Template.Annotations = nil
		if backupHash != "" {
			withDatastoreBackup(&sts.Spec.Template.Spec, cp)
			sts.Spec.Template.Annotations = map[string]string{datastoreBackupAnnotation: backupHash}
		}
		return controllerutil.SetControllerReference(cp, sts, r.Scheme)
	})
	return sts, err
}

func controlPlanePodSpec(cp *geassv1alpha1.GeassControlPlane, version, clusterIP string, port int32) corev1.PodSpec {
	image := "rancher/k3s:" + strings.Replace(version, "+", "-", 1)
	sans := append([]string{cp.Spec.Address, clusterIP,
		cp.Name + "." + cp.Namespace + ".svc", cp.Name + "." + cp.Namespace + ".svc.cluster.local"}, cp.Spec.Hostnames...)
	args := make([]string, 0, 10+len(sans))
	advertise, advertisePort := cp.Spec.Address, int(port)
	if cp.Spec.APIHost != "" {
		advertise, advertisePort = controlPlaneRelayAddress, controlPlaneAPIPort
		sans = append(sans, cp.Spec.APIHost, controlPlaneRelayAddress)
	}
	args = append(args, "server", "--disable-agent",
		"--advertise-address="+advertise,
		"--advertise-port="+strconv.Itoa(advertisePort),
		// The server reaches webhooks and pods on the customer's servers through the agents' tunnels.
		"--egress-selector-mode=cluster",
		"--disable=metrics-server",
		"--kube-apiserver-arg=watch-cache=false",
		"--kube-apiserver-arg=profiling=false",
		"--kube-controller-manager-arg=profiling=false",
		"--kube-scheduler-arg=profiling=false",
	)
	if cp.Spec.ServerNetwork == geassv1alpha1.ServerNetworkWireGuard {
		// Each server advertises its public address, and the network agent finds a better one where there is one.
		// Kubelets are then found by name. K3s would use the public address, which servers behind one router share, and logs,
		// terminals, and metrics would come from the wrong server.
		args = append(args, "--flannel-backend="+platform.WireGuardBackend, "--flannel-external-ip",
			"--kube-apiserver-arg=kubelet-preferred-address-types=Hostname,InternalIP,ExternalIP")
	}
	for _, san := range sans {
		args = append(args, "--tls-san="+san)
	}
	tokenRef := func(key string) *corev1.EnvVarSource {
		return &corev1.EnvVarSource{SecretKeyRef: &corev1.SecretKeySelector{
			LocalObjectReference: corev1.LocalObjectReference{Name: controlPlaneTokenName(cp)}, Key: key}}
	}
	env := []corev1.EnvVar{
		{Name: "K3S_TOKEN", ValueFrom: tokenRef(controlPlaneServerPassword)},
		{Name: "K3S_AGENT_TOKEN", ValueFrom: tokenRef(controlPlaneAgentPassword)},
		{Name: "GOGC", Value: "50"},
	}
	resources := platform.ControlPlaneResources(cp.Spec.Resources)
	env = append(env, goMemoryLimit(resources)...)
	if ds := cp.Spec.Datastore; ds != nil {
		ref := ds.EndpointSecretRef
		env = append(env, corev1.EnvVar{Name: "K3S_DATASTORE_ENDPOINT", ValueFrom: &corev1.EnvVarSource{SecretKeyRef: &ref}})
	}
	tls := controlPlaneDataDir + "/server/tls"
	var copyCAs strings.Builder
	// K3s makes the folder of its database only for its default datastore path.
	copyCAs.WriteString("set -e; mkdir -p " + tls + " " + path.Dir(controlPlaneStateDB) + "; ")
	for _, ca := range controlPlaneCAs {
		for _, ext := range []string{".crt", ".key"} {
			fmt.Fprintf(&copyCAs, "[ -s %[1]s/%[2]s ] || cp %[3]s/%[2]s %[1]s/%[2]s; ", tls, ca+ext, controlPlanePKIMount)
		}
	}
	data := corev1.VolumeMount{Name: "data", MountPath: controlPlaneDataDir}
	spec := corev1.PodSpec{
		// The pod talks to its own API server over loopback only.
		AutomountServiceAccountToken: new(bool),
		EnableServiceLinks:           new(bool),
		InitContainers: []corev1.Container{{
			Name:         "pki",
			Image:        image,
			Command:      []string{"sh", "-c", copyCAs.String()},
			VolumeMounts: []corev1.VolumeMount{data, {Name: "pki", MountPath: controlPlanePKIMount, ReadOnly: true}},
		}},
		Containers: []corev1.Container{{
			Name:         "k3s",
			Image:        image,
			Args:         args,
			Env:          env,
			Ports:        []corev1.ContainerPort{{Name: "https", ContainerPort: controlPlaneAPIPort, Protocol: corev1.ProtocolTCP}},
			Resources:    resources,
			VolumeMounts: []corev1.VolumeMount{data},
			ReadinessProbe: &corev1.Probe{
				ProbeHandler:     corev1.ProbeHandler{Exec: &corev1.ExecAction{Command: []string{"kubectl", "get", "--raw=/readyz"}}},
				PeriodSeconds:    20,
				TimeoutSeconds:   10,
				FailureThreshold: 3,
			},
		}},
		Volumes: []corev1.Volume{{
			Name:         "pki",
			VolumeSource: corev1.VolumeSource{Secret: &corev1.SecretVolumeSource{SecretName: controlPlanePKIName(cp)}},
		}},
	}
	if cp.Spec.APIHost != "" {
		// The server dials the address it advertises, so the pod holds it too.
		spec.InitContainers = append(spec.InitContainers, corev1.Container{
			Name:    "relay-address",
			Image:   image,
			Command: []string{"sh", "-c", "ip addr replace " + controlPlaneRelayAddress + "/32 dev lo"},
			SecurityContext: &corev1.SecurityContext{
				Capabilities: &corev1.Capabilities{Add: []corev1.Capability{"NET_ADMIN"}},
			},
		})
	}
	withEncryptionConfig(&spec, cp)
	return spec
}

func statefulSetRolledOut(sts *appsv1.StatefulSet) bool {
	return sts.Status.ObservedGeneration >= sts.Generation &&
		sts.Status.ReadyReplicas == 1 &&
		sts.Status.UpdatedReplicas == 1 &&
		sts.Status.CurrentRevision == sts.Status.UpdateRevision
}

// replaceStuckPod deletes a server pod that is not ready and runs an old template. A StatefulSet waits for its pod to be
// ready before it replaces it, so a broken server would never get the fix.
func (r *GeassControlPlaneReconciler) replaceStuckPod(ctx context.Context, sts *appsv1.StatefulSet) error {
	st := sts.Status
	if st.ObservedGeneration < sts.Generation || st.UpdateRevision == "" || st.CurrentRevision == st.UpdateRevision ||
		st.ReadyReplicas > 0 || st.CurrentReplicas != 1 || st.UpdatedReplicas != 0 {
		return nil
	}
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: sts.Name + "-0", Namespace: sts.Namespace}}
	if err := r.Delete(ctx, pod); err != nil {
		return client.IgnoreNotFound(err)
	}
	logf.FromContext(ctx).Info("Deleted Pod that was not ready on an old template", "pod", pod.Name, "revision", st.UpdateRevision)
	return nil
}

func (r *GeassControlPlaneReconciler) setReady(cp *geassv1alpha1.GeassControlPlane, status metav1.ConditionStatus, reason, message string) {
	cp.Status.ObservedGeneration = cp.Generation
	// A pause and its end each start a new time, so that the condition says since when.
	last := meta.FindStatusCondition(cp.Status.Conditions, controlPlaneReady)
	if last != nil && (last.Reason == platform.ControlPlaneReasonPaused) != (reason == platform.ControlPlaneReasonPaused) {
		meta.RemoveStatusCondition(&cp.Status.Conditions, controlPlaneReady)
	}
	meta.SetStatusCondition(&cp.Status.Conditions, metav1.Condition{
		Type:               controlPlaneReady,
		Status:             status,
		Reason:             reason,
		Message:            message,
		ObservedGeneration: cp.Generation,
	})
}

func (r *GeassControlPlaneReconciler) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

func controlPlaneLabels(cp *geassv1alpha1.GeassControlPlane) map[string]string {
	return map[string]string{
		"app.kubernetes.io/name":       "k3s-control-plane",
		"app.kubernetes.io/instance":   cp.Name,
		"app.kubernetes.io/managed-by": "geass",
	}
}

func controlPlanePKIName(cp *geassv1alpha1.GeassControlPlane) string { return cp.Name + "-pki" }

func controlPlaneTokenName(cp *geassv1alpha1.GeassControlPlane) string { return cp.Name + "-token" }

func controlPlaneKubeconfigName(cp *geassv1alpha1.GeassControlPlane) string {
	return cp.Name + "-kubeconfig"
}

// SetupWithManager sets up the controller with the Manager.
func (r *GeassControlPlaneReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&geassv1alpha1.GeassControlPlane{}).
		Owns(&appsv1.StatefulSet{}).
		Owns(&appsv1.Deployment{}).
		Owns(&corev1.Service{}).
		Owns(&corev1.Secret{}).
		Owns(&networkingv1.NetworkPolicy{}).
		Watches(&corev1.Secret{}, handler.EnqueueRequestsFromMapFunc(controlPlaneOfAuthSecret)).
		Named("geasscontrolplane").
		Complete(r)
}
