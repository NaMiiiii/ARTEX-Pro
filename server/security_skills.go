package server

// 安全管理 → Skill 技能库：agent 可执行的攻击手册/操作手册记录管理。
// 仅记录（CRUD），不关联 MCP、不注册执行器；按 Agent 授权可见。
// 内置技能（built-in）：默认内容随代码同步、不可删除，仅可改
// enabled / authorized_agents / display_name / description；
// 用户改写内容后自动转为自定义（custom），脱离同步且可删除。

import (
	"database/sql"
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"

	"github.com/wpsec/ARTEX-local/db"
)

const securitySkillMaxContent = 512 * 1024 // 512KB：单条技能内容上限

type securitySkillRequest struct {
	Name             string   `json:"name"`
	DisplayName      string   `json:"displayName"`
	Description      string   `json:"description"`
	Version          string   `json:"version"`
	Spec             string   `json:"spec"`
	AuthorizedAgents []string `json:"authorizedAgents"`
	Content          string   `json:"content"`
	Enabled          *bool    `json:"enabled"`
}

func securitySkillView(r *db.SecuritySkill) map[string]any {
	return map[string]any{
		"id":               strconv.FormatInt(r.ID, 10),
		"name":             r.Name,
		"displayName":      r.DisplayName,
		"description":      r.Description,
		"version":          r.Version,
		"spec":             r.Spec,
		"source":           r.Source,
		"authorizedAgents": r.AuthorizedAgents,
		"contentLength":    len(r.Content),
		"contentPreview":   truncateSkillPreview(r.Content),
		"enabled":          r.Enabled,
		"createdAt":        r.CreatedAt.Format("2006-01-02 15:04:05"),
		"updatedAt":        r.UpdatedAt.Format("2006-01-02 15:04:05"),
	}
}

// truncateSkillPreview 列表用：frontmatter 的 description 摘要（前 200 字符，去 frontmatter）。
func truncateSkillPreview(content string) string {
	body := strings.TrimPrefix(content, "---\n")
	if i := strings.Index(body, "\n---\n"); i >= 0 {
		body = body[i+5:]
	}
	body = strings.TrimSpace(body)
	runes := []rune(body)
	if len(runes) > 200 {
		return string(runes[:200]) + "…"
	}
	return body
}

func (s *Server) skillPG() (*db.DB, error) {
	pg := s.m.PG()
	if pg == nil {
		return nil, errors.New("数据库不可用")
	}
	return pg, nil
}

func (s *Server) securitySkillList(w http.ResponseWriter, r *http.Request) {
	pg, err := s.skillPG()
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, "数据库不可用")
		return
	}
	skills, err := pg.ListSecuritySkills(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "技能列表读取失败")
		return
	}
	items := make([]map[string]any, 0, len(skills))
	for _, sk := range skills {
		items = append(items, securitySkillView(sk))
	}
	writeJSON(w, http.StatusOK, map[string]any{"skills": items})
}

func (s *Server) securitySkillGet(w http.ResponseWriter, r *http.Request) {
	pg, err := s.skillPG()
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, "数据库不可用")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "无效的技能 ID")
		return
	}
	sk, err := pg.GetSecuritySkill(r.Context(), id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeErr(w, http.StatusNotFound, "技能不存在")
			return
		}
		writeErr(w, http.StatusInternalServerError, "技能读取失败")
		return
	}
	out := securitySkillView(sk)
	out["content"] = sk.Content
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) securitySkillCreate(w http.ResponseWriter, r *http.Request) {
	pg, err := s.skillPG()
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, "数据库不可用")
		return
	}
	var req securitySkillRequest
	if err := gzDecode(w, r, &req); err != nil {
		gzWriteDecodeError(w, err)
		return
	}
	if len(req.Content) > securitySkillMaxContent {
		writeErr(w, http.StatusBadRequest, "技能内容过大（最多 512KB）")
		return
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	id, err := pg.CreateSecuritySkill(r.Context(), db.SecuritySkillInput{
		Name:             req.Name,
		DisplayName:      req.DisplayName,
		Description:      req.Description,
		Version:          req.Version,
		Spec:             req.Spec,
		AuthorizedAgents: req.AuthorizedAgents,
		Content:          req.Content,
		Enabled:          enabled,
	})
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	log.Printf("[security-skills] create id=%d name=%s agents=%d", id, req.Name, len(req.AuthorizedAgents))
	writeJSON(w, http.StatusOK, map[string]any{"id": strconv.FormatInt(id, 10)})
}

