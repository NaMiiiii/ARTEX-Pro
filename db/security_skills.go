package db

// 安全管理 → Skill 技能库：agent 可执行的攻击手册/操作手册记录。
// 仅记录（CRUD + 内容存储），不关联 MCP、不注册执行器；
// 按 Agent 授权可见（authorized_agents JSON 数组，存 agent key）。

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// SecuritySkill 是一条技能记录。Source 区分内置（built-in，内容随代码同步）与
// 自定义（custom，用户全权编辑）。
type SecuritySkill struct {
	ID               int64     `json:"id"`
	Name             string    `json:"name"`
	DisplayName      string    `json:"display_name"`
	Description      string    `json:"description"`
	Version          string    `json:"version"`
	Spec             string    `json:"spec"`
	Source           string    `json:"source"`
	AuthorizedAgents []string  `json:"authorized_agents"`
	Content          string    `json:"content"`
	Enabled          bool      `json:"enabled"`
	CreatedAt        time.Time `json:"created_at"`
	UpdatedAt        time.Time `json:"updated_at"`
}

// SecuritySkillInput 是创建/更新技能记录的字段。
type SecuritySkillInput struct {
	Name             string
	DisplayName      string
	Description      string
	Version          string
	Spec             string
	AuthorizedAgents []string
	Content          string
	Enabled          bool
}

const securitySkillCols = `id, name, display_name, description, version, spec, source,
authorized_agents, content, enabled, created_at, updated_at`

func scanSecuritySkill(row interface{ Scan(...any) error }) (*SecuritySkill, error) {
	var r SecuritySkill
	var agents string
	err := row.Scan(&r.ID, &r.Name, &r.DisplayName, &r.Description, &r.Version, &r.Spec,
		&r.Source, &agents, &r.Content, &r.Enabled, &r.CreatedAt, &r.UpdatedAt)
	if err != nil {
		return nil, err
	}
	r.AuthorizedAgents = []string{}
	if agents != "" {
		_ = json.Unmarshal([]byte(agents), &r.AuthorizedAgents)
	}
	return &r, nil
}

func normalizeSkillInput(in *SecuritySkillInput) error {
	in.Name = strings.TrimSpace(in.Name)
	in.DisplayName = strings.TrimSpace(in.DisplayName)
	in.Description = strings.TrimSpace(in.Description)
	if in.Name == "" {
		return errors.New("技能标识不能为空")
	}
	if len(in.Name) > 64 {
		return errors.New("技能标识过长（最多 64 字符）")
	}
	if in.DisplayName == "" {
		in.DisplayName = in.Name
	}
	if in.Spec == "" {
		in.Spec = "agentskills.io"
	}
	if in.AuthorizedAgents == nil {
		in.AuthorizedAgents = []string{}
	}
	return nil
}

func agentsJSON(agents []string) string {
	if agents == nil {
		agents = []string{}
	}
	b, _ := json.Marshal(agents)
	return string(b)
}

// CreateSecuritySkill 新增一条自定义技能记录（source=custom）。
func (d *DB) CreateSecuritySkill(ctx context.Context, in SecuritySkillInput) (int64, error) {
	if err := normalizeSkillInput(&in); err != nil {
		return 0, err
	}
	var id int64
	err := d.QueryRowContext(ctx, `
INSERT INTO security_skills (name, display_name, description, version, spec, source,
    authorized_agents, content, enabled)
VALUES ($1,$2,$3,$4,$5,'custom',$6,$7,$8)
RETURNING id`,
		in.Name, in.DisplayName, in.Description, in.Version, in.Spec,
		agentsJSON(in.AuthorizedAgents), in.Content, in.Enabled).Scan(&id)
	if err != nil {
		if strings.Contains(err.Error(), "uq_security_skills_name") ||
			strings.Contains(err.Error(), "duplicate key") {
			return 0, errors.New("技能标识已存在")
		}
		return 0, err
	}
	return id, nil
}

// UpdateSecuritySkill 更新技能记录。内置技能由 server 层限制可改字段
// （enabled/authorized_agents/display_name/description），内容随代码同步。
// 字段指针为 nil 表示不改该字段。
func (d *DB) UpdateSecuritySkill(ctx context.Context, id int64, in SecuritySkillInput) error {
	if err := normalizeSkillInput(&in); err != nil {
		return err
	}
	res, err := d.ExecContext(ctx, `
UPDATE security_skills SET display_name=$2, description=$3, version=$4, spec=$5,
    authorized_agents=$6, content=$7, enabled=$8, updated_at=now()
WHERE id=$1`,
		id, in.DisplayName, in.Description, in.Version, in.Spec,
		agentsJSON(in.AuthorizedAgents), in.Content, in.Enabled)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// UpdateSecuritySkillAccess 只更新授权可见与启用开关（内置技能的编辑路径）。
func (d *DB) UpdateSecuritySkillAccess(ctx context.Context, id int64,
	agents []string, displayName, description string, enabled bool) error {
	if agents == nil {
		agents = []string{}
	}
	res, err := d.ExecContext(ctx, `
UPDATE security_skills SET authorized_agents=$2, display_name=$3, description=$4,
    enabled=$5, updated_at=now()
WHERE id=$1`,
		id, agentsJSON(agents), displayName, description, enabled)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// UpdateSecuritySkillSource 转换技能来源（内置 → 自定义）。用户改写内置技能
// 内容后调用：脱离代码同步，后续 seed 不再覆盖、且允许删除。
func (d *DB) UpdateSecuritySkillSource(ctx context.Context, id int64, source string) error {
	res, err := d.ExecContext(ctx,
		`UPDATE security_skills SET source=$2, updated_at=now() WHERE id=$1`, id, source)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// DeleteSecuritySkill 删除记录。内置技能由 server 层拒绝删除。
func (d *DB) DeleteSecuritySkill(ctx context.Context, id int64) error {
	res, err := d.ExecContext(ctx, `DELETE FROM security_skills WHERE id=$1`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// GetSecuritySkill 按 ID 取完整记录（含 content 全文）。
func (d *DB) GetSecuritySkill(ctx context.Context, id int64) (*SecuritySkill, error) {
	row := d.QueryRowContext(ctx,
		`SELECT `+securitySkillCols+` FROM security_skills WHERE id=$1`, id)
	return scanSecuritySkill(row)
}

// ListSecuritySkills 列出技能记录（含 content 全文；量级小，前端直接展示）。
func (d *DB) ListSecuritySkills(ctx context.Context) ([]*SecuritySkill, error) {
	rows, err := d.QueryContext(ctx,
		`SELECT `+securitySkillCols+` FROM security_skills ORDER BY updated_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]*SecuritySkill, 0, 8)
	for rows.Next() {
		r, err := scanSecuritySkill(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
