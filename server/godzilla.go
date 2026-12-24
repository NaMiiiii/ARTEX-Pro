package server

// 安全管理 → 内网作战：哥斯拉有状态连接代理层。
// worker 仅回环监听；本文件负责鉴权（requireAuth 统一施加）、任务与资产范围校验、
// 会话注册与归属校验、产物落盘、脱敏审计，并向 agent 暴露同级的 GodzillaBridge。

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/wpsec/ARTEX-local/agent"
	"github.com/wpsec/ARTEX-local/db"
)

const (
	gzRequestMaxBytes = 4 << 20
	gzUploadMaxBytes  = 2 << 20
	gzArtifactMax     = 2 << 20
	gzWorkerTimeout   = 60 * time.Second
	gzHealthTimeout   = 10 * time.Second
	gzOwnerUI         = "ui"
	gzOwnerAgent      = "agent"
)

// gzWorker 管理 Java worker 子进程。懒启动；退出随主进程回收。
type gzWorker struct {
	mu       sync.Mutex
	proc     *exec.Cmd
	baseURL  string
	startErr error
}

var gzWorkerInst = &gzWorker{}

func (w *gzWorker) ensure() error {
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
	cp, ok := gzWorkerClasspath()
	if !ok {
		w.startErr = fmt.Errorf("未找到哥斯拉 worker JAR（设置 GZ_WORKER_JAR / GODZILLA_JAR 或放入 /opt/godzilla/）")
		return w.startErr
	}
	cmd := exec.Command(gzJavaBin(), "-cp", cp, "gz.bridge.GzMain")
	cmd.Env = append(os.Environ(), "GZ_WORKER_PORT="+strconv.Itoa(port))
	// worker 内部 printStackTrace 可能带出参数片段；丢弃 stdout/stderr，
	// 就绪与错误判定完全依赖 /health 与 HTTP 状态码。
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		w.startErr = fmt.Errorf("启动哥斯拉 worker 失败: %w", err)
		return w.startErr
	}
	base := "http://127.0.0.1:" + strconv.Itoa(port)
	if err := waitGzHealthy(base); err != nil {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
		w.startErr = fmt.Errorf("哥斯拉 worker 健康检查失败: %w", err)
		return w.startErr
	}
	w.proc = cmd
	w.baseURL = base
	log.Printf("[godzilla] worker ready at %s", base)
	go func() { _ = cmd.Wait() }()
	return nil
}

func (w *gzWorker) reset() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.proc != nil && w.proc.Process != nil {
		_ = w.proc.Process.Kill()
		_, _ = w.proc.Process.Wait()
		w.proc = nil
	}
	w.baseURL = ""
	w.startErr = nil
	// worker 被终止或确认不可达时其内存会话全部失效，同步清空会话注册表避免幽灵会话。
	gzSessions.Lock()
	gzSessions.items = map[string]gzSessionMeta{}
	gzSessions.Unlock()
}

func (w *gzWorker) shutdown() { w.reset() }

func (w *gzWorker) call(ctx context.Context, method, path string, body []byte) ([]byte, int, error) {
	if err := w.ensure(); err != nil {
		return nil, 0, err
	}
	w.mu.Lock()
	base := w.baseURL
	w.mu.Unlock()
	if base == "" {
		return nil, 0, errors.New("哥斯拉 worker 未就绪")
	}
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, base+path, reader)
	if err != nil {
		return nil, 0, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := (&http.Client{Timeout: gzWorkerTimeout}).Do(req)
	if err != nil {
		// 调用方取消/超时（如前端探活 10s AbortController）不代表 worker 异常：
		// 直接复位会杀掉共享 Java 进程并清空所有内存会话。仅在确认 worker
		// 已不健康时复位，链路健康则保留会话池。
		if ctx.Err() == nil && w.health() != "ok" {
			w.reset()
		}
		return nil, 0, err
	}
	defer resp.Body.Close()
	limit := gzArtifactMax * 4
	data, err := io.ReadAll(io.LimitReader(resp.Body, int64(limit)+1))
	if err != nil {
		return nil, 0, err
	}
	if len(data) > limit {
		return nil, 0, errors.New("worker 响应过大")
	}
	return data, resp.StatusCode, nil
}

