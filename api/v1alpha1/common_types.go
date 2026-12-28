package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

// LocalReference names an object in the same Kubernetes namespace.
type LocalReference struct {
	// +kubebuilder:validation:MinLength=1
	Name string `json:"name"`
}

// KeyReference selects one key from a Secret or ConfigMap in the same namespace.
type KeyReference struct {
	// +kubebuilder:validation:MinLength=1
	Name string `json:"name"`
	// +kubebuilder:validation:MinLength=1
	Key string `json:"key"`
}

// ManagedSpec controls the target and lifecycle of an OCE resource.
type ManagedSpec struct {
	ConnectionRef LocalReference `json:"connectionRef"`
	// AdoptID requests ownership of a specific existing remote object.
	// +kubebuilder:validation:MinLength=1
	AdoptID string `json:"adoptID,omitempty"`
	// Suspend pauses all remote writes, including deletion.
	Suspend bool `json:"suspend,omitempty"`
}

// ResourceStatus records controller observations. Fields apply to the kinds that use them.
type ResourceStatus struct {
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`
	// RemoteID is the identifier returned by OCE for a created or adopted object.
	RemoteID string `json:"remoteID,omitempty"`
	// ConnectionUID and EndpointHash bind ownership to the original connection and endpoint.
	ConnectionUID     types.UID `json:"connectionUID,omitempty"`
	EndpointHash      string    `json:"endpointHash,omitempty"`
	RemoteNamespaceID string    `json:"remoteNamespaceID,omitempty"`
	// ConfigurationID identifies the OCE configuration associated with an agent.
	ConfigurationID         string `json:"configurationID,omitempty"`
	ConfigurationGeneration int64  `json:"configurationGeneration,omitempty"`
	DesiredRevision         string `json:"desiredRevision,omitempty"`
	ActiveRevision          string `json:"activeRevision,omitempty"`
	// ConfigurationOwned distinguishes created configurations from shared adopted ones.
	ConfigurationOwned bool `json:"configurationOwned,omitempty"`
	// PendingOperation records admission intent before a non-idempotent call.
	PendingOperation string `json:"pendingOperation,omitempty"`
	// PreviousRevision is the last visible revision before deploy admission.
	PreviousRevision string `json:"previousRevision,omitempty"`
	// NativeAdminAtCreation records a create-only option the API cannot read back.
	NativeAdminAtCreation *bool `json:"nativeAdminAtCreation,omitempty"`
	// DeletionSecretUID, resource version and key pin the API credential selector
	// across deletion admission and subsequent absence checks. No material is stored.
	DeletionSecretUID             types.UID `json:"deletionSecretUID,omitempty"`
	DeletionSecretResourceVersion string    `json:"deletionSecretResourceVersion,omitempty"`
	DeletionSecretKey             string    `json:"deletionSecretKey,omitempty"`
	// SourceType and HasConnectionTemplate describe the observed credential
	// source, including externally managed template links on adopted sources.
	SourceType            string `json:"sourceType,omitempty"`
	HasConnectionTemplate bool   `json:"hasConnectionTemplate,omitempty"`
	// ObservedSecretKey is the selected Kubernetes data key, never its value.
	ObservedSecretKey string `json:"observedSecretKey,omitempty"`
	// Secret metadata identifies which version supplied write-only credential material.
	ObservedSecretUID             types.UID `json:"observedSecretUID,omitempty"`
	ObservedSecretResourceVersion string    `json:"observedSecretResourceVersion,omitempty"`
	// CeilingVersion is the observed installation ceiling version.
	CeilingVersion int32                `json:"ceilingVersion,omitempty"`
	NetworkPolicy  *NetworkPolicyStatus `json:"networkPolicy,omitempty"`
	// +listType=map
	// +listMapKey=name
	Automations []AutomationStatus `json:"automations,omitempty"`
	// +listType=map
	// +listMapKey=type
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}
