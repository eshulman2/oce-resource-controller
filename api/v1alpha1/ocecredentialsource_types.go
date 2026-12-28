package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// OceCredentialSourceSpec declares a static source or explicitly adopts an existing source.
// +kubebuilder:validation:XValidation:rule="has(self.adoptID) || has(self.secretRef)",message="provide secretRef or an existing source's adoptID"
type OceCredentialSourceSpec struct {
	ManagedSpec  `json:",inline"`
	NamespaceRef LocalReference `json:"namespaceRef"`
	// +kubebuilder:validation:MinLength=1
	Name string `json:"name"`
	// SecretRef supplies write-only material for a static source.
	SecretRef             *KeyReference   `json:"secretRef,omitempty"`
	ConnectionTemplateRef *LocalReference `json:"connectionTemplateRef,omitempty"`
	// Config holds non-secret provider settings.
	// For adopted sources, omit config to preserve settings or use {} to clear them.
	// +optional
	Config map[string]string `json:"config,omitzero"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status

// OceCredentialSource is the Schema for the ocecredentialsources API
type OceCredentialSource struct {
	metav1.TypeMeta `json:",inline"`

	// metadata is a standard object metadata
	// +optional
	metav1.ObjectMeta `json:"metadata,omitempty,omitzero"`

	// spec defines the desired state of OceCredentialSource
	// +required
	Spec OceCredentialSourceSpec `json:"spec"`

	// status defines the observed state of OceCredentialSource
	// +optional
	Status ResourceStatus `json:"status,omitempty,omitzero"`
}

// +kubebuilder:object:root=true

// OceCredentialSourceList contains a list of OceCredentialSource
type OceCredentialSourceList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []OceCredentialSource `json:"items"`
}

func init() {
	SchemeBuilder.Register(&OceCredentialSource{}, &OceCredentialSourceList{})
}
