package controller

import (
	"testing"

	"sigs.k8s.io/controller-runtime/pkg/client"

	api "github.com/eshulman2/oce-resource-controller/api/v1alpha1"
	"github.com/eshulman2/oce-resource-controller/internal/oce"
)

const ceilingPath = "/installation/sandbox-network-policy-ceiling"
const installationID = "ins_" + uuid

func ceiling(name string) *api.OceNetworkPolicyCeiling {
	c := &api.OceNetworkPolicyCeiling{ObjectMeta: metadata(name), Spec: api.OceNetworkPolicyCeilingSpec{ManagedSpec: managed(), Rules: []api.NetworkGrant{}}}
	c.Spec.AdoptID = installationID
	return c
}

func remoteRules() []oce.NetworkGrant {
	return []oce.NetworkGrant{{ID: "docs", Binary: "/usr/bin/curl", Host: "private-docs.example.org", Ports: []oce.PortRange{{From: 443, To: 443}}}}
}

func preview(field string, rules []oce.NetworkGrant) any {
	return map[string]any{"success": true, "data": map[string]any{field: rules}}
}

func expectVersion(t *testing.T, version int) func(map[string]any) {
	return func(body map[string]any) {
		if body["expectedVersion"] != float64(version) {
			t.Errorf("stale precondition, want version %d", version)
		}
	}
}

func TestCeilingOwnershipValidationAndBlockedDelete(t *testing.T) {
	c, duplicate := ceiling("owner"), ceiling("duplicate")
	f := setup(t, c, duplicate)
	found := false
	for _, k := range kinds {
		if _, ok := k.obj.(*api.OceNetworkPolicyCeiling); !ok {
			continue
		}
		found = true
		if requests, err := consumers(t.Context(), f.Client, k, f.conn); err != nil || len(requests) != 2 {
			t.Fatalf("missing connection watch: %v %v", requests, err)
		}
	}
	if !found {
		t.Fatal("ceiling controller not registered")
	}
	c.Spec.Suspend = true
	f.save(c)
	f.run(c)
	readyReason(t, c.Status, "Suspended")
	c.Spec.Suspend = false
	f.save(c)
	before := oce.NetworkPolicyCeiling{InstallationID: installationID, Version: 3, Rules: remoteRules()}
	f.expect("GET "+ceilingPath, 200, before)
	f.run(c)
	if c.Status.RemoteID != installationID || c.Status.CeilingVersion != 3 {
		t.Fatalf("missing adoption: %+v", c.Status)
	}
	f.run(duplicate)
	readyReason(t, duplicate.Status, "OwnershipConflict")
	f.expect("GET "+ceilingPath, 200, before)
	f.expect("POST "+ceilingPath+"/validate", 200, map[string]any{"success": false}, expectVersion(t, 3))
	f.run(c)
	readyReason(t, c.Status, "InvalidSpec")
	after := oce.NetworkPolicyCeiling{InstallationID: installationID, Version: 4, Rules: []oce.NetworkGrant{}}
	f.expect("GET "+ceilingPath, 200, before)
	f.expect("POST "+ceilingPath+"/validate", 200, preview("rules", after.Rules), expectVersion(t, 3))
	f.expect("PUT "+ceilingPath, 200, after, expectVersion(t, 3))
	f.run(c)
	readyReason(t, c.Status, "Progressing")
	f.expect("GET "+ceilingPath, 200, after)
	f.run(c)
	readyReason(t, c.Status, "Ready")
	if c.Status.CeilingVersion != 4 {
		t.Fatal("stale version")
	}
	c.Spec.ConnectionRef.Name = "elsewhere"
	f.save(c)
	if !references(c, f.conn) {
		t.Fatal("released old connection on retarget")
	}
	for _, obj := range []*api.OceNetworkPolicyCeiling{c, duplicate} {
		if err := f.Delete(t.Context(), obj); err != nil {
			t.Fatal(err)
		}
		f.run(obj)
		if err := f.Get(t.Context(), client.ObjectKeyFromObject(obj), obj); err != nil || len(obj.Finalizers) != 1 {
			t.Fatalf("lost finalizer: %v", err)
		}
		readyReason(t, obj.Status, "DeletionBlocked")
	}
}

func TestCeilingRequiresExistingMatchingInstallation(t *testing.T) {
	c := ceiling("ceiling")
	f := setup(t, c)
	f.expect("GET "+ceilingPath, 404, nil)
	f.run(c)
	readyReason(t, c.Status, "Unsupported")
	f.expect("GET "+ceilingPath, 200, oce.NetworkPolicyCeiling{InstallationID: "ins_11234567-0123-4123-8123-0123456789ab", Version: 1, Rules: remoteRules()})
	f.run(c)
	readyReason(t, c.Status, "ReplacementRequired")
	if c.Status.RemoteID != "" {
		t.Fatal("claimed an unrelated installation")
	}
}
