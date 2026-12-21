package server

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/wpsec/ARTEX-local/db"
)

func TestGodzillaSafeHelpers(t *testing.T) {
	for _, id := range []string{"0123456789abcdef", "deadbeefdeadbeef"} {
		if !gzSafeArtifactID(id) {
			t.Fatalf("合法 id 被拒: %s", id)
		}
	}
	for _, id := range []string{"", "0123456789abcde", "../etc/passwd", "ABCDEFGHIJKLMNOP"} {
		if gzSafeArtifactID(id) {
			t.Fatalf("非法 id 被接受: %s", id)
		}
	}
	if got := gzSafeExt("JSP"); got != "jsp" {
		t.Fatalf("ext=%q", got)
	}
	if got := gzSafeExt("../evil"); got != "evil" {
		t.Fatalf("危险 ext 未清洗: %q", got)
	}
	if got := gzSafeFilename("a\"b\\c\r\nd.jsp"); got != "c__d.jsp" {
		t.Fatalf("filename=%q", got)
	}
}

func TestGodzillaErrorMapping(t *testing.T) {
	if got := gzErrorStatus(&gzError{status: 400, msg: "x"}); got != 400 {
		t.Fatalf("status=%d", got)
	}
	if got := gzErrorStatus(os.ErrNotExist); got != http.StatusInternalServerError {
		t.Fatalf("default status=%d", got)
	}
	if got := gzPublicError(&gzError{status: 403, msg: "插件未启用"}); got != "插件未启用" {
		t.Fatalf("msg=%q", got)
	}
}

func TestGodzillaResolveAssetURL(t *testing.T) {
	port80, port443 := 80, 443
	cases := []struct {
		name  string
		asset *db.Asset
		want  string
	}{
		{"URL 优先", &db.Asset{URL: "https://shell.example.com/gz"}, "https://shell.example.com/gz"},
		{"域名与端口", &db.Asset{Domain: "shell.example.com", Port: &port80}, "http://shell.example.com/"},
		{"IP 与 443", &db.Asset{IP: "10.0.0.8", Port: &port443}, "https://10.0.0.8/"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := gzResolveAssetURL(tc.asset)
			if err != nil || got != tc.want {
				t.Fatalf("got=%q err=%v want=%q", got, err, tc.want)
			}
		})
	}
	if _, err := gzResolveAssetURL(&db.Asset{URL: "file:///etc/passwd"}); err == nil {
		t.Fatal("file:// URL 应被拒绝")
	}
	if _, err := gzResolveAssetURL(&db.Asset{}); err == nil {
		t.Fatal("无域名/IP/URL 的资产应被拒绝")
	}
}

func TestGodzillaGenerateRequiresTask(t *testing.T) {
	s := &Server{}
	w := httptest.NewRecorder()
	body := strings.NewReader(`{"payload":"JavaDynamicPayload","cryption":"JAVA_AES_BASE64"}`)
	s.gzGenerate(w, httptest.NewRequest(http.MethodPost, "/api/security/godzilla/generate", body))
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "taskId") {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestGodzillaSessionOpenRequiresAsset(t *testing.T) {
	s := &Server{}
	w := httptest.NewRecorder()
	body := strings.NewReader(`{"taskId":"1","pass":"p","secretKey":"k","payload":"JavaDynamicPayload","cryption":"JAVA_AES_BASE64"}`)
	s.gzSessionOpen(w, httptest.NewRequest(http.MethodPost, "/api/security/godzilla/sessions", body))
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "assetId") {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestGodzillaBridgeSessionOwnership(t *testing.T) {
	id := "gz-test-session"
	gzSessions.Lock()
	gzSessions.items[id] = gzSessionMeta{ID: id, Owner: gzOwnerAgent, TaskID: 42, AssetID: 0}
	gzSessions.Unlock()
	t.Cleanup(func() {
		gzSessions.Lock()
		delete(gzSessions.items, id)
		gzSessions.Unlock()
	})

	b := &godzillaBridgeImpl{s: &Server{}}
	if _, err := b.SessionClose(nil, 43, id); err == nil {
		t.Fatal("跨任务会话应被拒绝")
	}
	gzSessions.Lock()
	gzSessions.items[id] = gzSessionMeta{ID: id, Owner: gzOwnerUI, TaskID: 42, AssetID: 0}
	gzSessions.Unlock()
	if _, err := b.SessionClose(nil, 42, id); err == nil {
		t.Fatal("跨执行域会话应被拒绝")
	}
}

func TestGodzillaWorkerErrorMapping(t *testing.T) {
	payload := []byte(`{"error":"插件未启用","code":"FORBIDDEN"}`)
	err := gzWorkerError(payload, http.StatusForbidden)
	if got := gzErrorStatus(err); got != http.StatusForbidden {
		t.Fatalf("status=%d", got)
	}
	if got := gzPublicError(err); got != "插件未启用" {
		t.Fatalf("msg=%q", got)
	}
}

func TestGodzillaSessionListIncludesAgentOwned(t *testing.T) {
	idA, idU := "gz-test-agent-owner", "gz-test-ui-owner"
	gzSessions.Lock()
	gzSessions.items[idA] = gzSessionMeta{ID: idA, Owner: gzOwnerAgent, TaskID: 42, TargetURL: "http://127.0.0.1:18081/uploads/shell.jsp"}
	gzSessions.items[idU] = gzSessionMeta{ID: idU, Owner: gzOwnerUI, TaskID: 42, TargetURL: "http://127.0.0.1:18082/waf/check"}
	gzSessions.Unlock()
	t.Cleanup(func() {
		gzSessions.Lock()
		delete(gzSessions.items, idA)
		delete(gzSessions.items, idU)
		gzSessions.Unlock()
	})
	s := &Server{}
	w := httptest.NewRecorder()
	s.gzSessionList(w, httptest.NewRequest(http.MethodGet, "/api/security/godzilla/sessions", nil))
	body := w.Body.String()
	if w.Code != http.StatusOK || !strings.Contains(body, idA) || !strings.Contains(body, idU) {
		t.Fatalf("内网作战列表应同时包含 agent 与 ui 会话: code=%d body=%s", w.Code, body)
	}
	if !strings.Contains(body, `"owner":"agent"`) || !strings.Contains(body, `"owner":"ui"`) {
		t.Fatalf("列表应返回 owner 来源字段: %s", body)
	}
}

func TestGodzillaAgentSessionAuthorizableByUI(t *testing.T) {
	id := "gz-test-agent-auth"
	gzSessions.Lock()
	gzSessions.items[id] = gzSessionMeta{ID: id, Owner: gzOwnerAgent, TaskID: 42}
	gzSessions.Unlock()
	t.Cleanup(func() {
		gzSessions.Lock()
		delete(gzSessions.items, id)
		gzSessions.Unlock()
	})
	s := &Server{}
	req := httptest.NewRequest(http.MethodGet, "/api/security/godzilla/sessions/"+id+"/basics?taskId=42", nil)
	req.SetPathValue("id", id)
	if _, err := s.gzAuthorizeSession(req, http.MethodGet); err != nil {
		t.Fatalf("同一任务下操作员应可操作 agent 会话: %v", err)
	}
	reqBad := httptest.NewRequest(http.MethodGet, "/api/security/godzilla/sessions/"+id+"/basics?taskId=43", nil)
	reqBad.SetPathValue("id", id)
	if _, err := s.gzAuthorizeSession(reqBad, http.MethodGet); err == nil {
		t.Fatal("跨任务访问 agent 会话应被拒绝")
	}
}
