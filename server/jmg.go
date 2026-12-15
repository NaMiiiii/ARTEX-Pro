package server

// Jmg 管理：Java worker 代理层。生成能力由 tools/jmg-bridge 提供（仅回环），
// 本文件负责鉴权（由 requireAuth 统一施加）、任务与资产范围校验、能力矩阵二次校验、
// 产物落盘与脱敏审计，并向 agent 暴露同级的 JmgBridge。

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/wpsec/ARTEX-local/agent"
)

const (
	jmgRequestMaxBytes = 4 << 20
	jmgArtifactMax     = 2 << 20
	jmgWorkerTimeout   = 30 * time.Second
	jmgHealthTimeout   = 10 * time.Second
)

// jmgWorker 管理 Java worker 子进程。懒启动：首次请求时拉起并轮询 /health。
// worker 只绑定 127.0.0.1，端口不映射到宿主机；Shutdown 随主进程关闭子进程。
type jmgWorker struct {
	mu       sync.Mutex
	proc     *exec.Cmd
	baseURL  string
	startErr error
}

var jmgWorkerInst = &jmgWorker{}

func (w *jmgWorker) ensure() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.baseURL != "" {
		return nil
	}
	if w.startErr != nil {
		return w.startErr
	}
	port, err := freeLoopbackPort()
	if err != nil {
		w.startErr = fmt.Errorf("分配回环端口失败: %w", err)
		return w.startErr
	}
	cp, ok := jmgWorkerClasspath()
	if !ok {
		w.startErr = fmt.Errorf("未找到 Jmg worker JAR（设置 JMG_WORKER_JAR / JMG_JAR 或放入 /opt/jmg/）")
		return w.startErr
	}
	cmd := exec.Command(jmgJavaBin(), "-cp", cp, "jmg.bridge.Main")
	cmd.Env = append(os.Environ(), "JMG_WORKER_PORT="+strconv.Itoa(port))
	// 不接管 worker 的 stdout/stderr：Jmg 内部 printStackTrace 可能带出参数片段，
	// 丢弃以避免凭据/载荷进入服务端日志；就绪判定完全依赖 /health 轮询。
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		w.startErr = fmt.Errorf("启动 Jmg worker 失败: %w", err)
		return w.startErr
	}
	base := "http://127.0.0.1:" + strconv.Itoa(port)
	if err := waitJmgHealthy(base); err != nil {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
		w.startErr = fmt.Errorf("Jmg worker 健康检查失败: %w", err)
		return w.startErr
	}
	w.proc = cmd
	w.baseURL = base
	log.Printf("[jmg] worker ready at %s", base)
	go func() {
		_ = cmd.Wait() // 回收子进程；非正常退出时由 call 侧 reset 重启
	}()
	return nil
}

func (w *jmgWorker) reset() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.proc != nil && w.proc.Process != nil {
		_ = w.proc.Process.Kill()
		_, _ = w.proc.Process.Wait()
		w.proc = nil
	}
	w.baseURL = ""
	w.startErr = nil
}

func (w *jmgWorker) shutdown() {
	w.reset()
}

func (w *jmgWorker) call(ctx context.Context, body []byte) ([]byte, error) {
	if err := w.ensure(); err != nil {
		return nil, err
	}
	w.mu.Lock()
	base := w.baseURL
	w.mu.Unlock()
	if base == "" {
		return nil, errors.New("Jmg worker 未就绪")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/generate", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Timeout: jmgWorkerTimeout}).Do(req)
	if err != nil {
		w.reset() // worker 可能已退出，下次请求重试拉起
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, jmgArtifactMax+1<<20))
	if err != nil {
		return nil, err
	}
	if len(data) > jmgArtifactMax {
		return nil, errors.New("worker 响应过大")
	}
	if resp.StatusCode != http.StatusOK {
		var e struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(data, &e)
		if e.Error != "" {
			return nil, fmt.Errorf("%s", e.Error)
		}
		return nil, fmt.Errorf("worker 返回 %d", resp.StatusCode)
	}
	return data, nil
}

func (w *jmgWorker) health() string {
	w.mu.Lock()
	base := w.baseURL
	w.mu.Unlock()
	if base == "" {
		return "unavailable"
	}
	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get(base + "/health")
	if err != nil {
		return "unavailable"
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, resp.Body)
	if resp.StatusCode == http.StatusOK {
		return "ok"
	}
	return "unavailable"
}

