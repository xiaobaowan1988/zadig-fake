package server

import (
	"bufio"
	"context"
	"encoding/base64"
	"fmt"
	"math/rand"
	"path"
	"regexp"
	"sort"
	"strings"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type logFn func(format string, a ...any)

/* ------------------------------ 部署任务 ------------------------------ */

// execDeploy 把镜像更新到环境里的服务：找到含有该组件的工作负载，改镜像，等滚动更新完成。
func (s *Server) execDeploy(ctx context.Context, tc *TaskCtx, job map[string]any, logf logFn) (map[string]any, error) {
	sp := jspec(job)
	envName, prod := jstr(sp, "env"), false
	prod, _ = sp["production"].(bool)
	if envName == "" {
		return nil, fmt.Errorf("no environment selected")
	}
	e, err := s.getEnv(tc.Project, envName, prod)
	if err != nil {
		return nil, err
	}
	if e.Sleeping {
		return nil, fmt.Errorf("environment %q is sleeping", envName)
	}
	timeout := 10 * time.Minute
	if v, ok := sp["timeout"].(float64); ok && v > 0 {
		timeout = time.Duration(v) * time.Minute
	}
	fromJob := jstr(sp, "source") == "fromjob"
	src := jstr(sp, "origin_job_name")
	if src == "" {
		src = jstr(sp, "job_name")
	}
	logf("Start deploy to environment %s (namespace %s).", e.Name, e.Namespace)
	summary := map[string]any{}
	svcs := asList(sp["services"])
	if len(svcs) == 0 {
		return nil, fmt.Errorf("no service selected to deploy")
	}
	for _, x := range svcs {
		sm, _ := x.(map[string]any)
		svc := jstr(sm, "service_name")
		for _, mx := range asList(sm["modules"]) {
			mm, _ := mx.(map[string]any)
			module, image := jstr(mm, "service_module"), tc.subst(jstr(mm, "image"))
			if fromJob {
				image = tc.output(src, svc, module)
				if image == "" {
					return nil, fmt.Errorf("upstream job %q did not produce an image for %s/%s (its build needs a docker build step)", src, svc, module)
				}
			}
			if image == "" {
				return nil, fmt.Errorf("image of %s/%s is empty", svc, module)
			}
			ws, err := s.workloadsOf(ctx, e, svc)
			if err != nil {
				return nil, err
			}
			var target *Workload
			for i := range ws {
				for _, c := range ws[i].Containers {
					if c.Name == module {
						target = &ws[i]
					}
				}
			}
			if target == nil {
				return nil, fmt.Errorf("service %s has no component %q in environment %s", svc, module, e.Name)
			}
			logf("Update %s/%s container %s → %s", strings.ToLower(target.Kind), target.Name, module, image)
			unlock := lockEnv(e.id())
			err = s.setImage(ctx, e, svc, target.Kind, target.Name, module, image)
			unlock()
			if err != nil {
				return nil, err
			}
			if err := s.waitRollout(ctx, e, *target, timeout, logf); err != nil {
				return nil, err
			}
			summary["service_name"], summary["service_module"], summary["image"] = svc, module, image
		}
	}
	logf("Deploy finished.")
	return summary, nil
}

// waitRollout 等工作负载滚动更新完成；镜像拉取失败等明显的错误会尽早失败，而不是干等到超时。
func (s *Server) waitRollout(ctx context.Context, e *Env, w Workload, timeout time.Duration, logf logFn) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	var lastLog time.Time
	badSince := map[string]time.Time{}
	for {
		select {
		case <-ctx.Done():
			if ctx.Err() == context.DeadlineExceeded {
				return fmt.Errorf("timed out waiting for %s/%s to roll out", w.Kind, w.Name)
			}
			return ctx.Err()
		case <-tick.C:
		}
		ready, want, done, err := s.rolloutState(ctx, e, w)
		if err != nil {
			return err
		}
		if time.Since(lastLog) > 5*time.Second {
			logf("Waiting for %s/%s to roll out: %d/%d ready.", strings.ToLower(w.Kind), w.Name, ready, want)
			lastLog = time.Now()
		}
		if done {
			logf("%s/%s rolled out.", strings.ToLower(w.Kind), w.Name)
			return nil
		}
		// 拉不到镜像 / 一直崩溃：持续 90 秒就判失败
		pods, _ := s.K.CS.CoreV1().Pods(e.Namespace).List(ctx, metav1.ListOptions{LabelSelector: fmt.Sprintf("%s=%s,%s=%s", labelService, "", labelEnv, e.Name)})
		_ = pods
		if reason := s.podProblem(ctx, e, w); reason != "" {
			if t, ok := badSince[reason]; !ok {
				badSince[reason] = time.Now()
			} else if time.Since(t) > 90*time.Second {
				return fmt.Errorf("%s/%s failed to roll out: %s", w.Kind, w.Name, reason)
			}
		}
	}
}

