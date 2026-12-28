package controller

import (
	"testing"
	"time"
)

func TestManagerNamespaceScope(t *testing.T) {
	opts, err := ManagerOptions("team-one", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := opts.Cache.DefaultNamespaces["team-one"]; !ok || len(opts.Cache.DefaultNamespaces) != 1 {
		t.Errorf("cache namespace configuration: %v", opts.Cache.DefaultNamespaces)
	}
	if opts.LeaderElectionNamespace != "team-one" {
		t.Errorf("lease namespace: %q", opts.LeaderElectionNamespace)
	}
}

func TestInvalidWatchSettings(t *testing.T) {
	for _, tc := range []struct {
		namespace string
		poll      time.Duration
	}{
		{"", time.Minute}, {"team,other", time.Minute}, {"team", 0}, {"team", -1},
	} {
		if _, err := ManagerOptions(tc.namespace, tc.poll); err == nil {
			t.Errorf("accepted namespace %q with interval %s", tc.namespace, tc.poll)
		}
	}
}