func (w *gzWorker) health() string {
	w.mu.Lock()
	base := w.baseURL
	w.mu.Unlock()
	if base == "" {
		return "unavailable"
	}
	resp, err := (&http.Client{Timeout: 2 * time.Second}).Get(base + "/health")
	if err != nil {
		return "unavailable"
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	if resp.StatusCode == http.StatusOK {
		return "ok"
	}
	return "unavailable"
}

func gzWorkerPaths() (workerJar, godzillaJar string) {
	workerJar = os.Getenv("GZ_WORKER_JAR")
	godzillaJar = os.Getenv("GODZILLA_JAR")
	if workerJar == "" {
		workerJar = "/opt/godzilla/godzilla-bridge.jar"
	}
	if godzillaJar == "" {
		godzillaJar = "/opt/godzilla/Godzilla特战版-Webshell免杀生成.jar"
	}
	if _, err := os.Stat(workerJar); err != nil {
		if local := filepath.Join("tools", "godzilla-bridge", "build", "godzilla-bridge.jar"); fileExists(local) {
			workerJar = local
		}
	}
	if _, err := os.Stat(godzillaJar); err != nil {
		if local := filepath.Join("tools", "godzilla-bridge", "lib", "Godzilla特战版-Webshell免杀生成.jar"); fileExists(local) {
			godzillaJar = local
		}
	}
	return
}

func gzWorkerClasspath() (string, bool) {
	workerJar, godzillaJar := gzWorkerPaths()
	if !fileExists(workerJar) || !fileExists(godzillaJar) {
		return "", false
	}
	return workerJar + string(os.PathListSeparator) + godzillaJar, true
}

func gzJavaBin() string {
	if j := os.Getenv("GZ_JAVA_BIN"); j != "" {
		return j
	}
	if h := os.Getenv("JAVA_HOME"); h != "" {
		return filepath.Join(h, "bin", "java")
	}
	return "java"
}

func waitGzHealthy(base string) error {
	deadline := time.Now().Add(gzHealthTimeout)
	client := &http.Client{Timeout: 2 * time.Second}
	for time.Now().Before(deadline) {
		resp, err := client.Get(base + "/health")
		if err == nil {
			_, _ = io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	return errors.New("worker 健康检查超时")
}

// ---------- 错误与 DTO ----------

type gzError struct {
	status int
	msg    string
}

func (e *gzError) Error() string { return e.msg }

func gzBad(msg string) error       { return &gzError{status: http.StatusBadRequest, msg: msg} }
func gzForbidden(msg string) error { return &gzError{status: http.StatusForbidden, msg: msg} }
func gzNotFound(msg string) error  { return &gzError{status: http.StatusNotFound, msg: msg} }

func gzErrorStatus(err error) int {
	var e *gzError
	if errors.As(err, &e) {
		return e.status
	}
	return http.StatusInternalServerError
}

func gzPublicError(err error) string {
	var e *gzError
	if errors.As(err, &e) {
		return e.msg
	}
	return "服务器内部错误"
}

func gzWorkerError(data []byte, status int) error {
	var payload struct {
		Error string `json:"error"`
		Code  string `json:"code"`
	}
	_ = json.Unmarshal(data, &payload)
	msg := payload.Error
	if msg == "" {
		msg = "生成服务暂不可用"
	}
	if status == http.StatusForbidden {
		return &gzError{status: http.StatusForbidden, msg: msg}
	}
	if status == http.StatusNotFound {
		return &gzError{status: http.StatusNotFound, msg: msg}
	}
	return &gzError{status: http.StatusServiceUnavailable, msg: msg}
}

type gzGenerateRequest struct {
	TaskID        string `json:"taskId"`
	Payload       string `json:"payload"`
	Cryption      string `json:"cryption"`
	Pass          string `json:"pass"`
	SecretKey     string `json:"secretKey"`
	Suffix        string `json:"suffix,omitempty"`
	C2ProfileName string `json:"c2ProfileName,omitempty"`
	C2ProfileYaml string `json:"c2ProfileYaml,omitempty"`
}

type gzGenerateResponse struct {
	Format        string `json:"format"`
	Payload       string `json:"payload,omitempty"`
	Cryption      string `json:"cryption,omitempty"`
	Bytes         int    `json:"bytes"`
	Filename      string `json:"filename,omitempty"`
	Suffix        string `json:"suffix,omitempty"`
	ContentBase64 string `json:"contentBase64,omitempty"`
	ArtifactID    string `json:"artifactId,omitempty"`
	DownloadURL   string `json:"downloadUrl,omitempty"`
	SHA256        string `json:"sha256,omitempty"`
}

type gzSessionOpenRequest struct {
	TaskID        string `json:"taskId"`
	AssetID       int64  `json:"assetId"`
	Pass          string `json:"pass"`
	SecretKey     string `json:"secretKey"`
	Payload       string `json:"payload"`
	Cryption      string `json:"cryption"`
	Headers       string `json:"headers,omitempty"`
	ReqLeft       string `json:"reqLeft,omitempty"`
	ReqRight      string `json:"reqRight,omitempty"`
	Encoding      string `json:"encoding,omitempty"`
	ConnTimeout   int    `json:"connTimeout,omitempty"`
	ReadTimeout   int    `json:"readTimeout,omitempty"`
	ProxyType     string `json:"proxyType,omitempty"`
	ProxyHost     string `json:"proxyHost,omitempty"`
	ProxyPort     int    `json:"proxyPort,omitempty"`
	Suffix        string `json:"suffix,omitempty"`
	C2ProfileName string `json:"c2ProfileName,omitempty"`
	C2ProfileYaml string `json:"c2ProfileYaml,omitempty"`
}

type gzSessionMeta struct {
	ID          string
	Owner       string
	TaskID      int64
	AssetID     int64
	TargetURL   string
	Payload     string
	Cryption    string
	CreatedAt   time.Time
	Fingerprint string
}

var gzSessions = struct {
	sync.RWMutex
	items map[string]gzSessionMeta
}{items: map[string]gzSessionMeta{}}

// ---------- HTTP handlers ----------

func (s *Server) gzOptions(w http.ResponseWriter, r *http.Request) {
	data, status, err := gzWorkerInst.call(r.Context(), http.MethodGet, "/options", nil)
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, "服务暂不可用")
		return
	}
	if status != http.StatusOK {
		writeErr(w, http.StatusServiceUnavailable, "服务暂不可用")
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (s *Server) gzHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"worker": gzWorkerInst.health()})
}

func (s *Server) gzGenerate(w http.ResponseWriter, r *http.Request) {
	var req gzGenerateRequest
	if err := gzDecode(w, r, &req); err != nil {
		gzWriteDecodeError(w, err)
		return
	}
	taskID, err := gzTaskID(req.TaskID)
	if err != nil {
		writeErr(w, gzErrorStatus(err), gzPublicError(err))
		return
	}
	if !gzTaskExists(s, taskID) {
		writeErr(w, http.StatusForbidden, "无权访问该任务")
		return
	}
	resp, err := s.gzDoGenerate(r.Context(), taskID, req)
	if err != nil {
		writeErr(w, gzErrorStatus(err), gzPublicError(err))
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) gzGenerateDownload(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	taskID, err := strconv.ParseInt(strings.TrimSpace(r.URL.Query().Get("taskId")), 10, 64)
	if err != nil || taskID <= 0 || !gzSafeArtifactID(id) {
		writeErr(w, http.StatusBadRequest, "参数非法")
		return
	}
	if !gzTaskExists(s, taskID) {
		writeErr(w, http.StatusForbidden, "无权访问该任务")
		return
	}
	dir := gzTaskArtifactDir(s.m.dir, taskID)
	real, ok := gzFindArtifact(dir, id)
	if !ok {
		writeErr(w, http.StatusNotFound, "产物不存在")
		return
	}
	name := gzArtifactFilename(real, id)
	http.SetCookie(w, &http.Cookie{Name: "download_token", Value: "", Path: "/", MaxAge: -1})
	w.Header().Set("Content-Disposition", "attachment; filename=\""+gzSafeFilename(name)+"\"")
	w.Header().Set("Content-Type", gzContentType(name))
	http.ServeFile(w, r, real)
}

func (s *Server) gzDoGenerate(ctx context.Context, taskID int64, req gzGenerateRequest) (*gzGenerateResponse, error) {
	req.Payload = strings.TrimSpace(req.Payload)
	req.Cryption = strings.TrimSpace(req.Cryption)
	if req.Payload == "" || req.Cryption == "" {
		return nil, gzBad("payload 与 cryption 必填")
	}
	if req.Pass == "" || req.SecretKey == "" {
		return nil, gzBad("pass 与 secretKey 必填")
	}
	body, _ := json.Marshal(map[string]any{
		"payload": req.Payload, "cryption": req.Cryption, "pass": req.Pass,
		"secretKey": req.SecretKey, "suffix": req.Suffix,
		"c2ProfileName": req.C2ProfileName, "c2ProfileYaml": req.C2ProfileYaml,
	})
	data, status, err := gzWorkerInst.call(ctx, http.MethodPost, "/generate", body)
	if err != nil {
		return nil, &gzError{status: http.StatusServiceUnavailable, msg: "生成服务暂不可用"}
	}
	if status != http.StatusOK {
		return nil, gzWorkerError(data, status)
	}
	var resp gzGenerateResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, errors.New("worker 响应无效")
	}
	raw, err := base64.StdEncoding.DecodeString(resp.ContentBase64)
	if err != nil || len(raw) == 0 || len(raw) > gzArtifactMax {
		return nil, errors.New("worker 产物无效")
	}
	sum := sha256.Sum256(raw)
	id := hex.EncodeToString(sum[:])[:16]
	dir := gzTaskArtifactDir(s.m.dir, taskID)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, errors.New("写入产物失败")
	}
	realDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return nil, errors.New("写入产物失败")
	}
	name := gzSafeFilename(resp.Filename)
	if name == "artifact.bin" {
		name = "shell." + gzSafeExt(resp.Suffix)
	}
	target := filepath.Join(realDir, id+"."+gzSafeExt(resp.Suffix))
	if !strings.HasPrefix(target, realDir+string(os.PathSeparator)) {
		return nil, errors.New("写入产物失败")
	}
	if err := os.WriteFile(target, raw, 0o640); err != nil {
		return nil, errors.New("写入产物失败")
	}
	_ = os.WriteFile(target+".meta", []byte(name), 0o640)
	resp.ArtifactID = id
	resp.SHA256 = hex.EncodeToString(sum[:])
	resp.DownloadURL = "/api/security/godzilla/artifacts/" + id + "?taskId=" + strconv.FormatInt(taskID, 10)
	gzAudit(taskID, "generate", "", req.Payload+"/"+req.Cryption, http.StatusOK)
	return &resp, nil
}

