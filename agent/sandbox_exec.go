package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	actool "github.com/Autumn-27/norma/tool"
	"github.com/wpsec/ARTEX-local/sandbox"
)

// TaskExec is the execution backend of one task. The panel implements it with
// the sandbox runner client (server/sandbox_client.go); tests use fakes.
//
// The interface is passed explicitly into AugmentTools: a nil TaskExec means
// "no task sandbox" and AugmentTools returns the tool list untouched (standalone
// conversations, non-task paths). There is no implicit context lookup and no
// silent local fallback: a task path that forgets to pass its TaskExec fails to
// compile, and a failing TaskExec.Run surfaces as an ordinary tool error.
type TaskExec interface {
	// TaskID is the task this executor belongs to.
	TaskID() string
	// Run executes argv once inside the task's sandbox.
	Run(ctx context.Context, req sandbox.ExecRequest) (sandbox.ExecResponse, error)
}

// TaskExecBindable is implemented by tools (custom command/script tools) that
// can be re-bound to a task sandbox. BindTaskExec returns a tool with the same
// name, description and schema whose Call executes in the task sandbox.
type TaskExecBindable interface {
	actool.CoreTool
	BindTaskExec(texec TaskExec) actool.CoreTool
}

// taskExecCtxKey carries the bound TaskExec from a wrapped tool down to its
// implementation helpers (Bash, interactive shell). It is an implementation
// detail of the wrappers in this file: only tools that AugmentTools wrapped
// with a non-nil TaskExec ever see it.
type taskExecCtxKey struct{}

func withTaskExec(ctx context.Context, texec TaskExec) context.Context {
	return context.WithValue(ctx, taskExecCtxKey{}, texec)
}

func taskExecFrom(ctx context.Context) TaskExec {
	if ctx == nil {
		return nil
	}
	t, _ := ctx.Value(taskExecCtxKey{}).(TaskExec)
	return t
}

// ExecInSandbox runs argv through the TaskExec bound to ctx. Used by the
// interactive-shell implementation; Bash and custom tools call texec.Run
// directly.
func ExecInSandbox(ctx context.Context, argv []string, workDir string, timeoutMS int, env []string) (sandbox.ExecResponse, error) {
	if err := ctx.Err(); err != nil {
		return sandbox.ExecResponse{}, err
	}
	texec := taskExecFrom(ctx)
	if texec == nil {
		return sandbox.ExecResponse{}, errors.New("missing task sandbox execution context")
	}
	return texec.Run(ctx, sandbox.ExecRequest{
		Argv:      argv,
		Workdir:   workDir,
		TimeoutMS: timeoutMS,
		Env:       sandbox.FilterPanelEnv(env),
	})
}

// bindTaskTools returns tools with task execution tools routed to texec.
// texec == nil returns tools unchanged (same slice, no copy, no filtering).
func bindTaskTools(tools []actool.CoreTool, texec TaskExec) []actool.CoreTool {
	if texec == nil {
		return tools
	}
	out := make([]actool.CoreTool, len(tools))
	copy(out, tools)
	shells := sandboxShellToolMap()
	pol := newTaskPathPolicy(texec)
	for i, t := range out {
		switch {
		case t.Name() == "Bash":
			out[i] = &taskBashTool{CoreTool: t, texec: texec}
		case isSandboxShellName(t.Name()):
			if st, ok := shells[t.Name()]; ok {
				out[i] = &boundTaskTool{CoreTool: st, texec: texec}
			}
		case isTaskFileTool(t.Name()):
			out[i] = &taskFileTool{
				CoreTool:   t,
				pol:        pol,
				pathField:  taskFileToolPathField(t.Name()),
				write:      taskFileToolWrites(t.Name()),
				defaultCWD: taskFileToolMayOmitPath(t.Name()),
			}
		default:
			if b, ok := t.(TaskExecBindable); ok {
				out[i] = b.BindTaskExec(texec)
			}
		}
	}
	return out
}

func isTaskFileTool(name string) bool {
	switch name {
	case "Read", "Write", "Edit", "MultiEdit", "LS", "Glob", "Grep":
		return true
	}
	return false
}

func taskFileToolPathField(name string) string {
	switch name {
	case "Read", "Write", "Edit", "MultiEdit":
		return "file_path"
	}
	return "path"
}

