// Package server 是 zadig-lite 的全部业务：路由、环境、流水线、执行引擎。
// 接口路径和 JSON 结构与 Zadig 的 OpenAPI 一致（/openapi/...），Zadig 前端自己用的内部接口放在 /api/...。
package server

import (
	"context"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/robfig/cron/v3"

	"github.com/xiaobaowan1988/zadig-fake/backend/internal/blob"
	"github.com/xiaobaowan1988/zadig-fake/backend/internal/httpx"
	"github.com/xiaobaowan1988/zadig-fake/backend/internal/kube"
	"github.com/xiaobaowan1988/zadig-fake/backend/internal/store"
)

// LocalClusterID 与 Zadig 一致：本集群的固定 ID。
const LocalClusterID = "0123456789abcdef12345678"

type Config struct {
	Addr, DBPath, Token, Kubeconfig string
	JobNamespace                    string // 构建任务（K8s Job）所在的命名空间
	S3                              blob.Config
	S3PublicEndpoint                string // Pod 能访问到的 S3 地址
	BuildBaseImage                  string // 带 ${BuildOS} 占位
	BuildkitImage                   string
	BuildkitAddr                    string // 独立 buildkitd 的地址，如 tcp://buildkitd.zadig-console:1234
	ImagePullPolicy                 string
	ClusterName                     string
	LogDir                          string
	Argo                            argoConf
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

// ConfigFromEnv 从环境变量读配置。
func ConfigFromEnv() Config {
	secure, _ := strconv.ParseBool(env("S3_SECURE", "false"))
	return Config{
		Addr: env("ZLITE_ADDR", ":25100"), DBPath: env("ZLITE_DB", "zlite.db"), Token: os.Getenv("ZLITE_TOKEN"), Kubeconfig: os.Getenv("KUBECONFIG"),
		JobNamespace:     env("ZLITE_NAMESPACE", "zlite"),
		S3:               blob.Config{Endpoint: os.Getenv("S3_ENDPOINT"), AccessKey: os.Getenv("S3_AK"), SecretKey: os.Getenv("S3_SK"), Bucket: env("S3_BUCKET", "zlite"), Secure: secure, LocalDir: env("ZLITE_LOG_DIR", "./data/blob")},
		S3PublicEndpoint: os.Getenv("S3_PUBLIC_ENDPOINT"),
		BuildkitAddr:     os.Getenv("BUILDKIT_ADDR"),
		BuildkitImage:    env("BUILDKIT_IMAGE", "docker.io/moby/buildkit:v0.23.2"),
		BuildBaseImage:   env("BUILD_BASE_IMAGE", "docker.io/library/buildpack-deps:${BuildOS}-scm"),
		ImagePullPolicy:  env("IMAGE_PULL_POLICY", "IfNotPresent"),
		ClusterName:      env("ZLITE_CLUSTER_NAME", "local"),
		Argo:             argoConfFromEnv(),
	}
}

var userHeaderRe = regexp.MustCompile(`^[\w.@+-]+$`)

type Server struct {
	Cfg  Config
	DB   *store.Store
	K    *kube.Client
	Blob *blob.Store
	Argo *argoClient
	Git  *gitops
	R    *httpx.Router
	Cron *cron.Cron
	ctx  context.Context

	mu        sync.Mutex
	running   map[string]context.CancelFunc // 运行中的任务 -> 取消函数，key 是 "<workflow>#<id>"
	sleepJobs map[string]cron.EntryID       // 环境定时睡眠/唤醒
	events    *eventHub
}

func New(ctx context.Context, cfg Config) (*Server, error) {
	if cfg.Token == "" {
		return nil, errNoToken
	}
	db, err := store.Open(cfg.DBPath)
	if err != nil {
		return nil, err
	}
	k, err := kube.New(cfg.Kubeconfig)
	if err != nil {
		return nil, err
	}
	b, err := blob.New(cfg.S3)
	if err != nil {
		return nil, err
	}
	s := &Server{Cfg: cfg, DB: db, K: k, Blob: b, R: &httpx.Router{}, Cron: cron.New(), ctx: ctx, running: map[string]context.CancelFunc{}, sleepJobs: map[string]cron.EntryID{}, events: newEventHub()}
	if cfg.Argo.enabled() {
		s.Argo = newArgoClient(cfg.Argo)
		s.Git = &gitops{c: cfg.Argo, dir: filepath.Join(filepath.Dir(cfg.DBPath), "gitops")}
	}
	s.R.Auth = s.auth
	s.R.Public = func(method, path string) bool {
		return method == "GET" && (path == "/api/health" || path == "/api/system/initialization/status")
	}
	s.routes()
	if err := s.ensureSystem(ctx); err != nil {
		return nil, err
	}
	s.Cron.Start()
	s.restoreSleepCrons()
	s.recoverTasks()
	return s, nil
}

var errNoToken = &httpx.APIError{Status: 500, Code: 500, Message: "config", Description: "ZLITE_TOKEN is required"}

func (s *Server) Handler() http.Handler { return s.R }

// auth：Authorization: Bearer <token>，SSE / WebSocket 这种带不了请求头的场合也接受 ?token=。
func (s *Server) auth(c *httpx.Ctx) error {
	tok := strings.TrimPrefix(c.R.Header.Get("Authorization"), "Bearer ")
	if tok == "" {
		tok = c.Query("token")
	}
	if tok == "" {
		return httpx.Unauthorized("missing authorization header")
	}
	if tok != s.Cfg.Token {
		return httpx.Unauthorized("invalid token")
	}
	c.User = "admin"
	// 前面的 BFF 已经验证过用户，把真实用户名带过来，用于任务创建人、变更记录等
	if u := c.R.Header.Get("X-Zlite-User"); u != "" && len(u) <= 64 && userHeaderRe.MatchString(u) {
		c.User = u
	}
	return nil
}

func (s *Server) routes() {
	r := s.R
	r.GET("/api/health", func(c *httpx.Ctx) error { return c.OK(map[string]string{"status": "ok"}) })
	r.GET("/api/system/initialization/status", func(c *httpx.Ctx) error { return c.OK(map[string]bool{"initialized": true}) })
	s.routesProjects(r)
	s.routesCodeHosts(r)
	s.routesArgo(r)
	s.routesEnvs(r)
	s.routesEnvExtra(r)
	s.routesWorkflows(r)
}

func logf(format string, a ...any) { log.Printf(format, a...) }

func now() int64 { return time.Now().Unix() }

func envOr(k, def string) string { return env(k, def) }