func (s *Server) gzSessionOpen(w http.ResponseWriter, r *http.Request) {
	var req gzSessionOpenRequest
	if err := gzDecode(w, r, &req); err != nil {
		gzWriteDecodeError(w, err)
		return
	}
	taskID, err := gzTaskID(req.TaskID)
	if err != nil {
		writeErr(w, gzErrorStatus(err), gzPublicError(err))
		return
	}
	if req.AssetID <= 0 {
		writeErr(w, http.StatusBadRequest, "缺少 assetId")
		return
	}
	if !gzTaskExists(s, taskID) {
		writeErr(w, http.StatusForbidden, "无权访问该任务")
		return
	}
	targetURL, err := s.gzAssetTargetURL(taskID, req.AssetID)
	if err != nil {
		writeErr(w, gzErrorStatus(err), gzPublicError(err))
		return
	}
	meta, result, err := s.gzDoSessionOpen(r.Context(), taskID, gzOwnerUI, req.AssetID, targetURL, req)
	if err != nil {
		writeErr(w, gzErrorStatus(err), gzPublicError(err))
		return
	}
	gzAudit(taskID, "session_open", meta.ID, req.Payload+"/"+req.Cryption, http.StatusOK)
	writeJSON(w, http.StatusOK, result)
}

// gzSessionList 列出内网作战活跃会话（操作员 owner=ui 与 agent 自主建立 owner=agent 均展示，
// 由 owner 字段区分来源）。
// taskId 缺省（或 all / 0）时返回全部任务的会话；显式指定时校验任务归属后只返回该任务。
func (s *Server) gzSessionList(w http.ResponseWriter, r *http.Request) {
	raw := strings.TrimSpace(r.URL.Query().Get("taskId"))
	listAll := raw == "" || strings.EqualFold(raw, "all") || raw == "0"
	var taskID int64
	if !listAll {
		v, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || v <= 0 {
			writeErr(w, http.StatusBadRequest, "缺少 taskId")
			return
		}
		if !gzTaskExists(s, v) {
			writeErr(w, http.StatusForbidden, "无权访问该任务")
			return
		}
		taskID = v
	}
	// Java worker 会话池空闲 30 分钟会自动回收；列表前以 worker 清单为准清理幽灵条目，
	// 避免页面展示大量实际已失效的会话（点击探活才会逐个因 404 消失）。
	gzPruneDeadSessions(r.Context())
	gzSessions.RLock()
	items := make([]map[string]any, 0)
	for _, m := range gzSessions.items {
		if m.Owner != gzOwnerUI && m.Owner != gzOwnerAgent {
			continue
		}
		if !listAll && m.TaskID != taskID {
			continue
		}
		items = append(items, map[string]any{
			"sessionId": m.ID, "taskId": strconv.FormatInt(m.TaskID, 10),
			"assetId": m.AssetID, "targetUrl": m.TargetURL,
			"payload": m.Payload, "cryption": m.Cryption,
			"owner":     m.Owner,
			"createdAt": m.CreatedAt.Format(time.RFC3339),
		})
	}
	gzSessions.RUnlock()
	writeJSON(w, http.StatusOK, map[string]any{"sessions": items})
}

func (s *Server) gzSessionFiles(w http.ResponseWriter, r *http.Request) {
	meta, err := s.gzAuthorizeSession(r, http.MethodGet)
	if err != nil {
		writeErr(w, gzErrorStatus(err), gzPublicError(err))
		return
	}
	path := strings.TrimSpace(r.URL.Query().Get("path"))
	data, _, workerErr := gzWorkerInst.call(r.Context(), http.MethodPost,
		"/session/"+url.PathEscape(meta.ID)+"/files",
		gzMustJSON(map[string]any{"op": "list", "path": path}))
	if !gzWorkerRespond(w, data, workerErr, meta.ID) {
		return
	}
	gzWriteRaw(w, data)
}

// gzSessionFileDownload 大文件流式下载：先取目标文件大小，再按 1MB 分块经 worker
// bigFileDownload 逐块拉取并直写响应（Content-Length 精确、边收边写不占服务端内存）。
// size 获取失败时回退为整文件 read（≤2MB 的常规路径）。
func (s *Server) gzSessionFileDownload(w http.ResponseWriter, r *http.Request) {
	meta, err := s.gzAuthorizeSession(r, http.MethodGet)
	if err != nil {
		writeErr(w, gzErrorStatus(err), gzPublicError(err))
		return
	}
	path := strings.TrimSpace(r.URL.Query().Get("path"))
	if path == "" {
		writeErr(w, http.StatusBadRequest, "缺少 path")
		return
	}
	// filename 兼容两种路径分隔符（Windows 反斜杠 / Unix 正斜杠）
	name := path
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	if name == "" || name == "." {
		name = "download.bin"
	}
	writeHeader := func(size int64) {
		w.Header().Set("Content-Disposition", "attachment; filename=\""+gzSafeFilename(name)+"\"")
		w.Header().Set("Content-Type", "application/octet-stream")
		if size >= 0 {
			w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
		}
		w.WriteHeader(http.StatusOK)
	}
	workerFiles := func(body map[string]any) ([]byte, error) {
		data, _, werr := gzWorkerInst.call(r.Context(), http.MethodPost,
			"/session/"+url.PathEscape(meta.ID)+"/files", gzMustJSON(body))
		if werr != nil {
			return nil, werr
		}
		if !bytes.HasPrefix(data, []byte("{")) {
			return nil, fmt.Errorf("worker 响应无效")
		}
		return data, nil
	}
	// 目标文件大小
	var total int64 = -1
	if data, err := workerFiles(map[string]any{"op": "size", "path": path}); err == nil {
		var out struct {
			Size int64 `json:"size"`
		}
		if json.Unmarshal(data, &out) == nil && out.Size >= 0 {
			total = out.Size
		}
	}
	if total < 0 {
		// 回退：小文件整读
		data, err := workerFiles(map[string]any{"op": "read", "path": path})
		if err != nil {
			writeErr(w, http.StatusServiceUnavailable, "worker 暂不可用")
			return
		}
		var out struct {
			ContentBase64 string `json:"contentBase64"`
		}
		if err := json.Unmarshal(data, &out); err != nil {
			writeErr(w, http.StatusBadGateway, "worker 响应无效")
			return
		}
		raw, derr := base64.StdEncoding.DecodeString(out.ContentBase64)
		if derr != nil {
			writeErr(w, http.StatusBadGateway, "文件内容无效")
			return
		}
		writeHeader(int64(len(raw)))
		_, _ = w.Write(raw)
		return
	}
	const chunkLen = 1 << 20 // 1MB，与哥斯拉 GUI 默认分块一致
	writeHeader(total)
	var offset int64 = 0
	for offset < total {
		data, err := workerFiles(map[string]any{
			"op": "readChunk", "path": path,
			"offset": offset, "length": chunkLen,
		})
		if err != nil {
			return // 头已写出，连接中断即客户端可见
		}
		var out struct {
			ContentBase64 string `json:"contentBase64"`
		}
		if json.Unmarshal(data, &out) != nil {
			return
		}
		raw, derr := base64.StdEncoding.DecodeString(out.ContentBase64)
		if derr != nil || len(raw) == 0 {
			return
		}
		if _, werr := w.Write(raw); werr != nil {
			return
		}
		offset += int64(len(raw))
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
	}
}

