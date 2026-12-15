package agent

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	actool "github.com/Autumn-27/norma/tool"
)

type mockJmgBridge struct {
	called  int
	gotTask int64
	out     *JmgGenerateOutput
	err     error
}

func (m *mockJmgBridge) Generate(ctx context.Context, taskID int64, in JmgGenerateInput) (*JmgGenerateOutput, error) {
	m.called++
	m.gotTask = taskID
	return m.out, m.err
}

func withJmgBridge(t *testing.T, b JmgBridge) {
	t.Helper()
	prev := jmgBridge
	jmgBridge = b
	t.Cleanup(func() { jmgBridge = prev })
}

func callJmgTool(t *testing.T, ts *ToolSet, input string) string {
	t.Helper()
	tool := ts.jmgGenerate()
	res, err := tool.Call(context.Background(), json.RawMessage(input), nil)
	if err != nil {
		t.Fatalf("tool.Call error: %v", err)
	}
	return resultText(res)
}

func resultText(res actool.Result) string {
	b, err := json.Marshal(res)
	if err != nil {
		return ""
	}
	var envelope struct {
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
	}
	if json.Unmarshal(b, &envelope) == nil && len(envelope.Content) > 0 {
		return envelope.Content[0].Text
	}
	return string(b)
}

func TestJmgToolRequiresTaskContext(t *testing.T) {
	withJmgBridge(t, &mockJmgBridge{out: &JmgGenerateOutput{Format: "BASE64"}})
	ts := NewToolSet(nil, "worker") // taskID 默认 0
	out := callJmgTool(t, ts, `{"tool_type":"Godzilla","server_type":"Tomcat","shell_type":"Filter","output_format":"BASE64"}`)
	if !strings.Contains(out, "任务上下文") {
		t.Fatalf("应提示任务上下文: %s", out)
	}
}

func TestJmgToolBridgeUnavailable(t *testing.T) {
	withJmgBridge(t, nil)
	ts := NewToolSet(nil, "worker")
	ts.SetTaskID(42)
	out := callJmgTool(t, ts, `{"tool_type":"Godzilla","server_type":"Tomcat","shell_type":"Filter","output_format":"BASE64"}`)
	if !strings.Contains(out, "不可用") {
		t.Fatalf("应提示不可用: %s", out)
	}
}

func TestJmgToolGeneratesWithTask(t *testing.T) {
	mock := &mockJmgBridge{out: &JmgGenerateOutput{
		Format: "BASE64", Text: "yv66vgAA", ArtifactPath: "/data/tasks/42/jmg/abc.class",
		ConnectionInfo: map[string]any{"pass": "p", "key": "k"},
	}}
	withJmgBridge(t, mock)
	ts := NewToolSet(nil, "worker")
	ts.SetTaskID(42)
	out := callJmgTool(t, ts, `{"tool_type":"Godzilla","server_type":"Tomcat","shell_type":"Filter","output_format":"CLASS","pass":"p","key":"k"}`)
	if mock.called != 1 || mock.gotTask != 42 {
		t.Fatalf("bridge called=%d task=%d", mock.called, mock.gotTask)
	}
	var parsed JmgGenerateOutput
	if err := json.Unmarshal([]byte(out), &parsed); err != nil {
		t.Fatalf("结果非 JSON: %s / %v", out, err)
	}
	if parsed.Format != "BASE64" || parsed.Text != "yv66vgAA" || parsed.ArtifactPath == "" {
		t.Fatalf("结果异常: %+v", parsed)
	}
}

func TestJmgToolTruncatesLargePayload(t *testing.T) {
	mock := &mockJmgBridge{out: &JmgGenerateOutput{
		Format: "BASE64", Text: strings.Repeat("A", jmgMaxInlinePayload+1),
		ArtifactPath: "/data/tasks/42/jmg/big.txt",
	}}
	withJmgBridge(t, mock)
	ts := NewToolSet(nil, "worker")
	ts.SetTaskID(42)
	out := callJmgTool(t, ts, `{"tool_type":"Godzilla","server_type":"Tomcat","shell_type":"Filter","output_format":"BASE64"}`)
	if strings.Contains(out, strings.Repeat("A", 1000)) {
		t.Fatal("超长载荷未被截断")
	}
	if !strings.Contains(out, "已写入产物") {
		t.Fatalf("应提示产物路径: %s", out)
	}
}

func TestJmgToolInvalidJSON(t *testing.T) {
	withJmgBridge(t, &mockJmgBridge{})
	ts := NewToolSet(nil, "worker")
	ts.SetTaskID(42)
	out := callJmgTool(t, ts, `not-json`)
	if !strings.Contains(out, "参数无效") {
		t.Fatalf("应提示参数无效: %s", out)
	}
}
