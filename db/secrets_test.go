package db

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"os"
	"strings"
	"testing"
)

func resetActiveSecretBox(t *testing.T) {
	t.Helper()
	prev := activeSecretBox.Load()
	activeSecretBox.Store(nil)
	t.Cleanup(func() { activeSecretBox.Store(prev) })
}

func TestSecretBoxRoundTripAndFailures(t *testing.T) {
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	box, err := newSecretBox(key)
	if err != nil {
		t.Fatal(err)
	}
	aad := colCredPass.aad()
	if aad != "task_credentials.password" {
		t.Fatalf("aad=%q", aad)
	}
	sealed, err := box.encrypt(aad, "s3cr3t-密码")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(sealed, secretPrefix) {
		t.Fatalf("ciphertext missing prefix: %q", sealed)
	}
	if strings.Contains(sealed, "s3cr3t") {
		t.Fatalf("ciphertext leaks plaintext")
	}
	got, err := box.decrypt(aad, sealed)
	if err != nil || got != "s3cr3t-密码" {
		t.Fatalf("decrypt got=%q err=%v", got, err)
	}
	// 同一明文两次加密应得到不同密文（随机 nonce）。
	sealed2, err := box.encrypt(aad, "s3cr3t-密码")
	if err != nil {
		t.Fatal(err)
	}
	if sealed2 == sealed {
		t.Fatalf("nonce reuse: ciphertexts identical")
	}
	// AAD 不匹配（例如跨列搬移密文）必须失败。
	if _, err := box.decrypt("task_credentials.username", sealed); err == nil {
		t.Fatalf("decrypt with wrong aad should fail")
	}
	// 另一把密钥必须失败。
	otherKey := make([]byte, 32)
	if _, err := rand.Read(otherKey); err != nil {
		t.Fatal(err)
	}
	other, err := newSecretBox(otherKey)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.decrypt(aad, sealed); err == nil {
		t.Fatalf("decrypt with wrong key should fail")
	}
	// 空明文保持为空，不产生密文。
	if v, err := box.encrypt(aad, ""); err != nil || v != "" {
		t.Fatalf("empty encrypt got=%q err=%v", v, err)
	}
	// 非密文 / 截断密文必须报错而不是当明文返回。
	if _, err := box.decrypt(aad, "plain"); err == nil {
		t.Fatalf("decrypt plaintext should fail")
	}
	if _, err := box.decrypt(aad, secretPrefix+"AAAA"); err == nil {
		t.Fatalf("decrypt short ciphertext should fail")
	}
}

func TestParseSecretKey(t *testing.T) {
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i)
	}
	for _, enc := range []string{
		base64.StdEncoding.EncodeToString(key),
		hex.EncodeToString(key),
		"  " + base64.StdEncoding.EncodeToString(key) + "\n",
	} {
		got, err := parseSecretKey(enc)
		if err != nil || len(got) != 32 {
			t.Fatalf("parse %q: len=%d err=%v", enc, len(got), err)
		}
	}
	for _, bad := range []string{"", "short", base64.StdEncoding.EncodeToString(key[:16])} {
		if _, err := parseSecretKey(bad); err == nil {
			t.Fatalf("parse %q should fail", bad)
		}
	}
}

func TestSealOpenSecretSemantics(t *testing.T) {
	resetActiveSecretBox(t)
	if SecretsReady() {
		t.Fatalf("SecretsReady must be false after reset")
	}
	// 未初始化：空值放行，非空明文拒绝加密，密文拒绝解密（fail-closed）。
	if v, err := sealSecret(colCredPass, ""); err != nil || v != "" {
		t.Fatalf("empty seal got=%q err=%v", v, err)
	}
	if _, err := sealSecret(colCredPass, "pw"); err != errNoSecretKey {
		t.Fatalf("uninitialized seal err=%v want errNoSecretKey", err)
	}
	if _, err := openSecret(colCredPass, secretPrefix+"AAAA"); err != errNoSecretKey {
		t.Fatalf("uninitialized open err=%v want errNoSecretKey", err)
	}
	// 历史明文即使未初始化也原样返回（启动回填前/兼容）。
	if v, err := openSecret(colCredPass, "legacy"); err != nil || v != "legacy" {
		t.Fatalf("plain open got=%q err=%v", v, err)
	}

	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(7 + i)
	}
	box, err := newSecretBox(key)
	if err != nil {
		t.Fatal(err)
	}
	activeSecretBox.Store(box)
	if !SecretsReady() {
		t.Fatalf("SecretsReady must be true after store")
	}
	sealed, err := sealSecret(colCredPass, "pw")
	if err != nil {
		t.Fatal(err)
	}
	// 已是密文的输入不被二次加密。
	again, err := sealSecret(colCredPass, sealed)
	if err != nil || again != sealed {
		t.Fatalf("seal of sealed value changed: %q err=%v", again, err)
	}
	if got, err := openSecret(colCredPass, sealed); err != nil || got != "pw" {
		t.Fatalf("open got=%q err=%v", got, err)
	}
}