func (s *Server) rolloutState(ctx context.Context, e *Env, w Workload) (ready, want int32, done bool, err error) {
	switch w.Kind {
	case "Deployment":
		d, err := s.K.CS.AppsV1().Deployments(e.Namespace).Get(ctx, w.Name, metav1.GetOptions{})
		if err != nil {
			return 0, 0, false, err
		}
		want = ptrOr(d.Spec.Replicas, 1)
		done = d.Generation <= d.Status.ObservedGeneration && d.Status.UpdatedReplicas == want && d.Status.Replicas == want && d.Status.AvailableReplicas == want
		return d.Status.AvailableReplicas, want, done, nil
	case "StatefulSet":
		d, err := s.K.CS.AppsV1().StatefulSets(e.Namespace).Get(ctx, w.Name, metav1.GetOptions{})
		if err != nil {
			return 0, 0, false, err
		}
		want = ptrOr(d.Spec.Replicas, 1)
		done = d.Generation <= d.Status.ObservedGeneration && d.Status.UpdatedReplicas == want && d.Status.ReadyReplicas == want
		return d.Status.ReadyReplicas, want, done, nil
	}
	return 1, 1, true, nil
}

func (s *Server) podProblem(ctx context.Context, e *Env, w Workload) string {
	pl, err := s.K.CS.CoreV1().Pods(e.Namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return ""
	}
	for _, p := range pl.Items {
		if !strings.HasPrefix(p.Name, w.Name+"-") {
			continue
		}
		for _, cs := range p.Status.ContainerStatuses {
			if cs.State.Waiting != nil {
				switch cs.State.Waiting.Reason {
				case "ErrImagePull", "ImagePullBackOff", "InvalidImageName", "CrashLoopBackOff", "CreateContainerConfigError":
					return fmt.Sprintf("pod %s: %s (%s)", p.Name, cs.State.Waiting.Reason, cs.State.Waiting.Message)
				}
			}
		}
	}
	return ""
}

/* ------------------------------ 构建 / 通用任务（在集群里起 Job） ------------------------------ */

var buildOSImages = map[string]string{"ubuntu 16.04": "xenial", "ubuntu 18.04": "bionic", "ubuntu 20.04": "focal", "ubuntu 22.04": "jammy", "ubuntu 24.04": "noble"}

// baseImage：build_os 是带 / 或 : 的就是自定义镜像，否则按系统名换成基础镜像。
func (s *Server) baseImage(buildOS string) string {
	if strings.ContainsAny(buildOS, "/:") {
		return buildOS
	}
	os := buildOS
	if v, ok := buildOSImages[strings.ToLower(buildOS)]; ok {
		os = v
	}
	return strings.ReplaceAll(s.Cfg.BuildBaseImage, "${BuildOS}", os)
}

