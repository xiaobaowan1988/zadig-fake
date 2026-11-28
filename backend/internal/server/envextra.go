package server

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/robfig/cron/v3"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/tools/remotecommand"

	"github.com/xiaobaowan1988/zadig-fake/backend/internal/httpx"
	"github.com/xiaobaowan1988/zadig-fake/backend/internal/store"
)

const DebugContainerName = "zadig-debug"

func (s *Server) routesEnvExtra(r *httpx.Router) {
	s.routesOps(r)
	const env = "/api/environment/environments/:name"
	r.POST(env+"/sleep", func(c *httpx.Ctx) error {
		project := c.Query("projectName")
		if _, err := s.project(project); err != nil {
			return err
		}
		action := c.Query("action")
		if action != "enable" && action != "disable" {
			return httpx.BadRequest("action can't be empty!")
		}
		prod := c.QueryBool("production")
		unlock := lockEnv(envID(project, c.Param("name"), prod))
		defer unlock()
		e, err := s.getEnv(project, c.Param("name"), prod)
		if err != nil {
			return err
		}
		sleep := action == "enable" // 与 Zadig 一致：action=enable 表示睡眠，disable 表示唤醒
		if err := s.sleepEnv(c.R.Context(), e, sleep); err != nil {
			return httpx.BadRequest("%v", err)
		}
		method := "睡眠"
		if !sleep {
			method = "唤醒"
		}
		s.audit(c, project, method, "环境", e.Name, "")
		return c.Success()
	})
	r.GET(env+"/sleep/cron", func(c *httpx.Ctx) error {
		e, err := s.getEnv(c.Query("projectName"), c.Param("name"), c.QueryBool("production"))
		if err != nil {
			return err
		}
		return c.OK(e.SleepCron)
	})
	r.PUT(env+"/sleep/cron", func(c *httpx.Ctx) error {
		project := c.Query("projectName")
		prod := c.QueryBool("production")
		unlock := lockEnv(envID(project, c.Param("name"), prod))
		defer unlock()
		e, err := s.getEnv(project, c.Param("name"), prod)
		if err != nil {
			return err
		}
		var req SleepCron
		if err := c.Bind(&req); err != nil {
			return err
		}
		for _, f := range []struct {
			on   bool
			expr string
			what string
		}{{req.SleepCronEnable, req.SleepCron, "sleep_cron"}, {req.AwakeCronEnable, req.AwakeCron, "awake_cron"}} {
			if f.on {
				if _, err := cron.ParseStandard(f.expr); err != nil {
					return httpx.BadRequest("invalid %s %q: %v", f.what, f.expr, err)
				}
			}
		}
		e.SleepCron = req
		if err := s.saveEnv(e); err != nil {
			return httpx.Internal(err)
		}
		s.scheduleSleep(e)
		s.audit(c, project, "更新", "环境-定时睡眠与唤醒", e.Name, "")
		return c.Success()
	})

	// 启动调试容器：给 Pod 注入临时容器
	r.POST("/api/environment/kube/:env/pods/:pod/debugcontainer", func(c *httpx.Ctx) error {
		project := c.Query("projectName")
		prod := c.QueryBool("production")
		e, err := s.getEnv(project, c.Param("env"), prod)
		if err != nil {
			return err
		}
		image := c.QueryDefault("debugImage", s.debugImage())
		ctx := c.R.Context()
		pod, err := s.K.CS.CoreV1().Pods(e.Namespace).Get(ctx, c.Param("pod"), metav1.GetOptions{})
		if err != nil {
			return httpx.BadRequest("pod %q: %v", c.Param("pod"), err)
		}
		for _, ec := range pod.Spec.EphemeralContainers {
			if ec.Name == DebugContainerName {
				return httpx.BadRequest("debug container already exists in pod %q", pod.Name)
			}
		}
		pod.Spec.EphemeralContainers = append(pod.Spec.EphemeralContainers, corev1.EphemeralContainer{
			EphemeralContainerCommon: corev1.EphemeralContainerCommon{Name: DebugContainerName, Image: image, Command: []string{"sh"}, Stdin: true, TTY: true, ImagePullPolicy: corev1.PullIfNotPresent},
			TargetContainerName:      c.Query("targetContainer"),
		})
		if _, err := s.K.CS.CoreV1().Pods(e.Namespace).UpdateEphemeralContainers(ctx, pod.Name, pod, metav1.UpdateOptions{}); err != nil {
			return httpx.BadRequest("start debug container: %v", err)
		}
		s.audit(c, project, "启动调试容器", "环境", e.Name, "")
		return c.Success()
	})

	// 容器终端（WebSocket）
	for _, pre := range []string{"/api/podexec", "/api/podexec/production"} {
		pre := pre
		r.GET(pre+"/:project/:pod/:container/podExec/:env", func(c *httpx.Ctx) error { return s.podExec(c, pre != "/api/podexec") })
	}

	// Pod 日志（SSE）
	r.GET("/openapi/logs/sse/pods/:pod/containers/:container", s.podLogs)
}

