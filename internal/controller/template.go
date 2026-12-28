package controller

import (
	"errors"
	"slices"

	api "github.com/eshulman2/oce-resource-controller/api/v1alpha1"
	"github.com/eshulman2/oce-resource-controller/internal/oce"
)

func (s *session) syncTemplate(spec api.OceConnectionTemplateSpec) error {
	ns := s.status.RemoteNamespaceID
	want := make([]oce.Destination, len(spec.Destinations))
	for i, d := range spec.Destinations {
		want[i] = oce.Destination(d)
	}
	if s.id() == "" {
		list, err := s.remote.ListConnectionTemplates(s.ctx)
		if err != nil {
			return err
		}
		for _, item := range list {
			if item.DisplayName == spec.DisplayName && (item.NamespaceID == ns || item.NamespaceID == "") {
				return conflict
			}
		}
		if err := s.begin("CreateTemplate"); err != nil {
			return err
		}
		created, err := s.remote.CreateConnectionTemplate(s.ctx, oce.CreateConnectionTemplateRequest{DisplayName: spec.DisplayName, NamespaceID: ns, Destinations: want})
		if err = s.admitted(err); err != nil {
			return err
		}
		s.status.RemoteID = created.ID
		return observing
	}
	t, err := s.remote.GetConnectionTemplate(s.ctx, s.id())
	if errors.Is(err, oce.ErrNotFound) && s.deleting {
		return s.absent("DeleteTemplate")
	}
	if err != nil {
		return err
	}
	if t.NamespaceID != ns {
		return mismatch
	}
	if t.Current.Mode != "static" || s.status.RemoteID == "" && t.DisplayName != spec.DisplayName {
		return replacement
	}
	if s.deleting {
		return s.waitAfterDelete("DeleteTemplate", s.remote.DeleteConnectionTemplate(s.ctx, t.ID))
	}
	if s.status.RemoteID == "" {
		s.status.RemoteID = t.ID
		return observing
	}
	patch := oce.UpdateConnectionTemplateRequest{}
	if t.DisplayName != spec.DisplayName {
		patch.DisplayName = spec.DisplayName
	}
	if !slices.Equal(t.Current.Destinations, want) {
		patch.Destinations = want
	}
	if patch.DisplayName == "" && patch.Destinations == nil {
		return nil
	}
	updated, err := s.remote.UpdateConnectionTemplate(s.ctx, t.ID, patch)
	if err != nil {
		return err
	}
	if updated.NamespaceID != ns {
		return mismatch
	}
	return observing
}
