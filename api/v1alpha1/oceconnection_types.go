package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// OCEConnectionSpec selects an HTTPS API origin and its credentials.
type OCEConnectionSpec struct {
	// URL is the HTTPS origin of the remote OCE API.
	// +kubebuilder:validation:Pattern=`^https://([a-zA-Z0-9][a-zA-Z0-9.-]*|\[[0-9a-fA-F:.]+\])(:[0-9]{1,5})?/?$`
	// +kubebuilder:validation:XValidation:rule="isURL(self) && (url(self).getPort() == '' || (int(url(self).getPort()) >= 1 && int(url(self).getPort()) <= 65535))",message="provide a valid HTTPS URL with an optional port from 1 through 65535"
	URL             string       `json:"url"`
	APIKeySecretRef KeyReference `json:"apiKeySecretRef"`
	// CASecretRef selects PEM trust roots for servers with a private CA.
	CASecretRef *KeyReference `json:"caSecretRef,omitempty"`
	// ProbeNamespaceID selects an existing OCE namespace for the readiness probe.
	// When omitted, readiness probes the installation-wide namespace list.
	// This selects only the probe; API key grants still authorize each operation.
	// +kubebuilder:validation:Pattern=`^ns_[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$`
	ProbeNamespaceID string `json:"probeNamespaceID,omitempty"`
	// Suspend pauses remote writes by every resource using this connection.
	Suspend bool `json:"suspend,omitempty"`
	// PollInterval overrides the manager's fixed remote polling interval.
	// +kubebuilder:validation:XValidation:rule="duration(self) > duration('0s')",message="pollInterval must be a positive duration"
	PollInterval *metav1.Duration `json:"pollInterval,omitempty"`
	// ExpectedServerCommit requests verification of an OCE server revision.
	// +kubebuilder:validation:Pattern=`^[0-9a-f]{7,64}$`
	ExpectedServerCommit string `json:"expectedServerCommit,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status

// OCEConnection is the Schema for the oceconnections API
type OCEConnection struct {
	metav1.TypeMeta `json:",inline"`

	// metadata is a standard object metadata
	// +optional
	metav1.ObjectMeta `json:"metadata,omitempty,omitzero"`

	// spec defines the desired state of OCEConnection
	// +required
	Spec OCEConnectionSpec `json:"spec"`

	// status defines the observed state of OCEConnection
	// +optional
	Status ResourceStatus `json:"status,omitempty,omitzero"`
}

// +kubebuilder:object:root=true

// OCEConnectionList contains a list of OCEConnection
type OCEConnectionList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []OCEConnection `json:"items"`
}

func init() {
	SchemeBuilder.Register(&OCEConnection{}, &OCEConnectionList{})
}
