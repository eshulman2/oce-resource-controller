package controller

import (
	"errors"
	"maps"
	"unicode/utf8"

	api "github.com/eshulman2/oce-resource-controller/api/v1alpha1"
	"github.com/eshulman2/oce-resource-controller/internal/oce"
	core "k8s.io/api/core/v1"
)

func (s *session) syncSource(spec api.OceCredentialSourceSpec) error {
	st := s.status
	ns := st.RemoteNamespaceID
	if s.deleting {
		source, err := s.remote.GetCredentialSource(s.ctx, ns, st.RemoteID)
		if errors.Is(err, oce.ErrNotFound) {
			return s.absent("DeleteSource")
		}
		if err != nil {
			return err
		}
		if source.State == "deleting" {
			return s.waitAfterDelete("DeleteSource", nil)
		}
		return s.waitAfterDelete("DeleteSource", s.remote.DeleteCredentialSource(s.ctx, ns, st.RemoteID))
	}
	var templateID string
	var err error
	if spec.ConnectionTemplateRef != nil {
		templateID, err = s.reference(spec.ConnectionTemplateRef.Name, &api.OceConnectionTemplate{})
		if err != nil {
			return err
		}
	}
	var secret *core.Secret
	var material string
	if spec.SecretRef != nil {
		var value []byte
		secret, value, err = s.secret(*spec.SecretRef)
		if err != nil {
			return err
		}
		if !utf8.Valid(value) {
			return problem("InvalidSecret", "Provide UTF-8 static credential material.")
		}
		material = string(value)
	}
	observeSecret := func() {
		st.ObservedSecretUID = secret.UID
		st.ObservedSecretResourceVersion = secret.ResourceVersion
		st.ObservedSecretKey = spec.SecretRef.Key
	}
	if s.id() == "" {
		if secret == nil {
			return oce.ErrInvalid
		}
		list, err := s.remote.ListCredentialSources(s.ctx, ns)
		if err != nil {
			return err
		}
		for _, item := range list {
			if item.Name == spec.Name {
				return conflict
			}
		}
		if err := s.begin("CreateSource"); err != nil {
			return err
		}
		source, err := s.remote.CreateCredentialSource(s.ctx, ns, oce.CreateCredentialSourceRequest{Name: spec.Name, Config: spec.Config, ConnectionTemplateID: templateID, Secret: material})
		if err = s.admitted(err); err != nil {
			return err
		}
		st.RemoteID = source.ID
		observeSecret()
		return observing
	}
	source, err := s.remote.GetCredentialSource(s.ctx, ns, s.id())
	if err != nil {
		return err
	}
	// An ID-only reference owns no provider configuration or template link.
	// Exact source identity and namespace are verified by GetCredentialSource.
	metadataOnly := spec.AdoptID != "" && secret == nil && spec.Config == nil && spec.ConnectionTemplateRef == nil
	if source.Name != spec.Name || !metadataOnly && source.ConnectionTemplateID != templateID {
		return replacement
	}
	if source.Type != "static" && (secret != nil || spec.Config != nil) {
		return oce.ErrUnsupported
	}
	adopting := st.RemoteID == ""
	st.RemoteID = source.ID
	st.SourceType = source.Type
	st.HasConnectionTemplate = source.ConnectionTemplateID != ""
	if source.State != "ready" {
		return observing
	}
	patch := oce.UpdateCredentialSourceRequest{}
	// An externally supplied source may be referenced by ID alone. Secret-backed
	// declarations own the entire static config, including an empty desired map.
	if secret != nil && spec.Config == nil {
		spec.Config = map[string]string{}
	}
	if spec.Config != nil && !maps.Equal(source.Config, spec.Config) {
		patch.Config = &spec.Config
	} else if secret != nil && (st.ObservedSecretUID != secret.UID || st.ObservedSecretResourceVersion != secret.ResourceVersion || st.ObservedSecretKey != spec.SecretRef.Key) {
		// Provider changes and material replacement cannot share a PATCH.
		patch.Secret = &material
	} else {
		return nil
	}
	if adopting {
		return observing
	}
	if _, err := s.remote.UpdateCredentialSource(s.ctx, ns, source.ID, patch); err != nil {
		return err
	}
	if patch.Secret != nil {
		observeSecret()
	}
	return observing
}
