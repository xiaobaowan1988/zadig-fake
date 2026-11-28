package server

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/xiaobaowan1988/zadig-fake/backend/internal/httpx"
	"github.com/xiaobaowan1988/zadig-fake/backend/internal/store"
)

/* ------------------------------ 创建任务：应用参数和 inputs ------------------------------ */

// createTask 校验请求、把参数和 inputs 应用到工作流快照上、保存任务并启动执行。
func (s *Server) createTask(user string, req RunRequest, restart bool) (*Task, error) {
	w, err := s.getWorkflow(req.WorkflowKey)
	if err != nil {
		return nil, err
	}
	if w.project() != req.ProjectKey {
		return nil, httpx.BadRequest("workflow does not belong to the specified project")
	}
	snap := deepCopy(w)
	if err := s.applyParams(snap, req.Parameters); err != nil {
		return nil, err
	}
	if err := s.applyInputs(snap, req.Inputs); err != nil {
		return nil, err
	}
	id, err := s.DB.Next("task:" + w.key())
	if err != nil {
		return nil, httpx.Internal(err)
	}
	t := &Task{TaskID: id, WorkflowKey: w.key(), WorkflowName: w.str("display_name"), ProjectKey: w.project(), Params: asList(snap["params"]), Status: stCreated,
		Remark: req.Remark, TaskCreator: user, CreateTime: now(), IsRestart: restart, Stages: []*TaskStage{}}
	if t.Params == nil {
		t.Params = []any{}
	}
	for si, st := range snap.stages() {
		ts := &TaskStage{Name: jstr(st, "name"), Jobs: []*TaskJob{}}
		ts.Parallel, _ = st["parallel"].(bool)
		ts.ManualExec, ts.Approval = st["manual_exec"], st["approval"]
		for ji, j := range jobsOf(st) {
			name := fmt.Sprintf("job-%d-%d-0-%s", si, ji, jstr(j, "name"))
			tj := &TaskJob{Name: name, Key: jstr(j, "name"), DisplayName: jstr(j, "name"), OriginName: jstr(j, "name"), Type: jstr(j, "type"), Spec: map[string]any{"repos": []any{}, "image": "", "package": "", "service_name": "", "service_module": "", "envs": []any{}},
				JobInfo: map[string]any{"job_name": jstr(j, "name"), "service_module": "", "service_name": ""}}
			if skipped, _ := j["skipped"].(bool); skipped {
				tj.Status = stSkipped
			}
			ts.Jobs = append(ts.Jobs, tj)
		}
		t.Stages = append(t.Stages, ts)
	}
	taskMu.Lock()
	s.saveTask(t)
	taskMu.Unlock()
	if err := s.DB.Put("taskspec", taskID(t.WorkflowKey, t.TaskID), t.ProjectKey, t.TaskID, taskSpec{Workflow: snap, Request: req}); err != nil {
		return nil, httpx.Internal(err)
	}
	ctx, cancel := context.WithCancel(s.ctx)
	s.mu.Lock()
	s.running[fmt.Sprintf("%s#%d", t.WorkflowKey, t.TaskID)] = cancel
	s.mu.Unlock()
	go s.runTask(ctx, t.WorkflowKey, t.TaskID, snap)
	return t, nil
}

func (s *Server) applyParams(w Workflow, params []RunParam) error {
	list := asList(w["params"])
	byName := map[string]map[string]any{}
	for _, x := range list {
		if m, ok := x.(map[string]any); ok {
			byName[jstr(m, "name")] = m
		}
	}
	for _, in := range params {
		p, ok := byName[in.Name]
		if !ok {
			continue // 未知参数忽略（与 Zadig 一致）
		}
		switch jstr(p, "type") {
		case "string", "text":
			p["value"] = in.Value
		case "choice":
			if !containsAny(p["choice_option"], in.Value) {
				return httpx.BadRequest("invalid choice value %s for param %s", in.Value, in.Name)
			}
			p["value"] = in.Value
		case "multi-select":
			for _, v := range in.ChoiceValue {
				if !containsAny(p["choice_option"], v) {
					return httpx.BadRequest("invalid choice value %s for param %s", v, in.Name)
				}
			}
			p["choice_value"] = in.ChoiceValue
		case "repo":
			if in.Repo == nil {
				return httpx.BadRequest("repo value is required for param %s", in.Name)
			}
			if err := validateRepoRef(in.Repo); err != nil {
				return httpx.BadRequest("invalid repo value for param %s: %v", in.Name, err)
			}
			b, _ := json.Marshal(in.Repo)
			var m map[string]any
			_ = json.Unmarshal(b, &m)
			p["repo"] = m
		}
	}
	return nil
}

