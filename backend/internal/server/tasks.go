package server

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"github.com/xiaobaowan1988/zadig-fake/backend/internal/httpx"
	"github.com/xiaobaowan1988/zadig-fake/backend/internal/store"
)

/* ------------------------------ 任务模型 ------------------------------ */

// 任务/阶段/任务项的状态，取值与 Zadig 一致。
const (
	stCreated   = "created"
	stQueued    = "queued"
	stRunning   = "running"
	stPassed    = "passed"
	stFailed    = "failed"
	stCancelled = "cancelled"
	stTimeout   = "timeout"
	stSkipped   = "skipped"
)

func isFinal(st string) bool {
	switch st {
	case stPassed, stFailed, stCancelled, stTimeout, stSkipped:
		return true
	}
	return false
}

type TaskJob struct {
	Name        string         `json:"name"`
	Key         string         `json:"key"`
	DisplayName string         `json:"display_name"`
	OriginName  string         `json:"origin_name"`
	Type        string         `json:"type"`
	Status      string         `json:"status"`
	Reverted    bool           `json:"reverted"`
	StartTime   int64          `json:"start_time"`
	EndTime     int64          `json:"end_time"`
	CostSeconds int64          `json:"cost_seconds"`
	Error       string         `json:"error"`
	Spec        map[string]any `json:"spec"`
	RetryCount  int            `json:"retry_count"`
	JobInfo     map[string]any `json:"job_info"`
}

type TaskStage struct {
	Name       string     `json:"name"`
	Status     string     `json:"status"`
	StartTime  int64      `json:"start_time"`
	EndTime    int64      `json:"end_time"`
	Parallel   bool       `json:"parallel"`
	ManualExec any        `json:"manual_exec"`
	Jobs       []*TaskJob `json:"jobs"`
	Error      string     `json:"error"`
}

type Task struct {
	TaskID       int64        `json:"task_id"`
	WorkflowKey  string       `json:"workflow_key"`
	WorkflowName string       `json:"workflow_name"`
	ProjectKey   string       `json:"project_key"`
	Params       []any        `json:"params"`
	Status       string       `json:"status"`
	Reverted     bool         `json:"reverted"`
	Remark       string       `json:"remark"`
	TaskCreator  string       `json:"task_creator"`
	TaskRevoker  string       `json:"task_revoker"`
	CreateTime   int64        `json:"create_time"`
	StartTime    int64        `json:"start_time"`
	EndTime      int64        `json:"end_time"`
	Stages       []*TaskStage `json:"stages"`
	IsRestart    bool         `json:"is_restart"`
	Debug        bool         `json:"debug"`
}

// taskSpec 是任务执行所需的、不对外返回的部分：运行当时的工作流快照（之后再改工作流不影响这次任务）和原始请求（重试用）。
type taskSpec struct {
	Workflow Workflow   `json:"workflow"`
	Request  RunRequest `json:"request"`
}

type RunParam struct {
	Name        string     `json:"name"`
	Type        string     `json:"type"`
	Value       string     `json:"value"`
	ChoiceValue []string   `json:"choice_value"`
	Repo        *RepoInput `json:"repo"`
}

type RunInput struct {
	JobName    string          `json:"job_name"`
	JobType    string          `json:"job_type"`
	Parameters json.RawMessage `json:"parameters"`
}

type RunRequest struct {
	WorkflowKey string     `json:"workflow_key"`
	ProjectKey  string     `json:"project_key"`
	Remark      string     `json:"remark"`
	Parameters  []RunParam `json:"parameters"`
	Inputs      []RunInput `json:"inputs"`
}

func taskID(wf string, id int64) string { return fmt.Sprintf("%s#%012d", wf, id) }

func (s *Server) getTask(wf string, id int64) (*Task, error) {
	var t Task
	ok, err := s.DB.Get("task", taskID(wf, id), &t)
	if err != nil {
		return nil, httpx.Internal(err)
	}
	if !ok {
		return nil, httpx.BadRequest("task %d of workflow %q not found", id, wf)
	}
	return &t, nil
}

var taskMu sync.Mutex // 任务文档的读改写都在这把锁里，避免并发的 job 互相覆盖

func (s *Server) saveTask(t *Task) {
	if err := s.DB.Put("task", taskID(t.WorkflowKey, t.TaskID), t.ProjectKey, t.TaskID, t); err != nil {
		logf("save task %s#%d: %v", t.WorkflowKey, t.TaskID, err)
	}
}

// updateTask 在锁内读出最新的任务，交给 fn 修改后保存。
func (s *Server) updateTask(wf string, id int64, fn func(*Task)) {
	taskMu.Lock()
	defer taskMu.Unlock()
	t, err := s.getTask(wf, id)
	if err != nil {
		return
	}
	fn(t)
	s.saveTask(t)
}

func (s *Server) hasRunningTask(wf string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k := range s.running {
		if strings.HasPrefix(k, wf+"#") {
			return true
		}
	}
	return false
}

/* ------------------------------ 路由 ------------------------------ */

