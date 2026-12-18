package controller

import (
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/tools/clientcmd"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/envtest"

	geassv1alpha1 "github.com/degoke/geass/api/v1alpha1"
)

const (
	testControlPlaneClusterIP = "10.43.0.10"
	testFreeNodePort          = 31234
)

func testControlPlane() *geassv1alpha1.GeassControlPlane {
	return &geassv1alpha1.GeassControlPlane{
		ObjectMeta: metav1.ObjectMeta{Name: "cp", Namespace: "customer-1", Generation: 1},
		Spec: geassv1alpha1.GeassControlPlaneSpec{
			Version: "v1.36.5+k3s1",
			Address: "203.0.113.7",
			Port:    30101,
		},
	}
}

func controlPlaneReconciler(t *testing.T, objs ...client.Object) *GeassControlPlaneReconciler {
	t.Helper()
	scheme := runtime.NewScheme()
	require.NoError(t, clientgoscheme.AddToScheme(scheme))
	require.NoError(t, geassv1alpha1.AddToScheme(scheme))
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).
		WithStatusSubresource(&geassv1alpha1.GeassControlPlane{}).
		WithInterceptorFuncs(interceptor.Funcs{Create: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
			if svc, ok := obj.(*corev1.Service); ok && svc.Spec.ClusterIP == "" {
				svc.Spec.ClusterIP = testControlPlaneClusterIP
				for i := range svc.Spec.Ports {
					if svc.Spec.Type == corev1.ServiceTypeNodePort && svc.Spec.Ports[i].NodePort == 0 {
						svc.Spec.Ports[i].NodePort = testFreeNodePort
					}
				}
			}
			return c.Create(ctx, obj, opts...)
		}}).Build()
	return &GeassControlPlaneReconciler{Client: c, Scheme: scheme}
}

func reconcileControlPlane(t *testing.T, r *GeassControlPlaneReconciler, cp *geassv1alpha1.GeassControlPlane) *geassv1alpha1.GeassControlPlane {
	t.Helper()
	_, err := r.Reconcile(context.Background(), reconcileRequest(cp))
	require.NoError(t, err)
	out := &geassv1alpha1.GeassControlPlane{}
	require.NoError(t, r.Get(context.Background(), client.ObjectKeyFromObject(cp), out))
	return out
}

func controlPlaneSecret(t *testing.T, r *GeassControlPlaneReconciler, name string) *corev1.Secret {
	t.Helper()
	s := &corev1.Secret{}
	require.NoError(t, r.Get(context.Background(), client.ObjectKey{Namespace: "customer-1", Name: name}, s))
	return s
}

func controlPlaneStatefulSet(t *testing.T, r *GeassControlPlaneReconciler) *appsv1.StatefulSet {
	t.Helper()
	sts := &appsv1.StatefulSet{}
	require.NoError(t, r.Get(context.Background(), client.ObjectKey{Namespace: "customer-1", Name: "cp"}, sts))
	return sts
}