func containsAny(list any, v string) bool {
	for _, x := range asList(list) {
		if fmt.Sprint(x) == v {
			return true
		}
	}
	return false
}

// validateRepoRef：分支(+PR) / Tag / Commit 三种模式互斥，与 Zadig 的校验一致。
func validateRepoRef(r *RepoInput) error {
	for _, id := range r.PRs {
		if id <= 0 {
			return fmt.Errorf("pull request IDs must be greater than zero")
		}
	}
	if len(r.PRs) > 0 && r.Branch == "" {
		return fmt.Errorf("branch is required when pull request IDs are specified")
	}
	if r.EnableCommit != (r.CommitID != "") {
		return fmt.Errorf("enable_commit and commit_id must be specified together")
	}
	modes := 0
	if r.Branch != "" || len(r.PRs) > 0 {
		modes++
	}
	if r.Tag != "" {
		modes++
	}
	if r.EnableCommit {
		modes++
	}
	if modes != 1 {
		return fmt.Errorf("branch, tag, pull request and commit modes are mutually exclusive")
	}
	return nil
}

// applyInputs 把运行请求里每个任务的 input 应用到快照上。
// Zadig 的语义：没有 input 的任务整体跳过，所以这里把它们标成 skipped。
func (s *Server) applyInputs(w Workflow, inputs []RunInput) error {
	byJob := map[string]RunInput{}
	for _, in := range inputs {
		if in.JobName == "" {
			return httpx.BadRequest("job_name is required")
		}
		if _, dup := byJob[in.JobName]; dup {
			return httpx.BadRequest("duplicate job input: %s", in.JobName)
		}
		byJob[in.JobName] = in
	}
	used := map[string]bool{}
	for _, st := range w.stages() {
		for _, j := range jobsOf(st) {
			in, ok := byJob[jstr(j, "name")]
			if !ok {
				if jstr(j, "type") != "notification" { // 通知任务不需要运行时输入，照常执行
					j["skipped"] = true
				}
				continue
			}
			used[in.JobName] = true
			var err error
			switch jstr(j, "type") {
			case "zadig-build":
				err = s.applyBuildInput(w.project(), j, in.Parameters)
			case "zadig-deploy":
				err = s.applyDeployInput(w.project(), j, in.Parameters)
			case "freestyle":
				err = applyFreestyleInput(j, in.Parameters)
			}
			if err != nil {
				return err
			}
			j["skipped"] = false
		}
	}
	for name := range byJob {
		if !used[name] {
			return httpx.BadRequest("job not found in workflow: %s", name)
		}
	}
	// 部署任务引用的上游构建任务必须被选中
	for _, st := range w.stages() {
		for _, j := range jobsOf(st) {
			if sk, _ := j["skipped"].(bool); sk || jstr(j, "type") != "zadig-deploy" {
				continue
			}
			sp := jspec(j)
			if jstr(sp, "source") == "fromjob" {
				src := jstr(sp, "origin_job_name")
				if src == "" {
					src = jstr(sp, "job_name")
				}
				if !jobSelected(w, src) {
					return httpx.BadRequest("deploy job %s references source job %s that is not selected", jstr(j, "name"), src)
				}
			}
		}
	}
	return nil
}

func jobSelected(w Workflow, name string) bool {
	for _, st := range w.stages() {
		for _, j := range jobsOf(st) {
			if jstr(j, "name") == name {
				sk, _ := j["skipped"].(bool)
				return !sk
			}
		}
	}
	return false
}

