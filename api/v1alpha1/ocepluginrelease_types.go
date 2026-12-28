package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// GitPluginSource selects an exact immutable repository commit.
type GitPluginSource struct {
	// +kubebuilder:validation:Pattern=`^https://([a-zA-Z0-9][a-zA-Z0-9.-]*|\[[0-9a-fA-F:.]+\])(:[0-9]{1,5})?/[^?#]+$`
	// +kubebuilder:validation:XValidation:rule="isURL(self) && (url(self).getPort() == '' || (int(url(self).getPort()) >= 1 && int(url(self).getPort()) <= 65535))",message="provide a valid HTTPS URL with an optional port from 1 through 65535"
	RepositoryURL string `json:"repositoryURL"`
	// +kubebuilder:validation:Pattern=`^[0-9a-f]{40}$`
	Commit string `json:"commit"`
}

// PluginSource selects one way to supply a plugin archive.
// +kubebuilder:validation:XValidation:rule="has(self.archiveConfigMapKeyRef) != has(self.git)",message="provide exactly one archiveConfigMapKeyRef or git source"
type PluginSource struct {
	// ArchiveConfigMapKeyRef selects raw archive bytes in ConfigMap.binaryData.
	ArchiveConfigMapKeyRef *KeyReference    `json:"archiveConfigMapKeyRef,omitempty"`
	Git                    *GitPluginSource `json:"git,omitempty"`
}

// OcePluginReleaseSpec pins both the reviewed release digest and the archive checksum.
type OcePluginReleaseSpec struct {
	ManagedSpec  `json:",inline"`
	NamespaceRef LocalReference `json:"namespaceRef"`
	Source       PluginSource   `json:"source"`
	// Digest identifies the reviewed release in OCE.
	// +kubebuilder:validation:Pattern=`^[0-9a-f]{64}$`
	Digest string `json:"digest"`
	// ArchiveSHA256 identifies the exact archive bytes.
	// +kubebuilder:validation:Pattern=`^[0-9a-f]{64}$`
	ArchiveSHA256    string `json:"archiveSha256"`
	MarketplaceEntry string `json:"marketplaceEntry,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status

// OcePluginRelease is the Schema for the ocepluginreleases API
type OcePluginRelease struct {
	metav1.TypeMeta `json:",inline"`

	// metadata is a standard object metadata
	// +optional
	metav1.ObjectMeta `json:"metadata,omitempty,omitzero"`

	// spec defines the desired state of OcePluginRelease
	// +required
	Spec OcePluginReleaseSpec `json:"spec"`

	// status defines the observed state of OcePluginRelease
	// +optional
	Status ResourceStatus `json:"status,omitempty,omitzero"`
}

// +kubebuilder:object:root=true

// OcePluginReleaseList contains a list of OcePluginRelease
type OcePluginReleaseList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []OcePluginRelease `json:"items"`
}

func init() {
	SchemeBuilder.Register(&OcePluginRelease{}, &OcePluginReleaseList{})
}
