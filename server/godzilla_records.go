package server

// 安全管理 → 内网作战：哥斯拉连接记录。
// 成功建会话自动 upsert（gzDoSessionOpen 成功返回后统一调用，UI 与 agent 同源）；
// 列表/编辑/删除/重连。凭据只在服务端内存中流转：列表响应不含凭据，
// 重连从 db 取存储凭据直接建会话，与哥斯拉 GUI 的 shell 记录语义一致。

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/wpsec/ARTEX-local/db"
)

// recordGodzillaSession 把一次成功建会话写入连接记录（异步、失败仅日志不阻断）。
// 同一任务内 url+pass+payload+cryption 相同的记录只更新 updated_at，remark 保留。
func recordGodzillaSession(ctx context.Context, s *Server, taskID, assetID int64,
	targetURL string, req gzSessionOpenRequest) {
	pg := s.m.PG()
	if pg == nil {
		return
	}
	go func() {
		_, err := pg.UpsertGodzillaRecord(context.Background(), db.GodzillaRecordInput{
			TaskID:        taskID,
			AssetID:       assetID,
			URL:           targetURL,
			Pass:          req.Pass,
			SecretKey:     req.SecretKey,
			Payload:       req.Payload,
			Cryption:      req.Cryption,
			Encoding:      req.Encoding,
			Headers:       req.Headers,
			ReqLeft:       req.ReqLeft,
			ReqRight:      req.ReqRight,
			ConnTimeout:   req.ConnTimeout,
			ReadTimeout:   req.ReadTimeout,
			ProxyType:     req.ProxyType,
			ProxyHost:     req.ProxyHost,
			ProxyPort:     req.ProxyPort,
			Suffix:        req.Suffix,
			C2ProfileName: req.C2ProfileName,
			C2ProfileYaml: req.C2ProfileYaml,
		})
		if err != nil {
			log.Printf("[godzilla] 连接记录保存失败 task=%d url=%s: %v", taskID, targetURL, err)
		}
	}()
}

// gzRecordList 列出连接记录。taskId 缺省（或 all / 0）时返回全部任务的记录；
// 显式指定时校验任务归属后只返回该任务。
func (s *Server) gzRecordList(w http.ResponseWriter, r *http.Request) {
	raw := strings.TrimSpace(r.URL.Query().Get("taskId"))
	listAll := raw == "" || strings.EqualFold(raw, "all") || raw == "0"
	var taskID int64
	if !listAll {
		v, err := gzTaskID(raw)
		if err != nil {
			writeErr(w, gzErrorStatus(err), gzPublicError(err))
			return
		}
		if !gzTaskExists(s, v) {
			writeErr(w, http.StatusForbidden, "无权访问该任务")
			return
		}
		taskID = v
	}
	pg := s.m.PG()
	if pg == nil {
		writeErr(w, http.StatusServiceUnavailable, "数据库不可用")
		return
	}
	var (
		records []*db.GodzillaRecord
		err     error
	)
	if listAll {
		records, err = pg.ListAllGodzillaRecords(r.Context(), 0)
	} else {
		records, err = pg.ListGodzillaRecords(r.Context(), taskID, 0)
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "连接记录读取失败")
		return
	}
	items := make([]map[string]any, 0, len(records))
	for _, rec := range records {
		items = append(items, gzRecordView(rec))
	}
	writeJSON(w, http.StatusOK, map[string]any{"records": items})
}

// gzRecordView 是对外视图：无凭据，时间统一 RFC3339。
func gzRecordView(rec *db.GodzillaRecord) map[string]any {
	return map[string]any{
		"id":        strconv.FormatInt(rec.ID, 10),
		"taskId":    strconv.FormatInt(rec.TaskID, 10),
		"assetId":   rec.AssetID,
		"url":       rec.URL,
		"payload":   rec.Payload,
		"cryption":  rec.Cryption,
		"encoding":  rec.Encoding,
		"proxyType": rec.ProxyType,
		"proxyHost": rec.ProxyHost,
		"proxyPort": rec.ProxyPort,
		"suffix":    rec.Suffix,
		"remark":    rec.Remark,
		"createdAt": rec.CreatedAt.Format(time.RFC3339),
		"updatedAt": rec.UpdatedAt.Format(time.RFC3339),
	}
}

