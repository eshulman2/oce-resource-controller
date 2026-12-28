package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

// RuntimeState selects the desired lifecycle state.
// +kubebuilder:validation:Enum=Running;Stopped
type RuntimeState string

const (
	RuntimeRunning RuntimeState = "Running"
	RuntimeStopped RuntimeState = "Stopped"
)

// WorkspaceFile declares a single supported OCE workspace document.
// +kubebuilder:validation:XValidation:rule="has(self.inline) != has(self.configMapKeyRef)",message="provide exactly one inline value or configMapKeyRef"
type WorkspaceFile struct {
	// +kubebuilder:validation:Enum=AGENTS.md;SOUL.md;IDENTITY.md;USER.md
	Name string `json:"name"`
	// Inline may be empty. OCE accepts up to 16 KiB of UTF-8 content.
	// +kubebuilder:validation:MaxLength=16384
	// +kubebuilder:validation:Pattern=`^[^\x00]*$`
	// +kubebuilder:validation:XValidation:rule="size(bytes(self)) <= 16384",message="workspace content must be at most 16 KiB of UTF-8"
	Inline          *string       `json:"inline,omitempty"`
	ConfigMapKeyRef *KeyReference `json:"configMapKeyRef,omitempty"`
}

// AgentPlugin selects a declared release or an existing OCE catalog entry.
// +kubebuilder:validation:XValidation:rule="has(self.catalogID) != has(self.pluginReleaseRef)",message="provide exactly one catalogID or pluginReleaseRef"
type AgentPlugin struct {
	// +kubebuilder:validation:MinLength=1
	CatalogID        string          `json:"catalogID,omitempty"`
	PluginReleaseRef *LocalReference `json:"pluginReleaseRef,omitempty"`
	Enabled          bool            `json:"enabled"`
	// ReleaseSHA256 pins a versioned occ-plugin catalog selection to its reviewed release.
	// +kubebuilder:validation:Pattern=`^[a-f0-9]{64}$`
	ReleaseSHA256 string `json:"releaseSha256,omitempty"`
	// Policy holds the selected OCE plugin's tool policy.
	// +kubebuilder:pruning:PreserveUnknownFields
	// +kubebuilder:validation:Type=object
	Policy *runtime.RawExtension `json:"policy,omitempty"`
}

// AgentCredentialSource binds an OCE credential source to an agent.
type AgentCredentialSource struct {
	SourceRef   LocalReference `json:"sourceRef"`
	Environment string         `json:"environment,omitempty"`
}

// OceAgentSpec declares agent configuration, plugin selections, workspace and runtime state.
type OceAgentSpec struct {
	ManagedSpec  `json:",inline"`
	NamespaceRef LocalReference `json:"namespaceRef"`
	// +kubebuilder:validation:MinLength=1
	Name         string       `json:"name"`
	RuntimeState RuntimeState `json:"runtimeState"`
	// +kubebuilder:validation:Enum=embedded;dedicated
	// +kubebuilder:default=dedicated
	ExecutionMode              string          `json:"executionMode,omitempty"`
	NativeAdmin                *bool           `json:"nativeAdmin,omitempty"`
	HarnessCredentialSourceRef *LocalReference `json:"harnessCredentialSourceRef,omitempty"`
	// Configuration contains non-secret native OCE configuration values.
	// +kubebuilder:pruning:PreserveUnknownFields
	// +kubebuilder:validation:Type=object
	Configuration     runtime.RawExtension    `json:"configuration"`
	Plugins           []AgentPlugin           `json:"plugins,omitempty"`
	CredentialSources []AgentCredentialSource `json:"credentialSources,omitempty"`
	// NetworkPolicy manages network additions only when present.
	NetworkPolicy *AgentNetworkPolicy `json:"networkPolicy,omitempty"`
	// Automations is unmanaged when absent. An empty list removes only owned jobs.
	// +optional
	// +listType=map
	// +listMapKey=name
	Automations []Automation `json:"automations,omitzero"`
	// +listType=map
	// +listMapKey=name
	// +kubebuilder:validation:MaxItems=4
	WorkspaceFiles []WorkspaceFile `json:"workspaceFiles,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status

// OceAgent is the Schema for the oceagents API
type OceAgent struct {
	metav1.TypeMeta `json:",inline"`

	// metadata is a standard object metadata
	// +optional
	metav1.ObjectMeta `json:"metadata,omitempty,omitzero"`

	// spec defines the desired state of OceAgent
	// +required
	Spec OceAgentSpec `json:"spec"`

	// status defines the observed state of OceAgent
	// +optional
	Status ResourceStatus `json:"status,omitempty,omitzero"`
}

// +kubebuilder:object:root=true

// OceAgentList contains a list of OceAgent
type OceAgentList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []OceAgent `json:"items"`
}

func init() {
	SchemeBuilder.Register(&OceAgent{}, &OceAgentList{})
}
