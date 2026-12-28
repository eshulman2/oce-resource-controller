package controller

import (
	"errors"
	"time"

	"k8s.io/apimachinery/pkg/util/validation"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"
)

// ManagerOptions confines cache watches and the election lease to one Kubernetes namespace.
func ManagerOptions(namespace string, pollInterval time.Duration) (ctrl.Options, error) {
	if len(validation.IsDNS1123Label(namespace)) > 0 {
		return ctrl.Options{}, errors.New("watch-namespace must be a Kubernetes namespace name")
	}
	if pollInterval <= 0 {
		return ctrl.Options{}, errors.New("poll-interval must be positive")
	}
	return ctrl.Options{
		Cache:                   cache.Options{DefaultNamespaces: map[string]cache.Config{namespace: {}}},
		LeaderElectionNamespace: namespace,
		LeaderElectionID:        "oce-resource-controller.oce.openclaw.dev",
		Metrics:                 metricsserver.Options{BindAddress: "0"},
	}, nil
}
