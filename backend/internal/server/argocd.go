package server

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"sigs.k8s.io/yaml"

	"github.com/xiaobaowan1988/zadig-fake/backend/internal/httpx"
)

/*
环境部署方式 "argocd"：服务不再由 zadig-lite 直接下发，而是
  1. 把渲染好的 YAML 提交到配置仓库（<项目>/<环境>/<服务>/manifests.yaml）
  2. 在 Argo CD 里为每个服务创建一个 Application，指向这个目录
  3. 触发同步并等待完成
这样集群里的状态来自 git，Argo CD 里能看到每个服务的同步 / 健康状态。
*/

const DeployModeArgo = "argocd"

type argoConf struct {
	Server, Token, User, Pass string
	Insecure                  bool
	Namespace                 string // Application 所在命名空间
	Repo                      string // Argo CD 拉取配置仓库的地址
	PushURL                   string // zadig-lite 推送的地址，默认同 Repo
	Branch                    string
	GitToken                  string // 推送用的访问令牌（可空）
}

func argoConfFromEnv() argoConf {
	insecure := os.Getenv("ZLITE_ARGOCD_INSECURE") == "true"
	c := argoConf{Server: strings.TrimSuffix(os.Getenv("ZLITE_ARGOCD_SERVER"), "/"), Token: os.Getenv("ZLITE_ARGOCD_TOKEN"), User: env("ZLITE_ARGOCD_USER", "admin"), Pass: os.Getenv("ZLITE_ARGOCD_PASSWORD"),
		Insecure: insecure, Namespace: env("ZLITE_ARGOCD_NAMESPACE", "argocd"), Repo: os.Getenv("ZLITE_GITOPS_REPO"), PushURL: os.Getenv("ZLITE_GITOPS_PUSH_URL"),
		Branch: env("ZLITE_GITOPS_BRANCH", "main"), GitToken: os.Getenv("ZLITE_GITOPS_TOKEN")}
	if c.PushURL == "" {
		c.PushURL = c.Repo
	}
	return c
}

func (c argoConf) enabled() bool { return c.Server != "" && c.Repo != "" }

type argoClient struct {
	c    argoConf
	http *http.Client
	mu   sync.Mutex
	tok  string
}

func newArgoClient(c argoConf) *argoClient {
	tr := &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: c.Insecure}, Proxy: http.ProxyFromEnvironment}
	return &argoClient{c: c, http: &http.Client{Timeout: 60 * time.Second, Transport: tr}, tok: c.Token}
}

func (a *argoClient) token() (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.tok != "" {
		return a.tok, nil
	}
	b, _ := json.Marshal(map[string]string{"username": a.c.User, "password": a.c.Pass})
	resp, err := a.http.Post(a.c.Server+"/api/v1/session", "application/json", bytes.NewReader(b))
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var out struct {
		Token string `json:"token"`
	}
	data, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 300 || json.Unmarshal(data, &out) != nil || out.Token == "" {
		return "", fmt.Errorf("argocd login failed: %d %s", resp.StatusCode, strings.TrimSpace(string(data)))
	}
	a.tok = out.Token
	return a.tok, nil
}

// do 调用 Argo CD REST API；401 时重新登录一次。
func (a *argoClient) do(ctx context.Context, method, path string, body any, out any) error {
	for attempt := 0; attempt < 2; attempt++ {
		tok, err := a.token()
		if err != nil {
			return err
		}
		var rd io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rd = bytes.NewReader(b)
		}
		req, _ := http.NewRequestWithContext(ctx, method, a.c.Server+path, rd)
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("Content-Type", "application/json") // Argo CD 的 gateway 对没有 content-type 的 DELETE 返回 415
		resp, err := a.http.Do(req)
		if err != nil {
			return err
		}
		data, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode == 401 && a.c.Token == "" && attempt == 0 {
			a.mu.Lock()
			a.tok = ""
			a.mu.Unlock()
			continue
		}
		if resp.StatusCode >= 300 {
			var e struct {
				Message string `json:"message"`
			}
			_ = json.Unmarshal(data, &e)
			if e.Message == "" {
				e.Message = strings.TrimSpace(string(data))
			}
			return &argoErr{Status: resp.StatusCode, Msg: e.Message}
		}
		if out != nil && len(data) > 0 {
			return json.Unmarshal(data, out)
		}
		return nil
	}
	return fmt.Errorf("argocd: unauthorized")
}

type argoErr struct {
	Status int
	Msg    string
}

func (e *argoErr) Error() string { return fmt.Sprintf("argocd API %d: %s", e.Status, e.Msg) }

