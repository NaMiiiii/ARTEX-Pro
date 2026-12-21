package db

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestTaskCredentialNormalize(t *testing.T) {
	ok := []struct {
		name string
		in   TaskCredentialInput
		want TaskCredentialInput
	}{
		{"trim-and-default-source", TaskCredentialInput{Domain: " a.com ", Username: " u ", Password: " p ", Note: " n "},
			TaskCredentialInput{Domain: "a.com", Username: "u", Password: "p", Note: "n", Source: "user"}},
		{"user-empty-password-allowed", TaskCredentialInput{Domain: "a.com", Username: "u", Source: "user"},
			TaskCredentialInput{Domain: "a.com", Username: "u", Source: "user"}},
		{"unknown-source-folds-to-user", TaskCredentialInput{Domain: "a.com", Username: "u", Source: "robot"},
			TaskCredentialInput{Domain: "a.com", Username: "u", Source: "user"}},
		{"agent-with-password", TaskCredentialInput{Domain: "a.com", Username: "u", Password: "p", Source: "agent"},
			TaskCredentialInput{Domain: "a.com", Username: "u", Password: "p", Source: "agent"}},
	}
	for _, tc := range ok {
		got, err := tc.in.Normalize()
		if err != nil {
			t.Fatalf("%s: unexpected err %v", tc.name, err)
		}
		if got != tc.want {
			t.Fatalf("%s: got=%+v want=%+v", tc.name, got, tc.want)
		}
	}
	bad := []TaskCredentialInput{
		{Domain: "", Username: "u"},
		{Domain: "a.com", Username: "  "},
		{Domain: "a.com", Username: "u", Password: "", Source: "agent"},
		{Domain: "a.com", Username: "u", Password: "   ", Source: "agent"},
	}
	for i, in := range bad {
		if _, err := in.Normalize(); err == nil {
			t.Fatalf("bad case %d (%+v) should fail", i, in)
		}
	}
}

func TestTaskCredentialJSONHidesPassword(t *testing.T) {
	raw, err := json.Marshal(TaskCredential{ID: 1, TaskID: 2, Domain: "a.com", Username: "u", Password: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "secret") || strings.Contains(string(raw), "password") {
		t.Fatalf("JSON leaks password: %s", raw)
	}
}

func TestTaskCredentialsStoreFlow(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		t.Skipf("postgres unavailable (%v) — skipping", err)
	}
	t.Cleanup(func() { d.Close() })
	resetActiveSecretBox(t)
	t.Setenv(secretKeyEnv, "")
	if err := d.InitSecrets(t.TempDir()); err != nil {
		t.Fatalf("InitSecrets: %v", err)
	}
	taskA := createTestTask(t, d)
	taskB := createTestTask(t, d)

	// 用户声明账号，密码留空待 agent 注册后回填。
	c1, err := d.UpsertTaskCredential(taskA, TaskCredentialInput{Domain: "app.example.com", Username: "alice"})
	if err != nil {
		t.Fatal(err)
	}
	if c1.Source != "user" || c1.Password != "" || c1.ID == 0 {
		t.Fatalf("insert user cred got=%+v", c1)
	}

	// 同 (task, domain, username) 再次登记：原地更新密码与 note，id 不变。
	c2, err := d.UpsertTaskCredential(taskA, TaskCredentialInput{Domain: "app.example.com", Username: "alice", Password: "pw-1", Note: "registered"})
	if err != nil {
		t.Fatal(err)
	}
	if c2.ID != c1.ID || c2.Password != "pw-1" || c2.Note != "registered" || c2.Source != "user" {
		t.Fatalf("upsert update got=%+v (want id=%d)", c2, c1.ID)
	}
	// note 为空时保留旧值。
	c3, err := d.UpsertTaskCredential(taskA, TaskCredentialInput{Domain: "app.example.com", Username: "alice", Password: "pw-2"})
	if err != nil {
		t.Fatal(err)
	}
	if c3.Note != "registered" || c3.Password != "pw-2" {
		t.Fatalf("empty note must keep old note: %+v", c3)
	}

	// 落库值必须是密文，不能出现明文密码。
	var stored string
	if err := d.QueryRow(`SELECT password FROM task_credentials WHERE id = $1`, c1.ID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if !isSealed(stored) || strings.Contains(stored, "pw-2") {
		t.Fatalf("stored password not sealed: %q", stored)
	}

	// agent 来源登记（带密码）。
	c4, err := d.UpsertTaskCredential(taskA, TaskCredentialInput{Domain: "app.example.com", Username: "bob", Password: "Bob#123", Source: "agent"})
	if err != nil {
		t.Fatal(err)
	}
	if c4.Source != "agent" {
		t.Fatalf("agent source got=%+v", c4)
	}
	// agent 空密码拒绝。
	if _, err := d.UpsertTaskCredential(taskA, TaskCredentialInput{Domain: "app.example.com", Username: "bob2", Source: "agent"}); err == nil {
		t.Fatalf("agent credential without password should fail")
	}

	// 列表按 id 升序且可解密。
	list, err := d.TaskCredentials(taskA)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].ID != c1.ID || list[0].Password != "pw-2" || list[1].Password != "Bob#123" {
		t.Fatalf("list=%+v", list)
	}
	// 跨任务隔离：taskB 看不到 taskA 的凭据。
	other, err := d.TaskCredentials(taskB)
	if err != nil {
		t.Fatal(err)
	}
	if len(other) != 0 {
		t.Fatalf("task B must be isolated, got %+v", other)
	}
	// 旧请求不能跨任务删除。
	if err := d.DeleteTaskCredential(taskB, c1.ID); err == nil {
		t.Fatalf("cross-task delete must fail")
	}
	if err := d.DeleteTaskCredential(taskA, c1.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if err := d.DeleteTaskCredential(taskA, c1.ID); err == nil {
		t.Fatalf("second delete must report not found")
	}

	// ExplorationStore 薄封装（nil-safe）。
	if got, err := (&ExplorationStore{}).TaskCredentialsForTask(taskA); err != nil || got != nil {
		t.Fatalf("nil store got=%+v err=%v", got, err)
	}
	es := &ExplorationStore{db: d}
	if got, err := es.TaskCredentialsForTask(taskA); err != nil || len(got) != 1 || got[0].Username != "bob" {
		t.Fatalf("store wrapper got=%+v err=%v", got, err)
	}

	// 删除任务级联删除凭据（Q7）。
	if _, err := d.Exec(`DELETE FROM tasks WHERE id = $1`, taskA); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := d.QueryRow(`SELECT count(*) FROM task_credentials WHERE task_id = $1`, taskA).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("task delete must cascade credentials, remaining=%d", n)
	}
}

