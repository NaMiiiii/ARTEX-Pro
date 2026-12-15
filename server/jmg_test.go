package server

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func baseJmgReq() jmgGenerateRequest {
	return jmgGenerateRequest{
		ToolType: "Godzilla", ServerType: "Tomcat", ShellType: "Filter",
		OutputFormat: "BASE64", GadgetType: "JDK_AbstractTranslet",
	}
}

func TestJmgValidateCombo(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*jmgGenerateRequest)
		wantOK bool
	}{
		{"合法基线", func(r *jmgGenerateRequest) {}, true},
		{"非法工具类型", func(r *jmgGenerateRequest) { r.ToolType = "Foo" }, false},
		{"非法输出格式", func(r *jmgGenerateRequest) { r.OutputFormat = "EXE" }, false},
		{"非法 gadget", func(r *jmgGenerateRequest) { r.GadgetType = "Foo" }, false},
		{"非法表达式", func(r *jmgGenerateRequest) { r.ExprEncoder = "Foo" }, false},
		{"JakartaFilter 仅 Tomcat", func(r *jmgGenerateRequest) { r.ShellType = "JakartaFilter"; r.ServerType = "WebLogic" }, false},
		{"Tomcat JakartaFilter 合法", func(r *jmgGenerateRequest) { r.ShellType = "JakartaFilter" }, true},
		{"Valve 仅 Tomcat", func(r *jmgGenerateRequest) { r.ShellType = "Valve"; r.ServerType = "Jetty" }, false},
		{"Tomcat Valve 合法", func(r *jmgGenerateRequest) { r.ShellType = "Valve" }, true},
		{"WF 仅 Godzilla", func(r *jmgGenerateRequest) {
			r.ToolType = "Behinder"
			r.ServerType = "SpringWebFlux"
			r.ShellType = "WFHandlerMethod"
		}, false},
		{"Godzilla SpringWebFlux WF 合法", func(r *jmgGenerateRequest) { r.ServerType = "SpringWebFlux"; r.ShellType = "WFHandlerMethod" }, true},
		{"非 Godzilla SpringWebFlux", func(r *jmgGenerateRequest) { r.ToolType = "AntSword"; r.ServerType = "SpringWebFlux" }, false},
		{"AntSword SpringMVC", func(r *jmgGenerateRequest) {
			r.ToolType = "AntSword"
			r.ServerType = "SpringMVC"
			r.ShellType = "Interceptor"
		}, false},
		{"Interceptor 仅 SpringMVC", func(r *jmgGenerateRequest) { r.ShellType = "Interceptor" }, false},
		{"SpringMVC Interceptor 合法", func(r *jmgGenerateRequest) { r.ServerType = "SpringMVC"; r.ShellType = "Interceptor" }, true},
		{"JAR_AGENT 仅 Tomcat/SpringMVC", func(r *jmgGenerateRequest) { r.OutputFormat = "JAR_AGENT"; r.ServerType = "Jetty" }, false},
		{"Tomcat JAR_AGENT 合法", func(r *jmgGenerateRequest) { r.OutputFormat = "JAR_AGENT" }, true},
		{"Tongweb 仅 Listener", func(r *jmgGenerateRequest) { r.ServerType = "Tongweb"; r.ShellType = "Filter" }, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := baseJmgReq()
			tc.mutate(&r)
			msg := jmgValidateCombo(&r)
			if (msg == "") != tc.wantOK {
				t.Fatalf("got msg=%q, wantOK=%v", msg, tc.wantOK)
			}
		})
	}
}

func TestJmgSafeArtifactID(t *testing.T) {
	for _, id := range []string{"0123456789abcdef", "deadbeefdeadbeef"} {
		if !jmgSafeArtifactID(id) {
			t.Fatalf("合法 id 被拒: %s", id)
		}
	}
	for _, id := range []string{"", "0123456789abcde", "0123456789abcdef0", "../etc/passwd", "ABCDEFGHIJKLMNOP", "0123456789abcdeg"} {
		if jmgSafeArtifactID(id) {
			t.Fatalf("非法 id 被接受: %s", id)
		}
	}
}