func (s *Server) execBuild(ctx context.Context, tc *TaskCtx, jobName string, job map[string]any, logf logFn, raw func(string)) (map[string]any, error) {
	sp := jspec(job)
	selected := asList(sp["service_and_builds"])
	if len(selected) == 0 {
		return nil, fmt.Errorf("no service selected to build")
	}
	summary := map[string]any{}
	for _, x := range selected {
		m, _ := x.(map[string]any)
		svc, module := jstr(m, "service_name"), jstr(m, "service_module")
		b, err := s.getBuild(tc.Project, jstr(m, "build_name"))
		if err != nil {
			return nil, err
		}
		if b.ScriptType != "shell" {
			return nil, fmt.Errorf("script type %q is not supported", b.ScriptType)
		}
		pj := &podJob{
			Name: jobName, Image: s.baseImage(b.BuildOS), Script: tc.subst(b.BuildScript), Env: map[string]string{},
			Timeout: 60 * time.Minute, Service: svc, Module: module,
		}
		if b.Advanced != nil {
			if b.Advanced.Timeout > 0 {
				pj.Timeout = time.Duration(b.Advanced.Timeout) * time.Minute
			}
			pj.Resources = b.Advanced.Spec
			if cs := b.Advanced.CacheSetting; cs != nil && cs.Enabled {
				pj.CacheDir = cs.CacheDir
				if pj.CacheDir == "" {
					pj.CacheDir = "/workspace"
				}
				pj.CacheKey = fmt.Sprintf("%s/cache/%s/%s/zadig-build-cache.tar.gz", tc.WfKey, svc, module)
			}
		}
		for _, kv := range b.Parameters {
			pj.Env[kv.Key] = tc.subst(kv.Str())
		}
		for _, kv := range asList(m["key_vals"]) { // 本次运行填写的变量覆盖构建里的默认值
			km, _ := kv.(map[string]any)
			pj.Env[jstr(km, "key")] = tc.subst(fmt.Sprint(km["value"]))
		}
		for _, rv := range asList(m["repos"]) {
			rm, _ := rv.(map[string]any)
			pj.Repos = append(pj.Repos, repoFromMap(rm))
		}
		if b.DockerBuild != nil {
			plan, err := s.dockerPlanFor(tc, sp, b, svc, module)
			if err != nil {
				return nil, err
			}
			pj.Docker, pj.Env["IMAGE"] = plan, plan.Image
		}
		s.addSystemEnv(pj, tc)
		logf("Start build %s/%s with build config %s.", svc, module, b.Name)
		if err := s.runPodJob(ctx, tc, pj, logf, raw); err != nil {
			return nil, err
		}
		summary["service_name"], summary["service_module"] = svc, module
		if pj.Docker != nil {
			summary["image"] = pj.Docker.Image
			tc.setOutput(jstr(job, "name"), svc, module, pj.Docker.Image)
		}
	}
	return summary, nil
}

// dockerPlanFor 算出要推送的镜像名：<仓库地址>/<命名空间>/<镜像名>:<时间戳>-<任务ID>-<工作流>。
func (s *Server) dockerPlanFor(tc *TaskCtx, sp map[string]any, b *Build, svc, module string) (*dockerPlan, error) {
	var reg Registry
	if ok, _ := s.DB.Get("registry", jstr(sp, "docker_registry_id"), &reg); !ok {
		return nil, fmt.Errorf("image registry of the build job is not found")
	}
	imgName := module
	if sv, err := s.getService(tc.Project, svc, false); err == nil {
		cbs, _ := containersOf(sv.Yaml)
		for _, cb := range cbs {
			if cb.Name == module && cb.ImageName != "" {
				imgName = cb.ImageName
			}
		}
	}
	host := strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(reg.Address, "https://"), "http://"), "/")
	path := host
	if reg.Namespace != "" {
		path += "/" + reg.Namespace
	}
	tag := fmt.Sprintf("%s-%d-%s", time.Now().Format("20060102150405"), tc.TaskID, tc.WfKey)
	d := b.DockerBuild
	df := jstr(d, "docker_file")
	if df == "" {
		df = "Dockerfile"
	}
	wd := jstr(d, "work_dir")
	if wd == "" {
		wd = "."
	}
	if s.Cfg.BuildkitAddr == "" {
		return nil, fmt.Errorf("zadig-lite has no buildkitd configured (set BUILDKIT_ADDR, e.g. tcp://buildkitd.zadig-console:1234)")
	}
	pl, err := s.dockerPlanBase(tc, reg, host, path, imgName, tag, d, df, wd, svc, module)
	return pl, err
}