func freeLoopbackPort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}

// jmgWorkerPaths 解析 worker 与 Jmg JAR 路径。优先环境变量（容器），回退仓库本地路径。
func jmgWorkerPaths() (workerJar, jmgJar string) {
	workerJar = os.Getenv("JMG_WORKER_JAR")
	jmgJar = os.Getenv("JMG_JAR")
	if workerJar == "" {
		workerJar = "/opt/jmg/jmg-bridge.jar"
	}
	if jmgJar == "" {
		jmgJar = "/opt/jmg/jmg-gui-1.0.9_250101.jar"
	}
	// 本地开发回退：仓库内 tools/jmg-bridge/
	if _, err := os.Stat(workerJar); err != nil {
		if local := filepath.Join("tools", "jmg-bridge", "build", "jmg-bridge.jar"); fileExists(local) {
			workerJar = local
		}
	}
	if _, err := os.Stat(jmgJar); err != nil {
		if local := filepath.Join("tools", "jmg-bridge", "lib", "jmg-gui-1.0.9_250101.jar"); fileExists(local) {
			jmgJar = local
		}
	}
	return
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.Mode().IsRegular()
}

func jmgWorkerClasspath() (string, bool) {
	workerJar, jmgJar := jmgWorkerPaths()
	if !fileExists(workerJar) || !fileExists(jmgJar) {
		return "", false
	}
	return workerJar + string(os.PathListSeparator) + jmgJar, true
}

func jmgJavaBin() string {
	if j := os.Getenv("JMG_JAVA_BIN"); j != "" {
		return j
	}
	if h := os.Getenv("JAVA_HOME"); h != "" {
		return filepath.Join(h, "bin", "java")
	}
	return "java"
}