func (s *Server) gzSessionFileMutate(w http.ResponseWriter, r *http.Request) {
	meta, err := s.gzAuthorizeSession(r, http.MethodPost)
	if err != nil {
		writeErr(w, gzErrorStatus(err), gzPublicError(err))
		return
	}
	contentType := r.Header.Get("Content-Type")
	// 允许的写入类操作：write 整文件 / mkdir 建目录 / createFile 新建文件 /
	// writeChunk 大文件分块追加 / move 移动 / size 查询目标文件大小。
	// op 由请求体显式给出并做白名单校验。
	allowed := map[string]bool{"write": true, "mkdir": true, "createFile": true, "writeChunk": true, "move": true, "size": true}
	req := map[string]any{"op": "write"}
	if strings.HasPrefix(contentType, "multipart/form-data") {
		r.Body = http.MaxBytesReader(w, r.Body, gzRequestMaxBytes)
		if err := r.ParseMultipartForm(gzUploadMaxBytes); err != nil {
			writeErr(w, http.StatusBadRequest, "上传内容过大或格式非法")
			return
		}
		req["path"] = strings.TrimSpace(r.FormValue("path"))
		file, header, err := r.FormFile("file")
		if err != nil {
			writeErr(w, http.StatusBadRequest, "缺少上传文件")
			return
		}
		defer file.Close()
		if header.Size > int64(gzUploadMaxBytes) {
			writeErr(w, http.StatusRequestEntityTooLarge, "上传文件不得超过 2MB")
			return
		}
		raw, err := io.ReadAll(io.LimitReader(file, int64(gzUploadMaxBytes)+1))
		if err != nil || len(raw) > gzUploadMaxBytes {
			writeErr(w, http.StatusRequestEntityTooLarge, "上传文件不得超过 2MB")
			return
		}
		req["contentBase64"] = base64.StdEncoding.EncodeToString(raw)
	} else {
		var body map[string]any
		if err := gzDecode(w, r, &body); err != nil {
			gzWriteDecodeError(w, err)
			return
		}
		if v, ok := body["op"]; ok {
			if op := strings.TrimSpace(fmt.Sprint(v)); allowed[op] {
				req["op"] = op
			} else {
				writeErr(w, http.StatusBadRequest, "不支持的文件操作")
				return
			}
		}
		req["path"] = strings.TrimSpace(fmt.Sprint(body["path"]))
		if v, ok := body["contentBase64"]; ok {
			req["contentBase64"] = fmt.Sprint(v)
		}
		if v, ok := body["offset"]; ok {
			req["offset"] = v
		}
		if v, ok := body["target"]; ok {
			req["target"] = fmt.Sprint(v)
		}
	}
	if req["path"] == "" || req["path"] == "<nil>" {
		writeErr(w, http.StatusBadRequest, "缺少 path")
		return
	}
	data, _, workerErr := gzWorkerInst.call(r.Context(), http.MethodPost,
		"/session/"+url.PathEscape(meta.ID)+"/files", gzMustJSON(req))
	if !gzWorkerRespond(w, data, workerErr, meta.ID) {
		return
	}
	gzWriteRaw(w, data)
}

func (s *Server) gzSessionFileDelete(w http.ResponseWriter, r *http.Request) {
	meta, err := s.gzAuthorizeSession(r, http.MethodDelete)
	if err != nil {
		writeErr(w, gzErrorStatus(err), gzPublicError(err))
		return
	}
	path := strings.TrimSpace(r.URL.Query().Get("path"))
	data, _, workerErr := gzWorkerInst.call(r.Context(), http.MethodPost,
		"/session/"+url.PathEscape(meta.ID)+"/files",
		gzMustJSON(map[string]any{"op": "delete", "path": path}))
	if !gzWorkerRespond(w, data, workerErr, meta.ID) {
		return
	}
	gzWriteRaw(w, data)
}

// gzSessionBasics 刷新会话基础信息（对应哥斯拉 GUI getInfo 页签），只读不改状态。
func (s *Server) gzSessionBasics(w http.ResponseWriter, r *http.Request) {
	meta, err := s.gzAuthorizeSession(r, http.MethodGet)
	if err != nil {
		writeErr(w, gzErrorStatus(err), gzPublicError(err))
		return
	}
	data, _, workerErr := gzWorkerInst.call(r.Context(), http.MethodGet,
		"/session/"+url.PathEscape(meta.ID)+"/basics", nil)
	if !gzWorkerRespond(w, data, workerErr, meta.ID) {
		return
	}
	gzAudit(meta.TaskID, "basics", meta.ID, "", http.StatusOK)
	gzWriteRaw(w, data)
}

func (s *Server) gzSessionExec(w http.ResponseWriter, r *http.Request) {
	meta, err := s.gzAuthorizeSession(r, http.MethodPost)
	if err != nil {
		writeErr(w, gzErrorStatus(err), gzPublicError(err))
		return
	}
	var body map[string]any
	if err := gzDecode(w, r, &body); err != nil {
		gzWriteDecodeError(w, err)
		return
	}
	command := fmt.Sprint(body["command"])
	if command == "" || command == "<nil>" {
		writeErr(w, http.StatusBadRequest, "缺少 command")
		return
	}
	data, _, workerErr := gzWorkerInst.call(r.Context(), http.MethodPost,
		"/session/"+url.PathEscape(meta.ID)+"/exec", gzMustJSON(body))
	if !gzWorkerRespond(w, data, workerErr, meta.ID) {
		return
	}
	gzAudit(meta.TaskID, "exec", meta.ID, "", http.StatusOK)
	gzWriteRaw(w, data)
}

func (s *Server) gzSessionSQL(w http.ResponseWriter, r *http.Request) {
	meta, err := s.gzAuthorizeSession(r, http.MethodPost)
	if err != nil {
		writeErr(w, gzErrorStatus(err), gzPublicError(err))
		return
	}
	var body map[string]any
	if err := gzDecode(w, r, &body); err != nil {
		gzWriteDecodeError(w, err)
		return
	}
	if fmt.Sprint(body["sql"]) == "" || fmt.Sprint(body["sql"]) == "<nil>" {
		writeErr(w, http.StatusBadRequest, "缺少 sql")
		return
	}
	data, _, workerErr := gzWorkerInst.call(r.Context(), http.MethodPost,
		"/session/"+url.PathEscape(meta.ID)+"/sql", gzMustJSON(body))
	if !gzWorkerRespond(w, data, workerErr, meta.ID) {
		return
	}
	gzAudit(meta.TaskID, "sql", meta.ID, "", http.StatusOK)
	gzWriteRaw(w, data)
}