func (s *Server) dockerPlanBase(tc *TaskCtx, reg Registry, host, path, imgName, tag string, d map[string]any, df, wd, svc, module string) (*dockerPlan, error) {
	pl := &dockerPlan{Addr: s.Cfg.BuildkitAddr}
	if s.Blob.HasS3() {
		ep := s.Cfg.S3PublicEndpoint
		if ep == "" {
			ep = s.Cfg.S3.Endpoint
		}
		if !strings.HasPrefix(ep, "http://") && !strings.HasPrefix(ep, "https://") {
			scheme := "http://"
			if s.Cfg.S3.Secure {
				scheme = "https://"
			}
			ep = scheme + ep
		}
		pl.CacheName = fmt.Sprintf("buildkit-cache/%s/%s/%s", tc.Project, svc, module)
		pl.S3Endpoint, pl.S3Bucket, pl.S3AK, pl.S3SK = ep, s.Cfg.S3.Bucket, s.Cfg.S3.AccessKey, s.Cfg.S3.SecretKey
	}
	pl.Image, pl.Host, pl.User, pl.Pass, pl.WorkDir, pl.DockerFile = path+"/"+imgName+":"+tag, host, reg.AccessKey, reg.SecretKey, wd, df
	pl.BuildArgs, pl.Platform = jstr(d, "build_args"), jstr(d, "platform")
	pl.Insecure = !reg.EnableTLS && !strings.HasPrefix(reg.Address, "https://")
	return pl, nil
}

func (s *Server) execFreestyle(ctx context.Context, tc *TaskCtx, jobName string, job map[string]any, logf logFn, raw func(string)) (map[string]any, error) {
	sp := jspec(job)
	script := jstr(sp, "script")
	if script == "" {
		return nil, fmt.Errorf("script is empty")
	}
	if st := jstr(sp, "script_type"); st != "" && st != "shell" {
		return nil, fmt.Errorf("script type %q is not supported", st)
	}
	rt, _ := sp["runtime"].(map[string]any)
	image := s.baseImage(orStr(jstr(rt, "build_os"), "ubuntu 20.04"))
	if jstr(rt, "image_from") == "custom" && jstr(rt, "image_id") != "" {
		image = jstr(rt, "image_id")
	}
	pj := &podJob{Name: jobName, Image: image, Script: tc.subst(script), Env: map[string]string{}, Timeout: 60 * time.Minute}
	if adv, ok := sp["advanced_setting"].(map[string]any); ok {
		if v, ok := adv["timeout"].(float64); ok && v > 0 {
			pj.Timeout = time.Duration(v) * time.Minute
		}
		if rs, ok := adv["res_req_spec"].(map[string]any); ok {
			pj.Resources = rs
		}
	}
	for _, kv := range asList(sp["envs"]) {
		km, _ := kv.(map[string]any)
		pj.Env[jstr(km, "key")] = tc.subst(fmt.Sprint(km["value"]))
	}
	for _, rv := range asList(sp["repos"]) {
		rm, _ := rv.(map[string]any)
		pj.Repos = append(pj.Repos, repoFromMap(rm))
	}
	s.addSystemEnv(pj, tc)
	logf("Start freestyle job %s.", jstr(job, "name"))
	return map[string]any{}, s.runPodJob(ctx, tc, pj, logf, raw)
}

func repoFromMap(m map[string]any) RepoInput {
	r := RepoInput{CodeHostName: jstr(m, "codehost_name"), RepoNamespace: jstr(m, "repo_namespace"), RepoName: jstr(m, "repo_name"), Branch: jstr(m, "branch"), Tag: jstr(m, "tag"),
		CommitID: jstr(m, "commit_id"), RemoteName: jstr(m, "remote_name"), CheckoutPath: jstr(m, "checkout_path"), Address: jstr(m, "address")}
	r.EnableCommit, _ = m["enable_commit"].(bool)
	switch ps := m["prs"].(type) {
	case []int:
		r.PRs = ps
	case []any:
		for _, p := range ps {
			if f, ok := p.(float64); ok {
				r.PRs = append(r.PRs, int(f))
			}
		}
	}
	return r
}

func (s *Server) addSystemEnv(pj *podJob, tc *TaskCtx) {
	for k, v := range map[string]string{
		"PROJECT": tc.Project, "WORKFLOW": tc.WfKey, "TASK_ID": fmt.Sprint(tc.TaskID), "TASK_CREATOR": tc.Creator, "WORKSPACE": "/workspace",
		"SERVICE": pj.Service, "SERVICE_NAME": pj.Service, "SERVICE_MODULE": pj.Module,
	} {
		if _, set := pj.Env[k]; !set {
			pj.Env[k] = v
		}
	}
}

// podJob 描述一个要在集群里跑的脚本任务。
type podJob struct {
	Name, Image, Script, Service, Module string
	Env                                  map[string]string
	Repos                                []RepoInput
	Timeout                              time.Duration
	CacheDir, CacheKey                   string
	Resources                            map[string]any
	Docker                               *dockerPlan
}