type buildInput struct {
	Registry    string `json:"registry"`
	ServiceList []struct {
		ServiceName   string      `json:"service_name"`
		ServiceModule string      `json:"service_module"`
		RepoInfo      []RepoInput `json:"repo_info"`
		Inputs        []KV        `json:"inputs"`
	} `json:"service_list"`
}

func (s *Server) applyBuildInput(project string, j map[string]any, raw json.RawMessage) error {
	var in buildInput
	if err := json.Unmarshal(raw, &in); err != nil {
		return httpx.BadRequest("job %s: invalid parameters: %v", jstr(j, "name"), err)
	}
	sp := jspec(j)
	// 镜像仓库按 “地址/命名空间” 匹配（与 Zadig 一致）
	regs, _ := store.List[Registry](s.DB, "registry", "", false, 0, 0)
	regID := ""
	for _, rg := range regs {
		if (contains(rg.Projects, allProjects) || contains(rg.Projects, project)) && rg.Address+"/"+rg.Namespace == in.Registry {
			regID = rg.ID
		}
	}
	if regID == "" {
		return httpx.BadRequest("didn't find the specified image registry")
	}
	sp["docker_registry_id"] = regID
	if err := s.presetBuildJob(project, j); err != nil {
		return err
	}
	opts := asList(sp["service_and_builds_options"])
	selected := []any{}
	for _, it := range in.ServiceList {
		var opt map[string]any
		for _, x := range opts {
			m, _ := x.(map[string]any)
			if jstr(m, "service_name") == it.ServiceName && jstr(m, "service_module") == it.ServiceModule {
				opt = m
			}
		}
		if opt == nil {
			return httpx.BadRequest("service_list contains a target not configured in build job")
		}
		cp := map[string]any{}
		for k, v := range opt {
			cp[k] = v
		}
		// 代码：按仓库名覆盖分支/Tag/Commit
		repos := []any{}
		for _, rv := range asList(opt["repos"]) {
			rm, _ := rv.(map[string]any)
			rc := map[string]any{}
			for k, v := range rm {
				rc[k] = v
			}
			for _, ov := range it.RepoInfo {
				if ov.RepoName == jstr(rm, "repo_name") && ov.RepoNamespace == jstr(rm, "repo_namespace") {
					if err := validateRepoRef(&ov); err != nil {
						return httpx.BadRequest("invalid repo value for %s: %v", ov.RepoName, err)
					}
					rc["branch"], rc["tag"], rc["prs"], rc["enable_commit"], rc["commit_id"] = ov.Branch, ov.Tag, ov.PRs, ov.EnableCommit, ov.CommitID
					if ov.Address != "" {
						rc["address"] = ov.Address
					}
				}
			}
			repos = append(repos, rc)
		}
		cp["repos"] = repos
		kvs := []any{}
		for _, kv := range asList(opt["key_vals"]) {
			km, _ := kv.(map[string]any)
			kc := map[string]any{}
			for k, v := range km {
				kc[k] = v
			}
			for _, ov := range it.Inputs {
				if ov.Key == jstr(km, "key") {
					kc["value"] = ov.Value
				}
			}
			kvs = append(kvs, kc)
		}
		cp["key_vals"] = kvs
		selected = append(selected, cp)
	}
	if len(selected) == 0 {
		return httpx.BadRequest("job %s: no service selected", jstr(j, "name"))
	}
	sp["service_and_builds"] = selected
	return nil
}

type deployInput struct {
	EnvName     string `json:"env_name"`
	ServiceList []struct {
		ServiceName   string `json:"service_name"`
		ServiceModule string `json:"service_module"`
		ImageName     string `json:"image_name"`
		UpdateConfig  bool   `json:"update_config"`
	} `json:"service_list"`
}

