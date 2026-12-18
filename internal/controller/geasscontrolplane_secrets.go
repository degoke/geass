package controller

import (
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/degoke/geass/pkg/platform"
	"github.com/degoke/geass/pkg/secretsnode"
)

const secretsNodeName = "geass-secrets"

// secretsNodeObjects run the secrets agent on each of the customer's servers: it makes the key on the first one and
// keeps it on their disks, so the control plane holds only sealed values.
func secretsNodeObjects(image string) []client.Object {
	labels := map[string]string{"app.kubernetes.io/name": secretsNodeName}
	meta := metav1.ObjectMeta{Name: secretsNodeName, Namespace: platform.SystemNamespace, Labels: labels}
	clusterMeta := metav1.ObjectMeta{Name: secretsNodeName, Labels: labels}
	directory := corev1.HostPathDirectoryOrCreate
	root := int64(0)
	no := false
	return []client.Object{
		&corev1.ServiceAccount{TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "ServiceAccount"}, ObjectMeta: meta},
		&rbacv1.Role{TypeMeta: metav1.TypeMeta{APIVersion: "rbac.authorization.k8s.io/v1", Kind: "Role"}, ObjectMeta: meta,
			Rules: []rbacv1.PolicyRule{{APIGroups: []string{""}, Resources: []string{"configmaps"},
				Verbs: []string{"get", "list", "watch", "create", "update", "delete"}}}},
		&rbacv1.RoleBinding{TypeMeta: metav1.TypeMeta{APIVersion: "rbac.authorization.k8s.io/v1", Kind: "RoleBinding"}, ObjectMeta: meta,
			RoleRef:  rbacv1.RoleRef{APIGroup: "rbac.authorization.k8s.io", Kind: "Role", Name: secretsNodeName},
			Subjects: []rbacv1.Subject{{Kind: "ServiceAccount", Name: secretsNodeName, Namespace: platform.SystemNamespace}}},
		&rbacv1.ClusterRole{TypeMeta: metav1.TypeMeta{APIVersion: "rbac.authorization.k8s.io/v1", Kind: "ClusterRole"}, ObjectMeta: clusterMeta,
			Rules: []rbacv1.PolicyRule{{APIGroups: []string{""}, Resources: []string{"nodes"}, Verbs: []string{"get"}}}},
		&rbacv1.ClusterRoleBinding{TypeMeta: metav1.TypeMeta{APIVersion: "rbac.authorization.k8s.io/v1", Kind: "ClusterRoleBinding"}, ObjectMeta: clusterMeta,
			RoleRef:  rbacv1.RoleRef{APIGroup: "rbac.authorization.k8s.io", Kind: "ClusterRole", Name: secretsNodeName},
			Subjects: []rbacv1.Subject{{Kind: "ServiceAccount", Name: secretsNodeName, Namespace: platform.SystemNamespace}}},
		&appsv1.DaemonSet{
			TypeMeta:   metav1.TypeMeta{APIVersion: "apps/v1", Kind: "DaemonSet"},
			ObjectMeta: meta,
			Spec: appsv1.DaemonSetSpec{
				Selector: &metav1.LabelSelector{MatchLabels: labels},
				Template: corev1.PodTemplateSpec{
					ObjectMeta: metav1.ObjectMeta{Labels: labels},
					Spec: corev1.PodSpec{
						ServiceAccountName: secretsNodeName,
						PriorityClassName:  "system-node-critical",
						Tolerations:        []corev1.Toleration{{Operator: corev1.TolerationOpExists}},
						Containers: []corev1.Container{{
							Name:  "agent",
							Image: image,
							Env: []corev1.EnvVar{{Name: "NODE_NAME", ValueFrom: &corev1.EnvVarSource{
								FieldRef: &corev1.ObjectFieldSelector{FieldPath: "spec.nodeName"}}}},
							SecurityContext: &corev1.SecurityContext{RunAsUser: &root, AllowPrivilegeEscalation: &no,
								ReadOnlyRootFilesystem: new(true), Capabilities: &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}}},
							Resources: corev1.ResourceRequirements{
								Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("5m"), corev1.ResourceMemory: resource.MustParse("24Mi")},
								Limits:   corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("96Mi")},
							},
							VolumeMounts: []corev1.VolumeMount{
								{Name: "key", MountPath: secretsnode.KeyDir},
								{Name: "providers", MountPath: "/var/run/secrets-store-csi-providers"},
							},
						}},
						Volumes: []corev1.Volume{
							{Name: "key", VolumeSource: corev1.VolumeSource{HostPath: &corev1.HostPathVolumeSource{Path: secretsnode.KeyDir, Type: &directory}}},
							{Name: "providers", VolumeSource: corev1.VolumeSource{HostPath: &corev1.HostPathVolumeSource{
								Path: "/var/run/secrets-store-csi-providers", Type: &directory}}},
						},
					},
				},
			},
		},
	}
}

func (r *GeassControlPlaneReconciler) secretsAgentImage() string {
	if r.SecretsAgentImage != "" {
		return r.SecretsAgentImage
	}
	return SecretsAgentImageFor(r.OperatorImage)
}

// SecretsAgentImageFor names the secrets agent image of the same release as an operator image:
// ghcr.io/degoke/geass:v1 gives ghcr.io/degoke/geass-secrets:v1, and geass-operator:v1 gives geass-secrets:v1.
func SecretsAgentImageFor(operatorImage string) string {
	ref, _, _ := strings.Cut(operatorImage, "@")
	slash := strings.LastIndex(ref, "/")
	name, tag := ref[slash+1:], ""
	if colon := strings.LastIndex(name, ":"); colon >= 0 {
		name, tag = name[:colon], name[colon:]
	}
	name = strings.TrimSuffix(name, "-operator") + "-secrets"
	return ref[:slash+1] + name + tag
}