// dockerPlan 描述构建完成后的镜像构建与推送（通过 Pod 里的 BuildKit 边车完成）。
type dockerPlan struct {
	Image, Host, User, Pass, WorkDir, DockerFile, BuildArgs string
	Platform                                                string
	Insecure                                                bool
	Addr                                                    string // 独立 buildkitd 的地址
	CacheName                                               string // 非空表示用 S3（MinIO）做层缓存
	S3Endpoint, S3Bucket, S3AK, S3SK                        string
}

var envNameRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func shQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// bootstrap 生成 Pod 里运行的脚本：恢复缓存 → 拉代码 → 执行用户脚本 → 保存缓存。
// 缓存和代码都只依赖容器里的 curl / tar / git，不需要在镜像里放任何 Zadig 的程序。
func (pj *podJob) bootstrap(cacheGet, cachePut string, logf logFn) (string, error) {
	var b strings.Builder
	b.WriteString(`set -u
log() { echo "[$(date '+%Y-%m-%d %H:%M:%S')]	$*"; }
mkdir -p /workspace && cd /workspace
`)
	if pj.CacheKey != "" {
		if cacheGet == "" {
			logf("Cache is enabled but object storage is not configured; running without cache.")
		} else {
			fmt.Fprintf(&b, `log "Start download archive zadig-build-cache.tar.gz."
if curl -fsS -o /tmp/zlite-cache.tgz %s 2>/tmp/zlite-cache.err; then
  tar -xzf /tmp/zlite-cache.tgz -C / && log "Download Archive ended." || log "cache archive is damaged, ignoring"
else
  log "no cache found: $(head -c 200 /tmp/zlite-cache.err | tr '\n' ' ')"
fi
`, shQuote(cacheGet))
		}
	}
	for i, r := range pj.Repos {
		dir := r.CheckoutPath
		if dir == "" {
			dir = r.RepoName
		}
		auth := ""
		if r.Auth != "" {
			auth = fmt.Sprintf(`-c http.extraHeader="Authorization: Basic $ZLITE_GIT_AUTH_%d" `, i)
		}
		fmt.Fprintf(&b, "log %s\n", shQuote("Start git clone "+r.RepoName+"."))
		depth := "--depth 1 "
		if r.EnableCommit || len(r.PRs) > 0 {
			depth = ""
		}
		ref := r.Branch
		if r.Tag != "" {
			ref = r.Tag
		}
		branchOpt := ""
		if ref != "" && !r.EnableCommit {
			branchOpt = "--branch " + shQuote(ref) + " "
		}
		fmt.Fprintf(&b, "git %sclone %s%s%s %s || exit 1\n", auth, depth, branchOpt, shQuote(r.Address), shQuote(dir))
		if r.EnableCommit && r.CommitID != "" {
			fmt.Fprintf(&b, "git -C %s checkout %s || exit 1\n", shQuote(dir), shQuote(r.CommitID))
		}
		for _, n := range r.PRs {
			fmt.Fprintf(&b, "log %s\ncd %s && git %sfetch origin %s:zlite-pr-%d && git -c user.name=zadig -c user.email=zadig@localhost merge --no-edit zlite-pr-%d || exit 1; cd /workspace\n",
				shQuote(fmt.Sprintf("Merge PR #%d.", n)), shQuote(dir), auth, shQuote(prRef(r.HostType, n)), n, n)
		}
	}
	b.WriteString(`echo "$ZLITE_SCRIPT_B64" | base64 -d > /tmp/zlite-script.sh
log "Executing user script."
bash -e /tmp/zlite-script.sh 2>&1 | while IFS= read -r line; do echo "[$(date '+%Y-%m-%d %H:%M:%S')]   $line"; done
rc=${PIPESTATUS[0]}
log "Script Execution ended."
`)
	if d := pj.Docker; d != nil {
		args := ""
		for _, f := range strings.Fields(d.BuildArgs) {
			if f == "--build-arg" {
				continue
			}
			args += " --opt " + shQuote("build-arg:"+strings.TrimPrefix(f, "--build-arg="))
		}
		if d.Platform != "" {
			args += " --opt " + shQuote("platform="+d.Platform)
		}
		insecure := ""
		if d.Insecure {
			insecure = ",registry.insecure=true"
		}
		cache := ""
		if d.CacheName != "" { // 层缓存放在 MinIO：先导入，构建完导出（mode=max 连中间层一起存）
			c := fmt.Sprintf("type=s3,region=us-east-1,bucket=%s,name=%s,endpoint_url=%s,use_path_style=true", d.S3Bucket, d.CacheName, d.S3Endpoint)
			cache = fmt.Sprintf(` --import-cache %[1]s,access_key_id="$ZLITE_S3_AK",secret_access_key="$ZLITE_S3_SK" --export-cache %[1]s,mode=max,access_key_id="$ZLITE_S3_AK",secret_access_key="$ZLITE_S3_SK"`, shQuote(c))
		}
		dockerfile := path.Join(d.WorkDir, d.DockerFile)
		fmt.Fprintf(&b, `if [ "$rc" -eq 0 ]; then
  export PATH=/zlite-tools:$PATH DOCKER_CONFIG=/tmp/docker-config
  bk() { buildctl --addr %[10]s "$@"; }
  log "Waiting for buildkitd."
  for i in $(seq 1 30); do bk debug workers >/dev/null 2>&1 && break; sleep 1; done
  if ! bk debug workers >/dev/null 2>&1; then log "buildkitd is not reachable at %[10]s"; rc=1; else
    if [ -n %[2]s ]; then mkdir -p "$DOCKER_CONFIG"; printf '{"auths":{%%s:{"auth":"%%s"}}}' %[4]s "$(printf %%s %[2]s:%[3]s | base64 -w0)" > "$DOCKER_CONFIG/config.json"; fi
    log "Start image build %[1]s."
    bk build --frontend dockerfile.v0 --local context=%[5]s --local dockerfile=%[6]s --opt filename=%[7]s%[8]s%[11]s \
      --output type=image,name=%[1]s,push=true%[9]s 2>&1 | sed 's/^/  /'; rc=${PIPESTATUS[0]}
    [ "$rc" -eq 0 ] && log "Image build and push ended." || log "image build/push failed"
  fi
fi
`, shQuote(d.Image), shQuote(d.User), shQuote(d.Pass), shQuote(`"`+d.Host+`"`), shQuote(d.WorkDir), shQuote(path.Dir(dockerfile)), shQuote(path.Base(dockerfile)), args, insecure, shQuote(d.Addr), cache)
	}
	if pj.CacheKey != "" && cachePut != "" {
		fmt.Fprintf(&b, `if [ "$rc" -eq 0 ]; then
  log "Start tar archive zadig-build-cache.tar.gz."
  if tar -czf /tmp/zlite-cache-up.tgz -C / %s 2>/dev/null && curl -fsS -T /tmp/zlite-cache-up.tgz %s >/dev/null; then log "Finish archive zadig-build-cache.tar.gz."; else log "failed to upload cache (ignored)"; fi
fi
`, shQuote(strings.TrimPrefix(pj.CacheDir, "/")), shQuote(cachePut))
	}
	b.WriteString(`if [ "$rc" -eq 0 ]; then log "Job Status: success"; else log "Job Status: fail (exit code $rc)"; fi
exit $rc
`)
	return b.String(), nil
}

