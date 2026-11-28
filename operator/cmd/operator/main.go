package main

import (
	"flag"
	"net/http"
	"os"

	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"

	"github.com/xiaobaowan1988/zadig-fake/operator/internal/controller"
)

func main() {
	var metrics, health string
	var leader bool
	flag.StringVar(&metrics, "metrics-bind-address", ":8085", "metrics 监听地址")
	flag.StringVar(&health, "health-probe-bind-address", ":8086", "健康检查监听地址")
	flag.BoolVar(&leader, "leader-elect", false, "多副本时开启选主")
	flag.Parse()
	ctrl.SetLogger(zap.New())
	log := ctrl.Log.WithName("setup")

	scheme := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(scheme)
	cfg := ctrl.GetConfigOrDie()
	mgr, err := ctrl.NewManager(cfg, ctrl.Options{Scheme: scheme, HealthProbeBindAddress: health, LeaderElection: leader, LeaderElectionID: "zadig-operator.ops.zadig-lite.io"})
	if err != nil {
		log.Error(err, "cannot create the manager")
		os.Exit(1)
	}
	kc, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		log.Error(err, "cannot create the kubernetes client")
		os.Exit(1)
	}
	if err := (&controller.HealthProbeReconciler{Client: mgr.GetClient(), KC: kc, Recorder: mgr.GetEventRecorderFor("zadig-operator")}).SetupWithManager(mgr); err != nil {
		log.Error(err, "cannot set up the controller")
		os.Exit(1)
	}
	_ = mgr.AddHealthzCheck("healthz", func(_ *http.Request) error { return nil })
	_ = mgr.AddReadyzCheck("readyz", func(_ *http.Request) error { return nil })
	log.Info("starting")
	if err := mgr.Start(ctrl.SetupSignalHandler()); err != nil {
		log.Error(err, "manager exited")
		os.Exit(1)
	}
}
