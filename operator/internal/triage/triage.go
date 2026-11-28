// Package triage 判断一次失败是环境问题还是代码问题。归因要保守：拿不准就是 unknown，不去改代码。
package triage

import (
	"errors"
	"regexp"
	"strings"

	"github.com/xiaobaowan1988/zadig-fake/operator/internal/zlite"
)

type Category string

const (
	Environment Category = "environment"  // 依赖不可用、资源不足、镜像拉不到等：只处理或报警，不动代码
	Code        Category = "code"         // 接口行为不符合契约：可能是代码缺陷
	Consistency Category = "consistency"  // 状态不一致 / 残留：运维类修复
	ProbeConfig Category = "probe-config" // 探针引用了不存在的东西（配置错了），不是被测系统的缺陷
	Unknown     Category = "unknown"
)

type Verdict struct {
	Category Category
	Reason   string
	// 建议的动作：只是建议，operator 第一版不自动执行
	Suggestion string
}

var envPatterns = regexp.MustCompile(`(?i)connection refused|no such host|i/o timeout|dial tcp|context deadline exceeded|ImagePullBackOff|ErrImagePull|Terminating|insufficient|no route to host|unexpected EOF|TLS handshake|too many requests|did not become running|did not reach|did not finish in time`)

var refersToMissingInput = regexp.MustCompile(`(?i)"[^"]*" not found|not found|does not exist|is required`)

// Classify 根据失败的步骤和错误给出判断。
func Classify(step string, err error) Verdict {
	if err == nil {
		return Verdict{Category: Unknown, Reason: "no error"}
	}
	msg := err.Error()
	switch step {
	case "health":
		return Verdict{Environment, "zadig-lite is not reachable", "check that the zadig-lite pod is running and its Service is reachable"}
	case "env-namespaces", "stuck-tasks", "leftover-probe-namespaces", "namespace-removed", "env-gone":
		return Verdict{Consistency, "recorded state and cluster state disagree", "clean up the leftover resources or re-sync the record"}
	}
	var ae *zlite.APIError
	if errors.As(err, &ae) {
		switch {
		case ae.Status >= 500:
			if envPatterns.MatchString(ae.Body) {
				return Verdict{Environment, "server error caused by a dependency problem", "check the dependency named in the error body"}
			}
			return Verdict{Code, "server returned " + http5xx(ae.Status) + " for a valid request", "reproduce with a failing test, then fix the handler"}
		case ae.Status >= 400:
			// 探针发的是合法请求，4xx 说明接口行为变了（契约被破坏），或者探针配置有误
			if strings.Contains(strings.ToLower(ae.Body), "not found") && ae.Method == "GET" && strings.Contains(ae.Path, "/openapi/environments/") {
				return Verdict{Consistency, "the environment record disappeared", "check whether the environment was deleted by another actor"}
			}
			if refersToMissingInput.MatchString(ae.Body) {
				return Verdict{ProbeConfig, "the probe references something that does not exist or is invalid: " + ae.Body, "fix the HealthProbe spec (cluster, registry, services, workflow)"}
			}
			return Verdict{Code, "a valid request was rejected with " + http4xx(ae.Status), "check whether the API contract changed; also verify the probe spec"}
		}
	}
	if strings.Contains(msg, "unexpected response shape") {
		return Verdict{Code, "response body no longer matches the contract", "reproduce with a contract test, then fix the response"}
	}
	if envPatterns.MatchString(msg) {
		return Verdict{Environment, "infrastructure or dependency problem", "check the cluster, registry and object storage"}
	}
	if strings.Contains(msg, "ended with status") {
		return Verdict{Unknown, "the workflow ran but failed; look at the job error before deciding", "inspect the task logs"}
	}
	return Verdict{Unknown, "could not classify", "needs a human to look"}
}

func http5xx(s int) string { return "HTTP " + itoa(s) }
func http4xx(s int) string { return "HTTP " + itoa(s) }
func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}