func (s *Server) runPodJob(ctx context.Context, tc *TaskCtx, pj *podJob, logf logFn, raw func(string)) error {
	var cacheGet, cachePut string
	if pj.CacheKey != "" && s.Blob.HasS3() {
		var err error
		if cacheGet, err = s.Blob.PresignGet(ctx, pj.CacheKey, s.Cfg.S3PublicEndpoint, 3*time.Hour); err != nil {
			return err
		}
		if cachePut, err = s.Blob.PresignPut(ctx, pj.CacheKey, s.Cfg.S3PublicEndpoint, 3*time.Hour); err != nil {
			return err
		}
	}
	if err := s.resolveRepos(pj.Repos); err != nil {
		return err
	}
	for i, r := range pj.Repos {
		if r.Auth != "" {
			pj.Env[fmt.Sprintf("ZLITE_GIT_AUTH_%d", i)] = r.Auth
		}
	}
	script, err := pj.bootstrap(cacheGet, cachePut, logf)
	if err != nil {
		return err
	}
	ns := s.Cfg.JobNamespace
	name := strings.ToLower(fmt.Sprintf("%s-%d-%s", tc.WfKey, tc.TaskID, randSuffix(5)))
	if len(name) > 60 {
		name = name[len(name)-60:]
	}
	name = strings.TrimLeft(name, "-")
	env := []corev1.EnvVar{{Name: "ZLITE_SCRIPT_B64", Value: base64.StdEncoding.EncodeToString([]byte(pj.Script))}}
	keys := make([]string, 0, len(pj.Env))
	for k := range pj.Env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if !envNameRe.MatchString(k) {
			logf("Ignoring variable %q: not a valid environment variable name.", k)
			continue
		}
		env = append(env, corev1.EnvVar{Name: k, Value: pj.Env[k]})
	}
	one, zero := int32(1), int32(0)
	deadline, ttl := int64(pj.Timeout.Seconds()), int32(3600)
	labels := map[string]string{labelManaged: "zlite", "zlite.io/workflow": tc.WfKey, "zlite.io/task": fmt.Sprint(tc.TaskID)}
	job := &batchv1.Job{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns, Labels: labels},
		Spec: batchv1.JobSpec{
			Completions: &one, Parallelism: &one, BackoffLimit: &zero, ActiveDeadlineSeconds: &deadline, TTLSecondsAfterFinished: &ttl,
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: labels},
				Spec: corev1.PodSpec{
					RestartPolicy: corev1.RestartPolicyNever,
					Containers: []corev1.Container{{
						Name: "job", Image: pj.Image, ImagePullPolicy: corev1.PullPolicy(s.Cfg.ImagePullPolicy), Command: []string{"bash", "-c"}, Args: []string{script}, Env: env,
						WorkingDir: "/workspace", Resources: podResources(pj.Resources),
						VolumeMounts: []corev1.VolumeMount{{Name: "workspace", MountPath: "/workspace"}},
					}},
					Volumes: []corev1.Volume{{Name: "workspace", VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}}},
				},
			},
		},
	}
	if pj.Docker != nil {
		addBuildctl(&job.Spec.Template.Spec, s.Cfg.BuildkitImage)
		if pj.Docker.CacheName != "" {
			c := &job.Spec.Template.Spec.Containers[0]
			c.Env = append(c.Env, corev1.EnvVar{Name: "ZLITE_S3_AK", Value: pj.Docker.S3AK}, corev1.EnvVar{Name: "ZLITE_S3_SK", Value: pj.Docker.S3SK})
		}
	}
	if _, err := s.K.CS.BatchV1().Jobs(ns).Create(ctx, job, metav1.CreateOptions{}); err != nil {
		return fmt.Errorf("create job: %w", err)
	}
	logf("Created job %s/%s (image %s).", ns, name, pj.Image)
	defer func() { // 不管成功失败都清理：日志已经在引擎里保存了
		bg := metav1.DeletePropagationBackground
		_ = s.K.CS.BatchV1().Jobs(ns).Delete(context.Background(), name, metav1.DeleteOptions{PropagationPolicy: &bg})
	}()
	return s.watchPodJob(ctx, ns, name, pj.Timeout, logf, raw)
}

