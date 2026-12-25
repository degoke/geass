// Package v1 defines CloudNativePG API types used by Geass controllers.
// +kubebuilder:object:generate=false
package v1

import (
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

const (
	GroupName    = "postgresql.cnpg.io"
	GroupVersion = "v1"
)

var (
	SchemeGroupVersion = schema.GroupVersion{Group: GroupName, Version: GroupVersion}
	SchemeBuilder      = runtime.NewSchemeBuilder(addKnownTypes)
	AddToScheme        = SchemeBuilder.AddToScheme
)

func addKnownTypes(scheme *runtime.Scheme) error {
	scheme.AddKnownTypes(SchemeGroupVersion,
		&Cluster{},
		&ClusterList{},
		&Backup{},
		&BackupList{},
		&ScheduledBackup{},
		&ScheduledBackupList{},
	)
	metav1.AddToGroupVersion(scheme, SchemeGroupVersion)
	return nil
}

// Cluster is a CloudNativePG PostgreSQL cluster.
// +kubebuilder:object:root=true
type Cluster struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`
	Spec              ClusterSpec   `json:"spec,omitempty"`
	Status            ClusterStatus `json:"status,omitempty"`
}

// ClusterList contains a list of Cluster resources.
// +kubebuilder:object:root=true
type ClusterList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Cluster `json:"items"`
}

// ClusterSpec defines a CNPG cluster.
type ClusterSpec struct {
	Instances int32                       `json:"instances,omitempty"`
	ImageName string                      `json:"imageName,omitempty"`
	Storage   StorageConfiguration        `json:"storage,omitempty"`
	Bootstrap BootstrapConfiguration      `json:"bootstrap,omitempty"`
	Resources corev1.ResourceRequirements `json:"resources,omitempty"`
	// Backup configures continuous archiving and base backups. Nil leaves the cluster unprotected.
	Backup *BackupConfiguration `json:"backup,omitempty"`
	// ExternalClusters lists clusters whose backups a recovery bootstrap can read.
	ExternalClusters []ExternalCluster `json:"externalClusters,omitempty"`
	// Affinity decides which nodes the instances may run on.
	Affinity *AffinityConfiguration `json:"affinity,omitempty"`
	// EnableSuperuserAccess makes CNPG create the postgres login's secret (<cluster>-superuser). The
	// application's own login is only the owner of its database and cannot create others.
	EnableSuperuserAccess *bool `json:"enableSuperuserAccess,omitempty"`
	// Env is set on the instances, and on the jobs that restore them.
	Env []corev1.EnvVar `json:"env,omitempty"`
}

// AffinityConfiguration is the part of CNPG's pod placement that Geass sets: the nodes instances are
// restricted to. CNPG's own anti-affinity, which spreads instances over nodes, is left at its default.
type AffinityConfiguration struct {
	NodeSelector map[string]string   `json:"nodeSelector,omitempty"`
	Tolerations  []corev1.Toleration `json:"tolerations,omitempty"`
}

// StorageConfiguration defines PVC settings.
type StorageConfiguration struct {
	Size string `json:"size,omitempty"`
	// StorageClass names the class the instance volumes are created from. Left nil
	// the cluster default is used. It cannot change once the volumes exist.
	StorageClass *string `json:"storageClass,omitempty"`
}

// BootstrapConfiguration defines initial database bootstrap. Exactly one method may be set, so
// both are pointers: a struct value would always serialize and CNPG would reject the pair.
type BootstrapConfiguration struct {
	InitDB   *InitDBConfiguration   `json:"initdb,omitempty"`
	Recovery *RecoveryConfiguration `json:"recovery,omitempty"`
}

// InitDBConfiguration defines initdb settings.
type InitDBConfiguration struct {
	Database string                      `json:"database,omitempty"`
	Owner    string                      `json:"owner,omitempty"`
	Secret   corev1.LocalObjectReference `json:"secret,omitempty"`
}

// ClusterStatus defines observed CNPG cluster state.
type ClusterStatus struct {
	Phase          string `json:"phase,omitempty"`
	ReadyInstances int32  `json:"readyInstances,omitempty"`
	CurrentPrimary string `json:"currentPrimary,omitempty"`
	// FirstRecoverabilityPoint is the earliest time (RFC 3339) the cluster can be restored to.
	FirstRecoverabilityPoint string `json:"firstRecoverabilityPoint,omitempty"`
	// LastSuccessfulBackup is when the latest base backup finished (RFC 3339).
	LastSuccessfulBackup string `json:"lastSuccessfulBackup,omitempty"`
	LastFailedBackup     string `json:"lastFailedBackup,omitempty"`
	// Conditions include ContinuousArchiving and LastBackupSucceeded.
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// DefaultStorageSize returns a default 10Gi quantity string.
func DefaultStorageSize() resource.Quantity {
	return resource.MustParse("10Gi")
}
