package server

// 任务级测试凭据的 HTTP 接口（服务 UI 的凭据页签、创建任务弹窗）。
// agent 侧写入走 save_task_credential 工具（agent/tools_creds.go）。
//
// 密码回显：库内仍为 AES-256-GCM 密文，HTTP 接口向已登录面板用户返回解密后的明文
// （掩码/密文对用户没有意义），空密码保持空串（「由 agent 注册后回填」语义）。
// 写入侧仍拒绝 __masked__ 占位符回写，避免历史掩码值被当成真实密码覆盖库内记录。

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/wpsec/ARTEX-local/db"
	"github.com/wpsec/ARTEX-local/notify"
)

var errMaskedCredential = errors.New("password is a masked placeholder; enter the real password")

// taskCredentialReq 是新增/创建任务时提交的单条凭据。
type taskCredentialReq struct {
	Domain   string `json:"domain"`
	Username string `json:"username"`
	Password string `json:"password"`
	Note     string `json:"note,omitempty"`
}

// taskCredentialDTO 把仓储对象转成响应体（password 为解密后的明文，空密码保持空串）。
func taskCredentialDTO(c db.TaskCredential) map[string]any {
	return map[string]any{
		"id": c.ID, "task_id": c.TaskID, "domain": c.Domain, "username": c.Username,
		"password": c.Password, "source": c.Source, "note": c.Note,
		"created_at": c.CreatedAt, "updated_at": c.UpdatedAt,
	}
}

// taskCredentialTaskID 解析路径里的任务 id；任务不存在或 id 非数值时写错误并返回 false。
func (s *Server) taskCredentialTaskID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	t, ok := s.m.Task(r.PathValue("id"))
	if !ok {
		writeErr(w, 404, "task not found")
		return 0, false
	}
	id, err := strconv.ParseInt(t.ID, 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, 500, "task id is not numeric")
		return 0, false
	}
	return id, true
}

// normalizeTaskCredentialReq 校验单条凭据入参（拒绝掩码占位符；source 固定 user）。
func normalizeTaskCredentialReq(req taskCredentialReq) (db.TaskCredentialInput, error) {
	if notify.IsMasked(req.Password) {
		return db.TaskCredentialInput{}, errMaskedCredential
	}
	return db.TaskCredentialInput{
		Domain: req.Domain, Username: req.Username, Password: req.Password,
		Source: "user", Note: req.Note,
	}.Normalize()
}

func (s *Server) listTaskCredentials(w http.ResponseWriter, r *http.Request) {
	id, ok := s.taskCredentialTaskID(w, r)
	if !ok {
		return
	}
	list, err := s.m.PG().TaskCredentials(id)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	out := make([]map[string]any, 0, len(list))
	for _, c := range list {
		out = append(out, taskCredentialDTO(c))
	}
	writeJSON(w, 200, out)
}

func (s *Server) addTaskCredential(w http.ResponseWriter, r *http.Request) {
	id, ok := s.taskCredentialTaskID(w, r)
	if !ok {
		return
	}
	var req taskCredentialReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, 400, "bad json: "+err.Error())
		return
	}
	in, err := normalizeTaskCredentialReq(req)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	// 页面手动新增固定 source=user（空密码允许，表示由 agent 注册后回填）。
	c, err := s.m.PG().UpsertTaskCredential(id, in)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, taskCredentialDTO(c))
}

func (s *Server) deleteTaskCredential(w http.ResponseWriter, r *http.Request) {
	id, ok := s.taskCredentialTaskID(w, r)
	if !ok {
		return
	}
	cid, err := strconv.ParseInt(r.PathValue("cid"), 10, 64)
	if err != nil || cid <= 0 {
		writeErr(w, 400, "invalid credential id")
		return
	}
	if err := s.m.PG().DeleteTaskCredential(id, cid); err != nil {
		writeErr(w, 404, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"deleted": cid})
}

// taskCredentialBridgeImpl 把 agent 包的 TaskCredentialBridge 接到 PG 仓储上，
// 与 HTTP 接口共用同一套校验、静态加密与任务作用域。
type taskCredentialBridgeImpl struct{ s *Server }

func (b *taskCredentialBridgeImpl) SaveTaskCredential(ctx context.Context, taskID int64, in db.TaskCredentialInput) (db.TaskCredential, error) {
	return b.s.m.PG().UpsertTaskCredential(taskID, in)
}

func (b *taskCredentialBridgeImpl) ListTaskCredentials(ctx context.Context, taskID int64) ([]db.TaskCredential, error) {
	return b.s.m.PG().TaskCredentialsContext(ctx, taskID)
}