func (s *Server) gzSessionPlugins(w http.ResponseWriter, r *http.Request) {
	meta, err := s.gzAuthorizeSession(r, r.Method)
	if err != nil {
		writeErr(w, gzErrorStatus(err), gzPublicError(err))
		return
	}
	body := map[string]any{"op": "list"}
	if r.Method == http.MethodPost {
		if err := gzDecode(w, r, &body); err != nil {
			gzWriteDecodeError(w, err)
			return
		}
	}
	data, status, workerErr := gzWorkerInst.call(r.Context(), r.Method,
		"/session/"+url.PathEscape(meta.ID)+"/plugins", gzMustJSON(body))
	if workerErr != nil {
		writeErr(w, http.StatusServiceUnavailable, "服务暂不可用")
		return
	}
	if status != http.StatusOK {
		var p struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(data, &p)
		msg := p.Error
		if msg == "" {
			msg = "插件未启用"
		}
		writeErr(w, status, msg)
		return
	}
	gzWriteRaw(w, data)
}

func (s *Server) gzSessionDelete(w http.ResponseWriter, r *http.Request) {
	meta, err := s.gzAuthorizeSession(r, http.MethodDelete)
	if err != nil {
		writeErr(w, gzErrorStatus(err), gzPublicError(err))
		return
	}
	gzSessions.Lock()
	delete(gzSessions.items, meta.ID)
	gzSessions.Unlock()
	data, _, workerErr := gzWorkerInst.call(r.Context(), http.MethodDelete,
		"/session/"+url.PathEscape(meta.ID), nil)
	if !gzWorkerRespond(w, data, workerErr, meta.ID) {
		return
	}
	gzWriteRaw(w, data)
}

// ---------- 会话公共逻辑 ----------

func (s *Server) gzDoSessionOpen(ctx context.Context, taskID int64, owner string, assetID int64,
	targetURL string, req gzSessionOpenRequest) (gzSessionMeta, map[string]any, error) {
	var meta gzSessionMeta
	if strings.TrimSpace(req.Payload) == "" || strings.TrimSpace(req.Cryption) == "" ||
		req.Pass == "" || req.SecretKey == "" {
		return meta, nil, gzBad("payload、cryption、pass、secretKey 必填")
	}
	if owner == gzOwnerUI && assetID <= 0 {
		return meta, nil, gzBad("缺少 assetId")
	}
	if owner == gzOwnerUI && targetURL == "" {
		return meta, nil, gzBad("资产无法解析目标 URL")
	}
	fingerprint := gzSessionFingerprint(taskID, assetID, targetURL, req)
	// 同一连接配置的并发建连（典型为多个 agent worker 同时重连同一条记录）串行执行，
	// 命中存活会话直接复用，避免同一目标堆积大量重复会话。
	unlock := gzLockOpen(fingerprint)
	defer unlock()
	if existing, out, reused, err := s.gzReuseSession(ctx, taskID, owner, fingerprint); err != nil {
		return meta, nil, err
	} else if reused {
		return existing, out, nil
	}
	sessionID := gzNewSessionID(taskID, assetID, targetURL)
	body, _ := json.Marshal(map[string]any{
		"sessionId": sessionID, "targetUrl": targetURL, "assetIdVerified": true,
		"pass": req.Pass, "secretKey": req.SecretKey,
		"payload": req.Payload, "cryption": req.Cryption,
		"headers": req.Headers, "reqLeft": req.ReqLeft, "reqRight": req.ReqRight,
		"encoding": req.Encoding, "connTimeout": req.ConnTimeout, "readTimeout": req.ReadTimeout,
		"proxyType": req.ProxyType, "proxyHost": req.ProxyHost, "proxyPort": req.ProxyPort,
		"suffix": req.Suffix, "c2ProfileName": req.C2ProfileName, "c2ProfileYaml": req.C2ProfileYaml,
	})
	data, status, err := gzWorkerInst.call(ctx, http.MethodPost, "/session", body)
	if err != nil {
		return meta, nil, &gzError{status: http.StatusServiceUnavailable, msg: "服务暂不可用"}
	}
	if status != http.StatusOK {
		return meta, nil, gzWorkerError(data, status)
	}
	var result map[string]any
	if err := json.Unmarshal(data, &result); err != nil {
		return meta, nil, errors.New("worker 响应无效")
	}
	meta = gzSessionMeta{ID: sessionID, Owner: owner, TaskID: taskID, AssetID: assetID,
		TargetURL: targetURL, Payload: req.Payload, Cryption: req.Cryption, CreatedAt: time.Now(),
		Fingerprint: fingerprint}
	gzSessions.Lock()
	gzSessions.items[sessionID] = meta
	gzSessions.Unlock()
	// 成功建会话自动保存连接记录（UI 与 agent 同源；异步落库，失败不阻断会话）。
	recordGodzillaSession(ctx, s, taskID, assetID, targetURL, req)
	return meta, result, nil
}

func (s *Server) gzAuthorizeSession(r *http.Request, method string) (gzSessionMeta, error) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		return gzSessionMeta{}, gzBad("缺少 sessionId")
	}
	gzSessions.RLock()
	meta, ok := gzSessions.items[id]
	gzSessions.RUnlock()
	if !ok {
		return gzSessionMeta{}, gzNotFound("会话不存在或已回收")
	}
	// 操作员页面可操作本任务下 UI 自建会话与 agent 自主建立的会话（agent 会话同样归属该任务）。
	if (meta.Owner != gzOwnerUI && meta.Owner != gzOwnerAgent) || method == "" {
		return gzSessionMeta{}, gzForbidden("无权访问该会话")
	}
	if q := strings.TrimSpace(r.URL.Query().Get("taskId")); q != "" {
		n, err := strconv.ParseInt(q, 10, 64)
		if err != nil || n != meta.TaskID {
			return gzSessionMeta{}, gzForbidden("无权访问该会话")
		}
	}
	return meta, nil
}

func (s *Server) gzAssetTargetURL(taskID, assetID int64) (string, error) {
	if s.m == nil || s.m.Assets() == nil {
		return "", gzBad("资产范围校验不可用")
	}
	assets, err := s.m.Assets().GetByIDsInScope(taskID, []int64{assetID})
	if err != nil {
		return "", errors.New("资产范围校验失败")
	}
	var target *db.Asset
	for _, a := range assets {
		if a != nil && a.ID == assetID {
			target = a
			break
		}
	}
	// GetByIDsInScope 对越界资产是静默丢弃；没有命中即视为越界。
	if target == nil {
		return "", gzBad("资产不在任务授权范围内")
	}
	return gzResolveAssetURL(target)
}

