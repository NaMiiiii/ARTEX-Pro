package server

import (
	"context"
	"encoding/json"
	"strings"

	actool "github.com/Autumn-27/norma/tool"
	"github.com/wpsec/ARTEX-local/agent"
)

// sandboxBindableTool wraps a user-defined custom tool so AugmentTools can
// re-bind it to a task's TaskExec. BindTaskExec is only called for tasks with
// a sandbox enabled; with a nil TaskExec the tool is used unchanged (original
// behavior, execution in the panel process).
type sandboxBindableTool struct {
	actool.CoreTool
	s       *Server
	kind    string
	key     string
	execRaw json.RawMessage
}

// BindTaskExec implements agent.TaskExecBindable. Only command and script tools
// move into the task sandbox; http tools keep their original implementation.
func (t *sandboxBindableTool) BindTaskExec(texec agent.TaskExec) actool.CoreTool {
	if t.kind != "command" && t.kind != "script" {
		return t
	}
	return &sandboxCustomTool{CoreTool: t.CoreTool, s: t.s, kind: t.kind, key: t.key, execRaw: t.execRaw, texec: texec}
}

// sandboxCustomTool runs a custom command/script tool inside the task sandbox.
type sandboxCustomTool struct {
	actool.CoreTool
	s       *Server
	kind    string
	key     string
	execRaw json.RawMessage
	texec   agent.TaskExec
}

func (t *sandboxCustomTool) Call(ctx context.Context, in json.RawMessage, tc *actool.ToolContext) (actool.Result, error) {
	var params map[string]any
	if len(in) > 0 {
		_ = json.Unmarshal(in, &params)
	}
	if params == nil {
		params = map[string]any{}
	}
	switch t.kind {
	case "command":
		var spec commandExec
		_ = json.Unmarshal(t.execRaw, &spec)
		if strings.TrimSpace(spec.Command) == "" {
			return actool.Errorf("command 为空"), nil
		}
		cmd := renderTemplate(spec.Command, params, shellQuote)
		return agent.RunBashInTask(ctx, t.texec, cmd, timeoutOr(spec.TimeoutMs, 120000), tc)
	case "script":
		var spec scriptExec
		_ = json.Unmarshal(t.execRaw, &spec)
		if strings.TrimSpace(spec.Code) == "" {
			return actool.Errorf("script code 为空"), nil
		}
		interp := t.s.pythonInterpreter()
		if interp == "" {
			return actool.Errorf("未配置且未检测到 python 解释器(在系统配置里设置)"), nil
		}
		return agent.RunScriptInTask(ctx, t.texec, interp, t.key, spec.Code, params, timeoutOr(spec.TimeoutMs, 120000), tc)
	}
	return t.CoreTool.Call(ctx, in, tc)
}
