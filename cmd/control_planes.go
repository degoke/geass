package main

import (
	"context"

	"k8s.io/client-go/rest"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/healthz"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	"github.com/degoke/geass/internal/controller"
)

// controlPlanesLeaderElectionID is the management cluster's lease. It differs from a customer cluster's.
const controlPlanesLeaderElectionID = "control-planes.geass.dev"

// runControlPlanes runs only the GeassControlPlane controller, on a management cluster. It runs no data migrations,
// no dashboard, and none of the controllers of a customer cluster.
func runControlPlanes(ctx context.Context, restConfig *rest.Config, probeAddr string, leaderElect bool) error {
	mgr, err := ctrl.NewManager(restConfig, ctrl.Options{
		Scheme:                        scheme,
		Metrics:                       metricsserver.Options{BindAddress: "0"},
		HealthProbeBindAddress:        probeAddr,
		LeaderElection:                leaderElect,
		LeaderElectionID:              controlPlanesLeaderElectionID,
		LeaderElectionReleaseOnCancel: true,
	})
	if err != nil {
		return err
	}
	if err := (&controller.GeassControlPlaneReconciler{
		Client: mgr.GetClient(),
		Scheme: mgr.GetScheme(),
	}).SetupWithManager(mgr); err != nil {
		return err
	}
	if err := mgr.AddHealthzCheck("healthz", healthz.Ping); err != nil {
		return err
	}
	if err := mgr.AddReadyzCheck("readyz", healthz.Ping); err != nil {
		return err
	}
	setupLog.Info("Starting control plane host")
	return mgr.Start(ctx)
}