func waitJmgHealthy(base string) error {
	deadline := time.Now().Add(jmgHealthTimeout)
	client := &http.Client{Timeout: 2 * time.Second}
	for time.Now().Before(deadline) {
		resp, err := client.Get(base + "/health")
		if err == nil {
			io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	return errors.New("worker 健康检查超时")
}

// ---------- 请求/响应 DTO ----------

type jmgGenerateRequest struct {
	TaskID             string  `json:"taskId"` // 任务 id（与 ARTEX 现有任务体系一致，为数字字符串）
	AssetIDs           []int64 `json:"assetIds,omitempty"`
	ToolType           string  `json:"toolType"`
	ServerType         string  `json:"serverType"`
	ShellType          string  `json:"shellType"`
	OutputFormat       string  `json:"outputFormat"`
	Pass               string  `json:"pass,omitempty"`
	Key                string  `json:"key,omitempty"`
	HeaderName         string  `json:"headerName,omitempty"`
	HeaderValue        string  `json:"headerValue,omitempty"`
	URLPattern         string  `json:"urlPattern,omitempty"`
	ShellClassName     string  `json:"shellClassName,omitempty"`
	InjectorClassName  string  `json:"injectorClassName,omitempty"`
	GadgetType         string  `json:"gadgetType,omitempty"`
	ExprEncoder        string  `json:"exprEncoder,omitempty"`
	EnableBypassJDKMod bool    `json:"enableBypassJDKModule,omitempty"`
	CustomClassBase64  string  `json:"customClassBase64,omitempty"`
}

type jmgGenerateResponse struct {
	Format         string         `json:"format"`
	ContentType    string         `json:"contentType"`
	Text           string         `json:"text,omitempty"`
	Base64         string         `json:"base64,omitempty"`
	ConnectionInfo map[string]any `json:"connectionInfo"`
	Debug          map[string]any `json:"debug"`
	ArtifactID     string         `json:"artifactId,omitempty"`
	DownloadURL    string         `json:"downloadUrl,omitempty"`
}

// ---------- 能力矩阵（与 worker 同款，Go 层二次校验） ----------

var jmgToolTypes = map[string]bool{"Godzilla": true, "Behinder": true, "AntSword": true, "Suo5": true, "NeoreGeorg": true, "Custom": true}
var jmgServerTypes = map[string]bool{
	"Tomcat": true, "SpringMVC": true, "SpringWebFlux": true, "Jetty": true, "Resin": true,
	"WebLogic": true, "WebSphere": true, "Undertow": true, "GlassFish": true, "JBoss": true,
	"Tongweb": true, "Apusic": true, "BES": true, "InforSuite": true,
}
var jmgShellTypes = map[string]bool{
	"Listener": true, "Filter": true, "JakartaListener": true, "JakartaFilter": true,
	"Valve": true, "Interceptor": true, "WFHandlerMethod": true,
}
var jmgFormats = map[string]bool{
	"CLASS": true, "BCEL": true, "JSP": true, "JAR": true, "JAR_AGENT": true, "JS": true, "BASE64": true, "BIGINTEGER": true,
}
var jmgGadgets = map[string]bool{
	"JDK_AbstractTranslet": true, "XALAN_AbstractTranslet": true, "FastjsonGroovy": true, "SnakeYaml": true, "NONE": true,
}
var jmgExprs = map[string]bool{
	"EL": true, "SpEL": true, "OGNL": true, "FreeMarker": true, "Velocity": true, "ScriptEngineManager(JS)": true,
}

func jmgShellsForServer(srv string) map[string]bool {
	switch srv {
	case "Tomcat":
		return map[string]bool{"Listener": true, "Filter": true, "JakartaListener": true, "JakartaFilter": true, "Valve": true}
	case "SpringMVC":
		return map[string]bool{"Interceptor": true}
	case "SpringWebFlux":
		return map[string]bool{"WFHandlerMethod": true}
	case "Tongweb":
		return map[string]bool{"Listener": true}
	case "Jetty", "Resin", "WebLogic", "WebSphere", "Undertow", "GlassFish", "JBoss", "Apusic", "BES", "InforSuite":
		return map[string]bool{"Listener": true, "Filter": true}
	default:
		return nil
	}
}

func jmgValidateCombo(r *jmgGenerateRequest) string {
	if !jmgToolTypes[r.ToolType] {
		return "工具类型不合法"
	}
	if !jmgServerTypes[r.ServerType] {
		return "中间件/框架类型不合法"
	}
	if !jmgShellTypes[r.ShellType] {
		return "组件类型不合法"
	}
	if !jmgFormats[r.OutputFormat] {
		return "输出格式不合法"
	}
	if r.GadgetType != "" && !jmgGadgets[r.GadgetType] {
		return "漏洞封装类型不合法"
	}
	if r.ExprEncoder != "" && !jmgExprs[r.ExprEncoder] {
		return "表达式封装类型不合法"
	}
	if !jmgShellsForServer(r.ServerType)[r.ShellType] {
		return "组件类型 " + r.ShellType + " 不适用于 " + r.ServerType
	}
	if (r.ShellType == "JakartaListener" || r.ShellType == "JakartaFilter") && r.ServerType != "Tomcat" {
		return "JakartaListener/JakartaFilter 仅支持 Tomcat"
	}
	if r.ShellType == "Valve" && r.ServerType != "Tomcat" {
		return "Valve 仅支持 Tomcat"
	}
	if r.ShellType == "WFHandlerMethod" {
		if r.ToolType != "Godzilla" {
			return "WFHandlerMethod 仅 Godzilla 支持"
		}
		if r.ServerType != "SpringWebFlux" {
			return "WFHandlerMethod 仅支持 SpringWebFlux"
		}
	}
	if r.ServerType == "SpringWebFlux" && r.ToolType != "Godzilla" {
		return "SpringWebFlux 仅 Godzilla 支持"
	}
	if r.ToolType == "AntSword" && (r.ServerType == "SpringMVC" || r.ServerType == "SpringWebFlux") {
		return "AntSword 不支持 SpringMVC/SpringWebFlux"
	}
	if r.ShellType == "Interceptor" && r.ServerType != "SpringMVC" {
		return "Interceptor 仅支持 SpringMVC"
	}
	if r.OutputFormat == "JAR_AGENT" && r.ServerType != "Tomcat" && r.ServerType != "SpringMVC" {
		return "JAR_AGENT 仅支持 Tomcat/SpringMVC"
	}
	return ""
}

// ---------- HTTP handlers ----------

// GET /api/security/jmg/options —— 全部枚举与能力矩阵（单一来源，前端据此禁用非法组合）
func (s *Server) jmgOptions(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"version":       "1.0.9_250101",
		"toolTypes":     mapKeys(jmgToolTypes),
		"serverTypes":   mapKeys(jmgServerTypes),
		"shellTypes":    mapKeys(jmgShellTypes),
		"outputFormats": mapKeys(jmgFormats),
		"gadgetTypes":   mapKeys(jmgGadgets),
		"exprEncoders":  mapKeys(jmgExprs),
		"matrix":        jmgMatrix(),
	})
}