func (s *Server) applyDeployInput(project string, j map[string]any, raw json.RawMessage) error {
	var in deployInput
	if err := json.Unmarshal(raw, &in); err != nil {
		return httpx.BadRequest("job %s: invalid parameters: %v", jstr(j, "name"), err)
	}
	if in.EnvName == "" {
		return httpx.BadRequest("job %s: env_name is required", jstr(j, "name"))
	}
	sp := jspec(j)
	prod, _ := sp["production"].(bool)
	e, err := s.getEnv(project, in.EnvName, prod)
	if err != nil {
		return err
	}
	byService := map[string][]any{}
	order := []string{}
	for _, it := range in.ServiceList {
		if _, ok := s.envServiceRecord(project, e.Name, prod, it.ServiceName); !ok {
			return httpx.BadRequest("service %q is not in environment %q", it.ServiceName, e.Name)
		}
		if _, ok := byService[it.ServiceName]; !ok {
			order = append(order, it.ServiceName)
		}
		byService[it.ServiceName] = append(byService[it.ServiceName], map[string]any{"service_module": it.ServiceModule, "image": it.ImageName})
	}
	services := []any{}
	for _, name := range order {
		services = append(services, map[string]any{"service_name": name, "modules": byService[name]})
	}
	sp["env"], sp["services"] = in.EnvName, services
	return nil
}

func applyFreestyleInput(j map[string]any, raw json.RawMessage) error {
	var in struct {
		Envs []KV `json:"envs"`
	}
	if len(raw) > 0 && string(raw) != "null" {
		if err := json.Unmarshal(raw, &in); err != nil {
			return httpx.BadRequest("job %s: invalid parameters: %v", jstr(j, "name"), err)
		}
	}
	if len(in.Envs) > 0 {
		list := []any{}
		for _, kv := range in.Envs {
			list = append(list, map[string]any{"key": kv.Key, "value": kv.Value})
		}
		jspec(j)["envs"] = list
	}
	return nil
}

/* ------------------------------ 调度 ------------------------------ */

// 每个工作流的并发控制：concurrency_limit 为 1 时串行排队，-1 不限，N 最多 N 个同时运行。
var slots = struct {
	sync.Mutex
	n map[string]int
}{n: map[string]int{}}

func acquireSlot(ctx context.Context, wf string, limit int64) bool {
	if limit < 0 {
		return true
	}
	for {
		slots.Lock()
		if int64(slots.n[wf]) < limit {
			slots.n[wf]++
			slots.Unlock()
			return true
		}
		slots.Unlock()
		select {
		case <-ctx.Done():
			return false
		case <-time.After(500 * time.Millisecond):
		}
	}
}

func releaseSlot(wf string, limit int64) {
	if limit < 0 {
		return
	}
	slots.Lock()
	slots.n[wf]--
	slots.Unlock()
}

// TaskCtx 是任务执行时各个 job 共享的上下文。
type TaskCtx struct {
	Workflow Workflow
	WfKey    string
	Project  string
	TaskID   int64
	Creator  string
	Params   map[string]string

	mu      sync.Mutex
	outputs map[string]string // "<job>/<service>/<module>" -> 镜像，给 fromjob 的部署任务用
}

func (tc *TaskCtx) setOutput(job, svc, mod, image string) {
	tc.mu.Lock()
	defer tc.mu.Unlock()
	tc.outputs[job+"/"+svc+"/"+mod] = image
}

func (tc *TaskCtx) output(job, svc, mod string) string {
	tc.mu.Lock()
	defer tc.mu.Unlock()
	return tc.outputs[job+"/"+svc+"/"+mod]
}

var wfVarRe = regexp.MustCompile(`\{\{\s*\.(workflow\.params\.[A-Za-z0-9_]+|workflow\.name|workflow\.task\.id|workflow\.task\.creator|project)\s*\}\}`)

// subst 替换 Zadig 的工作流变量：{{.workflow.params.X}}、{{.workflow.name}}、{{.workflow.task.id}}、{{.workflow.task.creator}}、{{.project}}。
func (tc *TaskCtx) subst(text string) string {
	return wfVarRe.ReplaceAllStringFunc(text, func(m string) string {
		key := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(m), "{{"), "}}"))
		switch {
		case strings.HasPrefix(key, ".workflow.params."):
			return tc.Params[strings.TrimPrefix(key, ".workflow.params.")]
		case key == ".workflow.name":
			return tc.WfKey
		case key == ".workflow.task.id":
			return fmt.Sprint(tc.TaskID)
		case key == ".workflow.task.creator":
			return tc.Creator
		case key == ".project":
			return tc.Project
		}
		return m
	})
}