func (s *Server) debugImage() string {
	if v := envOr("DEBUG_IMAGE", ""); v != "" {
		return v
	}
	return "docker.io/library/busybox:1.36"
}

/* ------------------------------ 睡眠 / 唤醒 ------------------------------ */

// sleepEnv：睡眠把 Deployment/StatefulSet 缩到 0 并记住原副本数，CronJob 暂停；唤醒按记住的副本数恢复。
func (s *Server) sleepEnv(ctx context.Context, e *Env, sleep bool) error {
	if e.Sleeping == sleep {
		return nil
	}
	svcs, err := s.envServices(e)
	if err != nil {
		return err
	}
	for _, es := range svcs {
		ws, err := s.workloadsOf(ctx, e, es.Name)
		if err != nil {
			return err
		}
		for _, w := range ws {
			if err := s.sleepWorkload(ctx, e, w, sleep); err != nil {
				return fmt.Errorf("%s/%s: %w", w.Kind, w.Name, err)
			}
		}
	}
	e.Sleeping = sleep
	e.UpdateBy, e.UpdateTime = "admin", now()
	return s.saveEnv(e)
}

func (s *Server) sleepWorkload(ctx context.Context, e *Env, w Workload, sleep bool) error {
	apps := s.K.CS.AppsV1()
	switch w.Kind {
	case "Deployment", "StatefulSet":
		var ann map[string]string
		var cur int32
		if w.Kind == "Deployment" {
			d, err := apps.Deployments(e.Namespace).Get(ctx, w.Name, metav1.GetOptions{})
			if err != nil {
				return err
			}
			ann, cur = d.Annotations, ptrOr(d.Spec.Replicas, 1)
		} else {
			d, err := apps.StatefulSets(e.Namespace).Get(ctx, w.Name, metav1.GetOptions{})
			if err != nil {
				return err
			}
			ann, cur = d.Annotations, ptrOr(d.Spec.Replicas, 1)
		}
		target := int32(0)
		var annVal string
		if sleep {
			annVal = strconv.Itoa(int(cur))
		} else {
			target = 1
			if v, err := strconv.Atoi(ann[annReplicas]); err == nil {
				target = int32(v)
			}
		}
		var annPatch string
		if sleep {
			annPatch = fmt.Sprintf(`%q`, annVal)
		} else {
			annPatch = "null"
		}
		patch := []byte(fmt.Sprintf(`{"metadata":{"annotations":{%q:%s}},"spec":{"replicas":%d}}`, annReplicas, annPatch, target))
		if sleep && cur == 0 { // 本来就是 0：不覆盖已记住的值
			return nil
		}
		var err error
		if w.Kind == "Deployment" {
			_, err = apps.Deployments(e.Namespace).Patch(ctx, w.Name, types.MergePatchType, patch, metav1.PatchOptions{})
		} else {
			_, err = apps.StatefulSets(e.Namespace).Patch(ctx, w.Name, types.MergePatchType, patch, metav1.PatchOptions{})
		}
		return err
	case "CronJob":
		patch := []byte(fmt.Sprintf(`{"spec":{"suspend":%t}}`, sleep))
		_, err := s.K.CS.BatchV1().CronJobs(e.Namespace).Patch(ctx, w.Name, types.MergePatchType, patch, metav1.PatchOptions{})
		return err
	}
	return nil
}

