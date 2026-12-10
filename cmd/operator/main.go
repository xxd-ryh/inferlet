// inferlet-operator: watches InferenceService CRDs and materializes engine workloads.
package main

import (
	"flag"
	"log"
	"os"

	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/healthz"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	inferencev1alpha1 "github.com/xxd-ryh/inferlet/api/v1alpha1"
	"github.com/xxd-ryh/inferlet/internal/controller"
)

func main() {
	metricsAddr := flag.String("metrics-bind-address", ":8081", "operator metrics address")
	probeAddr := flag.String("health-probe-bind-address", ":8082", "health probe address")
	enableLeaderElection := flag.Bool("leader-elect", false, "enable leader election")
	flag.Parse()

	scheme := runtime.NewScheme()
	if err := clientgoscheme.AddToScheme(scheme); err != nil {
		log.Fatal(err)
	}
	if err := inferencev1alpha1.AddToScheme(scheme); err != nil {
		log.Fatal(err)
	}

	mgr, err := ctrl.NewManager(ctrl.GetConfigOrDie(), ctrl.Options{
		Scheme:                 scheme,
		Metrics:                metricsserver.Options{BindAddress: *metricsAddr},
		HealthProbeBindAddress: *probeAddr,
		LeaderElection:         *enableLeaderElection,
		LeaderElectionID:       "inferlet-operator.inferlet.io",
	})
	if err != nil {
		log.Fatal(err)
	}

	if err = (&controller.InferenceServiceReconciler{
		Client: mgr.GetClient(),
		Scheme: mgr.GetScheme(),
	}).SetupWithManager(mgr); err != nil {
		log.Fatal(err)
	}

	if err := mgr.AddHealthzCheck("healthz", healthz.Ping); err != nil {
		log.Fatal(err)
	}
	if err := mgr.AddReadyzCheck("readyz", healthz.Ping); err != nil {
		log.Fatal(err)
	}

	log.Printf("inferlet-operator starting (KUBECONFIG set: %v)", os.Getenv("KUBECONFIG") != "")
	if err := mgr.Start(ctrl.SetupSignalHandler()); err != nil {
		log.Fatal(err)
	}
}

// NOTE: for production, wrap the metrics server with filters.WithAuthenticationAndName
// (controller-runtime/pkg/metrics/filters) so /metrics is not world-readable in-cluster.
