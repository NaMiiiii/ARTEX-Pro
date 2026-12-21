package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/wpsec/ARTEX-local/db"
	"github.com/wpsec/ARTEX-local/notify"
)

func TestNormalizeTaskCredentialReq(t *testing.T) {
	in, err := normalizeTaskCredentialReq(taskCredentialReq{
		Domain: " app.example.com ", Username: " alice ", Password: " pw ", Note: " n ",
	})
	if err != nil {
		t.Fatal(err)
	}
	if in.Domain != "app.example.com" || in.Username != "alice" || in.Password != "pw" || in.Note != "n" || in.Source != "user" {
		t.Fatalf("unexpected normalized input: %+v", in)
	}
	// 空密码允许（由 agent 注册后回填）。
	if _, err := normalizeTaskCredentialReq(taskCredentialReq{Domain: "a.com", Username: "u"}); err != nil {
		t.Fatalf("empty password should be allowed: %v", err)
	}
	// 掩码占位符回传必须被拒绝，避免把掩码当密码写回。
	if _, err := normalizeTaskCredentialReq(taskCredentialReq{Domain: "a.com", Username: "u", Password: notify.MaskedPrefix}); err != errMaskedCredential {
		t.Fatalf("masked placeholder err=%v want errMaskedCredential", err)
	}
	// 必填校验。
	if _, err := normalizeTaskCredentialReq(taskCredentialReq{Domain: "", Username: "u"}); err == nil {
		t.Fatalf("missing domain should fail")
	}
	if _, err := normalizeTaskCredentialReq(taskCredentialReq{Domain: "a.com", Username: " "}); err == nil {
		t.Fatalf("blank username should fail")
	}
}

func TestTaskCredentialDTOPlaintextPassword(t *testing.T) {
	now := time.Now()
	withPw := taskCredentialDTO(db.TaskCredential{
		ID: 1, TaskID: 2, Domain: "a.com", Username: "u", Password: "SuperSecret1", Source: "user", CreatedAt: now, UpdatedAt: now,
	})
	if withPw["password"] != "SuperSecret1" {
		t.Fatalf("password=%v want plaintext for panel user", withPw["password"])
	}
	noPw := taskCredentialDTO(db.TaskCredential{ID: 1, TaskID: 2, Domain: "a.com", Username: "u", Source: "user"})
	if noPw["password"] != "" {
		t.Fatalf("empty password must stay empty, got %v", noPw["password"])
	}
}

