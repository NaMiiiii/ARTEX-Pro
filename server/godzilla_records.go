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

// gzRecordEditView 是编辑回填视图：在列表视图基础上附带凭据与完整连接参数。
// 仅登录后的操作员编辑弹窗调用，列表接口继续不回显凭据。
func gzRecordEditView(rec *db.GodzillaRecord) map[string]any {
	conn := rec.Connection()
	view := gzRecordView(rec)
	view["pass"] = conn.Pass
	view["secretKey"] = conn.SecretKey
	view["headers"] = conn.Headers
	view["reqLeft"] = conn.ReqLeft
	view["reqRight"] = conn.ReqRight
	view["connTimeout"] = conn.ConnTimeout
	view["readTimeout"] = conn.ReadTimeout
	view["proxyHost"] = conn.ProxyHost
	view["proxyPort"] = conn.ProxyPort
	view["c2ProfileName"] = conn.C2ProfileName
	view["c2ProfileYaml"] = conn.C2ProfileYaml
	return view
}

// gzRecordGet 读取单条连接记录的完整配置，供「编辑」弹窗回填（对应哥斯拉 shell 编辑）。
func (s *Server) gzRecordGet(w http.ResponseWriter, r *http.Request) {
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
	gzAudit(taskID, "record_edit_view", strconv.FormatInt(id, 10), "", http.StatusOK)
	writeJSON(w, http.StatusOK, map[string]any{"record": gzRecordEditView(rec)})
}

// gzRecordUpdateRequest 是编辑连接记录的请求体：字段缺省（nil）表示保持原值，
// 兼容仅提交 remark 的旧调用。URL 不接受前端直接提交，目标变更必须通过 assetId 由服务端重新解析。
type gzRecordUpdateRequest struct {
	AssetID       *int64  `json:"assetId"`
	Pass          *string `json:"pass"`
	SecretKey     *string `json:"secretKey"`
	Payload       *string `json:"payload"`
	Cryption      *string `json:"cryption"`
	Encoding      *string `json:"encoding"`
	Headers       *string `json:"headers"`
	ReqLeft       *string `json:"reqLeft"`
	ReqRight      *string `json:"reqRight"`
	ConnTimeout   *int    `json:"connTimeout"`
	ReadTimeout   *int    `json:"readTimeout"`
	ProxyType     *string `json:"proxyType"`
	ProxyHost     *string `json:"proxyHost"`
	ProxyPort     *int    `json:"proxyPort"`
	Suffix        *string `json:"suffix"`
	C2ProfileName *string `json:"c2ProfileName"`
	C2ProfileYaml *string `json:"c2ProfileYaml"`
	Remark        *string `json:"remark"`
}

// gzNormalizeTimeout 与 worker 侧 clampTimeout 保持同一区间：<1000ms 用默认值，上限 120000ms。
func gzNormalizeTimeout(v, def int) int {
	if v < 1000 {
		return def
	}
	if v > 120000 {
		return 120000
	}
	return v
}

