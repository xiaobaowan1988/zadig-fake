package controller

import "sigs.k8s.io/controller-runtime/pkg/controller"

// 探针会跑很久（合成事务最长十几分钟），允许几个探针并行。
func ctrlOptions() controller.Options { return controller.Options{MaxConcurrentReconciles: 4} }