func TestTaskCredentialHandlers(t *testing.T) {
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		t.Skipf("postgres unavailable (%v)", err)
	}
	t.Cleanup(func() { m.Close() })
	s := &Server{m: m}

	expA, err := m.pg.CreateExploration("cred-http-a", "goal")
	if err != nil {
		t.Fatal(err)
	}
	expB, err := m.pg.CreateExploration("cred-http-b", "goal")
	if err != nil {
		t.Fatal(err)
	}
	var taskA, taskB int64
	if err := m.pg.QueryRow(`INSERT INTO tasks (name, description, goal, exploration_id) VALUES ('cred-http-a','d','g',$1) RETURNING id`, expA).Scan(&taskA); err != nil {
		t.Fatal(err)
	}
	if err := m.pg.QueryRow(`INSERT INTO tasks (name, description, goal, exploration_id) VALUES ('cred-http-b','d','g',$1) RETURNING id`, expB).Scan(&taskB); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = m.pg.Exec(`DELETE FROM tasks WHERE exploration_id IN ($1,$2)`, expA, expB)
		_, _ = m.pg.Exec(`DELETE FROM explorations WHERE id IN ($1,$2)`, expA, expB)
	})
	// Manager.Task 只读内存任务表：把两个任务登记进去以便 handler 解析路径 id。
	m.mu.Lock()
	m.tasks[strconv.FormatInt(taskA, 10)] = &Task{ID: strconv.FormatInt(taskA, 10)}
	m.tasks[strconv.FormatInt(taskB, 10)] = &Task{ID: strconv.FormatInt(taskB, 10)}
	m.mu.Unlock()
	t.Cleanup(func() {
		m.mu.Lock()
		delete(m.tasks, strconv.FormatInt(taskA, 10))
		delete(m.tasks, strconv.FormatInt(taskB, 10))
		m.mu.Unlock()
	})

	do := func(handler http.HandlerFunc, method, target, id, cid string, body any) *httptest.ResponseRecorder {
		t.Helper()
		var rd *bytes.Reader
		if body != nil {
			raw, err := json.Marshal(body)
			if err != nil {
				t.Fatal(err)
			}
			rd = bytes.NewReader(raw)
		} else {
			rd = bytes.NewReader(nil)
		}
		req := httptest.NewRequest(method, target, rd)
		req.SetPathValue("id", id)
		if cid != "" {
			req.SetPathValue("cid", cid)
		}
		rec := httptest.NewRecorder()
		handler(rec, req)
		return rec
	}

	// 新增：带密码 → 响应返回明文（面板用户需要看到真实密码）。
	rec := do(s.addTaskCredential, http.MethodPost, "/api/tasks/"+strconv.FormatInt(taskA, 10)+"/credentials",
		strconv.FormatInt(taskA, 10), "", map[string]any{
			"domain": "app.example.com", "username": "alice", "password": "SuperSecret1", "note": "初始账号",
		})
	if rec.Code != http.StatusOK {
		t.Fatalf("add status=%d body=%s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "enc:v1:") {
		t.Fatalf("response leaks ciphertext: %s", rec.Body.String())
	}
	var created map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created["password"] != "SuperSecret1" || created["source"] != "user" || created["domain"] != "app.example.com" {
		t.Fatalf("unexpected add response: %s", rec.Body.String())
	}
	cid := strconv.FormatInt(int64(created["id"].(float64)), 10)

	// 库内存的是密文。
	var stored string
	if err := m.pg.QueryRow(`SELECT password FROM task_credentials WHERE id=$1`, created["id"]).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(stored, "enc:v1:") || strings.Contains(stored, "SuperSecret1") {
		t.Fatalf("db password not encrypted: %q", stored)
	}

	// 列表：返回解密后的明文，不返回库内密文。
	rec = do(s.listTaskCredentials, http.MethodGet, "/api/tasks/"+strconv.FormatInt(taskA, 10)+"/credentials",
		strconv.FormatInt(taskA, 10), "", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "SuperSecret1") || strings.Contains(rec.Body.String(), "enc:v1:") {
		t.Fatalf("list status=%d body=%s", rec.Code, rec.Body.String())
	}
	var list []map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || len(list) != 1 {
		t.Fatalf("list=%s err=%v", rec.Body.String(), err)
	}
	if list[0]["password"] != "SuperSecret1" {
		t.Fatalf("list password=%v want plaintext", list[0]["password"])
	}

	// 空密码条目：允许，响应 password 保持空串。
	rec = do(s.addTaskCredential, http.MethodPost, "/api/tasks/"+strconv.FormatInt(taskA, 10)+"/credentials",
		strconv.FormatInt(taskA, 10), "", map[string]any{"domain": "app.example.com", "username": "bob"})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"password":""`) {
		t.Fatalf("empty password add status=%d body=%s", rec.Code, rec.Body.String())
	}

	// 掩码占位符写回 → 400。
	rec = do(s.addTaskCredential, http.MethodPost, "/api/tasks/"+strconv.FormatInt(taskA, 10)+"/credentials",
		strconv.FormatInt(taskA, 10), "", map[string]any{"domain": "app.example.com", "username": "alice", "password": notify.MaskedPrefix})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("masked placeholder status=%d body=%s", rec.Code, rec.Body.String())
	}

	// 非法凭据 → 400。
	rec = do(s.addTaskCredential, http.MethodPost, "/api/tasks/"+strconv.FormatInt(taskA, 10)+"/credentials",
		strconv.FormatInt(taskA, 10), "", map[string]any{"domain": "", "username": "x", "password": "p"})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid credential status=%d body=%s", rec.Code, rec.Body.String())
	}

	// 跨任务隔离：任务 B 列表为空；用任务 B 的路径删除任务 A 的凭据 → 404。
	rec = do(s.listTaskCredentials, http.MethodGet, "/api/tasks/"+strconv.FormatInt(taskB, 10)+"/credentials",
		strconv.FormatInt(taskB, 10), "", nil)
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Fatalf("task B list status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = do(s.deleteTaskCredential, http.MethodDelete, "/api/tasks/"+strconv.FormatInt(taskB, 10)+"/credentials/"+cid,
		strconv.FormatInt(taskB, 10), cid, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("cross-task delete status=%d body=%s", rec.Code, rec.Body.String())
	}

	// 删除凭据 id 非数值 → 400。
	rec = do(s.deleteTaskCredential, http.MethodDelete, "/api/tasks/"+strconv.FormatInt(taskA, 10)+"/credentials/abc",
		strconv.FormatInt(taskA, 10), "abc", nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad cid status=%d body=%s", rec.Code, rec.Body.String())
	}

	// 本任务删除成功；再次删除 → 404。
	rec = do(s.deleteTaskCredential, http.MethodDelete, "/api/tasks/"+strconv.FormatInt(taskA, 10)+"/credentials/"+cid,
		strconv.FormatInt(taskA, 10), cid, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), cid) {
		t.Fatalf("delete status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = do(s.deleteTaskCredential, http.MethodDelete, "/api/tasks/"+strconv.FormatInt(taskA, 10)+"/credentials/"+cid,
		strconv.FormatInt(taskA, 10), cid, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("second delete status=%d body=%s", rec.Code, rec.Body.String())
	}

	// 不存在的任务 → 404。
	rec = do(s.listTaskCredentials, http.MethodGet, "/api/tasks/999999999/credentials", "999999999", "", nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("missing task status=%d body=%s", rec.Code, rec.Body.String())
	}

	// 非数值任务 id → 500。
	m.mu.Lock()
	m.tasks["nonnumeric"] = &Task{ID: "nonnumeric"}
	m.mu.Unlock()
	t.Cleanup(func() {
		m.mu.Lock()
		delete(m.tasks, "nonnumeric")
		m.mu.Unlock()
	})
	rec = do(s.listTaskCredentials, http.MethodGet, "/api/tasks/nonnumeric/credentials", "nonnumeric", "", nil)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("non numeric task id status=%d body=%s", rec.Code, rec.Body.String())
	}
}

// Q5：创建任务时带凭据会整体预校验，任一条非法即整单 400 且不建任务。
func TestCreateTaskRejectsInvalidCredentialsBeforeCreating(t *testing.T) {
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		t.Skipf("postgres unavailable (%v)", err)
	}
	t.Cleanup(func() { m.Close() })
	s := &Server{m: m}

	desc := "q5-prevalidate-" + strconv.FormatInt(time.Now().UnixNano(), 10)
	t.Cleanup(func() { _, _ = m.pg.Exec(`DELETE FROM tasks WHERE description = $1`, desc) })
	count := func() int {
		var n int
		if err := m.pg.QueryRow(`SELECT count(*) FROM tasks WHERE description = $1`, desc).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	post := func(creds []map[string]any) *httptest.ResponseRecorder {
		raw, err := json.Marshal(map[string]any{"description": desc, "goal": "g", "credentials": creds})
		if err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		s.createTask(rec, httptest.NewRequest(http.MethodPost, "/api/tasks", bytes.NewReader(raw)))
		return rec
	}

	// 第一条合法、第二条缺 domain → 整单 400，任务与凭据都不落库。
	rec := post([]map[string]any{
		{"domain": "app.example.com", "username": "alice", "password": "pw"},
		{"domain": " ", "username": "bob", "password": "pw"},
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid credential status=%d body=%s", rec.Code, rec.Body.String())
	}
	if n := count(); n != 0 {
		t.Fatalf("task must not be created on invalid credentials, count=%d", n)
	}

	// 掩码占位符同样整单拒绝。
	rec = post([]map[string]any{
		{"domain": "app.example.com", "username": "alice", "password": notify.MaskedPrefix},
	})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "masked") {
		t.Fatalf("masked placeholder status=%d body=%s", rec.Code, rec.Body.String())
	}
	if n := count(); n != 0 {
		t.Fatalf("task must not be created on masked placeholder, count=%d", n)
	}
}
