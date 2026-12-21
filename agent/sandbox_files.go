package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	actool "github.com/Autumn-27/norma/tool"
)

// Task sandbox file-tool path policy (§10 A1–A7).
//
// The file tools (Read/Write/Edit/MultiEdit/LS/Glob/Grep) stay in the panel
// process so the model keeps the same file context as before. In a task
// context (texec != nil) they are wrapped with this policy; standalone
// conversations (texec == nil) never reach this file and stay untouched.
//
// Rules:
//   A1 read:  /app/data/tasks/<current task>/**, /app/data/** (rest, read-only),
//             /app/skills/** read-only
//   A2 write: only /app/data/tasks/<current task>/**
//   A3 deny (read and write): /app/keys/**, /proc/**, /sys/**, /app/config.json,
//             /app/artex, /app/start.sh, /app/data/traffic/_ca/**,
//             /app/data/traffic/_index/**, /etc/**, /root/**, /var/run/**,
//             /dev/**
//   A4 filepath.Clean → per-component symlink resolution (writes reject a
//      symlink target before touching it) → separator-boundary prefix checks
//   A5 rejection text: Error: path <p> is outside the task sandbox policy

const filePolicyDeniedMsg = "Error: path %s is outside the task sandbox policy"

// taskDirProvider is implemented by a TaskExec that knows the task directory on
// the panel filesystem (the production runner client does). Without it the
// policy falls back to the stock panel path /app/data/tasks/<taskID>.
type taskDirProvider interface {
	TaskDir() string
}

// taskPathPolicy is the resolved path policy for one task.
//
// Both the raw roots and their symlink-resolved forms are kept: on some hosts
// (e.g. macOS /var -> /private/var) the task directory itself is reached
// through a symlink, so a path under the task directory resolves to a
// different prefix than the raw root. A path is accepted only if both its raw
// form and its resolved form stay inside the allowed tree.
type taskPathPolicy struct {
	taskDir        string
	dataRoot       string
	skillsRoot     string
	realTaskDir    string
	realDataRoot   string
	realSkillsRoot string
}

func newTaskPathPolicy(texec TaskExec) taskPathPolicy {
	taskDir := ""
	if p, ok := texec.(taskDirProvider); ok {
		taskDir = p.TaskDir()
	}
	if taskDir == "" {
		taskDir = filepath.Join("/app/data/tasks", texec.TaskID())
	}
	taskDir = filepath.Clean(taskDir)
	dataRoot := filepath.Dir(filepath.Dir(taskDir))
	if dataRoot == "." || dataRoot == "/" || dataRoot == taskDir {
		dataRoot = "/app/data"
	}
	pol := taskPathPolicy{
		taskDir:    taskDir,
		dataRoot:   dataRoot,
		skillsRoot: "/app/skills",
	}
	pol.realTaskDir = resolveExistingPrefix(taskDir)
	pol.realDataRoot = resolveExistingPrefix(dataRoot)
	pol.realSkillsRoot = resolveExistingPrefix(pol.skillsRoot)
	return pol
}

// within reports whether p is root or lies under root, on a path-separator
// boundary (so /app/keys2 is not treated as /app/keys).
func within(p, root string) bool {
	if p == root {
		return true
	}
	if !strings.HasSuffix(root, string(filepath.Separator)) {
		root += string(filepath.Separator)
	}
	return strings.HasPrefix(p, root)
}

// denied lists the paths that are never readable or writable from a task.
func (pol taskPathPolicy) denied(p string) bool {
	roots := []string{
		"/app/keys",
		"/proc",
		"/sys",
		"/etc",
		"/root",
		"/var/run",
		"/dev",
		"/app/config.json",
		"/app/artex",
		"/app/start.sh",
		"/app/data/traffic/_ca",
		"/app/data/traffic/_index",
		filepath.Join(pol.dataRoot, "traffic", "_ca"),
		filepath.Join(pol.dataRoot, "traffic", "_index"),
	}
	for _, r := range roots {
		r = filepath.Clean(r)
		if within(p, r) {
			return true
		}
		if rr := resolveExistingPrefix(r); rr != r && within(p, rr) {
			return true
		}
	}
	return false
}

func (pol taskPathPolicy) allowed(p string, write bool) bool {
	if p == "" || !strings.HasPrefix(p, "/") {
		return false
	}
	if pol.denied(p) {
		return false
	}
	if within(p, pol.taskDir) || within(p, pol.realTaskDir) {
		return true
	}
	if write {
		return false
	}
	return within(p, pol.dataRoot) || within(p, pol.realDataRoot) ||
		within(p, pol.skillsRoot) || within(p, pol.realSkillsRoot)
}

