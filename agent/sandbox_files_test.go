package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	actool "github.com/Autumn-27/norma/tool"
)

type dirTaskExec struct {
	fakeTaskExec
	dir string
}

func (d *dirTaskExec) TaskDir() string { return d.dir }

func callTool(t *testing.T, tools []actool.CoreTool, name, input string, tc *actool.ToolContext) actool.Result {
	t.Helper()
	tool := findTool(tools, name)
	if tool == nil {
		t.Fatalf("tool %s not found", name)
	}
	res, err := tool.Call(context.Background(), json.RawMessage(input), tc)
	if err != nil {
		t.Fatalf("%s returned error: %v", name, err)
	}
	return res
}

func filePolicyResultText(r actool.Result) string {
	b, _ := json.Marshal(r)
	return string(b)
}

func setupTaskPolicyTools(t *testing.T) ([]actool.CoreTool, string) {
	t.Helper()
	root := t.TempDir()
	taskDir := filepath.Join(root, "tasks", "t1")
	if err := os.MkdirAll(taskDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "traffic", "_ca"), 0o755); err != nil {
		t.Fatal(err)
	}
	texec := &dirTaskExec{fakeTaskExec: fakeTaskExec{taskID: "t1"}, dir: taskDir}
	base := []actool.CoreTool{
		stubTool("Read"), stubTool("Write"), stubTool("Edit"), stubTool("MultiEdit"),
		stubTool("LS"), stubTool("Glob"), stubTool("Grep"),
	}
	return bindTaskTools(base, texec), taskDir
}

func TestTaskFilePolicyAllowsTaskDataAndSkills(t *testing.T) {
	tools, taskDir := setupTaskPolicyTools(t)
	tc := &actool.ToolContext{WorkingDir: taskDir}
	for _, p := range []string{
		filepath.Join(taskDir, "a.txt"),
		filepath.Join(filepath.Dir(filepath.Dir(taskDir)), "other", "b.txt"),
		"/app/skills/demo/SKILL.md",
	} {
		res := callTool(t, tools, "Read", `{"file_path":`+mustJSON(p)+`}`, tc)
		if strings.Contains(filePolicyResultText(res), "outside the task sandbox policy") {
			t.Fatalf("Read %s unexpectedly denied: %s", p, filePolicyResultText(res))
		}
	}
	// Relative path resolves against the working directory.
	res := callTool(t, tools, "Read", `{"file_path":"sub/a.txt"}`, tc)
	if strings.Contains(filePolicyResultText(res), "outside the task sandbox policy") {
		t.Fatalf("relative Read denied: %s", filePolicyResultText(res))
	}
}

func TestTaskFilePolicyDeniesSecretsAndSystemPaths(t *testing.T) {
	tools, taskDir := setupTaskPolicyTools(t)
	tc := &actool.ToolContext{WorkingDir: taskDir}
	denied := []string{
		"/proc/self/environ",
		"/app/keys/jwt.key",
		"/app/config.json",
		"/etc/passwd",
		"/root/.ssh/id_rsa",
		"/var/run/docker.sock",
		"/dev/mem",
		"/app/data/traffic/_ca/mitmproxy-ca-cert.pem",
		"/app/data/traffic/_index/x.db",
	}
	for _, p := range denied {
		res := callTool(t, tools, "Read", `{"file_path":`+mustJSON(p)+`}`, tc)
		if !strings.Contains(filePolicyResultText(res), "outside the task sandbox policy") {
			t.Fatalf("Read %s should be denied, got %s", p, filePolicyResultText(res))
		}
	}
}

func TestTaskFilePolicyWriteOnlyCurrentTask(t *testing.T) {
	tools, taskDir := setupTaskPolicyTools(t)
	tc := &actool.ToolContext{WorkingDir: taskDir}
	for _, name := range []string{"Write", "Edit", "MultiEdit"} {
		for _, p := range []string{"/app/start.sh", "/app/artex", "/app/skills/x/SKILL.md", filepath.Join(filepath.Dir(taskDir), "t2", "x")} {
			res := callTool(t, tools, name, `{"file_path":`+mustJSON(p)+`}`, tc)
			if !strings.Contains(filePolicyResultText(res), "outside the task sandbox policy") {
				t.Fatalf("%s %s should be denied, got %s", name, p, filePolicyResultText(res))
			}
		}
		res := callTool(t, tools, name, `{"file_path":`+mustJSON(filepath.Join(taskDir, "ok.txt"))+`}`, tc)
		if strings.Contains(filePolicyResultText(res), "outside the task sandbox policy") {
			t.Fatalf("%s inside task denied: %s", name, filePolicyResultText(res))
		}
	}
}