func (s *Server) runTask(ctx context.Context, wf string, id int64, snap Workflow) {
	key := fmt.Sprintf("%s#%d", wf, id)
	defer func() {
		s.mu.Lock()
		if c, ok := s.running[key]; ok {
			c()
			delete(s.running, key)
		}
		s.mu.Unlock()
	}()
	limit := snap.num("concurrency_limit")
	s.updateTask(wf, id, func(t *Task) { t.Status = stQueued })
	if !acquireSlot(ctx, wf, limit) {
		s.finishTask(wf, id, stCancelled)
		return
	}
	defer releaseSlot(wf, limit)

	tc := &TaskCtx{Workflow: snap, WfKey: wf, Project: snap.project(), TaskID: id, Params: map[string]string{}, outputs: map[string]string{}}
	s.updateTask(wf, id, func(t *Task) { t.Status, t.StartTime = stRunning, now(); tc.Creator = t.TaskCreator })
	for _, x := range asList(snap["params"]) {
		m, _ := x.(map[string]any)
		v := jstr(m, "value")
		if jstr(m, "type") == "multi-select" {
			var parts []string
			for _, c := range asList(m["choice_value"]) {
				parts = append(parts, fmt.Sprint(c))
			}
			v = strings.Join(parts, ",")
		}
		tc.Params[jstr(m, "name")] = v
	}

	final := stPassed
	for si, st := range snap.stages() {
		if ctx.Err() != nil {
			final = stCancelled
			break
		}
		if gs, msg := s.waitGates(ctx, tc, si, st); gs != "" {
			s.updateTask(wf, id, func(t *Task) { t.Stages[si].Status, t.Stages[si].Error, t.Stages[si].EndTime = gs, msg, now() })
			final = gs
			break
		}
		s.updateTask(wf, id, func(t *Task) { t.Stages[si].Status, t.Stages[si].StartTime = stRunning, now() })
		stageStatus := s.runStage(ctx, tc, si, st)
		s.updateTask(wf, id, func(t *Task) { t.Stages[si].Status, t.Stages[si].EndTime = stageStatus, now() })
		if stageStatus != stPassed {
			final = stageStatus
			break
		}
	}
	if ctx.Err() != nil && final == stPassed {
		final = stCancelled
	}
	s.finishTask(wf, id, final)
}

func (s *Server) finishTask(wf string, id int64, status string) {
	s.updateTask(wf, id, func(t *Task) {
		t.Status, t.EndTime = status, now()
		if t.StartTime == 0 {
			t.StartTime = t.EndTime
		}
		for _, st := range t.Stages { // 没跑到的阶段保持未开始；被取消时把进行中的标成 cancelled
			for _, j := range st.Jobs {
				if j.Status == stRunning {
					j.Status, j.EndTime = stCancelled, now()
				}
			}
			if st.Status == stRunning || st.Status == stWaitApprove || st.Status == stPause {
				st.Status, st.EndTime = status, now()
			}
		}
	})
}

// runStage 执行一个阶段：parallel 为 true 时其中的任务并发，否则按顺序。返回阶段状态。
func (s *Server) runStage(ctx context.Context, tc *TaskCtx, si int, st map[string]any) string {
	jobs := jobsOf(st)
	parallel, _ := st["parallel"].(bool)
	results := make([]string, len(jobs))
	run := func(ji int) {
		j := jobs[ji]
		if sk, _ := j["skipped"].(bool); sk {
			results[ji] = stSkipped
			return
		}
		results[ji] = s.runJob(ctx, tc, si, ji, j)
	}
	if parallel {
		var wg sync.WaitGroup
		for ji := range jobs {
			wg.Add(1)
			go func(ji int) { defer wg.Done(); run(ji) }(ji)
		}
		wg.Wait()
	} else {
		for ji := range jobs {
			run(ji)
			if results[ji] != stPassed && results[ji] != stSkipped {
				break
			}
		}
	}
	out := stPassed
	for _, r := range results {
		switch r {
		case stFailed, stTimeout:
			return r
		case stCancelled:
			out = stCancelled
		}
	}
	return out
}