/* ------------------------------ 定时睡眠 / 唤醒 ------------------------------ */

func (s *Server) dropSleepCron(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, suffix := range []string{"#sleep", "#awake"} {
		if eid, ok := s.sleepJobs[id+suffix]; ok {
			s.Cron.Remove(eid)
			delete(s.sleepJobs, id+suffix)
		}
	}
}

func (s *Server) scheduleSleep(e *Env) {
	s.dropSleepCron(e.id())
	add := func(suffix, expr string, sleep bool) {
		eid, err := s.Cron.AddFunc(expr, func() {
			unlock := lockEnv(e.id())
			defer unlock()
			cur, err := s.getEnv(e.Project, e.Name, e.Production)
			if err != nil {
				return
			}
			ctx, cancel := context.WithTimeout(s.ctx, time.Minute)
			defer cancel()
			if err := s.sleepEnv(ctx, cur, sleep); err != nil {
				logf("scheduled sleep=%v of %s failed: %v", sleep, cur.id(), err)
			}
		})
		if err != nil {
			logf("invalid cron %q for %s: %v", expr, e.id(), err)
			return
		}
		s.mu.Lock()
		s.sleepJobs[e.id()+suffix] = eid
		s.mu.Unlock()
	}
	if e.SleepCron.SleepCronEnable {
		add("#sleep", e.SleepCron.SleepCron, true)
	}
	if e.SleepCron.AwakeCronEnable {
		add("#awake", e.SleepCron.AwakeCron, false)
	}
}

func (s *Server) restoreSleepCrons() {
	envs, _ := store.List[Env](s.DB, "env", "", false, 0, 0)
	for i := range envs {
		s.scheduleSleep(&envs[i])
	}
}

/* ------------------------------ 终端 ------------------------------ */

type termMsg struct {
	Operation string `json:"operation"`
	Data      string `json:"data"`
	Rows      uint16 `json:"rows"`
	Cols      uint16 `json:"cols"`
}

var upgrader = websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}

// wsPty 把 WebSocket 接成 remotecommand 需要的 stdin/stdout/终端尺寸。
type wsPty struct {
	conn  *websocket.Conn
	sizes chan remotecommand.TerminalSize
	done  chan struct{}
	wmu   sync.Mutex
	once  sync.Once
}

func (p *wsPty) Close() { p.once.Do(func() { close(p.done); _ = p.conn.Close() }) }

func (p *wsPty) Next() *remotecommand.TerminalSize {
	select {
	case sz := <-p.sizes:
		return &sz
	case <-p.done:
		return nil
	}
}

func (p *wsPty) Read(b []byte) (int, error) {
	for {
		_, msg, err := p.conn.ReadMessage()
		if err != nil {
			p.Close()
			return 0, io.EOF
		}
		var m termMsg
		if json.Unmarshal(msg, &m) != nil {
			continue
		}
		switch m.Operation {
		case "stdin":
			return copy(b, m.Data), nil
		case "resize":
			select {
			case p.sizes <- remotecommand.TerminalSize{Width: m.Cols, Height: m.Rows}:
			case <-p.done:
				return 0, io.EOF
			default: // 尺寸队列满了就丢掉旧的变化，不阻塞输入
			}
		}
	}
}

func (p *wsPty) Write(b []byte) (int, error) {
	out, _ := json.Marshal(termMsg{Operation: "stdout", Data: string(b)})
	p.wmu.Lock()
	defer p.wmu.Unlock()
	if err := p.conn.WriteMessage(websocket.TextMessage, out); err != nil {
		return 0, err
	}
	return len(b), nil
}