func (s *Server) gzRecordUpdate(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "无效的记录 ID")
		return
	}
	taskID, err := gzTaskID(r.URL.Query().Get("taskId"))
	if err != nil {
		writeErr(w, gzErrorStatus(err), gzPublicError(err))
		return
	}
	if !gzTaskExists(s, taskID) {
		writeErr(w, http.StatusForbidden, "无权访问该任务")
		return
	}
	var req struct {
		Remark string `json:"remark"`
	}
	if err := gzDecode(w, r, &req); err != nil {
		gzWriteDecodeError(w, err)
		return
	}
	if len(req.Remark) > 500 {
		writeErr(w, http.StatusBadRequest, "备注过长（最多 500 字符）")
		return
	}
	pg := s.m.PG()
	if pg == nil {
		writeErr(w, http.StatusServiceUnavailable, "数据库不可用")
		return
	}
	if err := pg.UpdateGodzillaRecordRemark(r.Context(), taskID, id, req.Remark); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeErr(w, http.StatusNotFound, "连接记录不存在")
			return
		}
		writeErr(w, http.StatusInternalServerError, "备注更新失败")
		return
	}
	gzAudit(taskID, "record_remark", strconv.FormatInt(id, 10), "", http.StatusOK)
	writeJSON(w, http.StatusOK, map[string]any{"updated": true})
}

func (s *Server) gzRecordDelete(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "无效的记录 ID")
		return
	}
	taskID, err := gzTaskID(r.URL.Query().Get("taskId"))
	if err != nil {
		writeErr(w, gzErrorStatus(err), gzPublicError(err))
		return
	}
	if !gzTaskExists(s, taskID) {
		writeErr(w, http.StatusForbidden, "无权访问该任务")
		return
	}
	pg := s.m.PG()
	if pg == nil {
		writeErr(w, http.StatusServiceUnavailable, "数据库不可用")
		return
	}
	if err := pg.DeleteGodzillaRecord(r.Context(), taskID, id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeErr(w, http.StatusNotFound, "连接记录不存在")
			return
		}
		writeErr(w, http.StatusInternalServerError, "删除失败")
		return
	}
	gzAudit(taskID, "record_delete", strconv.FormatInt(id, 10), "", http.StatusOK)
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

func (s *Server) gzRecordConnect(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "无效的记录 ID")
		return
	}
	taskID, err := gzTaskID(r.URL.Query().Get("taskId"))
	if err != nil {
		writeErr(w, gzErrorStatus(err), gzPublicError(err))
		return
	}
	if !gzTaskExists(s, taskID) {
		writeErr(w, http.StatusForbidden, "无权访问该任务")
		return
	}
	pg := s.m.PG()
	if pg == nil {
		writeErr(w, http.StatusServiceUnavailable, "数据库不可用")
		return
	}
	rec, err := pg.GetGodzillaRecordForConnect(r.Context(), taskID, id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeErr(w, http.StatusNotFound, "连接记录不存在")
			return
		}
		writeErr(w, http.StatusInternalServerError, "连接记录读取失败")
		return
	}
	conn := rec.Connection()
	req := gzSessionOpenRequest{
		TaskID:        strconv.FormatInt(taskID, 10),
		AssetID:       conn.AssetID,
		Pass:          conn.Pass,
		SecretKey:     conn.SecretKey,
		Payload:       conn.Payload,
		Cryption:      conn.Cryption,
		Headers:       conn.Headers,
		ReqLeft:       conn.ReqLeft,
		ReqRight:      conn.ReqRight,
		Encoding:      conn.Encoding,
		ConnTimeout:   conn.ConnTimeout,
		ReadTimeout:   conn.ReadTimeout,
		ProxyType:     conn.ProxyType,
		ProxyHost:     conn.ProxyHost,
		ProxyPort:     conn.ProxyPort,
		Suffix:        conn.Suffix,
		C2ProfileName: conn.C2ProfileName,
		C2ProfileYaml: conn.C2ProfileYaml,
	}
	// 记录 URL 是建档时授权校验通过的地址，重连原样使用（与哥斯拉一致）。
	meta, result, err := s.gzDoSessionOpen(r.Context(), taskID, gzOwnerUI, conn.AssetID, conn.URL, req)
	if err != nil {
		writeErr(w, gzErrorStatus(err), gzPublicError(err))
		return
	}
	gzAudit(taskID, "record_connect", meta.ID, req.Payload+"/"+req.Cryption, http.StatusOK)
	raw, _ := json.Marshal(result)
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	if out == nil {
		out = map[string]any{}
	}
	out["recordId"] = strconv.FormatInt(rec.ID, 10)
	writeJSON(w, http.StatusOK, out)
}
