package agent

// 任务级测试凭据的 agent 工具与上下文注入（与 ARTEX-main #3 能力对齐）：
//   - save_task_credential：agent 注册/重置目标账号后登记下来（source 固定 agent，密码必填）；
//   - list_task_credentials：读取当前任务全部凭据（含明文密码），供认证测试复用；
//   - taskCredentialOverview：把凭据块注入 worker/主 agent 的 graph_overview，
//     planner 侧只保留元数据（不含密码）。
//
// 依赖方向：agent 包定义 TaskCredentialBridge 接口，server 包实现并经
// SetTaskCredentialBridge 注入（与 GodzillaBridge 同构）；agent 不反向 import server。

import (
	"context"
	"encoding/json"

	actool "github.com/Autumn-27/norma/tool"
	"github.com/wpsec/ARTEX-local/db"
)

// TaskCredentialBridge 由 server 包实现，落库与读取复用 HTTP 接口同款仓储与加密。
type TaskCredentialBridge interface {
	SaveTaskCredential(ctx context.Context, taskID int64, in db.TaskCredentialInput) (db.TaskCredential, error)
	ListTaskCredentials(ctx context.Context, taskID int64) ([]db.TaskCredential, error)
}

var taskCredentialBridge TaskCredentialBridge

// SetTaskCredentialBridge 在 server 初始化时注入实现。
func SetTaskCredentialBridge(b TaskCredentialBridge) { taskCredentialBridge = b }

// credentialTaskID 取当前运行上下文的任务 id：优先 ToolSet 绑定的 taskID
// （worker/planner/mainagent），否则取 RunInfo（经工具注册表注入的 pentest/auto 等）。
// 永不接受模型传入的 task_id。
func (t *ToolSet) credentialTaskID(ctx context.Context) int64 {
	if t.taskID > 0 {
		return t.taskID
	}
	return RunInfoFrom(ctx).TaskID
}

func (t *ToolSet) saveTaskCredential() actool.CoreTool {
	return writeTool("save_task_credential",
		"登记当前任务的一个测试账号（来源固定为 agent）。在目标系统注册或重置账号后调用：记录域名/主机、用户名与密码，供后续认证测试复用；同一 (domain, username) 重复登记会原地覆盖密码。只写当前任务，不接受任务 id。",
		map[string]any{
			"type": "object",
			"properties": map[string]any{
				"domain":   str("账号所属目标域/主机（例如 target.example.com）"),
				"username": str("账号名或邮箱"),
				"password": str("你为该账号设置的密码（必填）"),
				"note":     str("备注（可选，例如注册入口、权限角色）"),
			},
			"required": []string{"domain", "username", "password"},
		},
		func(ctx context.Context, raw json.RawMessage) (actool.Result, error) {
			var in struct {
				Domain   string `json:"domain"`
				Username string `json:"username"`
				Password string `json:"password"`
				Note     string `json:"note"`
			}
			if err := json.Unmarshal(raw, &in); err != nil {
				return actool.Errorf("save_task_credential 参数无效：" + err.Error()), nil
			}
			taskID := t.credentialTaskID(ctx)
			if taskID <= 0 {
				return actool.Errorf("save_task_credential 需要在已授权任务上下文中执行"), nil
			}
			if taskCredentialBridge == nil {
				return actool.Errorf("save_task_credential 当前不可用（凭据服务未装配）"), nil
			}
			c, err := taskCredentialBridge.SaveTaskCredential(ctx, taskID, db.TaskCredentialInput{
				Domain: in.Domain, Username: in.Username, Password: in.Password,
				Source: "agent", Note: in.Note,
			})
			if err != nil {
				return actool.Errorf("save_task_credential 失败：" + err.Error()), nil
			}
			// 不回传密码。
			return jsonResult(map[string]any{"id": c.ID, "domain": c.Domain, "username": c.Username, "source": c.Source})
		})
}

func (t *ToolSet) listTaskCredentials() actool.CoreTool {
	return readTool("list_task_credentials",
		"列出当前任务的测试账号（含已解密密码）：用户声明的账号（source=user，password 为空表示需要你先注册再 save_task_credential 回填）与 agent 已登记的账号（source=agent）。做认证测试时优先复用这些账号，不要重复注册；你新注册的账号一律用 save_task_credential 记录。",
		map[string]any{"type": "object", "properties": map[string]any{}},
		func(ctx context.Context, _ json.RawMessage) (actool.Result, error) {
			taskID := t.credentialTaskID(ctx)
			if taskID <= 0 {
				return actool.Errorf("list_task_credentials 需要在已授权任务上下文中执行"), nil
			}
			if taskCredentialBridge == nil {
				return actool.Errorf("list_task_credentials 当前不可用（凭据服务未装配）"), nil
			}
			list, err := taskCredentialBridge.ListTaskCredentials(ctx, taskID)
			if err != nil {
				return actool.Errorf("list_task_credentials 失败：" + err.Error()), nil
			}
			out := make([]map[string]any, 0, len(list))
			for _, c := range list {
				item := map[string]any{
					"id": c.ID, "domain": c.Domain, "username": c.Username,
					"password": c.Password, "source": c.Source,
				}
				if c.Note != "" {
					item["note"] = c.Note
				}
				out = append(out, item)
			}
			return jsonResult(map[string]any{"task_credentials": out})
		})
}

// taskCredentialOverview 生成注入 graph_overview 的凭据块。
// includePasswords=false（planner）时只输出元数据，密码永远不进入规划侧上下文。
func (t *ToolSet) taskCredentialOverview(includePasswords bool) []map[string]any {
	if t.ts == nil || t.taskID <= 0 {
		return nil
	}
	list, err := t.ts.TaskCredentialsForTask(t.taskID)
	if err != nil || len(list) == 0 {
		return nil
	}
	out := make([]map[string]any, 0, len(list))
	for _, c := range list {
		item := map[string]any{
			"id": c.ID, "domain": c.Domain, "username": c.Username, "source": c.Source,
		}
		if c.Note != "" {
			item["note"] = c.Note
		}
		if c.Password == "" {
			item["instruction"] = "该账号尚未注册：请先在目标系统注册它（使用强随机且唯一的密码），再用 save_task_credential 记录用户名与密码"
		} else if includePasswords {
			item["password"] = c.Password
		}
		out = append(out, item)
	}
	return out
}
