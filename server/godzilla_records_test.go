package server

import (
	"strings"
	"testing"

	"github.com/wpsec/ARTEX-local/db"
)

func gzStrPtr(v string) *string { return &v }
func gzIntPtr(v int) *int       { return &v }
func gzInt64Ptr(v int64) *int64 { return &v }

func TestGodzillaApplyRecordUpdateKeepsUnsetFields(t *testing.T) {
	base := db.GodzillaRecordConnection{
		AssetID: 3, URL: "https://shell.example.com/gz", Pass: "p1", SecretKey: "k1",
		Payload: "JavaDynamicPayload", Cryption: "JAVA_AES_BASE64", Encoding: "GBK",
		Headers: "X-K9m2-Trace: 1", ConnTimeout: 8000, ReadTimeout: 9000,
		ProxyType: "NO_PROXY", Suffix: "jsp",
	}
	in, remark, assetChanged, err := gzApplyRecordUpdate(7, base, "旧备注", gzRecordUpdateRequest{
		Remark: gzStrPtr("  新备注  "),
	})
	if err != nil {
		t.Fatalf("仅改备注不应失败: %v", err)
	}
	if assetChanged {
		t.Fatal("未提交资产不应判定为目标变更")
	}
	if remark != "新备注" {
		t.Fatalf("remark=%q", remark)
	}
	if in.TaskID != 7 || in.AssetID != 3 || in.URL != base.URL || in.Pass != "p1" || in.SecretKey != "k1" ||
		in.Payload != base.Payload || in.Cryption != base.Cryption || in.Encoding != "GBK" ||
		in.Headers != base.Headers || in.ConnTimeout != 8000 || in.ReadTimeout != 9000 || in.Suffix != "jsp" {
		t.Fatalf("未提交字段被意外覆盖: %+v", in)
	}
}

func TestGodzillaApplyRecordUpdateAssetChangeOnlyMarksChanged(t *testing.T) {
	base := db.GodzillaRecordConnection{
		AssetID: 3, URL: "https://old.example.com/gz", Pass: "p", SecretKey: "k",
		Payload: "JavaDynamicPayload", Cryption: "JAVA_AES_BASE64",
	}
	if _, _, changed, err := gzApplyRecordUpdate(7, base, "", gzRecordUpdateRequest{AssetID: gzInt64Ptr(3)}); err != nil || changed {
		t.Fatalf("相同资产不应触发重解析: changed=%v err=%v", changed, err)
	}
	in, _, changed, err := gzApplyRecordUpdate(7, base, "", gzRecordUpdateRequest{AssetID: gzInt64Ptr(9)})
	if err != nil || !changed || in.AssetID != 9 {
		t.Fatalf("变更资产应触发重解析: changed=%v assetId=%d err=%v", changed, in.AssetID, err)
	}
	if in.URL != base.URL {
		t.Fatalf("URL 必须由调用方按新资产重新解析，helper 不应自行拼装: %q", in.URL)
	}
	if _, _, _, err := gzApplyRecordUpdate(7, base, "", gzRecordUpdateRequest{AssetID: gzInt64Ptr(0)}); err == nil {
		t.Fatal("资产 ID 非法应报错")
	}
}

func TestGodzillaApplyRecordUpdateValidation(t *testing.T) {
	base := db.GodzillaRecordConnection{
		AssetID: 3, URL: "https://shell.example.com/gz", Pass: "p", SecretKey: "k",
		Payload: "JavaDynamicPayload", Cryption: "JAVA_AES_BASE64", Encoding: "UTF-8", ProxyType: "NO_PROXY",
	}
	cases := []struct {
		name string
		req  gzRecordUpdateRequest
	}{
		{"清空密码", gzRecordUpdateRequest{Pass: gzStrPtr("")}},
		{"清空密钥", gzRecordUpdateRequest{SecretKey: gzStrPtr("")}},
		{"清空载荷", gzRecordUpdateRequest{Payload: gzStrPtr("  ")}},
		{"清空加密器", gzRecordUpdateRequest{Cryption: gzStrPtr("")}},
		{"备注超长", gzRecordUpdateRequest{Remark: gzStrPtr(strings.Repeat("a", 501))}},
		{"代理类型非法", gzRecordUpdateRequest{ProxyType: gzStrPtr("FTP")}},
		{"代理缺主机", gzRecordUpdateRequest{ProxyType: gzStrPtr("HTTP"), ProxyPort: gzIntPtr(8080)}},
		{"代理端口过低", gzRecordUpdateRequest{ProxyType: gzStrPtr("SOCKS"), ProxyHost: gzStrPtr("127.0.0.1"), ProxyPort: gzIntPtr(0)}},
		{"代理端口过高", gzRecordUpdateRequest{ProxyType: gzStrPtr("SOCKS"), ProxyHost: gzStrPtr("127.0.0.1"), ProxyPort: gzIntPtr(70000)}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, _, _, err := gzApplyRecordUpdate(7, base, "", tc.req); err == nil {
				t.Fatal("非法输入应被拒绝")
			}
		})
	}
}

func TestGodzillaApplyRecordUpdateNormalization(t *testing.T) {
	base := db.GodzillaRecordConnection{
		AssetID: 3, URL: "https://shell.example.com/gz", Pass: "p", SecretKey: "k",
		Payload: "JavaDynamicPayload", Cryption: "JAVA_AES_BASE64", Encoding: "GBK",
		ProxyType: "NO_PROXY", ProxyHost: "stale", ProxyPort: 8080,
	}
	in, _, _, err := gzApplyRecordUpdate(7, base, "", gzRecordUpdateRequest{
		Encoding: gzStrPtr(""), ProxyType: gzStrPtr(" socks "), ProxyHost: gzStrPtr(" 127.0.0.1 "),
		ProxyPort: gzIntPtr(1080), ConnTimeout: gzIntPtr(0), ReadTimeout: gzIntPtr(50),
	})
	if err != nil {
		t.Fatalf("合法代理配置被拒: %v", err)
	}
	if in.Encoding != "UTF-8" || in.ProxyType != "SOCKS" || in.ProxyHost != "127.0.0.1" || in.ProxyPort != 1080 {
		t.Fatalf("归一化结果异常: %+v", in)
	}
	if in.ConnTimeout != 15000 || in.ReadTimeout != 30000 {
		t.Fatalf("超时默认值异常: conn=%d read=%d", in.ConnTimeout, in.ReadTimeout)
	}
	in, _, _, err = gzApplyRecordUpdate(7, base, "", gzRecordUpdateRequest{
		ProxyType: gzStrPtr("NO_PROXY"), ProxyHost: gzStrPtr("127.0.0.1"), ProxyPort: gzIntPtr(1080),
		ConnTimeout: gzIntPtr(6000), ReadTimeout: gzIntPtr(999999),
	})
	if err != nil {
		t.Fatalf("关闭代理解析失败: %v", err)
	}
	if in.ProxyHost != "" || in.ProxyPort != 0 {
		t.Fatalf("NO_PROXY 应清空代理主机与端口: host=%q port=%d", in.ProxyHost, in.ProxyPort)
	}
	if in.ConnTimeout != 6000 || in.ReadTimeout != 120000 {
		t.Fatalf("超时钳制异常: conn=%d read=%d", in.ConnTimeout, in.ReadTimeout)
	}
}
