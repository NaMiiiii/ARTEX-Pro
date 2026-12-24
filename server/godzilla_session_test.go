package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func withGzWorkerBase(t *testing.T, base string) {
	t.Helper()
	gzWorkerInst.mu.Lock()
	oldBase, oldProc, oldErr := gzWorkerInst.baseURL, gzWorkerInst.proc, gzWorkerInst.startErr
	gzWorkerInst.baseURL = base
	gzWorkerInst.proc = nil
	gzWorkerInst.startErr = nil
	gzWorkerInst.mu.Unlock()
	t.Cleanup(func() {
		gzWorkerInst.mu.Lock()
		gzWorkerInst.baseURL, gzWorkerInst.proc, gzWorkerInst.startErr = oldBase, oldProc, oldErr
		gzWorkerInst.mu.Unlock()
	})
}

func TestGodzillaSessionFingerprint(t *testing.T) {
	base := gzSessionOpenRequest{
		Payload: "JavaDynamicPayload", Cryption: "JAVA_AES_BASE64",
		Pass: "p", SecretKey: "k", Headers: "X-A: 1",
	}
	a := gzSessionFingerprint(1, 2, "https://example.test/a", base)
	if a != gzSessionFingerprint(1, 2, "https://example.test/a", base) {
		t.Fatal("相同配置指纹应一致")
	}
	changedPass := base
	changedPass.Pass = "p2"
	if a == gzSessionFingerprint(1, 2, "https://example.test/a", changedPass) {
		t.Fatal("密码变化后指纹应变化")
	}
	changedHeader := base
	changedHeader.Headers = "X-A: 2"
	if a == gzSessionFingerprint(1, 2, "https://example.test/a", changedHeader) {
		t.Fatal("请求头变化后指纹应变化")
	}
	if a == gzSessionFingerprint(2, 2, "https://example.test/a", base) {
		t.Fatal("任务变化后指纹应变化")
	}
	if a == gzSessionFingerprint(1, 2, "https://example.test/b", base) {
		t.Fatal("目标变化后指纹应变化")
	}
}

func TestGodzillaReuseSessionValidatesWithWorker(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/session/gz-live1/basics" {
			_, _ = w.Write([]byte(`{"basicsInfo":"os : linux"}`))
			return
		}
		if strings.HasPrefix(r.URL.Path, "/session/") && strings.HasSuffix(r.URL.Path, "/basics") {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"会话不存在或已回收","code":"NOT_FOUND"}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":"未知接口","code":"NOT_FOUND"}`))
	}))
	defer srv.Close()
	withGzWorkerBase(t, srv.URL)

	const taskID = int64(99001)
	gzSessions.Lock()
	gzSessions.items["gz-live1"] = gzSessionMeta{
		ID: "gz-live1", Owner: gzOwnerAgent, TaskID: taskID, Fingerprint: "fp1",
		Payload: "JavaDynamicPayload", Cryption: "JAVA_AES_BASE64", CreatedAt: time.Now(),
	}
	gzSessions.items["gz-dead1"] = gzSessionMeta{
		ID: "gz-dead1", Owner: gzOwnerAgent, TaskID: taskID, Fingerprint: "fp2",
		Payload: "JavaDynamicPayload", Cryption: "JAVA_AES_BASE64", CreatedAt: time.Now(),
	}
	gzSessions.Unlock()
	defer func() {
		gzSessions.Lock()
		delete(gzSessions.items, "gz-live1")
		delete(gzSessions.items, "gz-dead1")
		gzSessions.Unlock()
	}()

	s := &Server{}
	meta, out, reused, err := s.gzReuseSession(context.Background(), taskID, gzOwnerAgent, "fp1")
	if err != nil || !reused || meta.ID != "gz-live1" || out["basicsInfo"] != "os : linux" {
		t.Fatalf("存活会话应复用: reused=%v meta=%+v out=%v err=%v", reused, meta, out, err)
	}
	if _, _, reused, err := s.gzReuseSession(context.Background(), taskID, gzOwnerUI, "fp1"); err != nil || reused {
		t.Fatalf("不同 owner 不应复用: reused=%v err=%v", reused, err)
	}
	if _, _, reused, err := s.gzReuseSession(context.Background(), taskID, gzOwnerAgent, "fp2"); err != nil || reused {
		t.Fatalf("worker 已回收的会话不应复用: reused=%v err=%v", reused, err)
	}
	gzSessions.RLock()
	_, deadAlive := gzSessions.items["gz-dead1"]
	gzSessions.RUnlock()
	if deadAlive {
		t.Fatal("worker 已回收的候选会话应从注册表清理")
	}
}

func TestGodzillaSessionListPrunesDeadWorkerSessions(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/session" {
			_, _ = w.Write([]byte(`{"sessions":[{"sessionId":"gz-live2"}]}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":"未知接口","code":"NOT_FOUND"}`))
	}))
	defer srv.Close()
	withGzWorkerBase(t, srv.URL)

	old := time.Now().Add(-time.Hour)
	gzSessions.Lock()
	gzSessions.items["gz-live2"] = gzSessionMeta{ID: "gz-live2", Owner: gzOwnerAgent, TaskID: 99002, CreatedAt: old}
	gzSessions.items["gz-ghost2"] = gzSessionMeta{ID: "gz-ghost2", Owner: gzOwnerAgent, TaskID: 99002, CreatedAt: old}
	gzSessions.Unlock()
	defer func() {
		gzSessions.Lock()
		delete(gzSessions.items, "gz-live2")
		delete(gzSessions.items, "gz-ghost2")
		gzSessions.Unlock()
	}()

	s := &Server{}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/security/godzilla/sessions", nil)
	s.gzSessionList(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d", rec.Code)
	}
	gzSessions.RLock()
	_, liveAlive := gzSessions.items["gz-live2"]
	_, ghostAlive := gzSessions.items["gz-ghost2"]
	gzSessions.RUnlock()
	if !liveAlive {
		t.Fatal("worker 存活会话不应被清理")
	}
	if ghostAlive {
		t.Fatal("worker 不存在的幽灵会话应被清理")
	}
	if !strings.Contains(rec.Body.String(), "gz-live2") || strings.Contains(rec.Body.String(), "gz-ghost2") {
		t.Fatalf("列表响应未反映清理结果: %s", rec.Body.String())
	}
}
