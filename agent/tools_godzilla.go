package agent

// 哥斯拉 webshell 会话能力以进程内工具暴露给 ARTEX agent。依赖方向：
// agent 包定义 GodzillaBridge 接口，server 包实现并经 SetGodzillaBridge 注入；
// agent 不反向 import server。授权门槛与 detect_wafw00f 保持一致。

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"

	actool "github.com/Autumn-27/norma/tool"
)

const godzillaMaxInline = 64 * 1024

// GodzillaSessionOpenInput 是 agent 建会话入参。目标仅允许来自已批准服务画像或
// 通过 TaskCyberspaceExecutionTargetMatch 校验的 target，不接受任意 Url。
type GodzillaSessionOpenInput struct {
	Profile        int    `json:"profile,omitempty"`
	AssetID        int64  `json:"asset_id,omitempty"`
	Target         string `json:"target,omitempty"`
	Pass           string `json:"pass"`
	SecretKey      string `json:"secret_key"`
	Payload        string `json:"payload"`
	Cryption       string `json:"cryption"`
	Headers        string `json:"headers,omitempty"`
	Suffix         string `json:"suffix,omitempty"`
	TimeoutSeconds int    `json:"timeout_seconds,omitempty"`
	C2ProfileName  string `json:"c2_profile_name,omitempty"`
}

// GodzillaSessionOutput 是建会话结果。
type GodzillaSessionOutput struct {
	SessionID  string `json:"session_id"`
	Connected  bool   `json:"connected"`
	BasicsInfo string `json:"basics_info,omitempty"`
	Payload    string `json:"payload,omitempty"`
	Cryption   string `json:"cryption,omitempty"`
	Target     string `json:"target,omitempty"`
}

// GodzillaGenerateInput 对应普通 webshell 生成（只生成，不连接、不投递）。
type GodzillaGenerateInput struct {
	Payload       string `json:"payload"`
	Cryption      string `json:"cryption"`
	Pass          string `json:"pass"`
	SecretKey     string `json:"secret_key"`
	Suffix        string `json:"suffix,omitempty"`
	C2ProfileName string `json:"c2_profile_name,omitempty"`
}

// GodzillaGenerateOutput 是生成结果：服务端已把载荷落盘，ArtifactPath 为沙箱内可直接上传的绝对路径。
type GodzillaGenerateOutput struct {
	Format        string `json:"format"`
	Payload       string `json:"payload,omitempty"`
	Cryption      string `json:"cryption,omitempty"`
	Bytes         int    `json:"bytes"`
	Filename      string `json:"filename,omitempty"`
	Suffix        string `json:"suffix,omitempty"`
	ContentBase64 string `json:"content_base64,omitempty"`
	ArtifactID    string `json:"artifact_id,omitempty"`
	DownloadURL   string `json:"download_url,omitempty"`
	ArtifactPath  string `json:"artifact_path,omitempty"`
	SHA256        string `json:"sha256,omitempty"`
}

// GodzillaFilesInput 对应文件列表/读取/写入/删除/建目录/移动。
type GodzillaFilesInput struct {
	Op            string `json:"op"`
	Path          string `json:"path"`
	ContentBase64 string `json:"content_base64,omitempty"`
	Target        string `json:"target,omitempty"`
}

// GodzillaSQLInput 对应 SQL 执行。DBInfo 只传字段，不记录密码原文到 trace。
type GodzillaSQLInput struct {
	SQL      string         `json:"sql"`
	Database string         `json:"database,omitempty"`
	DBInfo   map[string]any `json:"db_info,omitempty"`
}

// GodzillaPluginsInput 对应插件清单与受控调用。invoke 默认禁用。
type GodzillaPluginsInput struct {
	Op   string         `json:"op"`
	Name string         `json:"name,omitempty"`
	Args map[string]any `json:"args,omitempty"`
}