func taskFileToolWrites(name string) bool {
	switch name {
	case "Write", "Edit", "MultiEdit":
		return true
	}
	return false
}

func taskFileToolMayOmitPath(name string) bool {
	switch name {
	case "LS", "Glob", "Grep":
		return true
	}
	return false
}

func isSandboxShellName(name string) bool {
	switch name {
	case "shell_open", "shell_send", "shell_read", "shell_close", "shell_list":
		return true
	}
	return false
}

// boundTaskTool binds a tool whose implementation reads its executor from ctx
// (sandbox_shell.go) to one TaskExec.
type boundTaskTool struct {
	actool.CoreTool
	texec TaskExec
}

func (b *boundTaskTool) Call(ctx context.Context, in json.RawMessage, tc *actool.ToolContext) (actool.Result, error) {
	return b.CoreTool.Call(withTaskExec(ctx, b.texec), in, tc)
}

// taskBashTool routes the Bash tool to the task's sandbox. It mirrors the
// output/error formatting of norma's synchronous Bash (combined output, timeout
// and exit-code notes) so the model sees the same shape as before.
type taskBashTool struct {
	actool.CoreTool
	texec TaskExec
}

func (t *taskBashTool) Call(ctx context.Context, input json.RawMessage, tc *actool.ToolContext) (actool.Result, error) {
	var in struct {
		Command         string `json:"command"`
		TimeoutMS       int    `json:"timeout_ms"`
		RunInBackground bool   `json:"run_in_background"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return actool.Errorf(fmt.Sprintf("Error: invalid Bash arguments: %v", err)), nil
	}
	if strings.TrimSpace(in.Command) == "" {
		return actool.Errorf("Error: command is required"), nil
	}
	if in.RunInBackground {
		return actool.Errorf("Error: run_in_background is not supported for task sandbox execution; run the command in the foreground or open an interactive session with shell_open"), nil
	}
	timeout := 120 * time.Second
	if in.TimeoutMS > 0 {
		timeout = time.Duration(in.TimeoutMS) * time.Millisecond
		if timeout > 600*time.Second {
			timeout = 600 * time.Second
		}
	}
	workDir := ""
	var env []string
	if tc != nil {
		workDir = tc.WorkingDir
		env = tc.Env
	}
	resp, err := t.texec.Run(ctx, sandbox.ExecRequest{
		Argv:      []string{"bash", "-c", in.Command},
		Workdir:   workDir,
		TimeoutMS: int(timeout / time.Millisecond),
		Env:       sandbox.FilterPanelEnv(env),
	})
	if err != nil {
		return actool.Errorf(fmt.Sprintf("Error: sandbox execution failed: %v", err)), nil
	}
	var b strings.Builder
	if resp.Stdout != "" {
		b.WriteString(resp.Stdout)
	}
	if resp.Stderr != "" {
		if b.Len() > 0 && !strings.HasSuffix(b.String(), "\n") {
			b.WriteByte('\n')
		}
		b.WriteString(resp.Stderr)
	}
	out := actool.Capture(tc, b.String())
	if resp.Truncated {
		out += "\n[output truncated]"
	}
	if resp.TimedOut {
		return actool.Errorf(out + fmt.Sprintf("\n\n[command timed out after %s]", timeout)), nil
	}
	if resp.ExitCode != 0 {
		if out == "" {
			out = "(no output)"
		}
		return actool.Errorf(fmt.Sprintf("%s\n\n[exit code %d]", out, resp.ExitCode)), nil
	}
	if strings.TrimSpace(out) == "" {
		out = "(command produced no output)"
	}
	return actool.Text(out), nil
}

// RunBashInTask runs a rendered shell command in the task sandbox on behalf of
// a custom command tool, with the same result formatting as taskBashTool.
func RunBashInTask(ctx context.Context, texec TaskExec, command string, timeout time.Duration, tc *actool.ToolContext) (actool.Result, error) {
	if texec == nil {
		return actool.Errorf("Error: missing task sandbox execution context"), nil
	}
	if strings.TrimSpace(command) == "" {
		return actool.Errorf("command 为空"), nil
	}
	workDir := ""
	var env []string
	if tc != nil {
		workDir = tc.WorkingDir
		env = tc.Env
	}
	timeoutMS := int(timeout / time.Millisecond)
	resp, err := texec.Run(ctx, sandbox.ExecRequest{
		Argv:      []string{"bash", "-c", command},
		Workdir:   workDir,
		TimeoutMS: timeoutMS,
		Env:       sandbox.FilterPanelEnv(env),
	})
	if err != nil {
		return actool.Errorf(fmt.Sprintf("Error: sandbox execution failed: %v", err)), nil
	}
	var b strings.Builder
	if resp.Stdout != "" {
		b.WriteString(resp.Stdout)
	}
	if resp.Stderr != "" {
		if b.Len() > 0 && !strings.HasSuffix(b.String(), "\n") {
			b.WriteByte('\n')
		}
		b.WriteString(resp.Stderr)
	}
	out := actool.Capture(tc, b.String())
	if resp.TimedOut {
		return actool.Errorf(out + fmt.Sprintf("\n\n[command timed out after %s]", timeout)), nil
	}
	if resp.ExitCode != 0 {
		if out == "" {
			out = "(no output)"
		}
		return actool.Errorf(fmt.Sprintf("%s\n\n[exit code %d]", out, resp.ExitCode)), nil
	}
	if strings.TrimSpace(out) == "" {
		out = "(command produced no output)"
	}
	return actool.Text(out), nil
}

// RunScriptInTask runs a custom script tool's Python code inside the task
// sandbox: code via ARTEX_TOOL_CODE (base64), params JSON on stdin, scalar
// params mirrored to TOOL_<NAME>. It mirrors execPython's contract without
// executing anything in the panel process.
func RunScriptInTask(ctx context.Context, texec TaskExec, interp, key, code string, params map[string]any, timeout time.Duration, tc *actool.ToolContext) (actool.Result, error) {
	if texec == nil {
		return actool.Errorf("Error: missing task sandbox execution context"), nil
	}
	if strings.TrimSpace(code) == "" {
		return actool.Errorf("script code 为空"), nil
	}
	if strings.TrimSpace(interp) == "" {
		return actool.Errorf("未配置且未检测到 python 解释器(在系统配置里设置)"), nil
	}
	workDir := ""
	var env []string
	if tc != nil {
		workDir = tc.WorkingDir
		env = tc.Env
	}
	envMap := sandbox.FilterPanelEnv(env)
	pj, _ := json.Marshal(params)
	// The runner does not accept stdin, so the params JSON travels in an env
	// var; the wrapper script writes the code to a temp file under /tmp and
	// execs the interpreter with the JSON on stdin, matching execPython.
	envMap["ARTEX_TOOL_PARAMS"] = string(pj)
	envMap["ARTEX_TOOL_CODE"] = code
	for k, v := range params {
		if sv, ok := scalarStr(v); ok {
			envMap["TOOL_"+strings.ToUpper(k)] = sv
		}
	}
	script := `set -e
f=$(mktemp /tmp/artex-tool-XXXXXX.py)
trap 'rm -f "$f"' EXIT
printf '%s' "$ARTEX_TOOL_CODE" > "$f"
printf '%s' "$ARTEX_TOOL_PARAMS" | ` + interp + ` -P "$f"
`
	resp, err := texec.Run(ctx, sandbox.ExecRequest{
		Argv:      []string{"bash", "-c", script},
		Workdir:   workDir,
		TimeoutMS: int(timeout / time.Millisecond),
		Env:       envMap,
	})
	if err != nil {
		return actool.Errorf(fmt.Sprintf("Error: sandbox execution failed: %v", err)), nil
	}
	body := resp.Stdout + resp.Stderr
	if resp.TimedOut {
		body += "\n... [超时终止] ..."
	} else if resp.ExitCode != 0 {
		body += "\n[exit: exit status " + fmt.Sprintf("%d", resp.ExitCode) + "]"
	}
	return actool.Text(actool.Capture(tc, body)), nil
}

func scalarStr(v any) (string, bool) {
	switch x := v.(type) {
	case string:
		return x, true
	case bool:
		return fmt.Sprintf("%t", x), true
	case float64:
		if x == float64(int64(x)) {
			return fmt.Sprintf("%d", int64(x)), true
		}
		return fmt.Sprintf("%g", x), true
	case nil:
		return "", true
	default:
		return "", false
	}
}
