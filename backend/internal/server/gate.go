package server

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/xiaobaowan1988/zadig-fake/backend/internal/httpx"
)

// 阶段闸门：人工审批（approval）和人工执行（manual_exec）。运行到该阶段时任务停下来，等 API 放行。
const (
	stWaitApprove = "waitforapprove"
	stPause       = "pause"
	stReject      = "reject"
)

type gateDecision struct {
	Approve bool
	User    string
	Comment string
}

var (
	gateMu sync.Mutex
	gates  = map[string]chan gateDecision{}
)

func gateKey(wf string, id int64, stage, kind string) string {
	return fmt.Sprintf("%s#%d#%s#%s", wf, id, stage, kind)
}

func openGate(key string) chan gateDecision {
	gateMu.Lock()
	defer gateMu.Unlock()
	ch := make(chan gateDecision, 32)
	gates[key] = ch
	return ch
}

func closeGate(key string) {
	gateMu.Lock()
	delete(gates, key)
	gateMu.Unlock()
}

func sendGate(key string, d gateDecision) bool {
	gateMu.Lock()
	ch, ok := gates[key]
	gateMu.Unlock()
	if !ok {
		return false
	}
	select {
	case ch <- d:
		return true
	default:
		return false
	}
}

func userList(v any) []map[string]any {
	out := []map[string]any{}
	for _, x := range asList(v) {
		if m, ok := x.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

func userMatches(list []map[string]any, user string) bool {
	for _, u := range list {
		if jstr(u, "user_name") == user || jstr(u, "user_id") == user {
			return true
		}
	}
	return false
}

// waitGates 在阶段开始前处理人工执行和审批；返回空串表示放行，否则是阶段的最终状态。
func (s *Server) waitGates(ctx context.Context, tc *TaskCtx, si int, st map[string]any) (string, string) {
	name := jstr(st, "name")
	if me, ok := st["manual_exec"].(map[string]any); ok {
		if en, _ := me["enabled"].(bool); en {
			key := gateKey(tc.WfKey, tc.TaskID, name, "manual")
			ch := openGate(key)
			s.updateTask(tc.WfKey, tc.TaskID, func(t *Task) { t.Stages[si].Status, t.Stages[si].StartTime = stPause, now() })
			select {
			case d := <-ch:
				closeGate(key)
				s.updateTask(tc.WfKey, tc.TaskID, func(t *Task) {
					m, _ := t.Stages[si].ManualExec.(map[string]any)
					if m == nil {
						m = map[string]any{}
					}
					m["enabled"], m["excuted"], m["manual_exector_id"], m["manual_exector_name"] = true, true, d.User, d.User
					t.Stages[si].ManualExec = m
				})
			case <-ctx.Done():
				closeGate(key)
				return stCancelled, ""
			}
		}
	}
	ap, ok := st["approval"].(map[string]any)
	if !ok {
		return "", ""
	}
	if en, _ := ap["enabled"].(bool); !en {
		return "", ""
	}
	if t := jstr(ap, "type"); t != "" && t != "native" {
		return stFailed, fmt.Sprintf("approval type %q is not supported (only native approval)", t)
	}
	na, _ := ap["native_approval"].(map[string]any)
	users := userList(na["approve_users"])
	needed := int(jnum(na["needed_approvers"]))
	if needed <= 0 {
		needed = 1
	}
	if needed > len(users) && len(users) > 0 {
		needed = len(users)
	}
	timeout := time.Duration(jnum(na["timeout"])) * time.Minute
	if timeout <= 0 {
		timeout = time.Hour
	}
	key := gateKey(tc.WfKey, tc.TaskID, name, "approve")
	ch := openGate(key)
	defer closeGate(key)
	record := func(status string, approved []map[string]any) {
		s.updateTask(tc.WfKey, tc.TaskID, func(t *Task) {
			a := map[string]any{}
			for k, v := range ap {
				a[k] = v
			}
			a["status"] = status
			n := map[string]any{}
			for k, v := range na {
				n[k] = v
			}
			n["approve_users"] = approvedUsers(users, approved)
			a["native_approval"] = n
			if status != "" && status != stWaitApprove {
				a["end_time"] = now()
			}
			t.Stages[si].Approval = a
		})
	}
	s.updateTask(tc.WfKey, tc.TaskID, func(t *Task) { t.Stages[si].Status, t.Stages[si].StartTime = stWaitApprove, now() })
	record(stWaitApprove, nil)
	approvedBy := []map[string]any{}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		select {
		case d := <-ch:
			if len(users) > 0 && d.User != "admin" && !userMatches(users, d.User) {
				continue // 不在审批人名单里
			}
			dup := false
			for _, a := range approvedBy {
				if jstr(a, "user_name") == d.User {
					dup = true
				}
			}
			if dup {
				continue
			}
			rec := map[string]any{"user_name": d.User, "user_id": d.User, "comment": d.Comment, "operation_time": now(), "reject_or_approve": map[bool]string{true: "approve", false: "reject"}[d.Approve]}
			approvedBy = append(approvedBy, rec)
			if !d.Approve {
				record(stReject, approvedBy)
				return stReject, "approval rejected by " + d.User
			}
			record(stWaitApprove, approvedBy)
			if len(approvedBy) >= needed {
				record(stPassed, approvedBy)
				return "", ""
			}
		case <-timer.C:
			record(stTimeout, approvedBy)
			return stTimeout, "approval timed out"
		case <-ctx.Done():
			record(stCancelled, approvedBy)
			return stCancelled, ""
		}
	}
}

func approvedUsers(users, approved []map[string]any) []any {
	out := []any{}
	seen := map[string]bool{}
	for _, a := range approved {
		seen[jstr(a, "user_name")] = true
		out = append(out, a)
	}
	for _, u := range users {
		if !seen[jstr(u, "user_name")] {
			out = append(out, u)
		}
	}
	return out
}

func jnum(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case int:
		return float64(n)
	case int64:
		return float64(n)
	}
	return 0
}