func TestAControlPlaneGetsItsCAsTokenServiceKubeconfigAndServer(t *testing.T) {
	r := controlPlaneReconciler(t, testControlPlane())
	cp := reconcileControlPlane(t, r, testControlPlane())

	pki := controlPlaneSecret(t, r, "cp-pki")
	for _, ca := range []string{"server-ca", "client-ca", "request-header-ca"} {
		cert, err := parseCert(pki.Data[ca+".crt"])
		require.NoError(t, err, ca)
		require.True(t, cert.IsCA, ca)
		require.NotEmpty(t, pki.Data[ca+".key"], ca)
	}

	token := controlPlaneSecret(t, r, "cp-token")
	sum := sha256.Sum256(pki.Data["server-ca.crt"])
	require.Equal(t, "K10"+hex.EncodeToString(sum[:])+"::node:"+string(token.Data["agent-password"]), string(token.Data["token"]))
	require.Equal(t, "https://203.0.113.7:30101", string(token.Data["url"]))
	require.NotEqual(t, token.Data["server-password"], token.Data["agent-password"])

	svc := &corev1.Service{}
	require.NoError(t, r.Get(context.Background(), client.ObjectKey{Namespace: "customer-1", Name: "cp"}, svc))
	require.Equal(t, corev1.ServiceTypeNodePort, svc.Spec.Type)
	require.Equal(t, int32(30101), svc.Spec.Ports[0].NodePort)
	require.Equal(t, int32(6443), svc.Spec.Ports[0].Port)

	kubeconfig := controlPlaneSecret(t, r, "cp-kubeconfig")
	for key, server := range map[string]string{"value": "https://10.43.0.10:6443", "external": "https://203.0.113.7:30101"} {
		cfg, err := clientcmd.Load(kubeconfig.Data[key])
		require.NoError(t, err, key)
		cluster := cfg.Clusters[cfg.Contexts[cfg.CurrentContext].Cluster]
		require.Equal(t, server, cluster.Server, key)
		require.Equal(t, pki.Data["server-ca.crt"], cluster.CertificateAuthorityData, key)
	}
	admin, err := parseCert(kubeconfig.Data["admin.crt"])
	require.NoError(t, err)
	clientCA, err := parseCert(pki.Data["client-ca.crt"])
	require.NoError(t, err)
	require.NoError(t, admin.CheckSignatureFrom(clientCA))
	require.Equal(t, []string{"system:masters"}, admin.Subject.Organization)
	require.Equal(t, []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}, admin.ExtKeyUsage)

	sts := controlPlaneStatefulSet(t, r)
	k3s := sts.Spec.Template.Spec.Containers[0]
	require.Equal(t, "rancher/k3s:v1.36.5-k3s1", k3s.Image)
	for _, arg := range []string{"server", "--disable-agent", "--advertise-address=203.0.113.7", "--advertise-port=30101",
		"--egress-selector-mode=cluster", "--tls-san=203.0.113.7", "--tls-san=10.43.0.10", "--tls-san=cp.customer-1.svc"} {
		require.Contains(t, k3s.Args, arg)
	}
	require.Equal(t, "agent-password", envVar(t, k3s, "K3S_AGENT_TOKEN").ValueFrom.SecretKeyRef.Key)
	require.Equal(t, "server-password", envVar(t, k3s, "K3S_TOKEN").ValueFrom.SecretKeyRef.Key)
	initScript := sts.Spec.Template.Spec.InitContainers[0].Command[2]
	require.Contains(t, initScript, "[ -s /var/lib/rancher/k3s/server/tls/server-ca.crt ] || cp /pki/server-ca.crt")
	require.Equal(t, appsv1.DeletePersistentVolumeClaimRetentionPolicyType, sts.Spec.PersistentVolumeClaimRetentionPolicy.WhenDeleted)
	require.Equal(t, "2Gi", sts.Spec.VolumeClaimTemplates[0].Spec.Resources.Requests.Storage().String())
	require.False(t, *sts.Spec.Template.Spec.AutomountServiceAccountToken)

	require.Equal(t, "v1.36.5+k3s1", cp.Status.Version)
	require.Equal(t, "https://203.0.113.7:30101", cp.Status.Endpoint)
	require.Equal(t, "cp-kubeconfig", cp.Status.KubeconfigSecretName)
	require.Equal(t, "cp-token", cp.Status.JoinTokenSecretName)
	ready := meta.FindStatusCondition(cp.Status.Conditions, "Ready")
	require.Equal(t, metav1.ConditionFalse, ready.Status)
	require.Equal(t, "Starting", ready.Reason)
}

func envVar(t *testing.T, c corev1.Container, name string) corev1.EnvVar {
	t.Helper()
	for _, e := range c.Env {
		if e.Name == name {
			return e
		}
	}
	t.Fatalf("no env var %s", name)
	return corev1.EnvVar{}
}

func TestAControlPlaneKeepsItsCAsPasswordsAndAdminCertificateAcrossReconciles(t *testing.T) {
	r := controlPlaneReconciler(t, testControlPlane())
	reconcileControlPlane(t, r, testControlPlane())
	pki := controlPlaneSecret(t, r, "cp-pki").Data
	token := controlPlaneSecret(t, r, "cp-token").Data
	admin := controlPlaneSecret(t, r, "cp-kubeconfig").Data["admin.crt"]

	reconcileControlPlane(t, r, testControlPlane())

	require.Equal(t, pki, controlPlaneSecret(t, r, "cp-pki").Data)
	require.Equal(t, token, controlPlaneSecret(t, r, "cp-token").Data)
	require.Equal(t, admin, controlPlaneSecret(t, r, "cp-kubeconfig").Data["admin.crt"])
}

