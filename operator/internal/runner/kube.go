package runner

import (
	"context"
	"io"
	"strings"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

// Kube 在沙箱命名空间里用 Job 运行 fixer。沙箱的约束：
//   - 不挂载 ServiceAccount token：Job 里的代码拿不到任何集群凭据
//   - 非 root、丢掉全部 capabilities、seccomp RuntimeDefault、不允许提权
//   - 只有显式列出的 Secret 才会注入（agent 阶段只有 Anthropic key 和只读 token；verify 阶段没有 Anthropic key）
//   - 有 activeDeadlineSeconds，不重试，结束后自动清理
//   - 网络出口要靠沙箱命名空间里的 NetworkPolicy 限制（见 config/manager/sandbox.yaml）
type Kube struct {
	KC        kubernetes.Interface
	Namespace string
	Image     string
}

const (
	labelKey       = "ops.zadig-lite.io/fix-run"
	maxLogBytes    = 256 * 1024
	defaultTimeout = 1800
)

func jobName(s Spec) string {
	name := "fix-" + s.Name
	if len(name) > 52 {
		name = name[:52]
	}
	return strings.TrimRight(name, "-.")
}

// BuildJob 只负责"生成 Job 的样子"，方便单元测试检查沙箱约束。
func (k *Kube) BuildJob(s Spec) (*batchv1.Job, *corev1.ConfigMap) {
	name := jobName(s)
	cmName := name + "-in"
	var cm *corev1.ConfigMap
	if len(s.Inputs) > 0 {
		cm = &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: cmName, Namespace: k.Namespace, Labels: map[string]string{labelKey: "true"}}, Data: map[string]string{}}
		for n, c := range s.Inputs {
			cm.Data[n] = c
		}
	}
	args := make([]string, len(s.Args))
	for i, a := range s.Args {
		args[i] = strings.ReplaceAll(a, "{{inputs}}", "/inputs")
	}
	args = append(args, "--work", "/workspace")
	var env []corev1.EnvVar
	for kk, v := range s.Env {
		env = append(env, corev1.EnvVar{Name: kk, Value: v})
	}
	for _, se := range s.SecretEnv {
		env = append(env, corev1.EnvVar{Name: se.Env, ValueFrom: &corev1.EnvVarSource{SecretKeyRef: &corev1.SecretKeySelector{LocalObjectReference: corev1.LocalObjectReference{Name: se.Secret}, Key: se.Key}}})
	}
	deadline := s.Timeout
	if deadline <= 0 {
		deadline = defaultTimeout
	}
	zero, ttl := int32(0), int32(3600)
	no, yes := false, true
	user := int64(65532)
	vols := []corev1.Volume{{Name: "workspace", VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{SizeLimit: resource.NewQuantity(2<<30, resource.BinarySI)}}}}
	mounts := []corev1.VolumeMount{{Name: "workspace", MountPath: "/workspace"}}
	if cm != nil {
		vols = append(vols, corev1.Volume{Name: "inputs", VolumeSource: corev1.VolumeSource{ConfigMap: &corev1.ConfigMapVolumeSource{LocalObjectReference: corev1.LocalObjectReference{Name: cmName}}}})
		mounts = append(mounts, corev1.VolumeMount{Name: "inputs", MountPath: "/inputs", ReadOnly: true})
	}
	job := &batchv1.Job{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: k.Namespace, Labels: map[string]string{labelKey: "true"}},
		Spec: batchv1.JobSpec{
			BackoffLimit: &zero, ActiveDeadlineSeconds: &deadline, TTLSecondsAfterFinished: &ttl,
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{labelKey: "true"}},
				Spec: corev1.PodSpec{
					RestartPolicy:                corev1.RestartPolicyNever,
					AutomountServiceAccountToken: &no,
					EnableServiceLinks:           &no,
					SecurityContext: &corev1.PodSecurityContext{RunAsNonRoot: &yes, RunAsUser: &user, RunAsGroup: &user, FSGroup: &user,
						SeccompProfile: &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault}},
					Containers: []corev1.Container{{
						Name: "fixer", Image: k.Image, Command: []string{"/fixer"}, Args: args, Env: env, VolumeMounts: mounts,
						SecurityContext: &corev1.SecurityContext{AllowPrivilegeEscalation: &no, Capabilities: &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}}},
						Resources: corev1.ResourceRequirements{
							Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("500m"), corev1.ResourceMemory: resource.MustParse("1Gi")},
							Limits:   corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("2"), corev1.ResourceMemory: resource.MustParse("4Gi")},
						},
					}},
					Volumes: vols,
				},
			},
		},
	}
	return job, cm
}

func (k *Kube) Start(ctx context.Context, s Spec) (string, error) {
	job, cm := k.BuildJob(s)
	if cm != nil {
		if _, err := k.KC.CoreV1().ConfigMaps(k.Namespace).Create(ctx, cm, metav1.CreateOptions{}); err != nil {
			return "", err
		}
	}
	if _, err := k.KC.BatchV1().Jobs(k.Namespace).Create(ctx, job, metav1.CreateOptions{}); err != nil {
		return "", err
	}
	return job.Name, nil
}

func (k *Kube) Poll(ctx context.Context, handle string) (State, error) {
	job, err := k.KC.BatchV1().Jobs(k.Namespace).Get(ctx, handle, metav1.GetOptions{})
	if err != nil {
		return State{}, err
	}
	var finished, failed bool
	var reason string
	for _, c := range job.Status.Conditions {
		if c.Status != corev1.ConditionTrue {
			continue
		}
		switch c.Type {
		case batchv1.JobComplete:
			finished = true
		case batchv1.JobFailed:
			finished, failed, reason = true, true, c.Reason+": "+c.Message
		}
	}
	if !finished {
		return State{}, nil
	}
	st := State{Done: true, Failed: failed, Reason: reason}
	pods, err := k.KC.CoreV1().Pods(k.Namespace).List(ctx, metav1.ListOptions{LabelSelector: "job-name=" + handle})
	if err == nil && len(pods.Items) > 0 {
		rc, err := k.KC.CoreV1().Pods(k.Namespace).GetLogs(pods.Items[0].Name, &corev1.PodLogOptions{LimitBytes: ptr(int64(maxLogBytes))}).Stream(ctx)
		if err == nil {
			defer rc.Close()
			b, _ := io.ReadAll(io.LimitReader(rc, maxLogBytes))
			st.Output = LastJSONLine(string(b))
		}
	}
	if st.Output != "" {
		st.Failed = false // fixer 给出了结论，哪怕退出码不是 0
	}
	return st, nil
}

func (k *Kube) Cleanup(ctx context.Context, handle string) {
	bg := metav1.DeletePropagationBackground
	_ = k.KC.BatchV1().Jobs(k.Namespace).Delete(ctx, handle, metav1.DeleteOptions{PropagationPolicy: &bg})
	_ = k.KC.CoreV1().ConfigMaps(k.Namespace).Delete(ctx, handle+"-in", metav1.DeleteOptions{})
}

func ptr[T any](v T) *T { return &v }

var _ Runner = (*Kube)(nil)
var _ Runner = (*Local)(nil)