func (s *Server) securitySkillUpdate(w http.ResponseWriter, r *http.Request) {
	pg, err := s.skillPG()
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, "数据库不可用")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "无效的技能 ID")
		return
	}
	var req securitySkillRequest
	if err := gzDecode(w, r, &req); err != nil {
		gzWriteDecodeError(w, err)
		return
	}
	sk, err := pg.GetSecuritySkill(r.Context(), id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeErr(w, http.StatusNotFound, "技能不存在")
			return
		}
		writeErr(w, http.StatusInternalServerError, "技能读取失败")
		return
	}
	if sk.Source == "built-in" {
		// 内置技能：改展示名/描述/授权/启用走 Access 更新；
		// 用户改写内容（content 与内置模板不同）→ 转为自定义技能（脱离代码同步，
		// 后续 seed 不再覆盖、允许删除），按全字段更新。
		contentChanged := req.Content != "" && req.Content != sk.Content
		if contentChanged && len(req.Content) > securitySkillMaxContent {
			writeErr(w, http.StatusBadRequest, "技能内容过大（最多 512KB）")
			return
		}
		if contentChanged {
			enabled := sk.Enabled
			if req.Enabled != nil {
				enabled = *req.Enabled
			}
			if err := pg.UpdateSecuritySkill(r.Context(), id, db.SecuritySkillInput{
				Name:             sk.Name, // 标识不可改（唯一键稳定）
				DisplayName:      req.DisplayName,
				Description:      req.Description,
				Version:          req.Version,
				Spec:             req.Spec,
				AuthorizedAgents: req.AuthorizedAgents,
				Content:          req.Content,
				Enabled:          enabled,
			}); err != nil {
				writeErr(w, http.StatusBadRequest, err.Error())
				return
			}
			if err := pg.UpdateSecuritySkillSource(r.Context(), id, "custom"); err != nil {
				writeErr(w, http.StatusInternalServerError, "技能来源转换失败")
				return
			}
			log.Printf("[security-skills] update(built-in→custom) id=%d name=%s", id, sk.Name)
			writeJSON(w, http.StatusOK, map[string]any{"updated": true, "source": "custom"})
			return
		}
		// 内置技能未改内容：仅允许改展示名/描述/授权/启用
		enabled := sk.Enabled
		if req.Enabled != nil {
			enabled = *req.Enabled
		}
		displayName := req.DisplayName
		if displayName == "" {
			displayName = sk.DisplayName
		}
		description := req.Description
		if description == "" {
			description = sk.Description
		}
		agents := req.AuthorizedAgents
		if agents == nil {
			agents = sk.AuthorizedAgents
		}
		if err := pg.UpdateSecuritySkillAccess(r.Context(), id, agents, displayName, description, enabled); err != nil {
			writeErr(w, http.StatusInternalServerError, "技能更新失败")
			return
		}
		log.Printf("[security-skills] update(built-in) id=%d name=%s", id, sk.Name)
		writeJSON(w, http.StatusOK, map[string]any{"updated": true})
		return
	}
	if len(req.Content) > securitySkillMaxContent {
		writeErr(w, http.StatusBadRequest, "技能内容过大（最多 512KB）")
		return
	}
	enabled := sk.Enabled
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	if err := pg.UpdateSecuritySkill(r.Context(), id, db.SecuritySkillInput{
		Name:             sk.Name, // 标识不可改（唯一键稳定）
		DisplayName:      req.DisplayName,
		Description:      req.Description,
		Version:          req.Version,
		Spec:             req.Spec,
		AuthorizedAgents: req.AuthorizedAgents,
		Content:          req.Content,
		Enabled:          enabled,
	}); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	log.Printf("[security-skills] update id=%d name=%s", id, sk.Name)
	writeJSON(w, http.StatusOK, map[string]any{"updated": true})
}

func (s *Server) securitySkillDelete(w http.ResponseWriter, r *http.Request) {
	pg, err := s.skillPG()
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, "数据库不可用")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "无效的技能 ID")
		return
	}
	sk, err := pg.GetSecuritySkill(r.Context(), id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeErr(w, http.StatusNotFound, "技能不存在")
			return
		}
		writeErr(w, http.StatusInternalServerError, "技能读取失败")
		return
	}
	if sk.Source == "built-in" {
		writeErr(w, http.StatusForbidden, "内置技能不可删除（可停用）")
		return
	}
	if err := pg.DeleteSecuritySkill(r.Context(), id); err != nil {
		writeErr(w, http.StatusInternalServerError, "删除失败")
		return
	}
	log.Printf("[security-skills] delete id=%d name=%s", id, sk.Name)
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
}