/* ------------------------------ 配置仓库 ------------------------------ */

type gitops struct {
	mu  sync.Mutex
	c   argoConf
	dir string
}

func (g *gitops) git(ctx context.Context, args ...string) (string, error) {
	full := []string{}
	if g.c.GitToken != "" {
		full = append(full, "-c", "http.extraHeader=Authorization: Basic "+base64.StdEncoding.EncodeToString([]byte("x-access-token:"+g.c.GitToken)))
	}
	full = append(full, "-c", "user.name=zadig-lite", "-c", "user.email=zadig-lite@localhost")
	full = append(full, args...)
	cmd := exec.CommandContext(ctx, "git", full...)
	cmd.Dir = g.dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	return strings.TrimSpace(out.String()), err
}

// update 把 files（路径 → 内容，nil 表示删除整个目录/文件）提交并推送；内容没变化就不提交。返回最新提交 id。
func (g *gitops) update(ctx context.Context, msg string, files map[string]*string) (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if _, err := os.Stat(filepath.Join(g.dir, ".git")); err != nil {
		if err := os.MkdirAll(filepath.Dir(g.dir), 0o755); err != nil {
			return "", err
		}
		cmd := exec.CommandContext(ctx, "git", "clone", g.c.PushURL, g.dir)
		cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
		if out, err := cmd.CombinedOutput(); err != nil {
			return "", fmt.Errorf("git clone config repo: %v: %s", err, out)
		}
	}
	for attempt := 0; attempt < 3; attempt++ {
		if out, err := g.git(ctx, "fetch", "origin"); err != nil {
			return "", fmt.Errorf("git fetch: %s", out)
		}
		// 以远端为准：先对齐，再写文件
		if _, err := g.git(ctx, "rev-parse", "--verify", "origin/"+g.c.Branch); err == nil {
			if out, err := g.git(ctx, "checkout", "-B", g.c.Branch, "origin/"+g.c.Branch); err != nil {
				return "", fmt.Errorf("git checkout: %s", out)
			}
		} else if out, err := g.git(ctx, "checkout", "-B", g.c.Branch); err != nil {
			return "", fmt.Errorf("git checkout: %s", out)
		}
		for p, content := range files {
			full := filepath.Join(g.dir, filepath.FromSlash(p))
			if content == nil {
				_ = os.RemoveAll(full)
				continue
			}
			if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
				return "", err
			}
			if err := os.WriteFile(full, []byte(*content), 0o644); err != nil {
				return "", err
			}
		}
		if _, err := g.git(ctx, "add", "-A"); err != nil {
			return "", fmt.Errorf("git add failed")
		}
		if out, _ := g.git(ctx, "status", "--porcelain"); out != "" {
			if out, err := g.git(ctx, "commit", "-m", msg); err != nil {
				return "", fmt.Errorf("git commit: %s", out)
			}
			if out, err := g.git(ctx, "push", "origin", "HEAD:"+g.c.Branch); err != nil {
				if attempt < 2 && strings.Contains(out, "rejected") {
					continue // 远端有新提交：重新对齐后再写一遍
				}
				return "", fmt.Errorf("git push: %s", out)
			}
		}
		rev, _ := g.git(ctx, "rev-parse", "HEAD")
		return rev, nil
	}
	return "", fmt.Errorf("git push kept being rejected")
}

/* ------------------------------ 与环境的对接 ------------------------------ */

func (e *Env) argo() bool { return e.DeployMode == DeployModeArgo }

func argoAppName(e *Env, svc string) string {
	return strings.ToLower(fmt.Sprintf("zl-%s-%s-%s", e.Project, e.Name, svc))
}

func argoPath(e *Env, svc string) string { return fmt.Sprintf("%s/%s/%s", e.Project, e.Name, svc) }

type argoApp struct {
	Metadata struct {
		Name string `json:"name"`
	} `json:"metadata"`
	Status struct {
		Sync struct {
			Status   string `json:"status"`
			Revision string `json:"revision"`
		} `json:"sync"`
		Health struct {
			Status  string `json:"status"`
			Message string `json:"message"`
		} `json:"health"`
		OperationState *struct {
			Phase      string `json:"phase"`
			Message    string `json:"message"`
			SyncResult *struct {
				Revision string `json:"revision"`
			} `json:"syncResult"`
		} `json:"operationState"`
	} `json:"status"`
}

// argoAppView 是返回给前端的 Argo CD 应用状态。
type argoAppView struct {
	Name         string `json:"name"`
	SyncStatus   string `json:"sync_status"`
	HealthStatus string `json:"health_status"`
	Revision     string `json:"revision,omitempty"`
	Path         string `json:"path"`
}

