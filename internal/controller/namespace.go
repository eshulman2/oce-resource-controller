package controller

import (
	"errors"

	api "github.com/eshulman2/oce-resource-controller/api/v1alpha1"
	"github.com/eshulman2/oce-resource-controller/internal/oce"
)

func (s *session) syncNamespace(spec api.OceNamespaceSpec) error {
	var n *oce.Namespace
	var err error
	if id := s.id(); id != "" {
		n, err = s.remote.GetNamespace(s.ctx, id)
		if errors.Is(err, oce.ErrNotFound) && s.deleting {
			return s.absent("DeleteNamespace")
		}
		if err != nil {
			return err
		}
		if n.Name != spec.Name || n.ExistingNamespace != spec.ExistingNamespace {
			return replacement
		}
	} else {
		list, err := s.remote.ListNamespaces(s.ctx)
		if err != nil {
			return err
		}
		for _, item := range list {
			if item.Name == spec.Name {
				return conflict
			}
		}
		if err := s.begin("CreateNamespace"); err != nil {
			return err
		}
		n, err = s.remote.CreateNamespace(s.ctx, oce.CreateNamespaceRequest{Name: spec.Name, ExistingNamespace: spec.ExistingNamespace})
		if err = s.admitted(err); err != nil {
			return err
		}
	}
	s.status.RemoteID = n.ID
	s.status.RemoteNamespaceID = n.ID
	if s.deleting {
		if n.Status == "deleting" {
			return s.waitAfterDelete("DeleteNamespace", nil)
		}
		return problem("DeletionBlocked", "OCE namespace deletion can cascade to seeded resources and archives. Remove the namespace separately after checking dependencies.")
	}
	switch n.Status {
	case "ready":
		return nil
	case "failed":
		return problem("ProvisioningFailed", "Inspect namespace provisioning in OCE.")
	default:
		return observing
	}
}
