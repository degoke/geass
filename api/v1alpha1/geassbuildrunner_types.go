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

// GeassBuildRunnerType is where a build runner builds.
type GeassBuildRunnerType string

const (
	// BuildRunnerServers builds on servers that are kept for builds.
	BuildRunnerServers GeassBuildRunnerType = "Servers"
	// BuildRunnerBuildKit builds on a BuildKit server.
	BuildRunnerBuildKit GeassBuildRunnerType = "BuildKit"
	// BuildRunnerDepot builds on Depot.
	BuildRunnerDepot GeassBuildRunnerType = "Depot"
	// BuildRunnerGitHubActions builds in a GitHub Actions workflow of the service's repository.
	BuildRunnerGitHubActions GeassBuildRunnerType = "GitHubActions"
	// BuildRunnerGeass is the type a build records when it ran on the built-in runner. No GeassBuildRunner has it.
	BuildRunnerGeass GeassBuildRunnerType = "Geass"
)

// GeassServersRunner builds on the servers that carry all of its tags.
type GeassServersRunner struct {
	// Tags are the server tags a build needs. Reserve them, so that nothing else runs on the servers.
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=8
	// +kubebuilder:validation:items:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
	// +kubebuilder:validation:items:MaxLength=40
	// +listType=set
	Tags []string `json:"tags"`
	// MaxMemory lowers the memory of a build. Without it a build may use 80% of a server.
	// +optional
	MaxMemory *resource.Quantity `json:"maxMemory,omitempty"`
	// MaxCPU lowers the CPUs of a build. Without it a build may use 80% of a server.
	// +optional
	MaxCPU *resource.Quantity `json:"maxCPU,omitempty"`
}

// GeassBuildKitRunner builds on a BuildKit server that Geass reaches over TLS.
type GeassBuildKitRunner struct {
	// Address is where the BuildKit server listens, such as tcp://build.example.com:1234.
	// +kubebuilder:validation:Pattern=`^tcp://[A-Za-z0-9.:\[\]-]+:[0-9]{1,5}$`
	// +kubebuilder:validation:MaxLength=300
	Address string `json:"address"`
	// ServerName is the name in the server's certificate, when it is not the host of the address.
	// +kubebuilder:validation:Pattern=`^[A-Za-z0-9.-]+$`
	// +kubebuilder:validation:MaxLength=253
	// +optional
	ServerName string `json:"serverName,omitempty"`
	// SecretRef holds ca.pem, cert.pem and key.pem. The server must ask for the client certificate.
	SecretRef corev1.LocalObjectReference `json:"secretRef"`
}

// GeassDepotRunner builds in a Depot project.
type GeassDepotRunner struct {
	// ProjectID is the ID of the Depot project.
	// +kubebuilder:validation:Pattern=`^[A-Za-z0-9_-]+$`
	// +kubebuilder:validation:MaxLength=100
	ProjectID string `json:"projectID"`
	// SecretRef holds the Depot token under the key token.
	SecretRef corev1.LocalObjectReference `json:"secretRef"`
}

// GeassGitHubActionsRunner starts a workflow in the service's own repository.
type GeassGitHubActionsRunner struct {
	// RunsOn are the labels of the GitHub runner. Without them the workflow runs on ubuntu-latest.
	// +kubebuilder:validation:MaxItems=10
	// +kubebuilder:validation:items:Pattern=`^[A-Za-z0-9._:/-]+$`
	// +kubebuilder:validation:items:MaxLength=100
	// +listType=atomic
	// +optional
	RunsOn []string `json:"runsOn,omitempty"`
	// Workflow is the name of the file in .github/workflows. Without it, geass-build.yml.
	// +kubebuilder:validation:Pattern=`^[A-Za-z0-9._-]+\.ya?ml$`
	// +kubebuilder:validation:MaxLength=100
	// +optional
	Workflow string `json:"workflow,omitempty"`
}