// 归档任务时任务级测试凭据随热库一并清除，且归档快照不携带凭据（Q7：归档不保留凭据）。
func TestTaskCredentialArchiveClearsCredentials(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		t.Skipf("postgres unavailable (%v) — skipping", err)
	}
	t.Cleanup(func() { d.Close() })
	resetActiveSecretBox(t)
	t.Setenv(secretKeyEnv, "")
	if err := d.InitSecrets(t.TempDir()); err != nil {
		t.Fatalf("InitSecrets: %v", err)
	}
	if err := d.EnsureLLMRecordsTable(); err != nil {
		t.Fatal(err)
	}
	if err := d.EnsureLLMUsageTable(); err != nil {
		t.Fatal(err)
	}
	task, err := d.CreateTaskWithOptions("archive credential test", "archive must drop credentials", TaskCreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_, _ = d.Exec(`DELETE FROM task_archives WHERE task_id=$1`, task.ID)
		_ = d.DeleteTask(task.ID)
	}()
	if err := d.SetPaused(task.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := d.UpsertTaskCredential(task.ID, TaskCredentialInput{Domain: "app.example.local", Username: "alice", Password: "Pw#12345"}); err != nil {
		t.Fatal(err)
	}
	archive, err := d.QueueTaskArchive(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	claimed, err := d.ClaimTaskArchiveJob(t.Context())
	if err != nil || claimed == nil || claimed.ID != archive.ID || claimed.State != Archiving {
		t.Fatalf("claim = %+v, %v", claimed, err)
	}
	snapshot, err := d.SnapshotTaskArchive(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := snapshot.Tables["task_credentials"]; ok {
		t.Fatalf("archive snapshot must not include task_credentials: %v", snapshot.DataCounts)
	}
	if err := d.CompleteTaskArchive(archive.ID, snapshot, "/tmp/test-task.tar.zst", "abc", 100, 50); err != nil {
		t.Fatal(err)
	}
	var remaining int
	if err := d.QueryRow(`SELECT count(*) FROM task_credentials WHERE task_id=$1`, task.ID).Scan(&remaining); err != nil {
		t.Fatal(err)
	}
	if remaining != 0 {
		t.Fatalf("archive must clear task credentials, remaining=%d", remaining)
	}
}
