/*
Copyright 2026 Adegoke Adewoye. All rights reserved.
*/

package v1alpha1

import (
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

// GeassControlPlaneSpec describes one customer's K3s server. It runs as a pod on a Geass management cluster, with no
// agent of its own: the customer's servers join it as K3s agents.
// +kubebuilder:validation:XValidation:rule="has(oldSelf.datastore) == has(self.datastore) && (!has(self.datastore) || self.datastore == oldSelf.datastore)",message="datastore cannot be changed: the cluster's state stays where it was created"
// +kubebuilder:validation:XValidation:rule="has(oldSelf.apiHost) == has(self.apiHost) && (!has(self.apiHost) || self.apiHost == oldSelf.apiHost)",message="apiHost cannot be changed: the customer's servers joined at it"
type GeassControlPlaneSpec struct {
	// version is the K3s release the server runs, such as v1.36.5+k3s1. A newer release upgrades the server. An older
	// one is refused.
	// +kubebuilder:validation:Pattern=`^v1\.[0-9]+\.[0-9]+\+k3s[0-9]+$`
	// +required
	Version string `json:"version"`

	// address is the public IP address that the customer's servers reach this control plane at.
	// +kubebuilder:validation:XValidation:rule="isIP(self)",message="address must be an IP address"
	// +required
	Address string `json:"address"`

	// port is the node port of the management cluster that serves this control plane at address. Unset means a free
	// port is picked, and status.port shows it.
	// +kubebuilder:validation:Minimum=30000
	// +kubebuilder:validation:Maximum=32767
	// +optional
	Port int32 `json:"port,omitempty"`

	// apiHost serves the control plane on port 443 of the management cluster's ingress controller, chosen by the TLS
	// server name, instead of on a node port. Point it, and the same name with "-relay" after its first label, at the
	// management cluster. The customer's servers join at https://<apiHost>:443, and run a relay that takes their pods'
	// connections to the API server there. It cannot be changed after the control plane is created.
	// +kubebuilder:validation:MaxLength=240
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$`
	// +optional
	APIHost string `json:"apiHost,omitempty"`

	// hostnames are more names that the server's certificate is valid for.
	// +optional
	// +listType=set
	Hostnames []string `json:"hostnames,omitempty"`

	// datastore holds the cluster's state outside the server's volume. Without it, the state is in SQLite on the
	// volume. It cannot be changed after the control plane is created.
	// +optional
	Datastore *GeassControlPlaneDatastore `json:"datastore,omitempty"`

	// storage is the server's volume.
	// +optional
	Storage GeassControlPlaneStorage `json:"storage,omitzero"`

	// resources are the server's CPU and memory requests and limits.
	// +optional
	Resources corev1.ResourceRequirements `json:"resources,omitzero"`

	// serverNetwork is the private network between the customer's servers. With WireGuard, their traffic is encrypted, and
	// the servers can be in different clouds or buildings. Without it, the servers must share a private network, and
	// the traffic is not encrypted. A change restarts the K3s server, and each of the customer's servers must join again.
	// +kubebuilder:validation:Enum=WireGuard
	// +optional
	ServerNetwork GeassServerNetwork `json:"serverNetwork,omitempty"`

	// dashboard gives the customer's dashboard a Service, which the console sends the organization's requests to.
	// +optional
	Dashboard *GeassControlPlaneDashboard `json:"dashboard,omitempty"`

	// paused stops the K3s server and the customer's Geass operator, and keeps their data. What already runs on the
	// customer's servers keeps running. Nothing can be deployed or changed until the control plane is started again.
	// +optional
	Paused bool `json:"paused,omitempty"`
}

// GeassServerNetwork is a private network between a customer's servers.
type GeassServerNetwork string

// ServerNetworkWireGuard is the WireGuard network of K3s.
const ServerNetworkWireGuard GeassServerNetwork = "WireGuard"

// GeassControlPlaneDashboard is the customer's dashboard behind the console.
type GeassControlPlaneDashboard struct {
	// host is the console's host name, which the dashboard's links use.
	// +kubebuilder:validation:MaxLength=253
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$`
	// +required
	Host string `json:"host"`
}

// GeassControlPlaneDatastore is an external datastore that K3s reaches through kine.
type GeassControlPlaneDatastore struct {
	// endpointSecretRef is the key of a Secret in this namespace that holds the datastore endpoint, such as
	// postgres://user:password@host:5432/database.
	// +required
	EndpointSecretRef corev1.SecretKeySelector `json:"endpointSecretRef"`
}

// GeassControlPlaneStorage is the server's volume.
type GeassControlPlaneStorage struct {
	// size is the volume's size. The default is 2Gi.
	// +optional
	Size *resource.Quantity `json:"size,omitempty"`

	// storageClassName is the storage class of the volume. The default is the cluster's default class.
	// +optional
	StorageClassName *string `json:"storageClassName,omitempty"`
}

// GeassControlPlaneStatus is what the operator observed of the control plane.
type GeassControlPlaneStatus struct {
	// conditions hold the Ready condition.
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// version is the K3s release the server was last given.
	// +optional
	Version string `json:"version,omitempty"`

	// endpoint is the URL that the customer's servers join.
	// +optional
	Endpoint string `json:"endpoint,omitempty"`

	// kubeconfigSecretName names the Secret with an admin kubeconfig. Its key "value" uses the address inside the
	// management cluster, and "external" uses the endpoint.
	// +optional
	KubeconfigSecretName string `json:"kubeconfigSecretName,omitempty"`

	// joinTokenSecretName names the Secret whose key "token" joins a server as a K3s agent.
	// +optional
	JoinTokenSecretName string `json:"joinTokenSecretName,omitempty"`

	// port is the node port that serves this control plane.
	// +optional
	Port int32 `json:"port,omitempty"`

	// dashboardURL is where the customer's dashboard is published.
	// +optional
	DashboardURL string `json:"dashboardURL,omitempty"`

	// operatorImage is the release of the customer's Geass operator whose CRDs the cluster has.
	// +optional
	OperatorImage string `json:"operatorImage,omitempty"`

	// observedGeneration is the generation the conditions describe.
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:printcolumn:name="Version",type=string,JSONPath=".status.version"
// +kubebuilder:printcolumn:name="Endpoint",type=string,JSONPath=".status.endpoint"
// +kubebuilder:printcolumn:name="Ready",type=string,JSONPath=".status.conditions[?(@.type=='Ready')].status"
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=".metadata.creationTimestamp"

// GeassControlPlane is one customer's K3s control plane, run on a Geass management cluster.
type GeassControlPlane struct {
	metav1.TypeMeta `json:",inline"`

	// metadata is a standard object metadata
	// +optional
	metav1.ObjectMeta `json:"metadata,omitzero"`

	// spec defines the desired state of GeassControlPlane
	// +required
	Spec GeassControlPlaneSpec `json:"spec"`

	// status defines the observed state of GeassControlPlane
	// +optional
	Status GeassControlPlaneStatus `json:"status,omitzero"`
}

// +kubebuilder:object:root=true

// GeassControlPlaneList contains a list of GeassControlPlane
type GeassControlPlaneList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []GeassControlPlane `json:"items"`
}

func init() {
	SchemeBuilder.Register(func(s *runtime.Scheme) error {
		s.AddKnownTypes(SchemeGroupVersion, &GeassControlPlane{}, &GeassControlPlaneList{})
		return nil
	})
}