// gzApplyRecordUpdate 在已有连接参数上叠加编辑请求并校验字段（纯函数，不访问数据库）。
// 返回 assetChanged=true 时由调用方按资产授权范围重新解析 URL。
func gzApplyRecordUpdate(taskID int64, base db.GodzillaRecordConnection, remark string, req gzRecordUpdateRequest) (db.GodzillaRecordInput, string, bool, error) {
	in := db.GodzillaRecordInput{
		TaskID: taskID, AssetID: base.AssetID, URL: base.URL,
		Pass: base.Pass, SecretKey: base.SecretKey, Payload: base.Payload, Cryption: base.Cryption,
		Encoding: base.Encoding, Headers: base.Headers, ReqLeft: base.ReqLeft, ReqRight: base.ReqRight,
		ConnTimeout: base.ConnTimeout, ReadTimeout: base.ReadTimeout,
		ProxyType: base.ProxyType, ProxyHost: base.ProxyHost, ProxyPort: base.ProxyPort,
		Suffix: base.Suffix, C2ProfileName: base.C2ProfileName, C2ProfileYaml: base.C2ProfileYaml,
	}
	assetChanged := false
	if req.AssetID != nil {
		if *req.AssetID <= 0 {
			return in, remark, false, gzBad("无效的资产 ID")
		}
		if *req.AssetID != base.AssetID {
			in.AssetID = *req.AssetID
			assetChanged = true
		}
	}
	setStr := func(dst *string, src *string) {
		if src != nil {
			*dst = *src
		}
	}
	setStr(&in.Pass, req.Pass)
	setStr(&in.SecretKey, req.SecretKey)
	setStr(&in.Payload, req.Payload)
	setStr(&in.Cryption, req.Cryption)
	setStr(&in.Encoding, req.Encoding)
	setStr(&in.Headers, req.Headers)
	setStr(&in.ReqLeft, req.ReqLeft)
	setStr(&in.ReqRight, req.ReqRight)
	setStr(&in.ProxyType, req.ProxyType)
	setStr(&in.ProxyHost, req.ProxyHost)
	setStr(&in.Suffix, req.Suffix)
	setStr(&in.C2ProfileName, req.C2ProfileName)
	setStr(&in.C2ProfileYaml, req.C2ProfileYaml)
	if req.ConnTimeout != nil {
		in.ConnTimeout = *req.ConnTimeout
	}
	if req.ReadTimeout != nil {
		in.ReadTimeout = *req.ReadTimeout
	}
	if req.ProxyPort != nil {
		in.ProxyPort = *req.ProxyPort
	}
	if req.Remark != nil {
		remark = *req.Remark
	}

	in.Payload = strings.TrimSpace(in.Payload)
	in.Cryption = strings.TrimSpace(in.Cryption)
	if in.Payload == "" || in.Cryption == "" || in.Pass == "" || in.SecretKey == "" {
		return in, remark, false, gzBad("payload、cryption、pass、secretKey 必填")
	}
	remark = strings.TrimSpace(remark)
	if len(remark) > 500 {
		return in, remark, false, gzBad("备注过长（最多 500 字符）")
	}
	in.Encoding = strings.TrimSpace(in.Encoding)
	if in.Encoding == "" {
		in.Encoding = "UTF-8"
	}
	in.ProxyType = strings.ToUpper(strings.TrimSpace(in.ProxyType))
	if in.ProxyType == "" {
		in.ProxyType = "NO_PROXY"
	}
	switch in.ProxyType {
	case "NO_PROXY":
		in.ProxyHost, in.ProxyPort = "", 0
	case "HTTP", "SOCKS":
		in.ProxyHost = strings.TrimSpace(in.ProxyHost)
		if in.ProxyHost == "" {
			return in, remark, false, gzBad("启用代理时必须填写代理主机")
		}
		if in.ProxyPort <= 0 || in.ProxyPort > 65535 {
			return in, remark, false, gzBad("代理端口无效")
		}
	default:
		return in, remark, false, gzBad("代理类型仅支持 NO_PROXY、HTTP 或 SOCKS")
	}
	in.Suffix = strings.TrimSpace(in.Suffix)
	in.C2ProfileName = strings.TrimSpace(in.C2ProfileName)
	in.ConnTimeout = gzNormalizeTimeout(in.ConnTimeout, 15000)
	in.ReadTimeout = gzNormalizeTimeout(in.ReadTimeout, 30000)
	return in, remark, assetChanged, nil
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
	var req gzRecordUpdateRequest
	if err := gzDecode(w, r, &req); err != nil {
		gzWriteDecodeError(w, err)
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
	in, remark, assetChanged, err := gzApplyRecordUpdate(taskID, rec.Connection(), rec.Remark, req)
	if err != nil {
		writeErr(w, gzErrorStatus(err), gzPublicError(err))
		return
	}
	if assetChanged {
		// 目标资产变更必须落在任务授权范围内，URL 由服务端重新解析，不信任前端提交的地址。
		targetURL, uerr := s.gzAssetTargetURL(taskID, in.AssetID)
		if uerr != nil {
			writeErr(w, gzErrorStatus(uerr), gzPublicError(uerr))
			return
		}
		in.URL = targetURL
	}
	if err := pg.UpdateGodzillaRecord(r.Context(), taskID, id, in, remark); err != nil {
		switch {
		case errors.Is(err, sql.ErrNoRows):
			writeErr(w, http.StatusNotFound, "连接记录不存在")
		case errors.Is(err, db.ErrGodzillaRecordConflict):
			writeErr(w, http.StatusConflict, err.Error())
		default:
			writeErr(w, http.StatusInternalServerError, "连接记录更新失败")
		}
		return
	}
	gzAudit(taskID, "record_edit", strconv.FormatInt(id, 10), in.Payload+"/"+in.Cryption, http.StatusOK)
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
