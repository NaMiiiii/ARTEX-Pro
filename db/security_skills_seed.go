package db

// 安全管理 → Skill 技能库：内置技能种子。
// 内置技能内容随代码发布（go:embed），启动时幂等同步；用户的
// enabled / authorized_agents / display_name / description 编辑保留。

import (
	"context"
	_ "embed"
	"encoding/json"
	"log"
	"strings"
)

//go:embed builtin_skills/vshell-operator.md
var builtinSkillVshellOperator string

// builtinSecuritySkill 是一个内置技能的种子定义。
type builtinSecuritySkill struct {
	Name             string
	DisplayName      string
	Description      string
	Version          string
	Spec             string
	AuthorizedAgents []string
	Content          string
}

// builtinSecuritySkills 内置技能清单（新增内置技能在此追加）。
// 不关联 MCP：内容是纯手册（agentskills.io 规范 markdown），由 agent 按授权读取执行。
var builtinSecuritySkills = []builtinSecuritySkill{
	{
		Name:        "vshell-operator",
		DisplayName: "Vshell Operator（C2 平台上线上线管理）",
		Description: "通过 HTTP API 全自动操控 Vshell C2 平台（v2.10.x）：登录鉴权、监听器管理、载荷生成、一键上线 dropper 命令、主机会话管理、隧道、文件管理、终端。用于将拿到权限的服务器上线到 vshell 统一管理。不关联 MCP，纯 HTTP API 手册。",
		Version:     "1.0.0",
		Spec:        "agentskills.io",
		// 主 agent 与 work agent 默认可见
		AuthorizedAgents: []string{"mainagent", "worker"},
		Content:          builtinSkillVshellOperator,
	},
}

// EnsureBuiltinSecuritySkills 启动时幂等同步内置技能：
// 按 name upsert，内容/版本/来源以代码为准（内置技能用户不可改内容），
// enabled / authorized_agents 仅在首次插入时用默认值，之后保留用户改动。
// 用户改写过内容的技能已转为 custom（见 server 层），WHERE 守卫使其不被覆盖。
func (d *DB) EnsureBuiltinSecuritySkills(ctx context.Context) error {
	for _, s := range builtinSecuritySkills {
		agents, _ := json.Marshal(s.AuthorizedAgents)
		if _, err := d.ExecContext(ctx, `
INSERT INTO security_skills (name, display_name, description, version, spec, source,
    authorized_agents, content, enabled)
VALUES ($1,$2,$3,$4,$5,'built-in',$6,$7,true)
ON CONFLICT (name) DO UPDATE SET
    display_name=EXCLUDED.display_name,
    version=EXCLUDED.version,
    spec=EXCLUDED.spec,
    content=EXCLUDED.content,
    updated_at=now()
WHERE security_skills.source='built-in'`,
			s.Name, s.DisplayName, s.Description, s.Version, s.Spec,
			string(agents), s.Content); err != nil {
			return err
		}
	}
	return nil
}

// ensureBuiltinSecuritySkillsLogged 启动期调用：失败仅记日志不阻断平台启动。
func ensureBuiltinSecuritySkillsLogged(d *DB) {
	if err := d.EnsureBuiltinSecuritySkills(context.Background()); err != nil {
		log.Printf("[security-skills] 内置技能种子失败（忽略，下次启动重试）: %v", err)
	}
}

// sanitizeSkillName 校验技能标识格式（agentskills.io：小写字母数字连字符下划线）。
func sanitizeSkillName(name string) bool {
	if strings.TrimSpace(name) == "" {
		return false
	}
	for _, c := range name {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}
