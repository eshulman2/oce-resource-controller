package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// TemplateDestination describes one static destination and allowed HTTP method.
type TemplateDestination struct {
	// +kubebuilder:validation:MinLength=1
	Host string `json:"host"`
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=65535
	Port int32 `json:"port"`
	// +kubebuilder:validation:MinLength=1
	Path string `json:"path"`
	// +kubebuilder:validation:MinLength=1
	Method string `json:"method"`
}

// OceConnectionTemplateSpec declares a static, namespace-owned connection template.
type OceConnectionTemplateSpec struct {
	ManagedSpec  `json:",inline"`
	NamespaceRef LocalReference `json:"namespaceRef"`
	// +kubebuilder:validation:MinLength=1
	DisplayName string `json:"displayName"`
	// +kubebuilder:validation:MinItems=1
	Destinations []TemplateDestination `json:"destinations"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status

// OceConnectionTemplate is the Schema for the oceconnectiontemplates API
type OceConnectionTemplate struct {
	metav1.TypeMeta `json:",inline"`

	// metadata is a standard object metadata
	// +optional
	metav1.ObjectMeta `json:"metadata,omitempty,omitzero"`

	// spec defines the desired state of OceConnectionTemplate
	// +required
	Spec OceConnectionTemplateSpec `json:"spec"`

	// status defines the observed state of OceConnectionTemplate
	// +optional
	Status ResourceStatus `json:"status,omitempty,omitzero"`
}

// +kubebuilder:object:root=true

// OceConnectionTemplateList contains a list of OceConnectionTemplate
type OceConnectionTemplateList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []OceConnectionTemplate `json:"items"`
}

func init() {
	SchemeBuilder.Register(&OceConnectionTemplate{}, &OceConnectionTemplateList{})
}
