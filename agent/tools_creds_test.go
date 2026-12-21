package agent

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	actool "github.com/Autumn-27/norma/tool"
	"github.com/wpsec/ARTEX-local/db"
)

type mockCredBridge struct {
	saveCalls []db.TaskCredentialInput
	saveTask  int64
	listTask  int64
	listOut   []db.TaskCredential
}

func (m *mockCredBridge) SaveTaskCredential(ctx context.Context, taskID int64, in db.TaskCredentialInput) (db.TaskCredential, error) {
	in, err := in.Normalize()
	if err != nil {
		return db.TaskCredential{}, err
	}
	m.saveTask = taskID
	m.saveCalls = append(m.saveCalls, in)
	return db.TaskCredential{ID: 11, TaskID: taskID, Domain: in.Domain, Username: in.Username, Password: in.Password, Source: in.Source}, nil
}

func (m *mockCredBridge) ListTaskCredentials(ctx context.Context, taskID int64) ([]db.TaskCredential, error) {
	m.listTask = taskID
	return m.listOut, nil
}

func withCredBridge(t *testing.T, b TaskCredentialBridge) {
	t.Helper()
	prev := taskCredentialBridge
	SetTaskCredentialBridge(b)
	t.Cleanup(func() { SetTaskCredentialBridge(prev) })
}

func TestTaskCredentialToolSchemas(t *testing.T) {
	ts := &ToolSet{}
	save := ts.saveTaskCredential()
	list := ts.listTaskCredentials()
	if save.Name() != "save_task_credential" || list.Name() != "list_task_credentials" {
		t.Fatalf("tool names: %s / %s", save.Name(), list.Name())
	}
	var saveSpec struct {
		Type       string                     `json:"type"`
		Properties map[string]json.RawMessage `json:"properties"`
		Required   []string                   `json:"required"`
		Extra      map[string]json.RawMessage `json:"-"`
	}
	raw, err := json.Marshal(save.InputSchema())
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &saveSpec); err != nil {
		t.Fatal(err)
	}
	if len(saveSpec.Required) != 3 || saveSpec.Required[0] != "domain" || saveSpec.Required[1] != "username" || saveSpec.Required[2] != "password" {
		t.Fatalf("save required=%v", saveSpec.Required)
	}
	if _, ok := saveSpec.Properties["note"]; !ok {
		t.Fatalf("save schema missing note: %s", raw)
	}
	// list 工具不接受任何入参（防止模型传入 task_id）。
	listRaw, err := json.Marshal(list.InputSchema())
	if err != nil {
		t.Fatal(err)
	}
	var listSpec struct {
		Properties map[string]json.RawMessage `json:"properties"`
		Required   []string                   `json:"required"`
	}
	if err := json.Unmarshal(listRaw, &listSpec); err != nil {
		t.Fatal(err)
	}
	if len(listSpec.Properties) != 0 || len(listSpec.Required) != 0 {
		t.Fatalf("list schema should take no parameters: %s", listRaw)
	}
}