// resolveExistingPrefix resolves symlinks of the longest existing prefix of p
// and re-appends the non-existing remainder, so a symlinked directory cannot
// hide an escape (A4).
func resolveExistingPrefix(p string) string {
	cur := p
	var tail []string
	for {
		if resolved, err := filepath.EvalSymlinks(cur); err == nil {
			for i := len(tail) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, tail[i])
			}
			return resolved
		}
		parent := filepath.Dir(cur)
		if parent == cur || parent == "." || parent == "/" {
			return p
		}
		tail = append(tail, filepath.Base(cur))
		cur = parent
	}
}

// hasSymlinkComponent reports whether any existing component of p at or below
// base is a symbolic link. Writes refuse symlinks (A4).
func hasSymlinkComponent(base, p string) bool {
	if !within(p, base) {
		return true
	}
	rel, err := filepath.Rel(base, p)
	if err != nil || rel == "." {
		return false
	}
	cur := base
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		if part == "" || part == "." {
			continue
		}
		cur = filepath.Join(cur, part)
		info, err := os.Lstat(cur)
		if err != nil {
			return false
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return true
		}
	}
	return false
}

// resolvePath mirrors norma's file-tool resolution: relative paths join the
// tool working directory (defaulting to the task directory).
func (pol taskPathPolicy) resolvePath(raw string, tc *actool.ToolContext) string {
	p := strings.TrimSpace(raw)
	if p == "" {
		return ""
	}
	if !filepath.IsAbs(p) {
		base := ""
		if tc != nil {
			base = strings.TrimSpace(tc.WorkingDir)
		}
		if base == "" {
			base = pol.taskDir
		}
		p = filepath.Join(base, p)
	}
	return filepath.Clean(p)
}

// permit checks one path for a read (write=false) or write (write=true).
// It returns the display path and whether the access is allowed.
func (pol taskPathPolicy) permit(raw string, tc *actool.ToolContext, write bool) (string, bool) {
	abs := pol.resolvePath(raw, tc)
	if abs == "" {
		// Empty path defaults to the working directory (LS/Glob/Grep); the
		// working directory itself must be inside the allowed tree.
		base := ""
		if tc != nil {
			base = strings.TrimSpace(tc.WorkingDir)
		}
		if base == "" {
			base = pol.taskDir
		}
		abs = filepath.Clean(base)
		raw = base
	}
	if !pol.allowed(abs, write) {
		return raw, false
	}
	if write {
		if hasSymlinkComponent(pol.taskDir, abs) {
			return raw, false
		}
		if info, err := os.Lstat(abs); err == nil && info.Mode()&os.ModeSymlink != 0 {
			return raw, false
		}
	}
	if resolved := resolveExistingPrefix(abs); resolved != abs {
		if !pol.allowed(resolved, write) {
			return raw, false
		}
		if write {
			parent := resolveExistingPrefix(filepath.Dir(abs))
			if !within(parent, pol.taskDir) && !within(parent, pol.realTaskDir) {
				return raw, false
			}
		}
	} else if write {
		parent := resolveExistingPrefix(filepath.Dir(abs))
		if !within(parent, pol.taskDir) && !within(parent, pol.realTaskDir) {
			return raw, false
		}
	}
	return raw, true
}

// taskFileTool wraps a file tool with the task sandbox path policy. Name,
// description and schema stay those of the wrapped tool (A6).
type taskFileTool struct {
	actool.CoreTool
	pol        taskPathPolicy
	pathField  string
	write      bool
	defaultCWD bool // tool may omit the path field (LS/Glob/Grep)
}

func (t *taskFileTool) Call(ctx context.Context, in json.RawMessage, tc *actool.ToolContext) (actool.Result, error) {
	var args map[string]json.RawMessage
	if err := json.Unmarshal(in, &args); err == nil {
		var raw string
		if v, ok := args[t.pathField]; ok {
			_ = json.Unmarshal(v, &raw)
		}
		if raw != "" || !t.defaultCWD {
			if shown, ok := t.pol.permit(raw, tc, t.write); !ok {
				return actool.Errorf(fmt.Sprintf(filePolicyDeniedMsg, shown)), nil
			}
		} else {
			// No path supplied: the tool uses the working directory.
			if shown, ok := t.pol.permit("", tc, t.write); !ok {
				return actool.Errorf(fmt.Sprintf(filePolicyDeniedMsg, shown)), nil
			}
		}
	}
	return t.CoreTool.Call(ctx, in, tc)
}