func jmgMatrix() map[string]any {
	matrix := make(map[string]any, len(jmgServerTypes))
	for srv := range jmgServerTypes {
		shells := jmgShellsForServer(srv)
		list := make([]string, 0, len(shells))
		for sh := range shells {
			list = append(list, sh)
		}
		matrix[srv] = list
	}
	return matrix
}

func mapKeys(m map[string]bool) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	return keys
}

// POST /api/security/jmg/generate —— 生成载荷并落盘
func (s *Server) jmgGenerate(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, jmgRequestMaxBytes)
	var req jmgGenerateRequest
	if err := decode(r, &req); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeErr(w, http.StatusRequestEntityTooLarge, "请求正文过大")
		} else {
			writeErr(w, http.StatusBadRequest, "请求参数无效")
		}
		return
	}
	resp, err := s.jmgDoGenerate(r.Context(), req)
	if err != nil {
		writeErr(w, jmgErrorStatus(err), jmgPublicError(err))
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

// GET /api/security/jmg/health —— worker 可用性
func (s *Server) jmgHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"worker": jmgWorkerInst.health()})
}

// GET /api/security/jmg/artifacts/{id}?taskId=... —— 下载产物（鉴权 + 任务绑定）
func (s *Server) jmgDownload(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	taskRaw := r.URL.Query().Get("taskId")
	taskID, err := strconv.ParseInt(taskRaw, 10, 64)
	if err != nil || taskID <= 0 || !jmgSafeArtifactID(id) {
		writeErr(w, http.StatusBadRequest, "产物标识无效")
		return
	}
	if !jmgTaskExists(s, taskID) {
		writeErr(w, http.StatusForbidden, "无权访问该任务")
		return
	}
	dir := jmgTaskArtifactDir(s.m.dir, taskID)
	path, ok := jmgFindArtifact(dir, id)
	if !ok {
		writeErr(w, http.StatusNotFound, "产物不存在")
		return
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil || !strings.HasPrefix(real, dir+string(os.PathSeparator)) {
		writeErr(w, http.StatusNotFound, "产物不存在")
		return
	}
	data, err := os.ReadFile(real)
	if err != nil {
		writeErr(w, http.StatusNotFound, "产物不存在")
		return
	}
	if len(data) > jmgArtifactMax {
		writeErr(w, http.StatusInternalServerError, "产物异常")
		return
	}
	name := jmgArtifactFilename(real, id)
	w.Header().Set("Content-Type", jmgContentType(name))
	w.Header().Set("Content-Disposition", "attachment; filename="+jmgSafeFilename(name))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

// jmgDoGenerate 是 HTTP 与 agent 工具共用的生成入口：校验 → 调用 worker → 落盘 → 审计。
func (s *Server) jmgDoGenerate(ctx context.Context, req jmgGenerateRequest) (*jmgGenerateResponse, error) {
	trimJmgRequest(&req)
	if combo := jmgValidateCombo(&req); combo != "" {
		return nil, &jmgError{status: http.StatusBadRequest, msg: combo}
	}
	taskNumeric, err := strconv.ParseInt(strings.TrimSpace(req.TaskID), 10, 64)
	if err != nil || taskNumeric <= 0 {
		return nil, &jmgError{status: http.StatusBadRequest, msg: "缺少 taskId"}
	}
	if !jmgTaskExists(s, taskNumeric) {
		return nil, &jmgError{status: http.StatusForbidden, msg: "无权访问该任务"}
	}
	if len(req.AssetIDs) > 0 {
		if err := jmgCheckAssetsInScope(s, taskNumeric, req.AssetIDs); err != nil {
			return nil, err
		}
	}

	workerBody, err := json.Marshal(map[string]any{
		"toolType": req.ToolType, "serverType": req.ServerType, "shellType": req.ShellType,
		"outputFormat": req.OutputFormat, "pass": req.Pass, "key": req.Key,
		"headerName": req.HeaderName, "headerValue": req.HeaderValue, "urlPattern": req.URLPattern,
		"shellClassName": req.ShellClassName, "injectorClassName": req.InjectorClassName,
		"gadgetType": req.GadgetType, "exprEncoder": req.ExprEncoder,
		"enableBypassJDKModule": req.EnableBypassJDKMod, "customClassBase64": req.CustomClassBase64,
	})
	if err != nil {
		return nil, &jmgError{status: http.StatusInternalServerError, msg: "服务器内部错误"}
	}
	raw, err := jmgWorkerInst.call(ctx, workerBody)
	if err != nil {
		return nil, &jmgError{status: http.StatusServiceUnavailable, msg: "生成服务暂不可用"}
	}
	var resp jmgGenerateResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, &jmgError{status: http.StatusInternalServerError, msg: "服务器内部错误"}
	}

	if resp.Base64 != "" {
		data, err := base64.StdEncoding.DecodeString(resp.Base64)
		if err != nil || len(data) > jmgArtifactMax {
			return nil, &jmgError{status: http.StatusInternalServerError, msg: "服务器内部错误"}
		}
		sum := sha256.Sum256(data)
		id := hex.EncodeToString(sum[:])[:16]
		ext := jmgFileExt(resp.Format)
		dir := jmgTaskArtifactDir(s.m.dir, taskNumeric)
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return nil, &jmgError{status: http.StatusInternalServerError, msg: "服务器内部错误"}
		}
		realDir, err := filepath.EvalSymlinks(dir)
		if err != nil {
			return nil, &jmgError{status: http.StatusInternalServerError, msg: "服务器内部错误"}
		}
		target := filepath.Join(realDir, id+ext)
		if !strings.HasPrefix(target, realDir+string(os.PathSeparator)) {
			return nil, &jmgError{status: http.StatusInternalServerError, msg: "服务器内部错误"}
		}
		if err := os.WriteFile(target, data, 0o640); err != nil {
			return nil, &jmgError{status: http.StatusInternalServerError, msg: "服务器内部错误"}
		}
		_ = os.WriteFile(target+".meta", []byte("jmg-"+id+ext), 0o640)
		resp.ArtifactID = id
		resp.DownloadURL = "/api/security/jmg/artifacts/" + id + "?taskId=" + strconv.FormatInt(taskNumeric, 10)
	}

	jmgAudit(taskNumeric, req, &resp)
	return &resp, nil
}

