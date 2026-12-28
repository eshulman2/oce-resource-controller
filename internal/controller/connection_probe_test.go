package controller

import (
	"encoding/json"
	"fmt"
	"testing"
)

// Configure the public JSON field so the regression fails on the actual HTTP
// route used by reconciliation, rather than a missing Go struct field.
func namespaceProbe(t *testing.T, f *fixture) {
	t.Helper()
	raw, err := json.Marshal(f.conn.Spec)
	if err != nil {
		t.Fatal(err)
	}
	var spec map[string]any
	if err := json.Unmarshal(raw, &spec); err != nil {
		t.Fatal(err)
	}
	spec["probeNamespaceID"] = nsID
	raw, err = json.Marshal(spec)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &f.conn.Spec); err != nil {
		t.Fatal(err)
	}
	f.save(f.conn)
}

func TestConnectionNamespaceProbe(t *testing.T) {
	f := setup(t)
	namespaceProbe(t, f)
	f.expect("GET "+root, 200, remoteNS())
	f.run(f.conn)
	readyReason(t, f.conn.Status, "Ready")
}

func TestConnectionNamespaceProbeDoesNotFallBackToListing(t *testing.T) {
	for _, status := range []int{401, 403, 404} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			f := setup(t)
			namespaceProbe(t, f)
			f.expect("GET "+root, status, nil)
			f.run(f.conn)
			want := "AccessDenied"
			if status == 404 {
				want = "RemoteNotFound"
			}
			readyReason(t, f.conn.Status, want)
		})
	}
}

func TestConnectionWithoutNamespaceProbeStillListsNamespaces(t *testing.T) {
	f := setup(t)
	f.expect("GET /namespaces", 200, []any{remoteNS()})
	f.run(f.conn)
	readyReason(t, f.conn.Status, "Ready")
}

func TestConnectionNamespaceProbeRejectsDifferentNamespace(t *testing.T) {
	f := setup(t)
	namespaceProbe(t, f)
	wrong := remoteNS()
	wrong.ID = "ns_11111111-1111-4111-8111-111111111111"
	f.expect("GET "+root, 200, wrong)
	f.run(f.conn)
	readyReason(t, f.conn.Status, "InvalidResponse")
}