func TestAControlPlaneIsReadyWhenItsServerHasRolledOut(t *testing.T) {
	r := controlPlaneReconciler(t, testControlPlane())
	reconcileControlPlane(t, r, testControlPlane())
	sts := controlPlaneStatefulSet(t, r)
	sts.Status = appsv1.StatefulSetStatus{ObservedGeneration: sts.Generation, Replicas: 1, ReadyReplicas: 1,
		UpdatedReplicas: 1, CurrentRevision: "r1", UpdateRevision: "r1"}
	require.NoError(t, r.Status().Update(context.Background(), sts))

	cp := reconcileControlPlane(t, r, testControlPlane())

	ready := meta.FindStatusCondition(cp.Status.Conditions, "Ready")
	require.Equal(t, metav1.ConditionTrue, ready.Status)
	require.Equal(t, "Running", ready.Reason)
}

func TestAControlPlaneUpgradesOneMinorVersionAndRefusesADowngradeOrASkip(t *testing.T) {
	for _, tc := range []struct {
		name, to, image, reason string
	}{
		{"one minor up", "v1.36.5+k3s1", "rancher/k3s:v1.36.5-k3s1", ""},
		{"patch down", "v1.35.1+k3s1", "rancher/k3s:v1.35.9-k3s1", "DowngradeRefused"},
		{"two minors up", "v1.37.1+k3s1", "rancher/k3s:v1.35.9-k3s1", "UpgradeTooLarge"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			old := testControlPlane()
			old.Spec.Version = "v1.35.9+k3s1"
			r := controlPlaneReconciler(t, old)
			cp := reconcileControlPlane(t, r, old)

			cp.Spec.Version = tc.to
			require.NoError(t, r.Update(context.Background(), cp))
			cp = reconcileControlPlane(t, r, cp)

			require.Equal(t, tc.image, controlPlaneStatefulSet(t, r).Spec.Template.Spec.Containers[0].Image)
			if tc.reason != "" {
				ready := meta.FindStatusCondition(cp.Status.Conditions, "Ready")
				require.Equal(t, tc.reason, ready.Reason)
				require.Equal(t, "v1.35.9+k3s1", cp.Status.Version)
				return
			}
			require.Equal(t, tc.to, cp.Status.Version)
		})
	}
}

func TestAControlPlaneDoesNotMakeNewCAsWhenItsServerAlreadyRan(t *testing.T) {
	r := controlPlaneReconciler(t, testControlPlane())
	reconcileControlPlane(t, r, testControlPlane())
	require.NoError(t, r.Delete(context.Background(), controlPlaneSecret(t, r, "cp-pki")))

	cp := reconcileControlPlane(t, r, testControlPlane())

	err := r.Get(context.Background(), client.ObjectKey{Namespace: "customer-1", Name: "cp-pki"}, &corev1.Secret{})
	require.True(t, apierrors.IsNotFound(err), "new CAs would not match the ones on the server's volume")
	require.Equal(t, "PKILost", meta.FindStatusCondition(cp.Status.Conditions, "Ready").Reason)
}

func TestAControlPlaneReadsAnExternalDatastoreFromItsSecret(t *testing.T) {
	cp := testControlPlane()
	cp.Spec.Datastore = &geassv1alpha1.GeassControlPlaneDatastore{EndpointSecretRef: corev1.SecretKeySelector{
		LocalObjectReference: corev1.LocalObjectReference{Name: "pg"}, Key: "endpoint"}}
	r := controlPlaneReconciler(t, cp)
	reconcileControlPlane(t, r, cp)

	ref := envVar(t, controlPlaneStatefulSet(t, r).Spec.Template.Spec.Containers[0], "K3S_DATASTORE_ENDPOINT").ValueFrom.SecretKeyRef
	require.Equal(t, "pg", ref.Name)
	require.Equal(t, "endpoint", ref.Key)
}