func trimJmgRequest(r *jmgGenerateRequest) {
	r.ToolType = strings.TrimSpace(r.ToolType)
	r.ServerType = strings.TrimSpace(r.ServerType)
	r.ShellType = strings.TrimSpace(r.ShellType)
	r.OutputFormat = strings.TrimSpace(r.OutputFormat)
	r.GadgetType = strings.TrimSpace(r.GadgetType)
	r.ExprEncoder = strings.TrimSpace(r.ExprEncoder)
	r.URLPattern = strings.TrimSpace(r.URLPattern)
	r.Pass = strings.TrimSpace(r.Pass)
	r.Key = strings.TrimSpace(r.Key)
	r.HeaderName = strings.TrimSpace(r.HeaderName)
	r.HeaderValue = strings.TrimSpace(r.HeaderValue)
}

func jmgTaskExists(s *Server, taskID int64) bool {
	if s.m == nil || s.m.pg == nil {
		return false
	}
	t, err := s.m.pg.GetTask(taskID)
	return err == nil && t != nil
}

func jmgCheckAssetsInScope(s *Server, taskID int64, ids []int64) error {
	if s.m == nil || s.m.Assets() == nil {
		return &jmgError{status: http.StatusBadRequest, msg: "资产范围校验不可用"}
	}
	unique := make([]int64, 0, len(ids))
	seen := map[int64]bool{}
	for _, id := range ids {
		if id > 0 && !seen[id] {
			seen[id] = true
			unique = append(unique, id)
		}
	}
	assets, err := s.m.Assets().GetByIDsInScope(taskID, unique)
	if err != nil {
		return &jmgError{status: http.StatusInternalServerError, msg: "服务器内部错误"}
	}
	// 关键：GetByIDsInScope 对越界资产静默丢弃，必须检查返回数量
	if len(assets) != len(unique) {
		return &jmgError{status: http.StatusBadRequest, msg: "资产不在任务授权范围内"}
	}
	return nil
}

type jmgError struct {
	status int
	msg    string
}

func (e *jmgError) Error() string { return e.msg }

func jmgErrorStatus(err error) int {
	var e *jmgError
	if errors.As(err, &e) {
		return e.status
	}
	return http.StatusInternalServerError
}

