package v1alpha1

import metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

// PortRange includes both endpoints.
// +kubebuilder:validation:XValidation:rule="self.from <= self.to",message="port range must be in ascending order"
type PortRange struct {
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=65535
	From int32 `json:"from"`
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=65535
	To int32 `json:"to"`
}

// NetworkGrant selects an executable and its network destinations.
type NetworkGrant struct {
	// +kubebuilder:validation:Pattern=`^[a-z][a-z0-9-]{0,47}$`
	ID string `json:"id"`
	// Binary is an absolute path or pattern. Use /** for every executable.
	// +kubebuilder:validation:MinLength=2
	// +kubebuilder:validation:MaxLength=512
	// +kubebuilder:validation:Pattern=`^/[^\s\x00-\x1f\x7f]+$`
	Binary string `json:"binary"`
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	// +kubebuilder:validation:Pattern=`^[a-z0-9*.-]+$`
	Host string `json:"host"`
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=16
	Ports []PortRange `json:"ports"`
}

// AgentNetworkPolicy manages the complete list of additions. An empty array clears them.
type AgentNetworkPolicy struct {
	// EditingEnabled explicitly manages the administrative gate. Omit it to leave the gate unchanged.
	EditingEnabled *bool `json:"editingEnabled,omitempty"`
	// +listType=map
	// +listMapKey=id
	// +kubebuilder:validation:MaxItems=16384
	Additions []NetworkGrant `json:"additions"`
}

// NetworkPolicyStatus records the saved version and evidence for the active deployment.
type NetworkPolicyStatus struct {
	Version               int32  `json:"version,omitempty"`
	EnforcedRevisionID    string `json:"enforcedRevisionID,omitempty"`
	ApplicationID         string `json:"applicationID,omitempty"`
	ApplicationRevisionID string `json:"applicationRevisionID,omitempty"`
	ApplicationVersion    int32  `json:"applicationVersion,omitempty"`
	ApplicationState      string `json:"applicationState,omitempty"`
	PendingOperation      string `json:"pendingOperation,omitempty"`
}

// OceNetworkPolicyCeilingSpec adopts the existing installation ceiling by ID.
// +kubebuilder:validation:XValidation:rule="has(self.adoptID) && self.adoptID.matches('^ins_[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$')",message="provide the existing OCE installation ID"
type OceNetworkPolicyCeilingSpec struct {
	ManagedSpec `json:",inline"`
	// Rules limit future network additions. An empty array clears all delegated rules.
	// +listType=map
	// +listMapKey=id
	// +kubebuilder:validation:MaxItems=16384
	Rules []NetworkGrant `json:"rules"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status

// OceNetworkPolicyCeiling manages the singleton for an OCE installation.
type OceNetworkPolicyCeiling struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty,omitzero"`
	Spec              OceNetworkPolicyCeilingSpec `json:"spec"`
	Status            ResourceStatus              `json:"status,omitempty,omitzero"`
}

// +kubebuilder:object:root=true

// OceNetworkPolicyCeilingList contains a list of OceNetworkPolicyCeiling.
type OceNetworkPolicyCeilingList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []OceNetworkPolicyCeiling `json:"items"`
}

func init() {
	SchemeBuilder.Register(&OceNetworkPolicyCeiling{}, &OceNetworkPolicyCeilingList{})
}