func gzResolveAssetURL(a *db.Asset) (string, error) {
	if a == nil {
		return "", gzBad("资产不存在")
	}
	if strings.TrimSpace(a.URL) != "" {
		u, err := url.Parse(strings.TrimSpace(a.URL))
		if err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" && u.User == nil {
			return u.String(), nil
		}
		return "", gzBad("资产 URL 不是合法的 HTTP(S) 地址")
	}
	host := strings.TrimSpace(a.Domain)
	if host == "" {
		host = strings.TrimSpace(a.IP)
	}
	if host == "" {
		return "", gzBad("资产没有可解析的域名或 IP")
	}
	port := 80
	if a.Port != nil && *a.Port > 0 && *a.Port < 65536 {
		port = *a.Port
	}
	scheme := "http"
	if port == 443 {
		scheme = "https"
	}
	u := &url.URL{Scheme: scheme, Host: net.JoinHostPort(host, strconv.Itoa(port)), Path: "/"}
	if (scheme == "http" && port == 80) || (scheme == "https" && port == 443) {
		u.Host = host
	}
	return u.String(), nil
}

func gzNewSessionID(taskID, assetID int64, target string) string {
	seed := fmt.Sprintf("%d:%d:%s:%d", taskID, assetID, target, time.Now().UnixNano())
	sum := sha256.Sum256([]byte(seed))
	return "gz-" + hex.EncodeToString(sum[:])[:16]
}

// gzSessionFingerprint 标识一组完整连接配置（含凭据与请求参数），仅存哈希值用于会话复用判定，
// 不保存或输出明文凭据。
func gzSessionFingerprint(taskID, assetID int64, targetURL string, req gzSessionOpenRequest) string {
	h := sha256.New()
	parts := []string{
		strconv.FormatInt(taskID, 10), strconv.FormatInt(assetID, 10), targetURL,
		req.Payload, req.Cryption, req.Pass, req.SecretKey,
		req.Headers, req.ReqLeft, req.ReqRight, req.Encoding,
		strconv.Itoa(req.ConnTimeout), strconv.Itoa(req.ReadTimeout),
		req.ProxyType, req.ProxyHost, strconv.Itoa(req.ProxyPort),
		req.Suffix, req.C2ProfileName, req.C2ProfileYaml,
	}
	for _, p := range parts {
		_, _ = h.Write([]byte(p))
		_, _ = h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

type gzOpenLock struct {
	mu   sync.Mutex
	refs int
}

var gzOpenLocks = struct {
	sync.Mutex
	items map[string]*gzOpenLock
}{items: map[string]*gzOpenLock{}}

func gzLockOpen(key string) func() {
	gzOpenLocks.Lock()
	lock := gzOpenLocks.items[key]
	if lock == nil {
		lock = &gzOpenLock{}
		gzOpenLocks.items[key] = lock
	}
	lock.refs++
	gzOpenLocks.Unlock()
	lock.mu.Lock()
	return func() {
		lock.mu.Unlock()
		gzOpenLocks.Lock()
		lock.refs--
		if lock.refs == 0 {
			delete(gzOpenLocks.items, key)
		}
		gzOpenLocks.Unlock()
	}
}

// gzReuseSession 在同任务同配置的已有会话中寻找可复用项；worker 校验存活后返回。
// 若 worker 已不存在该会话或目标已失连，则清理本地条目并返回 reused=false 走新建流程。
func (s *Server) gzReuseSession(ctx context.Context, taskID int64, owner, fingerprint string) (gzSessionMeta, map[string]any, bool, error) {
	gzSessions.RLock()
	var candidate gzSessionMeta
	found := false
	for _, m := range gzSessions.items {
		if m.TaskID != taskID || m.Owner != owner || m.Fingerprint != fingerprint || m.Fingerprint == "" {
			continue
		}
		if !found || m.CreatedAt.After(candidate.CreatedAt) {
			candidate = m
			found = true
		}
	}
	gzSessions.RUnlock()
	if !found {
		return gzSessionMeta{}, nil, false, nil
	}
	data, status, err := gzWorkerInst.call(ctx, http.MethodGet,
		"/session/"+url.PathEscape(candidate.ID)+"/basics", nil)
	if err != nil {
		// worker 链路异常时交由后续新建路径返回统一错误，但保留本地候选记录待下次同步判定。
		return gzSessionMeta{}, nil, false, nil
	}
	if status == http.StatusOK {
		var out struct {
			BasicsInfo string `json:"basicsInfo"`
			Error      string `json:"error"`
		}
		if json.Unmarshal(data, &out) == nil && out.Error == "" {
			result := map[string]any{
				"sessionId": candidate.ID,
				"connected": true,
				"reused":    true,
				"payload":   candidate.Payload,
				"cryption":  candidate.Cryption,
			}
			if out.BasicsInfo != "" {
				result["basicsInfo"] = out.BasicsInfo
			}
			return candidate, result, true, nil
		}
	}
	// 候选已失效（worker 已回收或目标失连）：清理本地记录，非 404 时顺手关闭 worker 残留会话。
	gzSessions.Lock()
	delete(gzSessions.items, candidate.ID)
	gzSessions.Unlock()
	if status != http.StatusNotFound {
		_, _, _ = gzWorkerInst.call(ctx, http.MethodDelete, "/session/"+url.PathEscape(candidate.ID), nil)
	}
	return gzSessionMeta{}, nil, false, nil
}

// gzWorkerLiveSessions 查询 worker 内存中的会话 ID 集合；worker 不可达或响应异常时返回 ok=false。
func gzWorkerLiveSessions(ctx context.Context) (map[string]bool, bool) {
	gzWorkerInst.mu.Lock()
	base := gzWorkerInst.baseURL
	gzWorkerInst.mu.Unlock()
	if base == "" {
		// worker 尚未启动时不应仅为列会话而拉起 Java 进程；此时本地注册表也没有可清理项。
		return nil, false
	}
	data, status, err := gzWorkerInst.call(ctx, http.MethodGet, "/session", nil)
	if err != nil || status != http.StatusOK {
		return nil, false
	}
	var payload struct {
		Sessions []struct {
			SessionID string `json:"sessionId"`
		} `json:"sessions"`
	}
	if json.Unmarshal(data, &payload) != nil {
		return nil, false
	}
	live := make(map[string]bool, len(payload.Sessions))
	for _, s := range payload.Sessions {
		live[s.SessionID] = true
	}
	return live, true
}

// gzPruneDeadSessions 以 worker 会话清单为准清理 Go 侧幽灵条目。
func gzPruneDeadSessions(ctx context.Context) {
	live, ok := gzWorkerLiveSessions(ctx)
	if !ok {
		return
	}
	gzSessions.Lock()
	for id, meta := range gzSessions.items {
		// 留出建连注册窗口：worker 清单快照之后才注册的新会话不能被误判为幽灵。
		if !live[id] && time.Since(meta.CreatedAt) > 10*time.Second {
			delete(gzSessions.items, id)
		}
	}
	gzSessions.Unlock()
}

func gzTaskID(raw string) (int64, error) {
	v, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if err != nil || v <= 0 {
		return 0, gzBad("缺少 taskId")
	}
	return v, nil
}

func gzTaskExists(s *Server, taskID int64) bool {
	if s.m == nil || s.m.pg == nil {
		return false
	}
	t, err := s.m.pg.GetTask(taskID)
	return err == nil && t != nil
}

func gzDecode(w http.ResponseWriter, r *http.Request, out any) error {
	r.Body = http.MaxBytesReader(w, r.Body, gzRequestMaxBytes)
	if err := decode(r, out); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return &gzError{status: http.StatusRequestEntityTooLarge, msg: "请求正文过大"}
		}
		return gzBad("请求参数无效")
	}
	return nil
}

