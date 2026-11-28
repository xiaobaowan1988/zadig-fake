package main

import (
	"context"
	"flag"
	"net/http"
	"os"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"

	"github.com/xiaobaowan1988/zadig-fake/operator/internal/controller"
	"github.com/xiaobaowan1988/zadig-fake/operator/internal/runner"
)

func main() {
	var metrics, health string
	var leader bool
	var fixRunner, fixerBin, fixerImage, sandboxNS string
	flag.StringVar(&metrics, "metrics-bind-address", ":8085", "metrics 监听地址")
	flag.StringVar(&health, "health-probe-bind-address", ":8086", "健康检查监听地址")
	flag.BoolVar(&leader, "leader-elect", false, "多副本时开启选主")
	flag.StringVar(&fixRunner, "fixer-runner", "", "运行 fixer 的方式：local（本机子进程，调试用）或 job（沙箱命名空间里的 Job）；留空则不启用 Agent 修复")
	flag.StringVar(&fixerBin, "fixer-bin", "/usr/local/bin/fixer", "local 模式下 fixer 的路径")
	flag.StringVar(&fixerImage, "fixer-image", "", "job 模式下 fixer 的镜像")
	flag.StringVar(&sandboxNS, "sandbox-namespace", "zadig-ops-sandbox", "job 模式下运行 fixer 的命名空间")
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
	if fixRunner != "" {
		var rn runner.Runner
		switch fixRunner {
		case "local":
			rn = &runner.Local{Bin: fixerBin, Resolve: func(ctx context.Context, se runner.SecretEnv) (string, error) {
				var sec corev1.Secret
				// local 模式没有沙箱：直接读 operator 所在命名空间里的 Secret（只用于本机调试）
				if err := mgr.GetAPIReader().Get(ctx, types.NamespacedName{Namespace: os.Getenv("POD_NAMESPACE"), Name: se.Secret}, &sec); err != nil {
					return "", err
				}
				return string(sec.Data[se.Key]), nil
			}}
		case "job":
			if fixerImage == "" {
				log.Error(nil, "--fixer-image is required with --fixer-runner=job")
				os.Exit(1)
			}
			rn = &runner.Kube{KC: kc, Namespace: sandboxNS, Image: fixerImage}
		default:
			log.Error(nil, "unknown --fixer-runner", "value", fixRunner)
			os.Exit(1)
		}
		if err := (&controller.FixProposalReconciler{Client: mgr.GetClient(), Runner: rn, Recorder: mgr.GetEventRecorderFor("zadig-operator-fix")}).SetupWithManager(mgr); err != nil {
			log.Error(err, "cannot set up the fix controller")
			os.Exit(1)
		}
	}
	_ = mgr.AddHealthzCheck("healthz", func(_ *http.Request) error { return nil })
	_ = mgr.AddReadyzCheck("readyz", func(_ *http.Request) error { return nil })
	log.Info("starting")
	if err := mgr.Start(ctrl.SetupSignalHandler()); err != nil {
		log.Error(err, "manager exited")
		os.Exit(1)
	}
}