// GodzillaBridge 由 server 包实现，复用 HTTP API 同款会话注册表、资产边界、超时与审计。
type GodzillaBridge interface {
	// Generate 生成普通 webshell 文件内容（只生成，不连接目标、不投递）。
	Generate(ctx context.Context, taskID int64, in GodzillaGenerateInput) (*GodzillaGenerateOutput, error)
	SessionOpen(ctx context.Context, taskID int64, in GodzillaSessionOpenInput, targetURL string, assetID int64, agentAuthorized bool) (*GodzillaSessionOutput, error)
	SessionClose(ctx context.Context, taskID int64, sessionID string) (bool, error)
	Files(ctx context.Context, taskID int64, sessionID string, in GodzillaFilesInput) (map[string]any, error)
	Exec(ctx context.Context, taskID int64, sessionID, command string) (string, error)
	SQL(ctx context.Context, taskID int64, sessionID string, in GodzillaSQLInput) (map[string]any, error)
	Plugins(ctx context.Context, taskID int64, sessionID string, in GodzillaPluginsInput) (map[string]any, error)
	// Records 列出任务连接记录（不含凭据）；RecordConnect 用存储凭据一键重连。
	Records(ctx context.Context, taskID int64) ([]map[string]any, error)
	RecordConnect(ctx context.Context, taskID int64, recordID int64) (*GodzillaSessionOutput, error)
}

var godzillaBridge GodzillaBridge

// SetGodzillaBridge 在 server 初始化时注入实现。
func SetGodzillaBridge(b GodzillaBridge) { godzillaBridge = b }

func (t *ToolSet) godzillaGenerate() actool.CoreTool {
	return writeTool("godzilla_generate",
		"生成哥斯拉普通 webshell 文件并落盘（仅生成，不连接目标、不投递）。返回 artifact_path（沙箱内可直接 curl -F 上传的绝对路径）、sha256、bytes 与后缀；不要手工转写 Base64（模型抄写长 Base64 极易引入字符错误，导致 JSP 编译失败或会话初始化失败）。上传后用 godzilla_session_open 按相同 pass/secret_key/payload/cryption 建立会话，会话会出现在安全管理→内网作战。Java 常用 payload=JavaDynamicPayload、cryption=JAVA_AES_BASE64。仅限当前已授权任务。",
		obj(map[string]any{
			"payload":         str("载荷类型：JavaDynamicPayload/PhpDynamicPayload/AspDynamicPayload/CSharpDynamicPayload/CPayload"),
			"cryption":        str("加密器名称：Java 常用 JAVA_AES_BASE64，其它如 JAVA_AES_RAW、PHP_XOR_BASE64、ASP_XOR_BASE64 等"),
			"pass":            str("连接密码（须与 godzilla_session_open 一致）"),
			"secret_key":      str("连接密钥（须与 godzilla_session_open 一致）"),
			"suffix":          str("可选输出后缀，如 jsp/php/aspx"),
			"c2_profile_name": str("可选：C2 加密器使用的 profile 名称，默认 ARTEX_DEFAULT"),
		}, "payload", "cryption", "pass", "secret_key"),
		func(ctx context.Context, in json.RawMessage) (actool.Result, error) {
			var input GodzillaGenerateInput
			if err := json.Unmarshal(in, &input); err != nil {
				return actool.Errorf("godzilla_generate 参数无效：" + err.Error()), nil
			}
			if input.Pass == "" || input.SecretKey == "" || input.Payload == "" || input.Cryption == "" {
				return actool.Errorf("pass、secret_key、payload、cryption 必填"), nil
			}
			if t.taskID <= 0 {
				return actool.Errorf("godzilla_generate 需要在任务上下文中执行"), nil
			}
			if godzillaBridge == nil {
				return actool.Errorf("godzilla_generate 当前不可用（会话服务未装配）"), nil
			}
			out, err := godzillaBridge.Generate(ctx, t.taskID, input)
			if err != nil {
				return actool.Errorf(err.Error()), nil
			}
			if out.ArtifactPath != "" {
				// 已落盘为沙箱可读文件：省略 Base64，避免模型转写引入字符错误。
				out.ContentBase64 = ""
			} else if len(out.ContentBase64) > godzillaMaxInline*2 {
				out.ContentBase64 = ""
				out.Format = fmt.Sprintf("%s；载荷过大且未落盘（bytes=%d）", out.Format, out.Bytes)
			}
			return jsonResult(out)
		})
}