func TestAControlPlaneRenewsItsAdminCertificateBeforeItExpires(t *testing.T) {
	r := controlPlaneReconciler(t, testControlPlane())
	reconcileControlPlane(t, r, testControlPlane())
	before := controlPlaneSecret(t, r, "cp-kubeconfig").Data["admin.crt"]

	r.Now = func() time.Time { return time.Now().Add(340 * 24 * time.Hour) }
	reconcileControlPlane(t, r, testControlPlane())

	after := controlPlaneSecret(t, r, "cp-kubeconfig").Data["admin.crt"]
	require.NotEqual(t, before, after)
	cert, err := parseCert(after)
	require.NoError(t, err)
	require.True(t, cert.NotAfter.After(time.Now().Add(700*24*time.Hour)))
}

// TestTheControlPlaneCRDRejectsABadAddressAndADatastoreChange needs the envtest binaries (make test sets
// KUBEBUILDER_ASSETS); without them it is skipped, not passed.
func TestTheControlPlaneCRDRejectsABadAddressHostOrDatastoreChange(t *testing.T) {
	if os.Getenv("KUBEBUILDER_ASSETS") == "" {
		t.Skip("needs the envtest binaries: run it with make test, or set KUBEBUILDER_ASSETS")
	}
	env := &envtest.Environment{CRDDirectoryPaths: []string{filepath.Join("..", "..", "config", "crd", "bases")}, ErrorIfCRDPathMissing: true}
	cfg, err := env.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = env.Stop() })
	scheme := runtime.NewScheme()
	require.NoError(t, clientgoscheme.AddToScheme(scheme))
	require.NoError(t, geassv1alpha1.AddToScheme(scheme))
	c, err := client.New(cfg, client.Options{Scheme: scheme})
	require.NoError(t, err)
	ctx := context.Background()
	require.NoError(t, c.Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "customer-1"}}))

	bad := testControlPlane()
	bad.Spec.Address = "cp.example.com"
	err = c.Create(ctx, bad)
	require.Error(t, err)
	require.Contains(t, err.Error(), "address must be an IP address")

	cp := testControlPlane()
	cp.Generation = 0
	require.NoError(t, c.Create(ctx, cp))
	cp.Spec.Datastore = &geassv1alpha1.GeassControlPlaneDatastore{EndpointSecretRef: corev1.SecretKeySelector{
		LocalObjectReference: corev1.LocalObjectReference{Name: "pg"}, Key: "endpoint"}}
	err = c.Update(ctx, cp)
	require.Error(t, err)
	require.True(t, strings.Contains(err.Error(), "datastore cannot be changed"), err.Error())

	noPort := testControlPlane()
	noPort.Name, noPort.Generation, noPort.Spec.Port = "no-port", 0, 0
	require.NoError(t, c.Create(ctx, noPort))
	badHost := testControlPlane()
	badHost.Name, badHost.Generation = "bad-host", 0
	badHost.Spec.Dashboard = &geassv1alpha1.GeassControlPlaneDashboard{Host: "https://acme.example.com"}
	require.Error(t, c.Create(ctx, badHost))
}

const testOperatorImage = "ghcr.io/degoke/geass:v0.2.0"

// customerCluster is a fake of a customer's K3s server. A server-side apply is only recorded.
type customerCluster struct {
	client.WithWatch
	applied        []string
	appliedObjects map[string]map[string]any
}

func newCustomerCluster(t *testing.T, scheme *runtime.Scheme, create func(client.Object) error, objs ...client.Object) *customerCluster {
	t.Helper()
	cc := &customerCluster{}
	cc.WithWatch = fake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).WithInterceptorFuncs(interceptor.Funcs{
		Apply: func(ctx context.Context, c client.WithWatch, obj runtime.ApplyConfiguration, opts ...client.ApplyOption) error {
			named, ok := obj.(interface{ GetName() string })
			require.True(t, ok)
			cc.applied = append(cc.applied, named.GetName())
			raw, err := json.Marshal(obj)
			require.NoError(t, err)
			fields := map[string]any{}
			require.NoError(t, json.Unmarshal(raw, &fields))
			if cc.appliedObjects == nil {
				cc.appliedObjects = map[string]map[string]any{}
			}
			cc.appliedObjects[named.GetName()] = fields
			return nil
		},
		Create: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
			if create != nil {
				if err := create(obj); err != nil {
					return err
				}
			}
			return c.Create(ctx, obj, opts...)
		},
	}).Build()
	return cc
}