func TestInitSecretsLifecycle(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		t.Skipf("postgres unavailable (%v) — skipping", err)
	}
	t.Cleanup(func() { d.Close() })
	resetActiveSecretBox(t)
	t.Setenv(secretKeyEnv, "")

	taskID := createTestTask(t, d)
	// 模拟历史明文行（绕过 UpsertTaskCredential 直接写库）。
	var rowID int64
	if err := d.QueryRow(`INSERT INTO task_credentials (task_id, domain, username, password, source)
		VALUES ($1, 'legacy.example.com', 'legacy', 'plain-pw', 'user') RETURNING id`, taskID).Scan(&rowID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Exec(`DELETE FROM tasks WHERE id = $1`, taskID) }) // 级联删除凭据

	keyDir := t.TempDir()
	if err := d.InitSecrets(keyDir); err != nil {
		t.Fatalf("InitSecrets: %v", err)
	}
	if !SecretsReady() {
		t.Fatalf("SecretsReady false after InitSecrets")
	}
	// 密钥文件已生成且权限为 0600。
	fi, err := os.Stat(keyDir + "/" + secretKeyFile)
	if err != nil {
		t.Fatalf("secret.key missing: %v", err)
	}
	if perm := fi.Mode().Perm(); perm != 0o600 {
		t.Fatalf("secret.key perm=%o want 600", perm)
	}
	// 历史明文行已被回填为密文，且能解回原值。
	var stored string
	if err := d.QueryRow(`SELECT password FROM task_credentials WHERE id = $1`, rowID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if !isSealed(stored) {
		t.Fatalf("legacy row not backfilled: %q", stored)
	}
	creds, err := d.TaskCredentials(taskID)
	if err != nil || len(creds) != 1 || creds[0].Password != "plain-pw" {
		t.Fatalf("TaskCredentials got=%+v err=%v", creds, err)
	}

	// 再次 InitSecrets 幂等：不再回填、不二次加密。
	if err := d.InitSecrets(keyDir); err != nil {
		t.Fatalf("second InitSecrets: %v", err)
	}
	if err := d.QueryRow(`SELECT password FROM task_credentials WHERE id = $1`, rowID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if strings.Count(stored, secretPrefix) != 1 {
		t.Fatalf("double sealed: %q", stored)
	}

	// 密钥缺失 + 库内已有密文 → 拒绝启动，绝不自动生成新密钥。
	emptyDir := t.TempDir()
	if err := d.InitSecrets(emptyDir); err == nil {
		t.Fatalf("InitSecrets with missing key and existing ciphertext should fail")
	}
	if _, err := os.Stat(emptyDir + "/" + secretKeyFile); err == nil {
		t.Fatalf("must not generate a new key when ciphertext exists")
	}

	// 错误的密钥 → 校验失败。
	badKey := make([]byte, 32)
	if _, err := rand.Read(badKey); err != nil {
		t.Fatal(err)
	}
	t.Setenv(secretKeyEnv, base64.StdEncoding.EncodeToString(badKey))
	if err := d.InitSecrets(keyDir); err == nil {
		t.Fatalf("InitSecrets with wrong key should fail")
	}

	// 正确密钥经环境变量恢复 → 正常打开。
	t.Setenv(secretKeyEnv, "")
	if err := d.InitSecrets(keyDir); err != nil {
		t.Fatalf("InitSecrets recover: %v", err)
	}
	if creds, err := d.TaskCredentials(taskID); err != nil || len(creds) != 1 || creds[0].Password != "plain-pw" {
		t.Fatalf("recover TaskCredentials got=%+v err=%v", creds, err)
	}
}

// createTestTask 建一条最小任务（exploration + task），测试结束由调用方清理 tasks 行。
func createTestTask(t *testing.T, d *DB) int64 {
	t.Helper()
	expID, err := d.CreateExploration("cred-test", "goal")
	if err != nil {
		t.Fatal(err)
	}
	var taskID int64
	err = d.QueryRow(`INSERT INTO tasks (name, description, goal, exploration_id)
		VALUES ('cred-test', 'desc', 'goal', $1) RETURNING id`, expID).Scan(&taskID)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM tasks WHERE exploration_id = $1`, expID)
		_, _ = d.Exec(`DELETE FROM explorations WHERE id = $1`, expID)
	})
	return taskID
}