func (t *ToolSet) godzillaSessionOpen() actool.CoreTool {
	return writeTool("godzilla_session_open",
		"在当前任务已授权的资产上建立哥斯拉 webshell 会话。内网作战由服务端 worker 直接执行，不经沙箱：直连模式请传 asset_id（任务内资产 ID，推荐，目标 URL 由服务端解析）或 target（主机须命中任务资产范围）。受限沙箱内的红队专项仍支持 profile/target 授权模式。会话绑定当前任务，凭据不写入 trace。仅限当前已授权任务的目标。",
		obj(map[string]any{
			"profile":         intp("仅沙箱红队专项的批准服务模式使用的服务画像编号，从 1 开始"),
			"asset_id":        intp("直连模式的目标资产 ID（当前任务授权范围内，推荐）；与 target 二选一"),
			"target":          str("直连模式或完整资产模式的 HTTP(S) URL（直连时主机须命中任务资产范围，完整资产模式仅允许当前任务已确认资产）"),
			"pass":            str("webshell 连接密码"),
			"secret_key":      str("webshell 连接密钥"),
			"payload":         str("载荷类型：JavaDynamicPayload/PhpDynamicPayload/AspDynamicPayload/CSharpDynamicPayload/CPayload"),
			"cryption":        str("加密器名称，如 JAVA_AES_BASE64"),
			"headers":         str("可选请求头，每行 Key: Value"),
			"suffix":          str("可选后缀，如 jsp/php/aspx"),
			"timeout_seconds": intp("可选连接超时秒数，1-120"),
			"c2_profile_name": str("C2 加密器使用的 profile 名称；默认 ARTEX_DEFAULT"),
		}, "pass", "secret_key", "payload", "cryption"),
		func(ctx context.Context, in json.RawMessage) (actool.Result, error) {
			var input GodzillaSessionOpenInput
			if err := json.Unmarshal(in, &input); err != nil {
				return actool.Errorf("godzilla_session_open 参数无效：" + err.Error()), nil
			}
			if input.Pass == "" || input.SecretKey == "" || input.Payload == "" || input.Cryption == "" {
				return actool.Errorf("pass、secret_key、payload、cryption 必填"), nil
			}
			target, assetID, authorized, err := t.godzillaTarget(ctx, input)
			if err != nil {
				return actool.Errorf(err.Error()), nil
			}
			if godzillaBridge == nil {
				return actool.Errorf("godzilla_session_open 当前不可用（会话服务未装配）"), nil
			}
			out, err := godzillaBridge.SessionOpen(ctx, t.taskID, input, target, assetID, authorized)
			if err != nil {
				return actool.Errorf(err.Error()), nil
			}
			return jsonResult(out)
		})
}

func (t *ToolSet) godzillaSessionClose() actool.CoreTool {
	return writeTool("godzilla_session_close",
		"关闭当前任务下的哥斯拉会话。会话跨任务或跨执行域使用会被拒绝。仅限当前已授权任务的目标。",
		obj(map[string]any{"session_id": str("要关闭的会话 ID")}, "session_id"),
		func(ctx context.Context, in json.RawMessage) (actool.Result, error) {
			var input struct {
				SessionID string `json:"session_id"`
			}
			if err := json.Unmarshal(in, &input); err != nil || strings.TrimSpace(input.SessionID) == "" {
				return actool.Errorf("session_id 必填"), nil
			}
			if godzillaBridge == nil {
				return actool.Errorf("godzilla_session_close 当前不可用（会话服务未装配）"), nil
			}
			closed, err := godzillaBridge.SessionClose(ctx, t.taskID, input.SessionID)
			if err != nil {
				return actool.Errorf(err.Error()), nil
			}
			return jsonResult(map[string]any{"closed": closed})
		})
}

func (t *ToolSet) godzillaFiles() actool.CoreTool {
	return writeTool("godzilla_files",
		"在已建立的哥斯拉会话中执行文件列表、读取、写入、删除或建目录。读取/写入内容超过 64 KiB 会截断提示分段读取。仅限当前已授权任务的目标。",
		obj(map[string]any{
			"session_id":     str("会话 ID"),
			"op":             str("操作：list/read/write/delete/mkdir/move"),
			"path":           str("目标路径"),
			"content_base64": str("write 操作的 Base64 内容，最大 2MB"),
			"target":         str("move 操作的目标路径"),
		}, "session_id", "op", "path"),
		func(ctx context.Context, in json.RawMessage) (actool.Result, error) {
			var input struct {
				SessionID string `json:"session_id"`
				GodzillaFilesInput
			}
			if err := json.Unmarshal(in, &input); err != nil {
				return actool.Errorf("godzilla_files 参数无效：" + err.Error()), nil
			}
			if input.SessionID == "" || input.Op == "" || input.Path == "" {
				return actool.Errorf("session_id、op、path 必填"), nil
			}
			if godzillaBridge == nil {
				return actool.Errorf("godzilla_files 当前不可用（会话服务未装配）"), nil
			}
			out, err := godzillaBridge.Files(ctx, t.taskID, input.SessionID, input.GodzillaFilesInput)
			if err != nil {
				return actool.Errorf(err.Error()), nil
			}
			return jsonResult(truncateGodzillaStrings(out))
		})
}