// GeassBuildRunnerSpec says where builds run, and who may use it.
// +kubebuilder:validation:XValidation:rule="(self.type == 'Servers') == has(self.servers)",message="servers is for the type Servers, which needs it"
// +kubebuilder:validation:XValidation:rule="(self.type == 'BuildKit') == has(self.buildKit)",message="buildKit is for the type BuildKit, which needs it"
// +kubebuilder:validation:XValidation:rule="(self.type == 'Depot') == has(self.depot)",message="depot is for the type Depot, which needs it"
// +kubebuilder:validation:XValidation:rule="self.type == 'GitHubActions' || !has(self.githubActions)",message="githubActions is for the type GitHubActions"
type GeassBuildRunnerSpec struct {
	// Type is where the runner builds.
	// +kubebuilder:validation:Enum=Servers;BuildKit;Depot;GitHubActions
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="the type of a runner cannot change"
	Type GeassBuildRunnerType `json:"type"`
	// Project limits the runner to one project.
	// +kubebuilder:validation:MaxLength=63
	// +optional
	Project string `json:"project,omitempty"`
	// Org makes a runner with no project an organization's: the name of a GeassOrganization. Every project of the
	// organization may use it. A runner with neither belongs to the platform, and every project may use it.
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
	// +kubebuilder:validation:MaxLength=63
	// +optional
	Org string `json:"org,omitempty"`
	// Servers is the configuration of the type Servers.
	// +optional
	Servers *GeassServersRunner `json:"servers,omitempty"`
	// BuildKit is the configuration of the type BuildKit.
	// +optional
	BuildKit *GeassBuildKitRunner `json:"buildKit,omitempty"`
	// Depot is the configuration of the type Depot.
	// +optional
	Depot *GeassDepotRunner `json:"depot,omitempty"`
	// GitHubActions is the configuration of the type GitHubActions.
	// +optional
	GitHubActions *GeassGitHubActionsRunner `json:"githubActions,omitempty"`
	// MaxConcurrent is how many builds the runner runs at the same time. It does not apply to the type Servers, which
	// runs one build on each server.
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=50
	// +kubebuilder:default=5
	// +optional
	MaxConcurrent int32 `json:"maxConcurrent,omitempty"`
	// TimeoutMinutes is how long a build may take before Geass stops it.
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=360
	// +kubebuilder:default=60
	// +optional
	TimeoutMinutes int32 `json:"timeoutMinutes,omitempty"`
	// AllowRequiredTags lets projects with required tags build on this runner although it is not on servers that carry
	// the tags. It does not apply to the type Servers, which always keeps to the tags.
	// +optional
	AllowRequiredTags bool `json:"allowRequiredTags,omitempty"`
}

// GeassBuildRunnerRepository is what the last test found in one repository, for the type GitHubActions.
type GeassBuildRunnerRepository struct {
	// Repository is the repository's owner and name.
	Repository string `json:"repository"`
	// Ready says that the repository can build.
	Ready bool `json:"ready"`
	// Message says what is missing.
	// +optional
	Message string `json:"message,omitempty"`
	// DefaultBranch is the branch the workflow file must be on.
	// +optional
	DefaultBranch string `json:"defaultBranch,omitempty"`
	// MissingWorkflow says that the workflow file is what is missing.
	// +optional
	MissingWorkflow bool `json:"missingWorkflow,omitempty"`
}

// ConditionBuildRunnerReady says whether the last test of a runner worked.
const ConditionBuildRunnerReady = "Ready"

// GeassBuildRunnerStatus is what the last test of the runner found.
type GeassBuildRunnerStatus struct {
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
	// ObservedGeneration is the generation the last test was for.
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`
	// TestRequest is the request (the annotation geass.dev/test-build-runner) that the last test answered.
	// +optional
	TestRequest string `json:"testRequest,omitempty"`
	// TestedAt is when the last test ended.
	// +optional
	TestedAt *metav1.Time `json:"testedAt,omitempty"`
	// Repositories are the repositories that build on the runner, for the type GitHubActions.
	// +kubebuilder:validation:MaxItems=50
	// +listType=atomic
	// +optional
	Repositories []GeassBuildRunnerRepository `json:"repositories,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:printcolumn:name="Type",type=string,JSONPath=`.spec.type`
// +kubebuilder:printcolumn:name="Ready",type=string,JSONPath=`.status.conditions[?(@.type=="Ready")].status`

// GeassBuildRunner is a place other than the customer's ordinary servers where Geass builds images.
type GeassBuildRunner struct {
	metav1.TypeMeta `json:",inline"`

	// +optional
	metav1.ObjectMeta `json:"metadata,omitzero"`

	// +required
	Spec GeassBuildRunnerSpec `json:"spec"`

	// +optional
	Status GeassBuildRunnerStatus `json:"status,omitzero"`
}

// +kubebuilder:object:root=true

// GeassBuildRunnerList contains a list of GeassBuildRunner
type GeassBuildRunnerList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []GeassBuildRunner `json:"items"`
}

func init() {
	SchemeBuilder.Register(func(s *runtime.Scheme) error {
		s.AddKnownTypes(SchemeGroupVersion, &GeassBuildRunner{}, &GeassBuildRunnerList{})
		return nil
	})
}