func randSuffix(n int) string {
	const letters = "abcdefghijklmnopqrstuvwxyz0123456789"
	b := make([]byte, n)
	for i := range b {
		b[i] = letters[rand.Intn(len(letters))]
	}
	return string(b)
}

func podResources(spec map[string]any) corev1.ResourceRequirements {
	rr := corev1.ResourceRequirements{Limits: corev1.ResourceList{}, Requests: corev1.ResourceList{}}
	num := func(k string) int64 {
		switch v := spec[k].(type) {
		case float64:
			return int64(v)
		case int64:
			return v
		case int:
			return int64(v)
		}
		return 0
	}
	if v := num("cpu_limit"); v > 0 {
		rr.Limits[corev1.ResourceCPU] = *resource.NewMilliQuantity(v, resource.DecimalSI)
	}
	if v := num("memory_limit"); v > 0 {
		rr.Limits[corev1.ResourceMemory] = *resource.NewQuantity(v*1024*1024, resource.BinarySI)
	}
	if v := num("cpu_request"); v > 0 {
		rr.Requests[corev1.ResourceCPU] = *resource.NewMilliQuantity(v, resource.DecimalSI)
	}
	if v := num("memory_request"); v > 0 {
		rr.Requests[corev1.ResourceMemory] = *resource.NewQuantity(v*1024*1024, resource.BinarySI)
	}
	return rr
}