func (t *ToolSet) godzillaExec() actool.CoreTool {
	return writeTool("godzilla_exec",
		"在已建立的哥斯拉会话中执行命令。仅用于当前已授权红队专项，输出超过 64 KiB 会截断。",
		obj(map[string]any{
			"session_id": str("会话 ID"),
			"command":    str("要执行的命令"),
		}, "session_id", "command"),
		func(ctx context.Context, in json.RawMessage) (actool.Result, error) {
			var input struct {
				SessionID string `json:"session_id"`
				Command   string `json:"command"`
			}
			if err := json.Unmarshal(in, &input); err != nil || input.SessionID == "" || input.Command == "" {
				return actool.Errorf("session_id、command 必填"), nil
			}
			if godzillaBridge == nil {
				return actool.Errorf("godzilla_exec 当前不可用（会话服务未装配）"), nil
			}
			output, err := godzillaBridge.Exec(ctx, t.taskID, input.SessionID, input.Command)
			if err != nil {
				return actool.Errorf(err.Error()), nil
			}
			return jsonResult(map[string]any{"output": godzillaTruncateString(output)})
		})
}

func (t *ToolSet) godzillaSQL() actool.CoreTool {
	return writeTool("godzilla_sql",
		"在已建立的哥斯拉会话中执行 SQL。连接信息只用于目标侧数据库，密码不写入 trace；结果超过 64 KiB 会截断。仅限当前已授权任务的目标。",
		obj(map[string]any{
			"session_id": str("会话 ID"),
			"sql":        str("SQL 语句"),
			"database":   str("可选数据库名"),
			"db_info":    map[string]any{"type": "object", "description": "数据库连接字段；password 字段会脱敏"},
		}, "session_id", "sql"),
		func(ctx context.Context, in json.RawMessage) (actool.Result, error) {
			var input struct {
				SessionID string `json:"session_id"`
				GodzillaSQLInput
			}
			if err := json.Unmarshal(in, &input); err != nil {
				return actool.Errorf("godzilla_sql 参数无效：" + err.Error()), nil
			}
			if input.SessionID == "" || input.SQL == "" {
				return actool.Errorf("session_id、sql 必填"), nil
			}
			if godzillaBridge == nil {
				return actool.Errorf("godzilla_sql 当前不可用（会话服务未装配）"), nil
			}
			out, err := godzillaBridge.SQL(ctx, t.taskID, input.SessionID, input.GodzillaSQLInput)
			if err != nil {
				return actool.Errorf(err.Error()), nil
			}
			return jsonResult(truncateGodzillaStrings(out))
		})
}

func (t *ToolSet) godzillaPlugins() actool.CoreTool {
	return writeTool("godzilla_plugins",
		"列出哥斯拉插件或调用受控插件。插件调用默认禁用，返回与 Web API 相同的拒绝语义；启用需配置开关并记账。仅限当前已授权任务的目标。",
		obj(map[string]any{
			"session_id": str("会话 ID"),
			"op":         str("操作：list/invoke"),
			"name":       str("invoke 时的插件名"),
			"args":       map[string]any{"type": "object", "description": "插件参数；默认为空"},
		}, "session_id", "op"),
		func(ctx context.Context, in json.RawMessage) (actool.Result, error) {
			var input struct {
				SessionID string `json:"session_id"`
				GodzillaPluginsInput
			}
			if err := json.Unmarshal(in, &input); err != nil {
				return actool.Errorf("godzilla_plugins 参数无效：" + err.Error()), nil
			}
			if input.SessionID == "" || input.Op == "" {
				return actool.Errorf("session_id、op 必填"), nil
			}
			if godzillaBridge == nil {
				return actool.Errorf("godzilla_plugins 当前不可用（会话服务未装配）"), nil
			}
			out, err := godzillaBridge.Plugins(ctx, t.taskID, input.SessionID, input.GodzillaPluginsInput)
			if err != nil {
				return actool.Errorf(err.Error()), nil
			}
			return jsonResult(truncateGodzillaStrings(out))
		})
}