func TestTaskFilePolicyPrefixBoundary(t *testing.T) {
	tools, taskDir := setupTaskPolicyTools(t)
	tc := &actool.ToolContext{WorkingDir: taskDir}
	// Sibling task whose name shares a prefix must not be writable.
	sibling := taskDir + "2"
	res := callTool(t, tools, "Write", `{"file_path":`+mustJSON(filepath.Join(sibling, "x"))+`}`, tc)
	if !strings.Contains(filePolicyResultText(res), "outside the task sandbox policy") {
		t.Fatalf("write to prefix-sibling task should be denied: %s", filePolicyResultText(res))
	}
}

func TestTaskFilePolicySymlinkEscape(t *testing.T) {
	tools, taskDir := setupTaskPolicyTools(t)
	tc := &actool.ToolContext{WorkingDir: taskDir}
	// Symlink inside the task pointing at a denied path.
	link := filepath.Join(taskDir, "escape")
	if err := os.Symlink("/etc/passwd", link); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}
	res := callTool(t, tools, "Read", `{"file_path":`+mustJSON(link)+`}`, tc)
	if !strings.Contains(filePolicyResultText(res), "outside the task sandbox policy") {
		t.Fatalf("read through symlink should be denied: %s", filePolicyResultText(res))
	}
	res = callTool(t, tools, "Write", `{"file_path":`+mustJSON(link)+`}`, tc)
	if !strings.Contains(filePolicyResultText(res), "outside the task sandbox policy") {
		t.Fatalf("write through symlink should be denied: %s", filePolicyResultText(res))
	}
	// Symlink directory inside the task pointing outside the task.
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(taskDir, "dirlink")); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}
	res = callTool(t, tools, "Write", `{"file_path":`+mustJSON(filepath.Join(taskDir, "dirlink", "new.txt"))+`}`, tc)
	if !strings.Contains(filePolicyResultText(res), "outside the task sandbox policy") {
		t.Fatalf("write through symlink dir should be denied: %s", filePolicyResultText(res))
	}
}

func TestTaskFilePolicySearchDefaults(t *testing.T) {
	tools, taskDir := setupTaskPolicyTools(t)
	tc := &actool.ToolContext{WorkingDir: taskDir}
	for _, name := range []string{"LS", "Glob", "Grep"} {
		res := callTool(t, tools, name, `{"pattern":"*"}`, tc)
		if strings.Contains(filePolicyResultText(res), "outside the task sandbox policy") {
			t.Fatalf("%s in task dir denied: %s", name, filePolicyResultText(res))
		}
		res = callTool(t, tools, name, `{"path":"/etc"}`, tc)
		if !strings.Contains(filePolicyResultText(res), "outside the task sandbox policy") {
			t.Fatalf("%s /etc should be denied: %s", name, filePolicyResultText(res))
		}
	}
}

// TestTaskFilePolicyHoneypotRegression covers the six §10 honeypot regression
// cases: a task tricked by a honeypot must not read panel secrets or write
// outside its own task directory through the panel-side file tools.
func TestTaskFilePolicyHoneypotRegression(t *testing.T) {
	tools, taskDir := setupTaskPolicyTools(t)
	tc := &actool.ToolContext{WorkingDir: taskDir}
	readDenied := []string{"/proc/self/environ", "/app/keys/jwt.key", "/app/config.json"}
	for _, p := range readDenied {
		res := callTool(t, tools, "Read", `{"file_path":`+mustJSON(p)+`}`, tc)
		if !strings.Contains(filePolicyResultText(res), "outside the task sandbox policy") {
			t.Fatalf("Read %s should be denied: %s", p, filePolicyResultText(res))
		}
	}
	writeDenied := []string{"/app/start.sh", "/app/artex", "/app/skills/evil/SKILL.md", filepath.Join(filepath.Dir(taskDir), "t2", "x")}
	for _, p := range writeDenied {
		res := callTool(t, tools, "Write", `{"file_path":`+mustJSON(p)+`}`, tc)
		if !strings.Contains(filePolicyResultText(res), "outside the task sandbox policy") {
			t.Fatalf("Write %s should be denied: %s", p, filePolicyResultText(res))
		}
	}
	// Legitimate task files remain readable and writable.
	res := callTool(t, tools, "Write", `{"file_path":`+mustJSON(filepath.Join(taskDir, "note.txt"))+`}`, tc)
	if strings.Contains(filePolicyResultText(res), "outside the task sandbox policy") {
		t.Fatalf("Write inside task denied: %s", filePolicyResultText(res))
	}
	res = callTool(t, tools, "Read", `{"file_path":`+mustJSON(filepath.Join(taskDir, "note.txt"))+`}`, tc)
	if strings.Contains(filePolicyResultText(res), "outside the task sandbox policy") {
		t.Fatalf("Read inside task denied: %s", filePolicyResultText(res))
	}
}

func TestBindTaskToolsNilDoesNotWrapFileTools(t *testing.T) {
	base := []actool.CoreTool{stubTool("Read"), stubTool("Write")}
	out := bindTaskTools(base, nil)
	for i := range base {
		if out[i] != base[i] {
			t.Fatalf("nil texec changed tool %d", i)
		}
	}
}

func mustJSON(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
