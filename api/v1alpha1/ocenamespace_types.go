package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// OceNamespaceSpec declares a remote OCE namespace.
type OceNamespaceSpec struct {
	ManagedSpec `json:",inline"`
	// +kubebuilder:validation:MinLength=1
	Name string `json:"name"`
	// ExistingNamespace selects an existing backing Kubernetes namespace in OCE.
	// +kubebuilder:validation:MinLength=1
	ExistingNamespace string `json:"existingNamespace,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status

// OceNamespace is the Schema for the ocenamespaces API
type OceNamespace struct {
	metav1.TypeMeta `json:",inline"`

	// metadata is a standard object metadata
	// +optional
	metav1.ObjectMeta `json:"metadata,omitempty,omitzero"`

	// spec defines the desired state of OceNamespace
	// +required
	Spec OceNamespaceSpec `json:"spec"`

	// status defines the observed state of OceNamespace
	// +optional
	Status ResourceStatus `json:"status,omitempty,omitzero"`
}

// +kubebuilder:object:root=true

// OceNamespaceList contains a list of OceNamespace
type OceNamespaceList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []OceNamespace `json:"items"`
}

func init() {
	SchemeBuilder.Register(&OceNamespace{}, &OceNamespaceList{})
}