func (s *Server) argoReady() error {
	if s.Argo == nil || !s.Cfg.Argo.enabled() {
		return httpx.BadRequest("Argo CD is not configured on this zadig-lite (set ZLITE_ARGOCD_SERVER and ZLITE_GITOPS_REPO)")
	}
	return nil
}

func (s *Server) argoApplication(e *Env, svc string) map[string]any {
	return map[string]any{
		"metadata": map[string]any{"name": argoAppName(e, svc), "namespace": s.Cfg.Argo.Namespace,
			"labels": map[string]string{labelManaged: "zlite", labelProject: e.Project, labelEnv: e.Name, labelService: svc}},
		"spec": map[string]any{
			"project":     "default",
			"source":      map[string]any{"repoURL": s.Cfg.Argo.Repo, "path": argoPath(e, svc), "targetRevision": s.Cfg.Argo.Branch},
			"destination": map[string]any{"server": "https://kubernetes.default.svc", "namespace": e.Namespace},
			"syncPolicy":  map[string]any{"syncOptions": []string{"ServerSideApply=true"}},
			// 扩缩容、睡眠、重启是直接改集群的，不应该让 Application 一直显示 OutOfSync
			"ignoreDifferences": []any{
				map[string]any{"group": "apps", "kind": "Deployment", "jsonPointers": []string{"/spec/replicas", "/spec/template/metadata/annotations/kubectl.kubernetes.io~1restartedAt"}},
				map[string]any{"group": "apps", "kind": "StatefulSet", "jsonPointers": []string{"/spec/replicas", "/spec/template/metadata/annotations/kubectl.kubernetes.io~1restartedAt"}},
			},
		},
	}
}

// argoDeploy 渲染服务 → 提交到配置仓库 → 创建/更新 Application → 同步。
func (s *Server) argoDeploy(ctx context.Context, e *Env, sv *Service, es *EnvService) error {
	if err := s.argoReady(); err != nil {
		return err
	}
	objs, err := s.renderObjects(ctx, e, sv, es)
	if err != nil {
		return err
	}
	var parts []string
	var res []string
	labels := s.labelsFor(e, sv.Name)
	for _, u := range objs {
		l := u.GetLabels()
		if l == nil {
			l = map[string]string{}
		}
		for k, v := range labels {
			l[k] = v
		}
		u.SetLabels(l)
		b, err := yaml.Marshal(u.Object)
		if err != nil {
			return httpx.Internal(err)
		}
		parts = append(parts, string(b))
		res = append(res, u.GetKind()+"/"+u.GetName())
	}
	content := strings.Join(parts, "---\n")
	rev, err := s.Git.update(ctx, fmt.Sprintf("deploy %s to %s/%s", sv.Name, e.Project, e.Name), map[string]*string{argoPath(e, sv.Name) + "/manifests.yaml": &content})
	if err != nil {
		return httpx.BadRequest("commit manifests of %q to the config repo: %v", sv.Name, err)
	}
	app := s.argoApplication(e, sv.Name)
	name := argoAppName(e, sv.Name)
	err = s.Argo.do(ctx, "POST", "/api/v1/applications?upsert=true", app, nil)
	if err != nil {
		return httpx.BadRequest("create Argo CD application %s: %v", name, err)
	}
	if err := s.argoSync(ctx, name, rev); err != nil {
		return httpx.BadRequest("sync Argo CD application %s: %v", name, err)
	}
	es.Resources = res
	es.Revision = sv.Revision
	return s.saveEnvService(es)
}

// argoSync 刷新并同步，等到同步结果出来（revision 对应本次提交）。
func (s *Server) argoSync(ctx context.Context, name, rev string) error {
	q := "/api/v1/applications/" + url.PathEscape(name)
	var cur argoApp
	if err := s.Argo.do(ctx, "GET", q+"?refresh=hard", nil, &cur); err != nil {
		return err
	}
	body := map[string]any{"prune": true, "revision": rev, "syncOptions": map[string]any{"items": []string{"ServerSideApply=true"}}}
	for i := 0; ; i++ {
		err := s.Argo.do(ctx, "POST", q+"/sync", body, nil)
		if err == nil {
			break
		}
		// 上一次操作还没结束
		if ae, ok := err.(*argoErr); ok && strings.Contains(ae.Msg, "another operation is already in progress") && i < 30 {
			time.Sleep(2 * time.Second)
			continue
		}
		return err
	}
	deadline := time.Now().Add(3 * time.Minute)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(1500 * time.Millisecond):
		}
		var a argoApp
		if err := s.Argo.do(ctx, "GET", q, nil, &a); err != nil {
			return err
		}
		op := a.Status.OperationState
		if op == nil {
			continue
		}
		switch op.Phase {
		case "Succeeded":
			if rev == "" || (op.SyncResult != nil && op.SyncResult.Revision == rev) {
				return nil
			}
		case "Failed", "Error":
			return fmt.Errorf("sync %s: %s", strings.ToLower(op.Phase), op.Message)
		}
	}
	return fmt.Errorf("timed out waiting for sync")
}