func (s *Server) routesTasks(r *httpx.Router) {
	const wf = "/openapi/workflows/custom"
	r.POST(wf+"/task", func(c *httpx.Ctx) error {
		var req RunRequest
		if err := c.Bind(&req); err != nil {
			return err
		}
		if req.ProjectKey == "" || req.WorkflowKey == "" {
			return httpx.BadRequest("project_key and workflow_key are required")
		}
		t, err := s.createTask(c.User, req, false)
		if err != nil {
			return err
		}
		s.audit(c, req.ProjectKey, "新建", "工作流任务", req.WorkflowKey, "")
		return c.OK(map[string]any{"project_name": t.ProjectKey, "workflow_name": t.WorkflowKey, "task_id": t.TaskID})
	})
	r.GET(wf+"/task", func(c *httpx.Ctx) error {
		id := int64(c.QueryInt("taskId", 0))
		t, err := s.getTask(c.Query("workflowKey"), id)
		if err != nil {
			return err
		}
		return c.OK(t)
	})
	r.DELETE(wf+"/task", func(c *httpx.Ctx) error {
		key, id := c.Query("workflowKey"), int64(c.QueryInt("taskId", 0))
		if _, err := s.getTask(key, id); err != nil {
			return err
		}
		if !s.cancelTask(key, id, c.User) {
			return httpx.BadRequest("task %d of workflow %q is not running", id, key)
		}
		return c.Success()
	})
	r.POST(wf+"/task/approve", func(c *httpx.Ctx) error {
		return httpx.BadRequest("approval is not supported by zadig-lite")
	})
	r.GET(wf+"/:name/tasks", func(c *httpx.Ctx) error {
		w, err := s.workflowInProject(c, c.Param("name"))
		if err != nil {
			return err
		}
		page, size := c.QueryInt("pageNum", 1), c.QueryInt("pageSize", 20)
		if page < 1 {
			page = 1
		}
		if size < 1 {
			size = 20
		}
		// 任务按 id 降序；序号在 id 里，用前缀查询
		all, err := store.ListPrefix[Task](s.DB, "task", w.key()+"#")
		if err != nil {
			return httpx.Internal(err)
		}
		type brief struct {
			WorkflowKey string `json:"workflow_key"`
			Name        string `json:"workflow_name"`
			Project     string `json:"project_key"`
			TaskID      int64  `json:"task_id"`
			CreateTime  int64  `json:"create_time"`
			Creator     string `json:"task_creator"`
			StartTime   int64  `json:"start_time"`
			EndTime     int64  `json:"end_time"`
			Status      string `json:"status"`
		}
		out := []brief{}
		for i := len(all) - 1; i >= 0; i-- {
			t := all[i]
			out = append(out, brief{t.WorkflowKey, t.WorkflowName, t.ProjectKey, t.TaskID, t.CreateTime, t.TaskCreator, t.StartTime, t.EndTime, t.Status})
		}
		lo, hi := (page-1)*size, page*size
		if lo > len(out) {
			lo = len(out)
		}
		if hi > len(out) {
			hi = len(out)
		}
		return c.OK(map[string]any{"total": len(all), "workflow_tasks": out[lo:hi]})
	})
	r.POST(wf+"/:name/task/:taskID", func(c *httpx.Ctx) error { // 重试：用同样的参数再跑一次
		w, err := s.workflowInProject(c, c.Param("name"))
		if err != nil {
			return err
		}
		var id int64
		fmt.Sscan(c.Param("taskID"), &id)
		var sp taskSpec
		if ok, _ := s.DB.Get("taskspec", taskID(w.key(), id), &sp); !ok {
			return httpx.BadRequest("task %d of workflow %q not found", id, w.key())
		}
		t, err := s.createTask(c.User, sp.Request, true)
		if err != nil {
			return err
		}
		return c.OK(map[string]any{"project_name": t.ProjectKey, "workflow_name": t.WorkflowKey, "task_id": t.TaskID})
	})
	r.PUT(wf+"/:name/task/:taskID", func(c *httpx.Ctx) error {
		var id int64
		fmt.Sscan(c.Param("taskID"), &id)
		var req struct {
			Remark string `json:"remark"`
		}
		if err := c.Bind(&req); err != nil {
			return err
		}
		if _, err := s.getTask(c.Param("name"), id); err != nil {
			return err
		}
		s.updateTask(c.Param("name"), id, func(t *Task) { t.Remark = req.Remark })
		return c.Success()
	})

	// 任务日志：已结束的是保存的纯文本，运行中的走 SSE
	r.GET("/openapi/logs/log/v4/workflow/:wf/:task/:job", s.storedJobLog)
	r.GET("/openapi/logs/sse/v4/workflow/:wf/:task/:job/:lines", s.jobLogSSE)
}

/* ------------------------------ 日志 ------------------------------ */

func logKey(wf string, id int64, job string) string {
	return fmt.Sprintf("%s/%d/log/%s.log", wf, id, job)
}

func (s *Server) storedJobLog(c *httpx.Ctx) error {
	var id int64
	fmt.Sscan(c.Param("task"), &id)
	wf, job := strings.ToLower(c.Param("wf")), c.Param("job")
	if b := s.events.get(wf, id, job); b != nil { // 还在运行：返回目前为止的日志
		c.Text(200, strings.Join(b.snapshot(), "\n")+"\n")
		return nil
	}
	data, ok, err := s.Blob.Get(c.R.Context(), logKey(wf, id, job))
	if err != nil {
		return httpx.Internal(err)
	}
	if !ok {
		return httpx.BadRequest("log of job %q in task %d not found", job, id)
	}
	c.Text(200, string(data))
	return nil
}

func (s *Server) jobLogSSE(c *httpx.Ctx) error {
	var id int64
	fmt.Sscan(c.Param("task"), &id)
	tails := c.QueryInt("lines", 0)
	fmt.Sscan(c.Param("lines"), &tails)
	wf, job := strings.ToLower(c.Param("wf")), c.Param("job")
	if b := s.events.get(wf, id, job); b != nil {
		return streamBuf(c, b, tails)
	}
	data, ok, err := s.Blob.Get(c.R.Context(), logKey(wf, id, job))
	if err != nil {
		return httpx.Internal(err)
	}
	if !ok {
		return httpx.BadRequest("log of job %q in task %d not found", job, id)
	}
	return streamLines(c, strings.NewReader(tailLines(string(data), tails)))
}

func tailLines(text string, n int) string {
	if n <= 0 {
		return text
	}
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}