func (s *Server) podExec(c *httpx.Ctx, prod bool) error {
	project := c.Param("project")
	e, err := s.getEnv(project, c.Param("env"), prod)
	if err != nil {
		return err
	}
	pod, container := c.Param("pod"), c.Param("container")
	if _, err := s.K.CS.CoreV1().Pods(e.Namespace).Get(c.R.Context(), pod, metav1.GetOptions{}); err != nil {
		return httpx.BadRequest("pod %q: %v", pod, err)
	}
	conn, err := upgrader.Upgrade(c.W, c.R, nil)
	if err != nil {
		return nil // Upgrade 已经写过响应
	}
	pty := &wsPty{conn: conn, sizes: make(chan remotecommand.TerminalSize, 4), done: make(chan struct{})}
	defer pty.Close()
	if cols, _ := strconv.Atoi(c.Query("cols")); cols > 0 {
		rows, _ := strconv.Atoi(c.Query("rows"))
		pty.sizes <- remotecommand.TerminalSize{Width: uint16(cols), Height: uint16(rows)}
	}
	req := s.K.CS.CoreV1().RESTClient().Post().Resource("pods").Namespace(e.Namespace).Name(pod).SubResource("exec").
		VersionedParams(&corev1.PodExecOptions{Container: container, Command: []string{"/bin/sh"}, Stdin: true, Stdout: true, Stderr: false, TTY: true}, scheme.ParameterCodec)
	ex, err := remotecommand.NewSPDYExecutor(s.K.Cfg, "POST", req.URL())
	if err != nil {
		_, _ = pty.Write([]byte("exec error: " + err.Error()))
		return nil
	}
	s.audit(c, project, "登录容器", "环境-服务实例", e.Name, "")
	ctx, cancel := context.WithCancel(c.R.Context())
	defer cancel()
	go func() { <-pty.done; cancel() }()
	if err := ex.StreamWithContext(ctx, remotecommand.StreamOptions{Stdin: pty, Stdout: pty, Tty: true, TerminalSizeQueue: pty}); err != nil && ctx.Err() == nil {
		_, _ = pty.Write([]byte("\r\nexec error: " + err.Error() + "\r\n"))
	}
	return nil
}

/* ------------------------------ Pod 日志（SSE） ------------------------------ */

func (s *Server) podLogs(c *httpx.Ctx) error {
	project := c.Query("projectKey")
	if project == "" {
		return httpx.BadRequest("projectKey is empty")
	}
	if c.Query("envName") == "" {
		return httpx.BadRequest("envName is empty")
	}
	e, err := s.getEnv(project, c.Query("envName"), c.QueryBool("production"))
	if err != nil {
		return err
	}
	tails := int64(c.QueryInt("tails", 100))
	if tails <= 0 {
		return httpx.BadRequest("tails must be a positive integer")
	}
	stream, err := s.K.CS.CoreV1().Pods(e.Namespace).GetLogs(c.Param("pod"), &corev1.PodLogOptions{Container: c.Param("container"), Follow: true, TailLines: &tails, Timestamps: false}).Stream(c.R.Context())
	if err != nil {
		if errors.IsNotFound(err) {
			return httpx.BadRequest("pod %q not found", c.Param("pod"))
		}
		return httpx.BadRequest("get logs: %v", err)
	}
	defer stream.Close()
	return streamLines(c, stream)
}

// streamLines 把一个 io.Reader 按行以 SSE 推给客户端（格式和 Zadig 一致：event:message / data:<行>）。
func streamLines(c *httpx.Ctx, r io.Reader) error {
	h := c.W.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("Connection", "keep-alive")
	c.W.WriteHeader(200)
	fl, _ := c.W.(http.Flusher)
	if fl != nil {
		fl.Flush()
	}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 1<<20)
	for sc.Scan() {
		if c.R.Context().Err() != nil {
			return nil
		}
		fmt.Fprintf(c.W, "event:message\ndata:%s\n\n", strings.TrimRight(sc.Text(), "\r"))
		if fl != nil {
			fl.Flush()
		}
	}
	return nil
}