// argoRemove 删除服务对应的 Application（连同它部署的资源）和配置仓库里的目录。
func (s *Server) argoRemove(ctx context.Context, e *Env, svc string, cascade bool) error {
	if err := s.argoReady(); err != nil {
		return err
	}
	name := argoAppName(e, svc)
	err := s.Argo.do(ctx, "DELETE", "/api/v1/applications/"+url.PathEscape(name)+fmt.Sprintf("?cascade=%v", cascade), nil, nil)
	if ae, ok := err.(*argoErr); err != nil && !(ok && ae.Status == 404) {
		return httpx.BadRequest("delete Argo CD application %s: %v", name, err)
	}
	// 等资源被级联删除
	for i := 0; i < 60; i++ {
		var a argoApp
		if err := s.Argo.do(ctx, "GET", "/api/v1/applications/"+url.PathEscape(name), nil, &a); err != nil {
			break
		}
		time.Sleep(time.Second)
	}
	if _, err := s.Git.update(ctx, fmt.Sprintf("remove %s from %s/%s", svc, e.Project, e.Name), map[string]*string{argoPath(e, svc): nil}); err != nil {
		return httpx.BadRequest("remove manifests of %q from the config repo: %v", svc, err)
	}
	return nil
}

// argoApps 返回环境里各服务的 Application 状态（key 是服务名）。
func (s *Server) argoApps(ctx context.Context, e *Env) map[string]argoAppView {
	out := map[string]argoAppView{}
	if s.Argo == nil || !s.Cfg.Argo.enabled() {
		return out
	}
	var list struct {
		Items []argoApp `json:"items"`
	}
	sel := url.QueryEscape(fmt.Sprintf("%s=%s,%s=%s", labelProject, e.Project, labelEnv, e.Name))
	if err := s.Argo.do(ctx, "GET", "/api/v1/applications?selector="+sel, nil, &list); err != nil {
		return out
	}
	prefix := argoAppName(e, "")
	for _, a := range list.Items {
		svc := strings.TrimPrefix(a.Metadata.Name, prefix)
		out[svc] = argoAppView{Name: a.Metadata.Name, SyncStatus: a.Status.Sync.Status, HealthStatus: a.Status.Health.Status, Revision: a.Status.Sync.Revision, Path: ""}
	}
	return out
}

func (s *Server) routesArgo(r *httpx.Router) {
	for _, base := range []string{"/openapi/environments", "/openapi/environments/production"} {
		prod := strings.HasSuffix(base, "production")
		// Argo CD 应用列表与手动同步
		r.GET(base+"/:name/argocd", func(c *httpx.Ctx) error {
			k, err := s.requireProjectKey(c)
			if err != nil {
				return err
			}
			e, err := s.getEnv(k, c.Param("name"), prod)
			if err != nil {
				return err
			}
			if !e.argo() {
				return httpx.BadRequest("environment %q is not deployed with Argo CD", e.Name)
			}
			apps := s.argoApps(c.R.Context(), e)
			out := []argoAppView{}
			for svc, a := range apps {
				a.Path = argoPath(e, svc)
				out = append(out, a)
			}
			return c.OK(out)
		})
		r.POST(base+"/:name/service/:svc/argocd/sync", func(c *httpx.Ctx) error {
			k, err := s.requireProjectKey(c)
			if err != nil {
				return err
			}
			e, err := s.getEnv(k, c.Param("name"), prod)
			if err != nil {
				return err
			}
			if !e.argo() {
				return httpx.BadRequest("environment %q is not deployed with Argo CD", e.Name)
			}
			if _, ok := s.envServiceRecord(k, e.Name, prod, c.Param("svc")); !ok {
				return httpx.BadRequest("service %q is not in environment %q", c.Param("svc"), e.Name)
			}
			if err := s.argoReady(); err != nil {
				return err
			}
			if err := s.argoSync(c.R.Context(), argoAppName(e, c.Param("svc")), ""); err != nil {
				return httpx.BadRequest("%v", err)
			}
			return c.Success()
		})
	}
}