func gzWriteDecodeError(w http.ResponseWriter, err error) {
	writeErr(w, gzErrorStatus(err), gzPublicError(err))
}

func gzMustJSON(v any) []byte {
	body, _ := json.Marshal(v)
	return body
}

func gzWorkerOK(w http.ResponseWriter, data []byte, err error) bool {
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, "服务暂不可用")
		return false
	}
	// 只做错误检查；响应由各 handler 单次写出（此前在这里 writeJSON 会导致
	// handler 的 gzWriteRaw 追加第二份响应体，产生非法的双 JSON）。
	return true
}

// gzWorkerRespond 在 gzWorkerOK 的传输层检查之上追加错误体识别：
// worker 会话级接口失败时其错误体原样带 error/code 字段，此前经 gzWriteRaw
// 一律以 200 转发，前端据状态码判定成功导致"探活误报存活/命令失败静默"。
// worker 判定会话已回收时，同步清理本地会话表，避免 UI 继续展示幽灵会话。
func gzWorkerRespond(w http.ResponseWriter, data []byte, callErr error, sessionID string) bool {
	if !gzWorkerOK(w, data, callErr) {
		return false
	}
	var payload struct {
		Error string `json:"error"`
		Code  string `json:"code"`
	}
	if json.Unmarshal(data, &payload) != nil || payload.Error == "" {
		return true
	}
	gone := payload.Code == "NOT_FOUND" || strings.Contains(payload.Error, "会话不存在")
	if gone && sessionID != "" {
		gzSessions.Lock()
		delete(gzSessions.items, sessionID)
		gzSessions.Unlock()
	}
	status := http.StatusBadGateway
	if gone {
		status = http.StatusNotFound
	}
	writeErr(w, status, payload.Error)
	return false
}

func gzWriteRaw(w http.ResponseWriter, data []byte) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func gzSafeArtifactID(id string) bool {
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

func gzSafeExt(value string) string {
	value = strings.TrimSpace(strings.ToLower(value))
	value = strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			return r
		}
		return -1
	}, value)
	if value == "" {
		return "bin"
	}
	return value
}

func gzContentType(name string) string {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".jar":
		return "application/java-archive"
	case ".class":
		return "application/octet-stream"
	case ".jsp", ".txt", ".php", ".aspx", ".ashx", ".js":
		return "text/plain; charset=utf-8"
	default:
		return "application/octet-stream"
	}
}

func gzSafeFilename(name string) string {
	name = filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	name = strings.Map(func(r rune) rune {
		if r == '"' || r == '\r' || r == '\n' || r == ';' {
			return '_'
		}
		return r
	}, name)
	if name == "" || name == "." || name == ".." {
		return "artifact.bin"
	}
	return name
}

func gzTaskArtifactDir(dataDir string, taskID int64) string {
	return filepath.Join(dataDir, "tasks", strconv.FormatInt(taskID, 10), "godzilla")
}

