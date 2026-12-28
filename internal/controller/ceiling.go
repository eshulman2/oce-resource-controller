package controller

import (
	"cmp"
	"errors"
	"reflect"
	"slices"

	api "github.com/eshulman2/oce-resource-controller/api/v1alpha1"
	"github.com/eshulman2/oce-resource-controller/internal/oce"
)

func networkGrants(in []api.NetworkGrant) []oce.NetworkGrant {
	if in == nil {
		return nil
	}
	out := make([]oce.NetworkGrant, len(in))
	for i, g := range in {
		ports := make([]oce.PortRange, len(g.Ports))
		for j, p := range g.Ports {
			ports[j] = oce.PortRange(p)
		}
		out[i] = oce.NetworkGrant{ID: g.ID, Host: g.Host, Binary: g.Binary, Ports: ports}
	}
	return out
}

// Grant identity and inclusive ranges matter. List order does not.
func canonicalGrants(in []oce.NetworkGrant) []oce.NetworkGrant {
	out := slices.Clone(in)
	slices.SortFunc(out, func(a, b oce.NetworkGrant) int { return cmp.Compare(a.ID, b.ID) })
	for i := range out {
		out[i].Ports = slices.Clone(out[i].Ports)
		slices.SortFunc(out[i].Ports, func(a, b oce.PortRange) int { return cmp.Or(cmp.Compare(a.From, b.From), cmp.Compare(a.To, b.To)) })
	}
	return out
}
func sameGrants(a, b []oce.NetworkGrant) bool {
	return reflect.DeepEqual(canonicalGrants(a), canonicalGrants(b))
}

func (s *session) syncCeiling(spec api.OceNetworkPolicyCeilingSpec) error {
	if spec.AdoptID == "" || spec.Rules == nil {
		return oce.ErrInvalid
	}
	c, err := s.remote.GetNetworkPolicyCeiling(s.ctx)
	if errors.Is(err, oce.ErrNotFound) {
		return oce.ErrUnsupported
	}
	if err != nil {
		return err
	}
	if c.InstallationID != spec.AdoptID {
		return replacement
	}
	st := s.status
	adopting := st.RemoteID == ""
	st.RemoteID, st.CeilingVersion = c.InstallationID, c.Version
	rules := networkGrants(spec.Rules)
	if sameGrants(c.Rules, rules) {
		return nil
	}
	if adopting {
		return observing
	} // Persist the verified installation before replacing its ceiling.
	admitted, err := s.remote.ValidateNetworkPolicyCeiling(s.ctx, c.Version, rules)
	if err != nil {
		return err
	}
	if !sameGrants(admitted, rules) {
		return oce.ErrProtocol
	}
	if _, err = s.remote.SaveNetworkPolicyCeiling(s.ctx, c.InstallationID, c.Version, admitted); err != nil {
		return err
	}
	return observing
}
