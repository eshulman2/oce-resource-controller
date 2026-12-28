package main

import (
	"flag"
	"fmt"
	"os"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/healthz"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"

	ocev1alpha1 "github.com/eshulman2/oce-resource-controller/api/v1alpha1"
	"github.com/eshulman2/oce-resource-controller/internal/controller"
)

func main() {
	namespace := flag.String("watch-namespace", os.Getenv("WATCH_NAMESPACE"), "Kubernetes namespace to watch (or set WATCH_NAMESPACE)")
	interval := flag.Duration("poll-interval", 30*time.Second, "fixed interval between remote observations")
	leaderElect := flag.Bool("leader-elect", false, "use a leader-election lease in the watched namespace")
	probeAddr := flag.String("health-probe-bind-address", ":8081", "address for health and readiness probes")
	flag.Parse()

	ctrl.SetLogger(zap.New())
	if err := run(*namespace, *interval, *leaderElect, *probeAddr); err != nil {
		ctrl.Log.WithName("manager").Error(err, "manager stopped")
		os.Exit(1)
	}
}

func run(namespace string, interval time.Duration, leaderElect bool, probeAddr string) error {
	options, err := controller.ManagerOptions(namespace, interval)
	if err != nil {
		return err
	}
	options.Scheme = runtime.NewScheme()
	utilruntime.Must(corev1.AddToScheme(options.Scheme))
	utilruntime.Must(ocev1alpha1.AddToScheme(options.Scheme))
	options.LeaderElection = leaderElect
	options.HealthProbeBindAddress = probeAddr

	config, err := ctrl.GetConfig()
	if err != nil {
		return fmt.Errorf("load Kubernetes configuration: %w", err)
	}
	manager, err := ctrl.NewManager(config, options)
	if err != nil {
		return fmt.Errorf("create manager: %w", err)
	}
	if err := controller.SetupControllers(manager, namespace, interval); err != nil {
		return fmt.Errorf("register OCE controllers: %w", err)
	}
	if err := manager.AddHealthzCheck("healthz", healthz.Ping); err != nil {
		return err
	}
	if err := manager.AddReadyzCheck("readyz", healthz.Ping); err != nil {
		return err
	}
	return manager.Start(ctrl.SetupSignalHandler())
}