func withCustomerCluster(r *GeassControlPlaneReconciler, cc *customerCluster) *GeassControlPlaneReconciler {
	r.OperatorImage = testOperatorImage
	r.CustomerClient = func(kubeconfig []byte) (client.Client, error) {
		cfg, err := clientcmd.Load(kubeconfig)
		if err != nil {
			return nil, err
		}
		if server := cfg.Clusters[cfg.Contexts[cfg.CurrentContext].Cluster].Server; server != "https://10.43.0.10:6443" {
			return nil, fmt.Errorf("connected to %s, not the service IP", server)
		}
		return cc, nil
	}
	return r
}

func rollOutControlPlane(t *testing.T, r *GeassControlPlaneReconciler) {
	t.Helper()
	sts := controlPlaneStatefulSet(t, r)
	sts.Status = appsv1.StatefulSetStatus{ObservedGeneration: sts.Generation, Replicas: 1, ReadyReplicas: 1,
		UpdatedReplicas: 1, CurrentRevision: "r1", UpdateRevision: "r1"}
	require.NoError(t, r.Status().Update(context.Background(), sts))
}

func customerOperator(t *testing.T, r *GeassControlPlaneReconciler) *appsv1.Deployment {
	t.Helper()
	deploy := &appsv1.Deployment{}
	require.NoError(t, r.Get(context.Background(), client.ObjectKey{Namespace: "customer-1", Name: "cp-geass"}, deploy))
	return deploy
}

func TestAReadyControlPlaneGetsGeassInstalledAndItsOwnOperator(t *testing.T) {
	r := controlPlaneReconciler(t, testControlPlane())
	cc := newCustomerCluster(t, r.Scheme, nil)
	withCustomerCluster(r, cc)
	reconcileControlPlane(t, r, testControlPlane())
	require.Empty(t, cc.applied, "nothing is installed before the K3s server is ready")

	rollOutControlPlane(t, r)
	cp := reconcileControlPlane(t, r, testControlPlane())

	require.Contains(t, cc.applied, "geassclusters.geass.geass.dev")
	require.Contains(t, cc.applied, "geassapps.geass.geass.dev")
	require.NotContains(t, cc.applied, "geasscontrolplanes.geass.geass.dev")
	for _, name := range cc.applied {
		require.True(t, strings.HasSuffix(name, ".geass.geass.dev"), "only Geass's own CRDs: %s", name)
	}
	token := &corev1.Secret{}
	require.NoError(t, cc.Get(context.Background(), client.ObjectKey{Namespace: "geass-system", Name: "geass-token"}, token))
	require.Equal(t, controlPlaneSecret(t, r, "cp-token").Data["token"], token.Data["token"])
	cluster := &geassv1alpha1.GeassCluster{}
	require.NoError(t, cc.Get(context.Background(), client.ObjectKey{Namespace: "geass-system", Name: "default"}, cluster))
	require.Equal(t, "https://203.0.113.7:30101", cluster.Spec.ServerURL)
	require.Equal(t, "geass-token", cluster.Spec.TokenSecretRef.Name)
	require.Equal(t, "off", cluster.Annotations["geass.dev/mesh-overlay-check"])
	require.False(t, *cluster.Spec.Addons.Monitoring.Enabled)

	deploy := customerOperator(t, r)
	pod := deploy.Spec.Template.Spec
	require.False(t, *pod.AutomountServiceAccountToken, "a customer's operator gets no credentials for the management cluster")
	manager := pod.Containers[0]
	require.Equal(t, testOperatorImage, manager.Image)
	require.Contains(t, manager.Args, "--outside-cluster")
	require.Contains(t, manager.Args, "--operator-image="+testOperatorImage)
	require.Equal(t, "cp-kubeconfig", pod.Volumes[0].Secret.SecretName)
	require.Equal(t, "value", pod.Volumes[0].Secret.Items[0].Key)
	require.Equal(t, appsv1.RecreateDeploymentStrategyType, deploy.Spec.Strategy.Type)
	require.Equal(t, testOperatorImage, cp.Status.OperatorImage)
	require.Equal(t, "OperatorStarting", meta.FindStatusCondition(cp.Status.Conditions, "Ready").Reason)

	deploy.Status = appsv1.DeploymentStatus{ObservedGeneration: deploy.Generation, UpdatedReplicas: 1,
		Conditions: []appsv1.DeploymentCondition{{Type: appsv1.DeploymentAvailable, Status: corev1.ConditionTrue}}}
	require.NoError(t, r.Status().Update(context.Background(), deploy))
	cp = reconcileControlPlane(t, r, testControlPlane())
	ready := meta.FindStatusCondition(cp.Status.Conditions, "Ready")
	require.Equal(t, metav1.ConditionTrue, ready.Status)
	require.Equal(t, "Running", ready.Reason)
}

