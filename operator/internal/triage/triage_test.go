package triage

import (
	"errors"
	"fmt"
	"testing"

	"github.com/xiaobaowan1988/zadig-fake/operator/internal/zlite"
)

func TestClassify(t *testing.T) {
	api := func(m, p string, st int, body string) error {
		return &zlite.APIError{Method: m, Path: p, Status: st, Body: body}
	}
	cases := []struct {
		name string
		step string
		err  error
		want Category
	}{
		{"service down", "health", errors.New("connection refused"), Environment},
		{"leftover namespace", "leftover-probe-namespaces", errors.New("x"), Consistency},
		{"500 internal", "create-env", api("POST", "/openapi/environments", 500, `{"message":"Internal Error"}`), Code},
		{"500 caused by the dependency", "create-env", api("POST", "/openapi/environments", 500, `dial tcp 10.0.0.1:9000: connection refused`), Environment},
		{"400 on a valid request", "scale", api("POST", "/openapi/environments/scale", 400, `{"description":"bad field"}`), Code},
		{"400 registry not found = bad probe spec", "create-env", api("POST", "/openapi/environments", 400, `registry "x" not found`), ProbeConfig},
		{"env record vanished", "env-running", api("GET", "/openapi/environments/probe-1", 404, `environment not found`), Consistency},
		{"response shape changed", "env-running", fmt.Errorf("GET /x: unexpected response shape: json: cannot unmarshal"), Code},
		{"never became running", "env-running", errors.New("environment did not become running in time (after 3m0s)"), Environment},
		{"workflow failed", "workflow", errors.New("task 3 ended with status failed build: exit 1"), Unknown},
		{"something odd", "scale", errors.New("weird"), Unknown},
	}
	for _, c := range cases {
		if got := Classify(c.step, c.err).Category; got != c.want {
			t.Errorf("%s: got %s, want %s", c.name, got, c.want)
		}
	}
}