func (s *Server) routesGates(r *httpx.Router) {
	const wf = "/openapi/workflows/custom"
	r.POST(wf+"/task/approve", func(c *httpx.Ctx) error {
		var req struct {
			StageName string `json:"stage_name"`
			Workflow  string `json:"workflow_key"`
			TaskID    int64  `json:"task_id"`
			Approve   bool   `json:"approve"`
			Comment   string `json:"comment"`
		}
		if err := c.Bind(&req); err != nil {
			return err
		}
		if req.Workflow == "" || req.StageName == "" || req.TaskID == 0 {
			return httpx.BadRequest("workflow_key, task_id and stage_name are required")
		}
		if !sendGate(gateKey(req.Workflow, req.TaskID, req.StageName, "approve"), gateDecision{req.Approve, c.User, req.Comment}) {
			return httpx.BadRequest("stage %q of task %d is not waiting for approval", req.StageName, req.TaskID)
		}
		return c.Success()
	})
	r.GET(wf+"/:name/task/:taskID/manual-exec", func(c *httpx.Ctx) error {
		t, err := s.getTask(c.Param("name"), int64(atoi(c.Param("taskID"))))
		if err != nil {
			return err
		}
		resp := map[string]any{"project_key": t.ProjectKey, "workflow_key": t.WorkflowKey, "task_id": t.TaskID, "status": t.Status, "stage_name": "", "can_execute": false, "executors": []any{}}
		for _, st := range t.Stages {
			if st.Status == stPause {
				resp["stage_name"], resp["can_execute"] = st.Name, true
				if m, ok := st.ManualExec.(map[string]any); ok {
					execs := []any{}
					for _, u := range userList(m["manual_exec_users"]) {
						execs = append(execs, map[string]any{"type": "user", "user_id": u["user_id"], "user_name": u["user_name"]})
					}
					resp["executors"] = execs
				}
				break
			}
		}
		return c.OK(resp)
	})
	r.POST(wf+"/:name/task/:taskID/manual-exec", func(c *httpx.Ctx) error {
		var req struct {
			StageName string `json:"stage_name"`
		}
		if err := c.Bind(&req); err != nil {
			return err
		}
		id := int64(atoi(c.Param("taskID")))
		t, err := s.getTask(c.Param("name"), id)
		if err != nil {
			return err
		}
		if req.StageName == "" {
			for _, st := range t.Stages {
				if st.Status == stPause {
					req.StageName = st.Name
				}
			}
		}
		if !sendGate(gateKey(t.WorkflowKey, id, req.StageName, "manual"), gateDecision{Approve: true, User: c.User}) {
			return httpx.BadRequest("task %d is not waiting for manual execution", id)
		}
		return c.OK(map[string]any{"project_key": t.ProjectKey, "workflow_key": t.WorkflowKey, "task_id": id, "status": stRunning, "stage_name": req.StageName})
	})
}

func atoi(s string) int {
	n := 0
	fmt.Sscan(strings.TrimSpace(s), &n)
	return n
}