func TestTheGeassCRDsAreAppliedAgainOnlyWhenTheOperatorsReleaseChanges(t *testing.T) {
	r := controlPlaneReconciler(t, testControlPlane())
	cc := newCustomerCluster(t, r.Scheme, nil)
	withCustomerCluster(r, cc)
	reconcileControlPlane(t, r, testControlPlane())
	rollOutControlPlane(t, r)
	reconcileControlPlane(t, r, testControlPlane())
	first := len(cc.applied)

	reconcileControlPlane(t, r, testControlPlane())
	require.Len(t, cc.applied, first, "the same release")

	r.OperatorImage = "ghcr.io/degoke/geass:v0.3.0"
	cp := reconcileControlPlane(t, r, testControlPlane())
	require.Len(t, cc.applied, 2*first)
	require.Equal(t, "ghcr.io/degoke/geass:v0.3.0", customerOperator(t, r).Spec.Template.Spec.Containers[0].Image)
	require.Equal(t, "ghcr.io/degoke/geass:v0.3.0", cp.Status.OperatorImage)
}

func TestTheCustomersGeassClusterIsNotOverwritten(t *testing.T) {
	r := controlPlaneReconciler(t, testControlPlane())
	theirs := customerGeassCluster("https://203.0.113.99:6443")
	theirs.Spec.DefaultRegion = "eu"
	cc := newCustomerCluster(t, r.Scheme, nil, theirs)
	withCustomerCluster(r, cc)
	reconcileControlPlane(t, r, testControlPlane())
	rollOutControlPlane(t, r)
	reconcileControlPlane(t, r, testControlPlane())

	cluster := &geassv1alpha1.GeassCluster{}
	require.NoError(t, cc.Get(context.Background(), client.ObjectKey{Namespace: "geass-system", Name: "default"}, cluster))
	require.Equal(t, "eu", cluster.Spec.DefaultRegion)
	require.Equal(t, "https://203.0.113.99:6443", cluster.Spec.ServerURL)
}

func TestTheOperatorWaitsForTheCustomersCRDsToBeEstablished(t *testing.T) {
	r := controlPlaneReconciler(t, testControlPlane())
	cc := newCustomerCluster(t, r.Scheme, func(obj client.Object) error {
		if _, ok := obj.(*geassv1alpha1.GeassCluster); ok {
			return &meta.NoKindMatchError{GroupKind: geassv1alpha1.GroupVersion.WithKind("GeassCluster").GroupKind()}
		}
		return nil
	})
	withCustomerCluster(r, cc)
	reconcileControlPlane(t, r, testControlPlane())
	rollOutControlPlane(t, r)

	result, err := r.Reconcile(context.Background(), reconcileRequest(testControlPlane()))
	require.NoError(t, err)
	require.Equal(t, 5*time.Second, result.RequeueAfter)
	cp := &geassv1alpha1.GeassControlPlane{}
	require.NoError(t, r.Get(context.Background(), client.ObjectKeyFromObject(testControlPlane()), cp))
	require.Equal(t, "OperatorStarting", meta.FindStatusCondition(cp.Status.Conditions, "Ready").Reason)
	require.Empty(t, cp.Status.OperatorImage, "the CRDs are applied again on the next try")
	err = r.Get(context.Background(), client.ObjectKey{Namespace: "customer-1", Name: "cp-geass"}, &appsv1.Deployment{})
	require.True(t, apierrors.IsNotFound(err), "no operator before its CRDs")
}

