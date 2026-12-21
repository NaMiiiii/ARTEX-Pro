package agent

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/Autumn-27/norma/permission"
	actool "github.com/Autumn-27/norma/tool"
	"github.com/wpsec/ARTEX-local/sandbox"
)

type fakeTaskExec struct {
	taskID string
	reqs   []sandbox.ExecRequest
	resp   sandbox.ExecResponse
	err    error
}

func (f *fakeTaskExec) TaskID() string { return f.taskID }

func (f *fakeTaskExec) Run(ctx context.Context, req sandbox.ExecRequest) (sandbox.ExecResponse, error) {
	f.reqs = append(f.reqs, req)
	return f.resp, f.err
}

func stubTool(name string) actool.CoreTool {
	return actool.Build(actool.Spec{
		Name: name,
		Permissions: func(context.Context, json.RawMessage, permission.Context) permission.Decision {
			return permission.Allowed()
		},
		Run: func(context.Context, json.RawMessage, *actool.ToolContext) (actool.Result, error) {
			return actool.Text("local:" + name), nil
		},
	})
}

func findTool(tools []actool.CoreTool, name string) actool.CoreTool {
	for _, t := range tools {
		if t.Name() == name {
			return t
		}
	}
	return nil
}

// nil TaskExec must leave the tool list completely untouched (standalone chat,
// sandbox disabled): same slice, no wrapper, no filtering.
func TestBindTaskToolsNilTexecUnchanged(t *testing.T) {
	base := []actool.CoreTool{stubTool("Bash"), stubTool("shell_open"), stubTool("Read")}
	out := bindTaskTools(base, nil)
	if len(out) != len(base) {
		t.Fatalf("len=%d want %d", len(out), len(base))
	}
	for i := range base {
		if out[i] != base[i] {
			t.Fatalf("tool %d changed with nil texec", i)
		}
	}
}

func TestAugmentToolsNilTexecDoesNotWrapBash(t *testing.T) {
	oldAug, oldResolve := ToolAugment, ToolResolve
	ToolAugment, ToolResolve = nil, nil
	defer func() { ToolAugment, ToolResolve = oldAug, oldResolve }()

	out, _, cleanup := AugmentTools(context.Background(), "standalone", []actool.CoreTool{stubTool("Bash")}, nil)
	defer cleanup()
	bash := findTool(out, "Bash")
	if bash == nil {
		t.Fatal("Bash missing")
	}
	if _, wrapped := bash.(*taskBashTool); wrapped {
		t.Fatal("Bash must not be wrapped when texec is nil")
	}
	res, err := bash.Call(context.Background(), json.RawMessage(`{"command":"x"}`), nil)
	if err != nil || res.IsError || !strings.Contains(res.Flatten(), "local:Bash") {
		t.Fatalf("nil texec must keep local execution: %+v %v", res, err)
	}
}

func TestTaskBashRoutesToTexec(t *testing.T) {
	f := &fakeTaskExec{taskID: "42", resp: sandbox.ExecResponse{ExitCode: 0, Stdout: "hello\n"}}
	out := bindTaskTools([]actool.CoreTool{stubTool("Bash")}, f)
	bash := findTool(out, "Bash")
	if _, ok := bash.(*taskBashTool); !ok {
		t.Fatalf("Bash not wrapped: %T", bash)
	}
	tc := &actool.ToolContext{WorkingDir: "/app/data/tasks/42/i1", Env: []string{"FOO=bar", "ARTEX_PG_DSN=secret"}}
	res, err := bash.Call(context.Background(), json.RawMessage(`{"command":"echo hello","timeout_ms":5000}`), tc)
	if err != nil || res.IsError {
		t.Fatalf("unexpected result: %+v err=%v", res, err)
	}
	if !strings.Contains(res.Flatten(), "hello") {
		t.Fatalf("output=%q", res.Flatten())
	}
	if len(f.reqs) != 1 {
		t.Fatalf("requests=%d want 1", len(f.reqs))
	}
	req := f.reqs[0]
	if strings.Join(req.Argv, " ") != "bash -c echo hello" {
		t.Fatalf("argv=%v", req.Argv)
	}
	if req.Workdir != "/app/data/tasks/42/i1" {
		t.Fatalf("workdir=%q", req.Workdir)
	}
	if req.TimeoutMS != 5000 {
		t.Fatalf("timeout=%d", req.TimeoutMS)
	}
	if req.Env["FOO"] != "bar" {
		t.Fatalf("env FOO missing: %v", req.Env)
	}
	if _, leaked := req.Env["ARTEX_PG_DSN"]; leaked {
		t.Fatalf("secret env leaked to sandbox request: %v", req.Env)
	}
}