func TestJmgSafeFilename(t *testing.T) {
	cases := map[string]string{
		"jmg-abc.class":    "jmg-abc.class",
		"../../etc/passwd": "passwd",
		"a\"b\\c\r\nd.jsp": "a_b_c__d.jsp",
		"":                 "artifact.bin",
		"..":               "artifact.bin",
	}
	for in, want := range cases {
		got := jmgSafeFilename(in)
		if got != want {
			t.Fatalf("safeFilename(%q)=%q, want %q", in, got, want)
		}
	}
}

func TestJmgFindArtifact(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "deadbeefdeadbeef.class"), []byte("x"), 0o640)
	os.WriteFile(filepath.Join(dir, "deadbeefdeadbeef.class.meta"), []byte("jmg.class"), 0o640)
	os.Mkdir(filepath.Join(dir, "deadbeefdeadbeef.jar"), 0o750)

	p, ok := jmgFindArtifact(dir, "deadbeefdeadbeef")
	if !ok || !strings.HasSuffix(p, ".class") {
		t.Fatalf("应找到 .class，得到 p=%q ok=%v", p, ok)
	}
	name := jmgArtifactFilename(p, "deadbeefdeadbeef")
	if name != "jmg.class" {
		t.Fatalf("meta 文件名未读取: %q", name)
	}
	if _, ok := jmgFindArtifact(dir, "ffffffffffffffff"); ok {
		t.Fatal("不存在的 id 不应被找到")
	}
}

func TestJmgErrorMapping(t *testing.T) {
	if got := jmgErrorStatus(&jmgError{status: 400, msg: "x"}); got != 400 {
		t.Fatalf("status=%d", got)
	}
	if got := jmgErrorStatus(os.ErrNotExist); got != http.StatusInternalServerError {
		t.Fatalf("默认 status=%d", got)
	}
	if got := jmgPublicError(&jmgError{status: 403, msg: "无权访问该任务"}); got != "无权访问该任务" {
		t.Fatalf("msg=%q", got)
	}
	if got := jmgPublicError(os.ErrNotExist); got != "服务器内部错误" {
		t.Fatalf("默认 msg=%q", got)
	}
}

func TestJmgGenerateRequiresTask(t *testing.T) {
	// 无 DB 的最小 Server：generate 应在校验阶段即因缺 taskId 返回 400，不触碰 worker。
	s := &Server{}
	w := httptest.NewRecorder()
	body := strings.NewReader(`{"toolType":"Godzilla","serverType":"Tomcat","shellType":"Filter","outputFormat":"BASE64"}`)
	s.jmgGenerate(w, httptest.NewRequest(http.MethodPost, "/api/security/jmg/generate", body))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status=%d want 400; body=%s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "taskId") {
		t.Fatalf("应提示缺少 taskId: %s", w.Body.String())
	}
}

func TestJmgGenerateRejectsBadCombo(t *testing.T) {
	s := &Server{}
	w := httptest.NewRecorder()
	body := strings.NewReader(`{"taskId":"1","toolType":"Godzilla","serverType":"WebLogic","shellType":"JakartaFilter","outputFormat":"BASE64"}`)
	s.jmgGenerate(w, httptest.NewRequest(http.MethodPost, "/api/security/jmg/generate", body))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status=%d want 400; body=%s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "Jakarta") {
		t.Fatalf("应提示 Jakarta 限制: %s", w.Body.String())
	}
}

func TestJmgOptions(t *testing.T) {
	s := &Server{}
	w := httptest.NewRecorder()
	s.jmgOptions(w, httptest.NewRequest(http.MethodGet, "/api/security/jmg/options", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d", w.Code)
	}
	if !strings.Contains(w.Body.String(), "matrix") || !strings.Contains(w.Body.String(), "Godzilla") {
		t.Fatalf("options 缺字段: %s", w.Body.String())
	}
}
