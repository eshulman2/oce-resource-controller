package v1alpha1

import (
	"encoding/json"
	"testing"
)

func TestOptionalManagementRoundTrip(t *testing.T) {
	for _, raw := range []string{`{}`, `{"networkPolicy":{"additions":[]},"automations":[]}`} {
		var spec OceAgentSpec
		if err := json.Unmarshal([]byte(raw), &spec); err != nil {
			t.Fatal(err)
		}
		data, err := json.Marshal(spec.DeepCopy())
		if err != nil {
			t.Fatal(err)
		}
		var actual map[string]json.RawMessage
		if err := json.Unmarshal(data, &actual); err != nil {
			t.Fatal(err)
		}
		if raw == "{}" {
			if actual["networkPolicy"] != nil || actual["automations"] != nil {
				t.Errorf("unintended management: %s", data)
			}
		} else if string(actual["networkPolicy"]) != `{"additions":[]}` || string(actual["automations"]) != "[]" {
			t.Errorf("lost explicit clear: %s", data)
		}
	}
}

func TestEditingGateTriState(t *testing.T) {
	for _, raw := range []string{`{"additions":[]}`, `{"editingEnabled":false,"additions":[]}`, `{"editingEnabled":true,"additions":[]}`} {
		var p AgentNetworkPolicy
		if err := json.Unmarshal([]byte(raw), &p); err != nil {
			t.Fatal(err)
		}
		saved, err := json.Marshal(p.DeepCopy())
		if err != nil || string(saved) != raw {
			t.Errorf("got %s, want %s, err %v", saved, raw, err)
		}
	}
}