func jmgPublicError(err error) string {
	var e *jmgError
	if errors.As(err, &e) {
		return e.msg
	}
	return "服务器内部错误"
}

func jmgSafeArtifactID(id string) bool {
	if len(id) != 16 {
		return false
	}
	for _, c := range id {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func jmgSafeFilename(name string) string {
	name = filepath.Base(name)
	name = strings.Map(func(r rune) rune {
		if r == '"' || r == '\\' || r == '\r' || r == '\n' || r == ';' {
			return '_'
		}
		return r
	}, name)
	if name == "" || name == "." || name == ".." {
		return "artifact.bin"
	}
	return name
}

func jmgTaskArtifactDir(dataDir string, taskID int64) string {
	return filepath.Join(dataDir, "tasks", strconv.FormatInt(taskID, 10), "jmg")
}

func jmgFindArtifact(dir, id string) (string, bool) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", false
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if strings.HasPrefix(name, id+".") && !strings.HasSuffix(name, ".meta") {
			return filepath.Join(dir, name), true
		}
	}
	return "", false
}

func jmgArtifactFilename(real, id string) string {
	data, err := os.ReadFile(real + ".meta")
	if err == nil && strings.TrimSpace(string(data)) != "" {
		return strings.TrimSpace(string(data))
	}
	return "jmg-" + id + ".bin"
}

func jmgFileExt(format string) string {
	switch format {
	case "CLASS":
		return ".class"
	case "JAR", "JAR_AGENT":
		return ".jar"
	case "JSP":
		return ".jsp"
	default:
		return ".txt"
	}
}

func jmgContentType(name string) string {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".jar":
		return "application/java-archive"
	case ".class":
		return "application/octet-stream"
	case ".jsp", ".txt":
		return "text/plain; charset=utf-8"
	default:
		return "application/octet-stream"
	}
}

func jmgAudit(taskID int64, req jmgGenerateRequest, resp *jmgGenerateResponse) {
	log.Printf("[jmg] audit task=%d combo=%s/%s/%s format=%s gadget=%s expr=%s pass_len=%d key_len=%d header=%s artifact=%s result=ok",
		taskID, req.ToolType, req.ServerType, req.ShellType, req.OutputFormat,
		req.GadgetType, req.ExprEncoder, len(req.Pass), len(req.Key),
		jmgMaskHeader(req.HeaderName), resp.ArtifactID)
}

func jmgMaskHeader(name string) string {
	if name == "" {
		return "-"
	}
	return name + ":***"
}

// ---------- Agent Bridge 实现 ----------

type jmgBridgeImpl struct{ s *Server }

// Generate 实现 agent.JmgBridge，复用 HTTP API 同款矩阵校验、worker 调用、落盘与审计。
func (b *jmgBridgeImpl) Generate(ctx context.Context, taskID int64, in agent.JmgGenerateInput) (*agent.JmgGenerateOutput, error) {
	req := jmgGenerateRequest{
		TaskID:             strconv.FormatInt(taskID, 10),
		ToolType:           in.ToolType,
		ServerType:         in.ServerType,
		ShellType:          in.ShellType,
		OutputFormat:       in.OutputFormat,
		Pass:               in.Pass,
		Key:                in.Key,
		HeaderName:         in.HeaderName,
		HeaderValue:        in.HeaderValue,
		URLPattern:         in.URLPattern,
		ShellClassName:     "",
		InjectorClassName:  "",
		GadgetType:         in.GadgetType,
		ExprEncoder:        in.ExprEncoder,
		EnableBypassJDKMod: in.EnableBypassJDKMod,
		CustomClassBase64:  in.CustomClassBase64,
	}
	resp, err := b.s.jmgDoGenerate(ctx, req)
	if err != nil {
		return nil, err
	}
	out := &agent.JmgGenerateOutput{
		Format:         resp.Format,
		Text:           resp.Text,
		ConnectionInfo: resp.ConnectionInfo,
		Debug:          resp.Debug,
		DownloadURL:    resp.DownloadURL,
	}
	if resp.ArtifactID != "" {
		out.ArtifactPath = jmgFindArtifactPath(b.s.m.dir, taskID, resp.ArtifactID)
	}
	return out, nil
}

func jmgFindArtifactPath(dataDir string, taskID int64, id string) string {
	dir := jmgTaskArtifactDir(dataDir, taskID)
	if p, ok := jmgFindArtifact(dir, id); ok {
		return p
	}
	return ""
}