func gzFindArtifact(dir, id string) (string, bool) {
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

func gzArtifactFilename(real, id string) string {
	data, err := os.ReadFile(real + ".meta")
	if err == nil && strings.TrimSpace(string(data)) != "" {
		return strings.TrimSpace(string(data))
	}
	return "godzilla-" + id + ".bin"
}

func gzAudit(taskID int64, op, sessionID, combo string, status int) {
	log.Printf("[godzilla] audit task=%d op=%s session=%s combo=%s status=%d",
		taskID, op, sessionID, combo, status)
}

// ---------- Agent Bridge 实现 ----------

type godzillaBridgeImpl struct{ s *Server }

// Generate 为 agent 生成普通 webshell 文件内容（只生成不投递），复用 HTTP 生成接口同一校验/落盘/审计。
func (b *godzillaBridgeImpl) Generate(ctx context.Context, taskID int64, in agent.GodzillaGenerateInput) (*agent.GodzillaGenerateOutput, error) {
	if taskID <= 0 || !gzTaskExists(b.s, taskID) {
		return nil, gzForbidden("无权访问该任务")
	}
	resp, err := b.s.gzDoGenerate(ctx, taskID, gzGenerateRequest{
		TaskID: strconv.FormatInt(taskID, 10), Payload: in.Payload, Cryption: in.Cryption,
		Pass: in.Pass, SecretKey: in.SecretKey, Suffix: in.Suffix, C2ProfileName: in.C2ProfileName,
	})
	if err != nil {
		return nil, err
	}
	artifactPath := ""
	if resp.ArtifactID != "" {
		artifactPath = filepath.Join(gzTaskArtifactDir(b.s.m.dir, taskID), resp.ArtifactID+"."+gzSafeExt(resp.Suffix))
	}
	return &agent.GodzillaGenerateOutput{
		Format: resp.Format, Payload: resp.Payload, Cryption: resp.Cryption, Bytes: resp.Bytes,
		Filename: resp.Filename, Suffix: resp.Suffix, ContentBase64: resp.ContentBase64,
		ArtifactID: resp.ArtifactID, DownloadURL: resp.DownloadURL,
		ArtifactPath: artifactPath, SHA256: resp.SHA256,
	}, nil
}

func (b *godzillaBridgeImpl) SessionOpen(ctx context.Context, taskID int64,
	in agent.GodzillaSessionOpenInput, targetURL string, assetID int64, agentAuthorized bool) (*agent.GodzillaSessionOutput, error) {
	if taskID <= 0 || !agentAuthorized {
		return nil, gzForbidden("仅能在已确认授权范围的红队专项中执行")
	}
	if !gzTaskExists(b.s, taskID) {
		return nil, gzForbidden("无权访问该任务")
	}
	target := targetURL
	if assetID > 0 {
		resolved, err := b.s.gzAssetTargetURL(taskID, assetID)
		if err != nil {
			return nil, err
		}
		target = resolved
	}
	req := gzSessionOpenRequest{
		TaskID: strconv.FormatInt(taskID, 10), AssetID: assetID,
		Pass: in.Pass, SecretKey: in.SecretKey, Payload: in.Payload, Cryption: in.Cryption,
		Headers: in.Headers, Suffix: in.Suffix, C2ProfileName: in.C2ProfileName,
		ConnTimeout: in.TimeoutSeconds * 1000, ReadTimeout: in.TimeoutSeconds * 1000,
	}
	meta, out, err := b.s.gzDoSessionOpen(ctx, taskID, gzOwnerAgent, assetID, target, req)
	if err != nil {
		return nil, err
	}
	gzAudit(taskID, "agent_session_open", meta.ID, in.Payload+"/"+in.Cryption, http.StatusOK)
	result := &agent.GodzillaSessionOutput{
		SessionID: meta.ID, Target: target, Payload: in.Payload, Cryption: in.Cryption,
	}
	if connected, ok := out["connected"].(bool); ok {
		result.Connected = connected
	}
	if basics, ok := out["basicsInfo"].(string); ok {
		result.BasicsInfo = basics
	}
	return result, nil
}

func (b *godzillaBridgeImpl) SessionClose(ctx context.Context, taskID int64, sessionID string) (bool, error) {
	meta, err := gzBridgeSession(taskID, sessionID)
	if err != nil {
		return false, err
	}
	gzSessions.Lock()
	delete(gzSessions.items, meta.ID)
	gzSessions.Unlock()
	_, status, err := gzWorkerInst.call(ctx, http.MethodDelete, "/session/"+url.PathEscape(meta.ID), nil)
	if err != nil || status != http.StatusOK {
		return false, &gzError{status: http.StatusServiceUnavailable, msg: "服务暂不可用"}
	}
	gzAudit(taskID, "agent_session_close", meta.ID, "", http.StatusOK)
	return true, nil
}

func (b *godzillaBridgeImpl) Files(ctx context.Context, taskID int64, sessionID string,
	in agent.GodzillaFilesInput) (map[string]any, error) {
	meta, err := gzBridgeSession(taskID, sessionID)
	if err != nil {
		return nil, err
	}
	body := gzMustJSON(map[string]any{
		"op": in.Op, "path": in.Path, "contentBase64": in.ContentBase64, "target": in.Target,
	})
	data, status, err := gzWorkerInst.call(ctx, http.MethodPost, "/session/"+url.PathEscape(meta.ID)+"/files", body)
	return gzBridgeMap(data, status, err, "文件操作失败")
}

func (b *godzillaBridgeImpl) Exec(ctx context.Context, taskID int64, sessionID, command string) (string, error) {
	meta, err := gzBridgeSession(taskID, sessionID)
	if err != nil {
		return "", err
	}
	data, status, err := gzWorkerInst.call(ctx, http.MethodPost, "/session/"+url.PathEscape(meta.ID)+"/exec",
		gzMustJSON(map[string]any{"command": command}))
	out, err := gzBridgeMap(data, status, err, "命令执行失败")
	if err != nil {
		return "", err
	}
	gzAudit(taskID, "agent_exec", meta.ID, "", http.StatusOK)
	value, _ := out["output"].(string)
	return value, nil
}

func (b *godzillaBridgeImpl) SQL(ctx context.Context, taskID int64, sessionID string,
	in agent.GodzillaSQLInput) (map[string]any, error) {
	meta, err := gzBridgeSession(taskID, sessionID)
	if err != nil {
		return nil, err
	}
	body := gzMustJSON(map[string]any{"sql": in.SQL, "database": in.Database, "dbInfo": in.DBInfo})
	data, status, err := gzWorkerInst.call(ctx, http.MethodPost, "/session/"+url.PathEscape(meta.ID)+"/sql", body)
	out, err := gzBridgeMap(data, status, err, "SQL 执行失败")
	if err != nil {
		return nil, err
	}
	gzAudit(taskID, "agent_sql", meta.ID, "", http.StatusOK)
	return out, nil
}

func (b *godzillaBridgeImpl) Plugins(ctx context.Context, taskID int64, sessionID string,
	in agent.GodzillaPluginsInput) (map[string]any, error) {
	meta, err := gzBridgeSession(taskID, sessionID)
	if err != nil {
		return nil, err
	}
	body := gzMustJSON(map[string]any{"op": in.Op, "name": in.Name, "args": in.Args})
	data, status, err := gzWorkerInst.call(ctx, http.MethodPost, "/session/"+url.PathEscape(meta.ID)+"/plugins", body)
	return gzBridgeMap(data, status, err, "插件未启用")
}

// Records 列出任务连接记录（agent 视图，不含凭据）。
func (b *godzillaBridgeImpl) Records(ctx context.Context, taskID int64) ([]map[string]any, error) {
	if taskID <= 0 {
		return nil, gzForbidden("无权访问该任务")
	}
	if !gzTaskExists(b.s, taskID) {
		return nil, gzForbidden("无权访问该任务")
	}
	pg := b.s.m.PG()
	if pg == nil {
		return nil, gzBad("数据库不可用")
	}
	records, err := pg.ListGodzillaRecords(ctx, taskID, 0)
	if err != nil {
		return nil, gzBad("连接记录读取失败")
	}
	out := make([]map[string]any, 0, len(records))
	for _, rec := range records {
		out = append(out, gzRecordView(rec))
	}
	return out, nil
}

// RecordConnect 用存储凭据一键重连（凭据只在服务端流转，不进入对话/trace）。
func (b *godzillaBridgeImpl) RecordConnect(ctx context.Context, taskID int64, recordID int64) (*agent.GodzillaSessionOutput, error) {
	if taskID <= 0 || !gzTaskExists(b.s, taskID) {
		return nil, gzForbidden("无权访问该任务")
	}
	pg := b.s.m.PG()
	if pg == nil {
		return nil, gzBad("数据库不可用")
	}
	rec, err := pg.GetGodzillaRecordForConnect(ctx, taskID, recordID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, gzNotFound("连接记录不存在")
		}
		return nil, gzBad("连接记录读取失败")
	}
	conn := rec.Connection()
	req := gzSessionOpenRequest{
		TaskID: strconv.FormatInt(taskID, 10), AssetID: conn.AssetID,
		Pass: conn.Pass, SecretKey: conn.SecretKey, Payload: conn.Payload, Cryption: conn.Cryption,
		Headers: conn.Headers, Suffix: conn.Suffix, C2ProfileName: conn.C2ProfileName,
		Encoding: conn.Encoding, ReqLeft: conn.ReqLeft, ReqRight: conn.ReqRight,
		ConnTimeout: conn.ConnTimeout, ReadTimeout: conn.ReadTimeout,
		ProxyType: conn.ProxyType, ProxyHost: conn.ProxyHost, ProxyPort: conn.ProxyPort,
		C2ProfileYaml: conn.C2ProfileYaml,
	}
	meta, out, err := b.s.gzDoSessionOpen(ctx, taskID, gzOwnerAgent, conn.AssetID, conn.URL, req)
	if err != nil {
		return nil, err
	}
	gzAudit(taskID, "agent_record_connect", meta.ID, req.Payload+"/"+req.Cryption, http.StatusOK)
	result := &agent.GodzillaSessionOutput{
		SessionID: meta.ID, Target: conn.URL, Payload: conn.Payload, Cryption: conn.Cryption,
	}
	if connected, ok := out["connected"].(bool); ok {
		result.Connected = connected
	}
	if basics, ok := out["basicsInfo"].(string); ok {
		result.BasicsInfo = basics
	}
	return result, nil
}

func gzBridgeSession(taskID int64, sessionID string) (gzSessionMeta, error) {
	gzSessions.RLock()
	meta, ok := gzSessions.items[sessionID]
	gzSessions.RUnlock()
	if !ok {
		return gzSessionMeta{}, gzNotFound("会话不存在或已回收")
	}
	if meta.Owner != gzOwnerAgent || meta.TaskID != taskID {
		return gzSessionMeta{}, gzForbidden("无权访问该会话")
	}
	return meta, nil
}

func gzBridgeMap(data []byte, status int, callErr error, fallback string) (map[string]any, error) {
	if callErr != nil {
		return nil, &gzError{status: http.StatusServiceUnavailable, msg: "服务暂不可用"}
	}
	if status != http.StatusOK {
		return nil, gzWorkerError(data, status)
	}
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, errors.New(fallback)
	}
	return out, nil
}

var _ agent.GodzillaBridge = (*godzillaBridgeImpl)(nil)