// watchPodJob 等 Pod 起来、转发日志、直到 Pod 结束，返回执行结果。
func (s *Server) watchPodJob(ctx context.Context, ns, job string, timeout time.Duration, logf logFn, raw func(string)) error {
	deadline := time.Now().Add(timeout + 2*time.Minute)
	started := time.Now()
	streaming := false
	logDone := make(chan struct{})
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	var badSince time.Time
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
		}
		if time.Now().After(deadline) {
			return context.DeadlineExceeded
		}
		pl, err := s.K.CS.CoreV1().Pods(ns).List(ctx, metav1.ListOptions{LabelSelector: "job-name=" + job})
		if err != nil {
			continue
		}
		if len(pl.Items) == 0 {
			if time.Since(started) > time.Minute {
				return fmt.Errorf("no pod was created for job %s", job)
			}
			continue
		}
		p := pl.Items[0]
		if !streaming && p.Status.Phase != corev1.PodPending {
			streaming = true
			go func() { defer close(logDone); s.streamPodLogs(ctx, ns, p.Name, raw) }()
		}
		for _, cs := range p.Status.ContainerStatuses {
			if w := cs.State.Waiting; w != nil {
				switch w.Reason {
				case "ErrImagePull", "ImagePullBackOff", "InvalidImageName", "CreateContainerConfigError":
					if badSince.IsZero() {
						badSince = time.Now()
						logf("Container waiting: %s %s", w.Reason, w.Message)
					} else if time.Since(badSince) > 90*time.Second {
						return fmt.Errorf("pod %s cannot start: %s: %s", p.Name, w.Reason, w.Message)
					}
				}
			}
		}
		switch p.Status.Phase {
		case corev1.PodSucceeded:
			s.waitLog(logDone, streaming)
			return nil
		case corev1.PodFailed:
			s.waitLog(logDone, streaming)
			code, reason := int32(-1), p.Status.Reason
			for _, cs := range p.Status.ContainerStatuses {
				if t := cs.State.Terminated; t != nil {
					code = t.ExitCode
					if t.Reason != "" {
						reason = t.Reason
					}
				}
			}
			if reason == "DeadlineExceeded" {
				return context.DeadlineExceeded
			}
			return fmt.Errorf("job exited with code %d (%s)", code, reason)
		}
	}
}

func (s *Server) waitLog(done chan struct{}, streaming bool) {
	if !streaming {
		return
	}
	select {
	case <-done:
	case <-time.After(15 * time.Second):
	}
}

func (s *Server) streamPodLogs(ctx context.Context, ns, pod string, raw func(string)) {
	for attempt := 0; attempt < 5 && ctx.Err() == nil; attempt++ {
		st, err := s.K.CS.CoreV1().Pods(ns).GetLogs(pod, &corev1.PodLogOptions{Container: "job", Follow: true}).Stream(ctx)
		if err != nil {
			time.Sleep(time.Second)
			continue
		}
		sc := bufio.NewScanner(st)
		sc.Buffer(make([]byte, 64*1024), 1<<20)
		for sc.Scan() {
			raw(strings.TrimRight(sc.Text(), "\r"))
		}
		st.Close()
		return
	}
}

// addBuildctl 用初始化容器把 buildctl 拷出来：构建 Pod 只是 buildkitd 的客户端，不需要特权，也不需要 docker。
func addBuildctl(p *corev1.PodSpec, image string) {
	p.Volumes = append(p.Volumes, corev1.Volume{Name: "tools", VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}})
	p.InitContainers = append(p.InitContainers,
		corev1.Container{Name: "buildctl", Image: image, ImagePullPolicy: corev1.PullIfNotPresent, Command: []string{"sh", "-c", "cp /usr/bin/buildctl /zlite-tools/buildctl"},
			VolumeMounts: []corev1.VolumeMount{{Name: "tools", MountPath: "/zlite-tools"}}})
	p.Containers[0].VolumeMounts = append(p.Containers[0].VolumeMounts, corev1.VolumeMount{Name: "tools", MountPath: "/zlite-tools"})
}