func (t *ToolSet) godzillaRecords() actool.CoreTool {
	return readTool("godzilla_records",
		"列出当前任务的哥斯拉 webshell 连接记录（目标、载荷、加密器、编码、代理、备注、连接时间）。记录在每次成功建会话后自动保存；不含凭据。用于回顾历史连接或配合 godzilla_record_connect 重连。",
		obj(map[string]any{}),
		func(ctx context.Context, in json.RawMessage) (actool.Result, error) {
			if godzillaBridge == nil {
				return actool.Errorf("godzilla_records 当前不可用（会话服务未装配）"), nil
			}
			records, err := godzillaBridge.Records(ctx, t.taskID)
			if err != nil {
				return actool.Errorf(err.Error()), nil
			}
			return jsonResult(map[string]any{"records": records})
		})
}

func (t *ToolSet) godzillaRecordConnect() actool.CoreTool {
	return writeTool("godzilla_record_connect",
		"用已保存的哥斯拉连接记录一键重连（服务端取存储凭据建会话，凭据不经过对话）。记录必须属于当前任务。仅限当前已授权任务的目标。",
		obj(map[string]any{"record_id": intp("要重连的记录 ID，来自 godzilla_records")}, "record_id"),
		func(ctx context.Context, in json.RawMessage) (actool.Result, error) {
			var input struct {
				RecordID int64 `json:"record_id"`
			}
			if err := json.Unmarshal(in, &input); err != nil || input.RecordID <= 0 {
				return actool.Errorf("record_id 必填"), nil
			}
			if godzillaBridge == nil {
				return actool.Errorf("godzilla_record_connect 当前不可用（会话服务未装配）"), nil
			}
			out, err := godzillaBridge.RecordConnect(ctx, t.taskID, input.RecordID)
			if err != nil {
				return actool.Errorf(err.Error()), nil
			}
			return jsonResult(out)
		})
}

func (t *ToolSet) godzillaTarget(ctx context.Context, input GodzillaSessionOpenInput) (string, int64, bool, error) {
	run := RunInfoFrom(ctx)
	sandboxed := run.NetworkRestricted && run.EgressProxy != ""
	if t.taskID <= 0 || t.as == nil {
		return "", 0, false, fmt.Errorf("godzilla_session_open 需要在已授权任务上下文中执行")
	}
	timeout := input.TimeoutSeconds
	if timeout == 0 {
		timeout = 15
	}
	if timeout < 1 || timeout > 120 {
		return "", 0, false, fmt.Errorf("timeout_seconds 必须为 1-120")
	}
	// 受限沙箱内运行（egress 代理白名单）时保持原红队专项授权校验。
	if sandboxed {
		if len(t.approvedServices) > 0 {
			if input.Profile < 1 || input.Profile > len(t.approvedServices) || strings.TrimSpace(input.Target) != "" || input.AssetID != 0 {
				return "", 0, false, fmt.Errorf("仅批准服务模式必须指定 profile，且不能指定 target/asset_id")
			}
			service := t.approvedServices[input.Profile-1]
			if service.Scheme != "http" && service.Scheme != "https" {
				return "", 0, false, fmt.Errorf("已批准服务不是 HTTP(S)")
			}
			if service.ConnectAddress != "" || service.HTTPHost != "" || service.TLSMode == "explicit" || service.TLSMode == "none" || (service.Scheme == "https" && service.AllowInsecureTLS) {
				return "", 0, false, fmt.Errorf("该服务使用非标准连接画像，godzilla 会话无法保留 Host/SNI 语义")
			}
			return wafw00fURL(service.Scheme, service.Host, service.Port), 0, true, nil
		}
		if input.Profile != 0 || strings.TrimSpace(input.Target) == "" {
			return "", 0, false, fmt.Errorf("完整资产测试模式必须指定已授权 HTTP(S) target")
		}
		host, _, _, targetURL, err := parseGodzillaTarget(input.Target)
		if err != nil {
			return "", 0, false, err
		}
		authorized, reason, err := t.as.TaskCyberspaceExecutionTargetMatch(ctx, t.taskID, host)
		if err != nil {
			return "", 0, false, fmt.Errorf("检查 godzilla 目标授权失败：%w", err)
		}
		if !authorized {
			return "", 0, false, fmt.Errorf("target 不在已确认授权范围：%s", reason)
		}
		return targetURL, 0, true, nil
	}
	// 非沙箱直连：内网作战由服务端 worker 执行，不受沙箱网络限制；
	// 按任务已授权资产范围放行（asset_id 由服务端解析 URL，或 target 主机命中任务资产）。
	if input.Profile != 0 {
		return "", 0, false, fmt.Errorf("直连模式不能指定 profile，请使用 asset_id 或 target")
	}
	if input.AssetID > 0 {
		assets, err := t.as.GetByIDsInScope(t.taskID, []int64{input.AssetID})
		if err != nil {
			return "", 0, false, fmt.Errorf("检查资产授权失败：%w", err)
		}
		hit := false
		for _, a := range assets {
			if a != nil && a.ID == input.AssetID {
				hit = true
				break
			}
		}
		if !hit {
			return "", 0, false, fmt.Errorf("asset_id 不在当前任务授权范围内")
		}
		// target 留空，由服务端按资产解析目标 URL（与操作员页面同一路径）。
		return "", input.AssetID, true, nil
	}
	if strings.TrimSpace(input.Target) == "" {
		return "", 0, false, fmt.Errorf("必须提供 asset_id（任务资产）或已授权的 HTTP(S) target")
	}
	host, _, _, targetURL, err := parseGodzillaTarget(input.Target)
	if err != nil {
		return "", 0, false, err
	}
	hosts, err := t.as.HostsByTask(t.taskID)
	if err != nil {
		return "", 0, false, fmt.Errorf("检查 godzilla 目标授权失败：%w", err)
	}
	matched := false
	for _, h := range hosts {
		if strings.EqualFold(strings.TrimSpace(h), host) {
			matched = true
			break
		}
	}
	if !matched {
		return "", 0, false, fmt.Errorf("target 主机不在当前任务资产范围内：%s", host)
	}
	return targetURL, 0, true, nil
}