func TestAControlPlaneWithNoPortKeepsTheFreeOneItWasGiven(t *testing.T) {
	cp := testControlPlane()
	cp.Spec.Port = 0
	r := controlPlaneReconciler(t, cp)
	out := reconcileControlPlane(t, r, cp)
	out = reconcileControlPlane(t, r, out)

	require.Equal(t, int32(testFreeNodePort), out.Status.Port)
	require.Equal(t, "https://203.0.113.7:31234", out.Status.Endpoint)
	require.Equal(t, "https://203.0.113.7:31234", string(controlPlaneSecret(t, r, "cp-token").Data["url"]))
	require.Contains(t, controlPlaneStatefulSet(t, r).Spec.Template.Spec.Containers[0].Args, "--advertise-port=31234")
	svc := &corev1.Service{}
	require.NoError(t, r.Get(context.Background(), client.ObjectKey{Namespace: "customer-1", Name: "cp"}, svc))
	require.Equal(t, int32(testFreeNodePort), svc.Spec.Ports[0].NodePort)
}

func TestACustomersDashboardIsPublishedWithSignInThroughTheProvider(t *testing.T) {
	cp := testControlPlane()
	cp.Spec.Dashboard = &geassv1alpha1.GeassControlPlaneDashboard{
		Host: "acme.app.example.com",
		OIDC: geassv1alpha1.GeassPlatformOIDCSpec{
			Issuer:        "https://auth.example.com/api/auth",
			ClientID:      "acme",
			CredentialRef: &corev1.LocalObjectReference{Name: "acme-sign-in"},
			RoleClaim:     "org.role",
			RoleMap:       map[string]string{"owner": "admin", "member": "viewer"},
			RequireClaim:  map[string]string{"org.id": "org_acme"},
		},
	}
	clientSecret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "acme-sign-in", Namespace: "customer-1"},
		Data: map[string][]byte{"clientSecret": []byte("s3cret")}}
	r := controlPlaneReconciler(t, cp, clientSecret)
	cc := newCustomerCluster(t, r.Scheme, nil)
	withCustomerCluster(r, cc)
	reconcileControlPlane(t, r, cp)
	rollOutControlPlane(t, r)
	out := reconcileControlPlane(t, r, cp)

	copied := &corev1.Secret{}
	require.NoError(t, cc.Get(context.Background(), client.ObjectKey{Namespace: "geass-system", Name: "geass-sign-in"}, copied))
	require.Equal(t, "s3cret", string(copied.Data["clientSecret"]))
	config := cc.appliedObjects["platform"]
	require.NotNil(t, config, "the customer's platform config is applied")
	require.Equal(t, "geass-system", config["metadata"].(map[string]any)["namespace"])
	spec := config["spec"].(map[string]any)
	require.Equal(t, map[string]any{"dashboardURL": "https://acme.app.example.com", "auth": map[string]any{
		"mode": "external",
		"oidc": map[string]any{
			"issuer":        "https://auth.example.com/api/auth",
			"clientID":      "acme",
			"credentialRef": map[string]any{"name": "geass-sign-in"},
			"roleClaim":     "org.role",
			"roleMap":       map[string]any{"owner": "admin", "member": "viewer"},
			"requireClaim":  map[string]any{"org.id": "org_acme"},
		},
	}}, spec, "only the address and sign-in are owned, so the customer's other settings stay")

	svc := &corev1.Service{}
	require.NoError(t, r.Get(context.Background(), client.ObjectKey{Namespace: "customer-1", Name: "cp-dashboard"}, svc))
	require.Equal(t, customerOperatorLabels(out), svc.Spec.Selector)
	require.Equal(t, int32(8085), svc.Spec.Ports[0].TargetPort.IntVal)
	ing := &networkingv1.Ingress{}
	require.NoError(t, r.Get(context.Background(), client.ObjectKey{Namespace: "customer-1", Name: "cp-dashboard"}, ing))
	require.Equal(t, "acme.app.example.com", ing.Spec.Rules[0].Host)
	require.Equal(t, "cp-dashboard", ing.Spec.Rules[0].HTTP.Paths[0].Backend.Service.Name)
	require.Equal(t, []string{"acme.app.example.com"}, ing.Spec.TLS[0].Hosts)
	require.Equal(t, "https://acme.app.example.com", out.Status.DashboardURL)

	out.Spec.Dashboard = nil
	require.NoError(t, r.Update(context.Background(), out))
	out = reconcileControlPlane(t, r, out)
	require.True(t, apierrors.IsNotFound(r.Get(context.Background(), client.ObjectKey{Namespace: "customer-1", Name: "cp-dashboard"}, ing)))
	require.Empty(t, out.Status.DashboardURL)
}