func TestTaskCredentialToolsUseTaskContext(t *testing.T) {
	b := &mockCredBridge{listOut: []db.TaskCredential{
		{ID: 1, TaskID: 5, Domain: "app.example.com", Username: "alice", Password: "pw", Source: "user", Note: "n"},
	}}
	withCredBridge(t, b)

	// 没有任务上下文：拒绝执行，不写库。
	ts := &ToolSet{}
	res, err := ts.saveTaskCredential().Call(context.Background(), json.RawMessage(`{"domain":"a.com","username":"u","password":"p"}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(resultText(res), "需要在已授权任务上下文") {
		t.Fatalf("no-context save result=%q", resultText(res))
	}
	if len(b.saveCalls) != 0 {
		t.Fatalf("bridge must not be called without task context")
	}

	// ToolSet 绑定任务：source 固定 agent，密码必填；响应不回传密码。
	ts.SetTaskID(5)
	out := resultText(mustCallCred(t, ts.saveTaskCredential(), `{"domain":" app.example.com ","username":" alice ","password":"P@ssw0rd","note":"提交"}`, context.Background()))
	if strings.Contains(out, "P@ssw0rd") {
		t.Fatalf("save result leaks password: %s", out)
	}
	if b.saveTask != 5 || len(b.saveCalls) != 1 {
		t.Fatalf("save task=%d calls=%d", b.saveTask, len(b.saveCalls))
	}
	got := b.saveCalls[0]
	if got.Source != "agent" || got.Domain != "app.example.com" || got.Username != "alice" || got.Password != "P@ssw0rd" {
		t.Fatalf("bridge input=%+v", got)
	}
	if !strings.Contains(out, `"source":"agent"`) {
		t.Fatalf("save result=%s", out)
	}

	// 空密码 / 缺少必填：由数据库规范化拒绝，不落库。
	out = resultText(mustCallCred(t, ts.saveTaskCredential(), `{"domain":"a.com","username":"u"}`, context.Background()))
	if !strings.Contains(out, "失败") {
		t.Fatalf("empty password agent save result=%q", out)
	}

	// list：只读当前任务，返回明文密码（agent 侧语义）。
	out = resultText(mustCallCred(t, ts.listTaskCredentials(), `{}`, context.Background()))
	if b.listTask != 5 {
		t.Fatalf("list task=%d want 5", b.listTask)
	}
	if !strings.Contains(out, `"password":"pw"`) || !strings.Contains(out, `"username":"alice"`) || !strings.Contains(out, `"note":"n"`) {
		t.Fatalf("list result=%q", out)
	}

	// 未绑定 ToolSet 时回落到 RunInfo 中的任务 id（pentest/auto 经注册表调用）。
	ts2 := &ToolSet{}
	ctx := WithRunInfo(context.Background(), RunInfo{TaskID: 9})
	mustCallCred(t, ts2.listTaskCredentials(), `{}`, ctx)
	if b.listTask != 9 {
		t.Fatalf("runinfo list task=%d want 9", b.listTask)
	}
	mustCallCred(t, ts2.saveTaskCredential(), `{"domain":"d.com","username":"u","password":"p"}`, ctx)
	if b.saveTask != 9 {
		t.Fatalf("runinfo save task=%d want 9", b.saveTask)
	}

	// 未装配 bridge：明确报错而不是 panic。
	withCredBridge(t, nil)
	out = resultText(mustCallCred(t, ts.listTaskCredentials(), `{}`, context.Background()))
	if !strings.Contains(out, "不可用") {
		t.Fatalf("nil bridge result=%q", out)
	}
}

func mustCallCred(t *testing.T, tool actool.CoreTool, input string, ctx context.Context) actool.Result {
	t.Helper()
	if ctx == nil {
		ctx = context.Background()
	}
	res, err := tool.Call(ctx, json.RawMessage(input), nil)
	if err != nil {
		t.Fatalf("tool.Call error: %v", err)
	}
	return res
}

func TestWorkerAndPentestCatalogIncludeCredentialTools(t *testing.T) {
	ts := &ToolSet{}
	names := map[string]bool{}
	for _, tool := range ts.WorkerTools() {
		names[tool.Name()] = true
	}
	if !names["save_task_credential"] || !names["list_task_credentials"] {
		t.Fatalf("WorkerTools missing credential tools")
	}
	catalog := map[string]bool{}
	for _, tool := range builtinToolsByAgent()["pentest"] {
		catalog[tool.Name()] = true
	}
	if !catalog["save_task_credential"] || !catalog["list_task_credentials"] {
		t.Fatalf("pentest catalog missing credential tools")
	}
}

func TestTaskCredentialOverviewPasswordVisibility(t *testing.T) {
	dsn, _, err := db.DSN()
	if err != nil {
		t.Skipf("no database config (%v) — skipping", err)
	}
	d, err := db.Open(dsn)
	if err != nil {
		t.Skipf("postgres unavailable (%v) — skipping", err)
	}
	t.Cleanup(func() { d.Close() })
	if err := d.InitSecrets(t.TempDir()); err != nil {
		t.Fatalf("InitSecrets: %v", err)
	}
	expID, err := d.CreateExploration("cred-overview", "goal")
	if err != nil {
		t.Fatal(err)
	}
	var taskID int64
	if err := d.QueryRow(`INSERT INTO tasks (name, description, goal, exploration_id) VALUES ('cred-overview','d','g',$1) RETURNING id`, expID).Scan(&taskID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM tasks WHERE exploration_id=$1`, expID)
		_, _ = d.Exec(`DELETE FROM explorations WHERE id=$1`, expID)
	})
	if _, err := d.UpsertTaskCredential(taskID, db.TaskCredentialInput{Domain: "app.example.com", Username: "declared"}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.UpsertTaskCredential(taskID, db.TaskCredentialInput{Domain: "app.example.com", Username: "bot", Password: "AgentPw1", Source: "agent"}); err != nil {
		t.Fatal(err)
	}

	ts := NewToolSet(d.Exploration(expID), "worker-1")
	ts.SetTaskID(taskID)

	workerView := ts.taskCredentialOverview(true)
	if len(workerView) != 2 {
		t.Fatalf("worker overview len=%d want 2", len(workerView))
	}
	var sawDeclared, sawBot bool
	for _, item := range workerView {
		switch item["username"] {
		case "declared":
			sawDeclared = true
			if item["password"] != nil {
				t.Fatalf("empty password must not appear: %+v", item)
			}
			if item["instruction"] == nil {
				t.Fatalf("empty password should carry instruction: %+v", item)
			}
		case "bot":
			sawBot = true
			if item["password"] != "AgentPw1" {
				t.Fatalf("worker overview should expose password: %+v", item)
			}
		}
	}
	if !sawDeclared || !sawBot {
		t.Fatalf("overview items=%+v", workerView)
	}

	// planner 侧（includePasswords=false）：任何密码都不出现。
	plannerView := ts.taskCredentialOverview(false)
	raw, err := json.Marshal(plannerView)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "AgentPw1") || strings.Contains(string(raw), `"password"`) {
		t.Fatalf("planner overview leaks password: %s", raw)
	}
	if len(plannerView) != 2 {
		t.Fatalf("planner overview len=%d want 2", len(plannerView))
	}

	// 未绑定任务 / nil store：不输出。
	if got := (&ToolSet{}).taskCredentialOverview(true); got != nil {
		t.Fatalf("unbound toolset overview=%+v", got)
	}
	tsNoTask := NewToolSet(d.Exploration(expID), "w")
	if got := tsNoTask.taskCredentialOverview(true); got != nil {
		t.Fatalf("taskID=0 overview=%+v", got)
	}

	// graph_overview 注入：worker 侧带密码，planner 侧（false）不带。
	workerOv, err := json.Marshal(ts.graphOverviewDataFor(true))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(workerOv), "task_credentials") || !strings.Contains(string(workerOv), "AgentPw1") {
		t.Fatalf("worker graph overview missing credentials block: %s", workerOv)
	}
	plannerOv, err := json.Marshal(ts.graphOverviewDataFor(false))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(plannerOv), "task_credentials") || strings.Contains(string(plannerOv), "AgentPw1") {
		t.Fatalf("planner graph overview wrong: %s", plannerOv)
	}
}