// parseGodzillaTarget 校验并规整 HTTP(S) 目标 URL，返回规整后的主机名、协议、端口，
// 以及保留路径与查询串的完整目标 URL（上传类 webshell 通常位于 /uploads/xxx.jsp 等非根路径）。
func parseGodzillaTarget(raw string) (host, scheme string, port int, targetURL string, err error) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || parsed.User != nil {
		return "", "", 0, "", fmt.Errorf("target 必须是无凭据的 HTTP(S) URL")
	}
	host = parsed.Hostname()
	if host == "" {
		return "", "", 0, "", fmt.Errorf("target 缺少主机名")
	}
	if ip := net.ParseIP(host); ip != nil {
		host = ip.String()
	} else {
		host = normalizeServiceHost(host)
		if host == "" {
			return "", "", 0, "", fmt.Errorf("target 主机名无效")
		}
	}
	scheme = parsed.Scheme
	port = requestPort(parsed)
	out := &url.URL{Scheme: scheme, Host: net.JoinHostPort(host, strconv.Itoa(port)), Path: parsed.Path, RawQuery: parsed.RawQuery}
	if out.Path == "" {
		out.Path = "/"
	}
	if (scheme == "http" && port == 80) || (scheme == "https" && port == 443) {
		out.Host = host
	}
	return host, scheme, port, out.String(), nil
}

func truncateGodzillaStrings(in map[string]any) map[string]any {
	if in == nil {
		return map[string]any{}
	}
	out := make(map[string]any, len(in))
	for k, v := range in {
		switch value := v.(type) {
		case string:
			if len(value) > godzillaMaxInline {
				out[k] = value[:godzillaMaxInline] + "\n[结果已截断]"
			} else {
				out[k] = value
			}
		case map[string]any:
			out[k] = truncateGodzillaStrings(value)
		case []any:
			limited := value
			if len(limited) > 200 {
				limited = limited[:200]
			}
			out[k] = limited
		default:
			out[k] = v
		}
	}
	return out
}

func godzillaTruncateString(value string) string {
	if len(value) <= godzillaMaxInline {
		return value
	}
	return value[:godzillaMaxInline] + "\n[结果已截断]"
}

func godzillaTimeoutSeconds(value int) int {
	if value < 1 || value > 120 {
		return 30
	}
	return value
}

func godzillaPortString(port int) string {
	return strconv.Itoa(port)
}
