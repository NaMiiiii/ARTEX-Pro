package server

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/wpsec/ARTEX-local/agent"
	"github.com/wpsec/ARTEX-local/sandbox"
)

// Task sandbox execution (panel side).
//
// ARTEX_SANDBOX=required enables the task sandbox: every task's execution tools
// (Bash, shell_*, custom command/script) are routed through the task's
// TaskExec, which calls artex-runner over HTTP. When ARTEX_SANDBOX is unset or
// "off" the panel keeps its original behavior: no runner client is created and
// task tools run in the panel process exactly as before.
//
// This file adds no startup gate, no schema, no API field and no lifecycle
// change: a runner that is down surfaces as an ordinary tool error.

// taskSandboxExec implements agent.TaskExec for one task.
type taskSandboxExec struct {
	client  *sandbox.Client
	taskID  string
	taskDir string
	srv     *Server
}

// TaskID implements agent.TaskExec.
func (e *taskSandboxExec) TaskID() string { return e.taskID }

// TaskDir returns the task directory on the panel filesystem. It is used by
// the task file-tool path policy (§10) so the policy matches the panel's data
// directory.
func (e *taskSandboxExec) TaskDir() string { return e.taskDir }

// Run implements agent.TaskExec by calling the runner's exec endpoint.
func (e *taskSandboxExec) Run(ctx context.Context, req sandbox.ExecRequest) (sandbox.ExecResponse, error) {
	if e == nil || e.client == nil {
		return sandbox.ExecResponse{}, errors.New("sandbox runner is not configured")
	}
	if len(req.Argv) == 0 {
		return sandbox.ExecResponse{}, errors.New("empty argv")
	}
	if req.TimeoutMS <= 0 {
		req.TimeoutMS = sandbox.DefaultTimeoutMS
	}
	if req.TimeoutMS > sandbox.MaxTimeoutMS {
		req.TimeoutMS = sandbox.MaxTimeoutMS
	}
	// Task egress policy and traffic capture (C1, D4, M5): scope whitelist for
	// red-team tasks, enabled intercept block rules, and the recording proxy
	// CA + capture token while capture is on.
	if e.srv != nil {
		if err := e.srv.applySandboxNetPolicy(ctx, e.taskID, &req); err != nil {
			return sandbox.ExecResponse{}, fmt.Errorf("sandbox network policy: %w", err)
		}
	}
	// D3: the worker mounts the task directory at its original absolute path,
	// so the panel's working directory needs no translation. Empty defaults to
	// the task directory (the runner enforces it stays inside the task).
	if strings.TrimSpace(req.Workdir) == "" {
		req.Workdir = e.taskDir
	}
	resp, err := e.client.Exec(ctx, e.taskID, req)
	if err != nil {
		return sandbox.ExecResponse{}, fmt.Errorf("sandbox runner: %w", err)
	}
	return resp, nil
}

// initSandbox reads the sandbox configuration from the environment once at
// startup. Unset ARTEX_SANDBOX keeps the original (no sandbox) behavior; an
// invalid configuration only disables the sandbox with a log line, never fails
// startup.
func (s *Server) initSandbox() {
	if strings.TrimSpace(os.Getenv(sandbox.EnvSandboxMode)) == "" {
		return
	}
	cfg, err := sandbox.PanelConfigFromEnv()
	if err != nil {
		log.Printf("[sandbox] 配置无效，任务沙箱未启用（按原行为执行）: %v", err)
		return
	}
	if cfg.Mode != sandbox.ModeRequired {
		log.Printf("[sandbox] ARTEX_SANDBOX=off，任务沙箱未启用（按原行为执行）")
		return
	}
	if cfg.RunnerToken == "" {
		log.Printf("[sandbox] ARTEX_SANDBOX=required 但 ARTEX_RUNNER_TOKEN 为空，任务沙箱未启用（按原行为执行）")
		return
	}
	s.sandboxClient = sandbox.NewClient(cfg.RunnerURL, cfg.RunnerToken)
	log.Printf("[sandbox] 任务沙箱已启用: runner=%s", cfg.RunnerURL)
	// M6: best-effort startup reconciliation of orphan sandboxes (workers whose
	// task row no longer exists). Runs in the background; never blocks startup.
	go s.reconcileSandboxOrphans()
}

// taskExecFor returns the TaskExec for one task, or nil when the sandbox is
// disabled (nil keeps AugmentTools on the original tool list).
func (s *Server) taskExecFor(taskID string) agent.TaskExec {
	if s == nil || s.sandboxClient == nil || strings.TrimSpace(taskID) == "" {
		return nil
	}
	return &taskSandboxExec{client: s.sandboxClient, taskID: taskID, taskDir: filepath.Join(s.m.dir, "tasks", taskID), srv: s}
}

// destroyTaskSandbox best-effort destroys a task's worker and egress proxy.
// It is called after a task is deleted or archived and never blocks or changes
// the caller's response or error.
func (s *Server) destroyTaskSandbox(taskID string) {
	if s == nil || s.sandboxClient == nil || strings.TrimSpace(taskID) == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if _, err := s.sandboxClient.Delete(ctx, taskID); err != nil && !errors.Is(err, sandbox.ErrNotFound) {
			log.Printf("[sandbox] destroy task %s sandbox failed: %v", taskID, err)
		}
	}()
}
