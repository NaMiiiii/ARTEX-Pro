package agent

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	actool "github.com/Autumn-27/norma/tool"
	"github.com/wpsec/ARTEX-local/db"
)

type mockGodzillaBridge struct {
	openCalled    int
	gotTaskID     int64
	gotTarget     string
	gotAssetID    int64
	closeCalled   int
	filesCalled   int
	execCalled    int
	sqlCalled     int
	pluginsCalled int
	execOutput    string
	pluginErr     error
}

func (m *mockGodzillaBridge) SessionOpen(ctx context.Context, taskID int64, in GodzillaSessionOpenInput,
	targetURL string, assetID int64, agentAuthorized bool) (*GodzillaSessionOutput, error) {
	m.openCalled++
	m.gotTaskID = taskID
	m.gotTarget = targetURL
	m.gotAssetID = assetID
	return &GodzillaSessionOutput{SessionID: "gz-mock", Connected: true, BasicsInfo: "Linux", Target: targetURL}, nil
}

func (m *mockGodzillaBridge) SessionClose(ctx context.Context, taskID int64, sessionID string) (bool, error) {
	m.closeCalled++
	return true, nil
}

func (m *mockGodzillaBridge) Files(ctx context.Context, taskID int64, sessionID string, in GodzillaFilesInput) (map[string]any, error) {
	m.filesCalled++
	return map[string]any{"files": []any{map[string]any{"path": "/tmp"}}}, nil
}

func (m *mockGodzillaBridge) Exec(ctx context.Context, taskID int64, sessionID, command string) (string, error) {
	m.execCalled++
	return m.execOutput, nil
}

func (m *mockGodzillaBridge) SQL(ctx context.Context, taskID int64, sessionID string, in GodzillaSQLInput) (map[string]any, error) {
	m.sqlCalled++
	return map[string]any{"columns": []any{"id"}, "rows": []any{[]any{"1"}}}, nil
}

func (m *mockGodzillaBridge) Plugins(ctx context.Context, taskID int64, sessionID string, in GodzillaPluginsInput) (map[string]any, error) {
	m.pluginsCalled++
	if m.pluginErr != nil {
		return nil, m.pluginErr
	}
	return map[string]any{"plugins": []any{}}, nil
}

func (m *mockGodzillaBridge) Records(ctx context.Context, taskID int64) ([]map[string]any, error) {
	return []map[string]any{{
		"id": "1", "taskId": "1", "assetId": int64(0), "url": "http://example/a.jsp",
		"payload": "JavaDynamicPayload", "cryption": "JAVA_AES_BASE64",
		"encoding": "UTF-8", "proxyType": "NO_PROXY", "proxyHost": "", "proxyPort": 0,
		"suffix": "", "remark": "", "createdAt": "2026-12-15T00:00:00Z", "updatedAt": "2026-12-15T00:00:00Z",
	}}, nil
}

func (m *mockGodzillaBridge) RecordConnect(ctx context.Context, taskID int64, recordID int64) (*GodzillaSessionOutput, error) {
	return &GodzillaSessionOutput{SessionID: "gz-mock-2", Connected: true, Target: "http://example/a.jsp",
		Payload: "JavaDynamicPayload", Cryption: "JAVA_AES_BASE64"}, nil
}

func withGodzillaBridge(t *testing.T, b GodzillaBridge) {
	t.Helper()
	prev := godzillaBridge
	godzillaBridge = b
	t.Cleanup(func() { godzillaBridge = prev })
}

func mustCallGodzilla(t *testing.T, tool actool.CoreTool, ctx context.Context, input string) actool.Result {
	t.Helper()
	res, err := tool.Call(ctx, json.RawMessage(input), nil)
	if err != nil {
		t.Fatalf("tool.Call error: %v", err)
	}
	return res
}

func TestGodzillaSessionOpenRequiresRedTeamContext(t *testing.T) {
	withGodzillaBridge(t, &mockGodzillaBridge{})
	ts := NewToolSet(nil, "worker")
	ts.SetTaskID(42)
	out := resultText(mustCallGodzilla(t, ts.godzillaSessionOpen(), context.Background(),
		`{"pass":"p","secret_key":"k","payload":"JavaDynamicPayload","cryption":"JAVA_AES_BASE64"}`))
	if !strings.Contains(out, "红队专项") {
		t.Fatalf("应提示授权门槛: %s", out)
	}
}

func TestGodzillaSessionOpenApprovedProfile(t *testing.T) {
	mock := &mockGodzillaBridge{}
	withGodzillaBridge(t, mock)
	ts := NewToolSet(nil, "worker")
	ts.SetTaskID(42)
	ts.as = &db.AssetStore{}
	ts.SetApprovedTaskServices([]approvedTaskService{{
		Host: "shell.example.com", Port: 443, Scheme: "https",
	}})
	ctx := WithRunInfo(context.Background(), RunInfo{NetworkRestricted: true, EgressProxy: "http://127.0.0.1:43111"})
	out := resultText(mustCallGodzilla(t, ts.godzillaSessionOpen(), ctx,
		`{"profile":1,"pass":"p","secret_key":"k","payload":"JavaDynamicPayload","cryption":"JAVA_AES_BASE64"}`))
	if mock.openCalled != 1 || mock.gotTaskID != 42 || mock.gotTarget != "https://shell.example.com/" {
		t.Fatalf("bridge called=%d task=%d target=%q out=%s", mock.openCalled, mock.gotTaskID, mock.gotTarget, out)
	}
	if !strings.Contains(out, "gz-mock") {
		t.Fatalf("结果缺 session_id: %s", out)
	}
}

func TestGodzillaToolsBridgeCalls(t *testing.T) {
	mock := &mockGodzillaBridge{execOutput: "uid=0(root)"}
	withGodzillaBridge(t, mock)
	ts := NewToolSet(nil, "worker")
	ts.SetTaskID(42)

	_ = resultText(mustCallGodzilla(t, ts.godzillaSessionClose(), context.Background(), `{"session_id":"gz-mock"}`))
	_ = resultText(mustCallGodzilla(t, ts.godzillaFiles(), context.Background(), `{"session_id":"gz-mock","op":"list","path":"/"}`))
	_ = resultText(mustCallGodzilla(t, ts.godzillaExec(), context.Background(), `{"session_id":"gz-mock","command":"id"}`))
	_ = resultText(mustCallGodzilla(t, ts.godzillaSQL(), context.Background(), `{"session_id":"gz-mock","sql":"select 1"}`))

	if mock.closeCalled != 1 || mock.filesCalled != 1 || mock.execCalled != 1 || mock.sqlCalled != 1 {
		t.Fatalf("bridge calls close=%d files=%d exec=%d sql=%d",
			mock.closeCalled, mock.filesCalled, mock.execCalled, mock.sqlCalled)
	}
}

func TestGodzillaPluginsDisabled(t *testing.T) {
	withGodzillaBridge(t, &mockGodzillaBridge{pluginErr: errors.New("插件未启用")})
	ts := NewToolSet(nil, "worker")
	ts.SetTaskID(42)
	out := resultText(mustCallGodzilla(t, ts.godzillaPlugins(), context.Background(),
		`{"session_id":"gz-mock","op":"invoke","name":"EvalCode"}`))
	if !strings.Contains(out, "插件未启用") {
		t.Fatalf("应返回插件禁用语义: %s", out)
	}
}
