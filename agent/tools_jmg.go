package agent

// Jmg 生成能力以进程内工具暴露给 ARTEX agent。依赖方向：
// agent 包定义 JmgBridge 接口，server 包实现并经 SetJmgBridge 注入；
// agent 不反向 import server（与 ToolResolve / killWork 回调模式一致）。

import (
	"context"
	"encoding/json"
	"fmt"

	actool "github.com/Autumn-27/norma/tool"
)

const jmgMaxInlinePayload = 64 * 1024

// JmgGenerateInput 是 agent 工具到 Bridge 的生成入参（不含 taskId，由 Bridge 从上下文绑定）。
type JmgGenerateInput struct {
	ToolType           string `json:"tool_type"`
	ServerType         string `json:"server_type"`
	ShellType          string `json:"shell_type"`
	OutputFormat       string `json:"output_format"`
	Pass               string `json:"pass,omitempty"`
	Key                string `json:"key,omitempty"`
	HeaderName         string `json:"header_name,omitempty"`
	HeaderValue        string `json:"header_value,omitempty"`
	URLPattern         string `json:"url_pattern,omitempty"`
	GadgetType         string `json:"gadget_type,omitempty"`
	ExprEncoder        string `json:"expr_encoder,omitempty"`
	EnableBypassJDKMod bool   `json:"enable_bypass_jdk_module,omitempty"`
	CustomClassBase64  string `json:"custom_class_base64,omitempty"`
}

// JmgGenerateOutput 是 Bridge 返回给工具的结构化结果。
type JmgGenerateOutput struct {
	Format         string         `json:"format"`
	Text           string         `json:"text,omitempty"`
	ConnectionInfo map[string]any `json:"connection_info"`
	Debug          map[string]any `json:"debug,omitempty"`
	ArtifactPath   string         `json:"artifact_path,omitempty"`
	DownloadURL    string         `json:"download_url,omitempty"`
}

// JmgBridge 由 server 包实现，复用 HTTP API 同款校验/落盘/审计。
type JmgBridge interface {
	Generate(ctx context.Context, taskID int64, in JmgGenerateInput) (*JmgGenerateOutput, error)
}

var jmgBridge JmgBridge

// SetJmgBridge 在 server 初始化时注入实现。
func SetJmgBridge(b JmgBridge) { jmgBridge = b }

type jmgGenerateToolInput struct {
	JmgGenerateInput
	AssetIDs []int64 `json:"asset_ids,omitempty"`
}

func (t *ToolSet) jmgGenerate() actool.CoreTool {
	return writeTool("jmg_generate",
		"为当前已授权任务生成 Java 内存马载荷（仅生成，不连接目标、不投递）。仅能在任务上下文中调用，产物自动写入该任务工作区并记账。工具类型/中间件/组件/输出格式必须合法组合，非法组合会被拒绝。仅限当前已授权任务，不得用于授权范围外的目标。",
		obj(map[string]any{
			"tool_type":                str("工具类型：Godzilla/Behinder/AntSword/Suo5/NeoreGeorg/Custom"),
			"server_type":              str("中间件/框架：Tomcat/SpringMVC/SpringWebFlux/Jetty/Resin/WebLogic/WebSphere/Undertow/GlassFish/JBoss/Tongweb/Apusic/BES/InforSuite"),
			"shell_type":               str("组件类型：Listener/Filter/JakartaListener/JakartaFilter/Valve/Interceptor/WFHandlerMethod"),
			"output_format":            str("输出格式：CLASS/BCEL/JSP/JAR/JAR_AGENT/JS/BASE64/BIGINTEGER"),
			"pass":                     str("连接密码（可选，留空随机生成）"),
			"key":                      str("连接密钥（可选，留空随机生成）"),
			"header_name":              str("触发请求头名（可选）"),
			"header_value":             str("触发请求头值（可选）"),
			"url_pattern":              str("Filter/WFHandlerMethod 的 URL 匹配（可选，默认 /*）"),
			"gadget_type":              str("漏洞封装：JDK_AbstractTranslet/XALAN_AbstractTranslet/FastjsonGroovy/SnakeYaml/NONE"),
			"expr_encoder":             str("表达式封装：EL/SpEL/OGNL/FreeMarker/Velocity/ScriptEngineManager(JS)，启用后代替输出格式"),
			"enable_bypass_jdk_module": map[string]any{"type": "boolean", "description": "是否注入绕过高版本 JDK Module 访问限制（可选）"},
			"custom_class_base64":      str("Custom 模式的 class 文件 Base64（仅 Custom 需要）"),
			"asset_ids":                map[string]any{"type": "array", "items": map[string]any{"type": "integer"}, "description": "可选：目标资产 ID 列表，必须属于当前任务授权范围"},
		}, "tool_type", "server_type", "shell_type", "output_format"),
		func(ctx context.Context, in json.RawMessage) (actool.Result, error) {
			var input jmgGenerateToolInput
			if err := json.Unmarshal(in, &input); err != nil {
				return actool.Errorf("jmg_generate 参数无效：" + err.Error()), nil
			}
			if t.taskID <= 0 {
				return actool.Errorf("jmg_generate 需要在任务上下文中执行"), nil
			}
			if jmgBridge == nil {
				return actool.Errorf("jmg_generate 当前不可用（生成服务未装配）"), nil
			}
			out, err := jmgBridge.Generate(ctx, t.taskID, input.JmgGenerateInput)
			if err != nil {
				return actool.Errorf(err.Error()), nil
			}
			// 载荷过大时只回产物路径，避免撑爆模型上下文
			if len(out.Text) > jmgMaxInlinePayload {
				out.Text = fmt.Sprintf("<载荷 %d 字节，已写入产物，请用 Read 工具读取路径获取全文>", len(out.Text))
			}
			return jsonResult(out)
		})
}