func TestTaskBashFormatsExitCodeAndTimeout(t *testing.T) {
	f := &fakeTaskExec{taskID: "7", resp: sandbox.ExecResponse{ExitCode: 3, Stderr: "boom"}}
	bash := findTool(bindTaskTools([]actool.CoreTool{stubTool("Bash")}, f), "Bash")
	res, err := bash.Call(context.Background(), json.RawMessage(`{"command":"false"}`), nil)
	if err != nil || !res.IsError {
		t.Fatalf("expected tool error result: %+v %v", res, err)
	}
	if !strings.Contains(res.Flatten(), "boom") || !strings.Contains(res.Flatten(), "[exit code 3]") {
		t.Fatalf("unexpected format: %q", res.Flatten())
	}

	f2 := &fakeTaskExec{taskID: "7", resp: sandbox.ExecResponse{ExitCode: -1, TimedOut: true}}
	bash2 := findTool(bindTaskTools([]actool.CoreTool{stubTool("Bash")}, f2), "Bash")
	res2, err := bash2.Call(context.Background(), json.RawMessage(`{"command":"sleep 9","timeout_ms":1000}`), nil)
	if err != nil || !res2.IsError || !strings.Contains(res2.Flatten(), "timed out") {
		t.Fatalf("unexpected timeout format: %q %v", res2.Flatten(), err)
	}
}

func TestTaskBashRunnerFailureIsToolError(t *testing.T) {
	f := &fakeTaskExec{taskID: "7", err: errors.New("runner down")}
	bash := findTool(bindTaskTools([]actool.CoreTool{stubTool("Bash")}, f), "Bash")
	res, err := bash.Call(context.Background(), json.RawMessage(`{"command":"id"}`), nil)
	if err != nil {
		t.Fatalf("runner failure must be a tool result, not a Go error: %v", err)
	}
	if !res.IsError || !strings.Contains(res.Flatten(), "runner down") {
		t.Fatalf("unexpected: %+v", res)
	}
}

func TestTaskBashRejectsBackground(t *testing.T) {
	f := &fakeTaskExec{taskID: "7"}
	bash := findTool(bindTaskTools([]actool.CoreTool{stubTool("Bash")}, f), "Bash")
	res, err := bash.Call(context.Background(), json.RawMessage(`{"command":"id","run_in_background":true}`), nil)
	if err != nil || !res.IsError || len(f.reqs) != 0 {
		t.Fatalf("background must be rejected without calling texec: %+v %v reqs=%d", res, err, len(f.reqs))
	}
}

// shell_* tools are swapped for the worker-backed implementation and bound to
// the task's TaskExec.
func TestBindTaskToolsSwapsShellTools(t *testing.T) {
	f := &fakeTaskExec{taskID: "42", resp: sandbox.ExecResponse{ExitCode: 0, Stdout: ""}}
	tools := []actool.CoreTool{stubTool("shell_list"), stubTool("Read")}
	out := bindTaskTools(tools, f)
	sl := findTool(out, "shell_list")
	if _, ok := sl.(*boundTaskTool); !ok {
		t.Fatalf("shell_list not bound: %T", sl)
	}
	_, _ = sl.Call(context.Background(), json.RawMessage(`{}`), nil)
	if len(f.reqs) == 0 {
		t.Fatal("shell_list did not reach the task exec")
	}
	if f.reqs[0].Argv[0] != "tmux" {
		t.Fatalf("shell_list argv=%v", f.reqs[0].Argv)
	}
	if read := findTool(out, "Read"); read == nil {
		t.Fatal("Read must be kept")
	}
}

type bindableStub struct {
	actool.CoreTool
	bound bool
}

func (b *bindableStub) BindTaskExec(texec TaskExec) actool.CoreTool {
	c := *b
	c.bound = true
	return &c
}

func TestBindTaskToolsBindsCustomTools(t *testing.T) {
	f := &fakeTaskExec{taskID: "42"}
	orig := &bindableStub{CoreTool: stubTool("my_cmd")}
	out := bindTaskTools([]actool.CoreTool{orig}, f)
	got, ok := findTool(out, "my_cmd").(*bindableStub)
	if !ok || !got.bound {
		t.Fatalf("custom tool not rebound: %#v", findTool(out, "my_cmd"))
	}
	if orig.bound {
		t.Fatal("original tool must not be mutated")
	}
}
