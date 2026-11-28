// Package probe 是探针：合成事务（真的跑一遍核心流程）和一致性检查。
package probe

import (
	"fmt"
	"time"
)

// Step 是探针里的一步，成功与否都记录，方便归因和出报告。
type Step struct {
	Name     string        `json:"name"`
	OK       bool          `json:"ok"`
	Duration time.Duration `json:"-"`
	Seconds  float64       `json:"seconds"`
	Error    string        `json:"error,omitempty"`
	Err      error         `json:"-"`
}

type Result struct {
	Steps []Step
}

func (r *Result) Failed() *Step {
	for i := range r.Steps {
		if !r.Steps[i].OK {
			return &r.Steps[i]
		}
	}
	return nil
}

func (r *Result) OK() bool { return r.Failed() == nil }

func (r *Result) Summary() string {
	if f := r.Failed(); f != nil {
		return fmt.Sprintf("step %q failed: %s", f.Name, f.Error)
	}
	return "all steps passed"
}

// run 执行一步并记录结果。
func (r *Result) run(name string, fn func() error) bool {
	t0 := time.Now()
	err := fn()
	st := Step{Name: name, OK: err == nil, Duration: time.Since(t0), Err: err}
	st.Seconds = st.Duration.Seconds()
	if err != nil {
		st.Error = err.Error()
		if len(st.Error) > 800 {
			st.Error = st.Error[:800] + "…"
		}
	}
	r.Steps = append(r.Steps, st)
	return err == nil
}