func (s *Server) runJob(ctx context.Context, tc *TaskCtx, si, ji int, job map[string]any) string {
	name := fmt.Sprintf("job-%d-%d-0-%s", si, ji, jstr(job, "name"))
	start := now()
	s.updateTask(tc.WfKey, tc.TaskID, func(t *Task) { j := t.Stages[si].Jobs[ji]; j.Status, j.StartTime = stRunning, start })
	buf := s.events.open(strings.ToLower(tc.WfKey), tc.TaskID, name)
	logLine := func(format string, a ...any) {
		buf.add(fmt.Sprintf("[%s]\t%s", time.Now().Format("2006-01-02 15:04:05"), fmt.Sprintf(format, a...)))
	}
	raw := func(line string) { buf.add(line) } // 容器里输出的行原样记录

	var err error
	spec := map[string]any{}
	switch jstr(job, "type") {
	case "zadig-deploy":
		spec, err = s.execDeploy(ctx, tc, job, logLine)
	case "zadig-build":
		spec, err = s.execBuild(ctx, tc, name, job, logLine, raw)
	case "notification":
		spec, err = s.execNotification(ctx, tc, job, logLine)
	case "freestyle":
		spec, err = s.execFreestyle(ctx, tc, name, job, logLine, raw)
	default:
		err = fmt.Errorf("job type %q is not supported", jstr(job, "type"))
	}

	status, msg := stPassed, ""
	switch {
	case err == nil:
	case ctx.Err() != nil:
		status, msg = stCancelled, "cancelled"
	case err == context.DeadlineExceeded:
		status, msg = stTimeout, "job timed out"
	default:
		status, msg = stFailed, err.Error()
	}
	if status != stPassed {
		logLine("Job Status: %s %s", status, msg)
	}
	// 先把日志保存到对象存储，再对外宣布结束，这样“任务结束就能看到日志”
	lctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	if perr := s.Blob.Put(lctx, logKey(strings.ToLower(tc.WfKey), tc.TaskID, name), []byte(strings.Join(buf.snapshot(), "\n")+"\n")); perr != nil {
		logf("save log of %s#%d/%s: %v", tc.WfKey, tc.TaskID, name, perr)
	}
	cancel()
	s.events.close(strings.ToLower(tc.WfKey), tc.TaskID, name)
	end := now()
	s.updateTask(tc.WfKey, tc.TaskID, func(t *Task) {
		j := t.Stages[si].Jobs[ji]
		j.Status, j.EndTime, j.CostSeconds, j.Error = status, end, end-start, msg
		for k, v := range spec {
			j.Spec[k] = v
		}
		if svc, ok := spec["service_name"].(string); ok {
			j.JobInfo["service_name"], j.JobInfo["service_module"] = svc, spec["service_module"]
		}
	})
	return status
}

/* ------------------------------ 取消 / 恢复 ------------------------------ */

func (s *Server) cancelTask(wf string, id int64, user string) bool {
	s.mu.Lock()
	cancel, ok := s.running[fmt.Sprintf("%s#%d", wf, id)]
	s.mu.Unlock()
	if !ok {
		return false
	}
	s.updateTask(wf, id, func(t *Task) { t.TaskRevoker = user })
	cancel()
	return true
}

// recoverTasks 在启动时把上次进程退出时还没结束的任务标成失败（执行它们的 goroutine 已经不在了）。
func (s *Server) recoverTasks() {
	all, err := store.ListPrefix[Task](s.DB, "task", "")
	if err != nil {
		return
	}
	for _, t := range all {
		if isFinal(t.Status) {
			continue
		}
		s.updateTask(t.WorkflowKey, t.TaskID, func(t *Task) {
			t.Status, t.EndTime = stFailed, now()
			for _, st := range t.Stages {
				for _, j := range st.Jobs {
					if !isFinal(j.Status) && j.Status != "" {
						j.Status, j.Error, j.EndTime = stFailed, "interrupted by server restart", now()
					}
				}
				if st.Status == stRunning || st.Status == stWaitApprove || st.Status == stPause {
					st.Status, st.EndTime = stFailed, now()
				}
			}
		})
	}
}
