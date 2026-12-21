package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestHostOfURL(t *testing.T) {
	cases := []struct {
		raw  string
		host string
		port int
	}{
		{"http://Example.COM/shell.jsp", "example.com", 80},
		{"https://app.example.com:8443/x?y=1", "app.example.com", 8443},
		{"https://app.example.com/x", "app.example.com", 443},
		{"not-a-url", "", 0},
	}
	for _, tc := range cases {
		h, p := hostOfURL(tc.raw)
		if h != tc.host || p != tc.port {
			t.Fatalf("hostOfURL(%q)=(%q,%d) want (%q,%d)", tc.raw, h, p, tc.host, tc.port)
		}
	}
}

func TestScopeAndCredentialMatching(t *testing.T) {
	if !scopeMatchesIP("10.0.0.0/24", "10.0.0.7") || scopeMatchesIP("10.0.0.0/24", "10.0.1.7") {
		t.Fatalf("cidr scope mismatch")
	}
	if !scopeMatchesIP("10.0.0.9", "10.0.0.9") || scopeMatchesIP("10.0.0.9", "10.0.0.8") {
		t.Fatalf("single ip scope mismatch")
	}
	scopes := []topoScope{
		{TaskID: 1, Kind: "cidr", Net: "10.0.0.0/24"},
		{TaskID: 2, Kind: "cidr", Net: "10.9.0.0/24"},
	}
	if !taskAllowsIP(scopes, 1, "10.0.0.7") {
		t.Fatalf("taskAllowsIP should allow in-cidr ip")
	}
	if taskAllowsIP(scopes, 1, "192.168.1.7") {
		t.Fatalf("taskAllowsIP must reject out-of-cidr ip")
	}
	if taskAllowsIP(scopes, 1, "10.9.0.7") {
		t.Fatalf("scopes are per-task isolated")
	}
	if !taskAllowsIP(nil, 1, "172.16.0.9") {
		t.Fatalf("task without ip/cidr scope should not restrict by ip")
	}
	if taskAllowsIP(scopes, 1, "host.docker.internal") {
		t.Fatalf("domain host is not an ip")
	}
	if !credMatchesHost("10.0.0.6", "10.0.0.6") || !credMatchesHost("http://10.0.0.6:8080", "10.0.0.6") {
		t.Fatalf("credential host matching failed")
	}
	if credMatchesHost("10.0.0.7", "10.0.0.6") || credMatchesHost("", "10.0.0.6") {
		t.Fatalf("credential domain should not match unrelated host")
	}
}

// 没有任何服务器权限证据（会话 / 取得权限类发现）时输出空拓扑；
// 账号与资产不生成节点，只计入 summary 的过滤数量。
func TestBuildTopologyEmptyWithoutPermission(t *testing.T) {
	tasks := []topoTask{{ID: 3, TargetIPs: []string{"10.0.0.5"}}}
	scopes := []topoScope{{TaskID: 3, Kind: "cidr", Net: "10.0.0.0/24"}}
	findings := []topoFinding{{
		TaskID: 3, ID: 1, Name: "未授权访问 README.md 泄露测试账号", Summary: "泄露了登录凭据", AssetIPs: []string{"10.0.0.5"},
	}}
	creds := []topoCred{{TaskID: 3, Domain: "10.0.0.5", Username: "alice", Source: "user"}}
	res := buildTopology(tasks, scopes, nil, findings, nil, creds)
	if len(res.Nodes) != 0 || len(res.Edges) != 0 {
		t.Fatalf("expected empty topology, got %+v", res)
	}
	if res.Nodes == nil || res.Edges == nil {
		t.Fatalf("nodes/edges must be non-nil slices for stable JSON")
	}
	if res.Summary.FilteredCredentials != 1 {
		t.Fatalf("filtered credentials=%d want 1", res.Summary.FilteredCredentials)
	}
	if strings.Contains(topoMustJSON(t, res), "password") || strings.Contains(topoMustJSON(t, res), "alice") {
		t.Fatalf("topology must not expose accounts: %s", topoMustJSON(t, res))
	}
}

// 严格范围：只包含入口机器与经横向移动成功取得权限的机器；
// 授权外主机、无权限证据的资产与账号都不进图；边带方向并标注横向方式。
func TestBuildTopologyLateralScopeAndFiltering(t *testing.T) {
	t0 := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	tasks := []topoTask{{ID: 3, TargetIPs: []string{"10.0.0.5"}}}
	scopes := []topoScope{{TaskID: 3, Kind: "cidr", Net: "10.0.0.0/24"}}
	sessions := []topoSession{
		{TaskID: 3, Host: "10.0.0.5", URL: "http://10.0.0.5:8080/uploads/a.php", Payload: "PHP_XOR_BASE64", SessionID: "gz-entry", Live: true, At: t0},
		// 同一入口主机的历史记录（同一 URL 去重）
		{TaskID: 3, Host: "10.0.0.5", URL: "http://10.0.0.5:8080/uploads/a.php", Payload: "PHP_XOR_BASE64", At: t0.Add(2 * time.Minute)},
		// 横向取得权限的内网机器（历史记录）
		{TaskID: 3, Host: "10.0.0.6", URL: "http://10.0.0.6/uploads/b.php", Payload: "PHP_XOR_BASE64", At: t0.Add(10 * time.Minute)},
		// 授权范围外的会话：不进入拓扑
		{TaskID: 3, Host: "192.168.1.50", URL: "http://192.168.1.50/x.php", At: t0.Add(20 * time.Minute)},
		// 非 IP 主机（域名型）：不是内网机器
		{TaskID: 3, Host: "host.docker.internal", URL: "http://host.docker.internal:18083/shell.php", At: t0},
	}
	findings := []topoFinding{
		{TaskID: 3, ID: 100, Name: "企业门户 upload.php 任意文件上传导致远程代码执行并取得服务器权限", Summary: "上传 webshell 后取得 uid=0 权限", AssetIPs: []string{"10.0.0.5"}, At: t0},
		{TaskID: 3, ID: 101, Name: "未授权访问 README.md 泄露账号", Summary: "泄露账号密码", AssetIPs: []string{"10.0.0.5"}, At: t0},
		{TaskID: 3, ID: 102, Name: "内网 HR 系统 upload.php 任意文件上传导致远程代码执行（RCE）", Summary: "通过内网 HR 后台上传 webshell 取得服务器权限", AssetIPs: []string{"10.0.0.6"}, At: t0.Add(9 * time.Minute)},
	}
	texts := []topoText{
		{TaskID: 3, ID: 1, At: t0.Add(time.Minute), Text: `{"detail":"在 10.0.0.5 上执行 id 与 hostname，hostname 输出：entry-web，uid=0(root)@entry-web"}`},
		{TaskID: 3, ID: 2, At: t0.Add(8 * time.Minute), Text: `{"detail":"在 10.0.0.5 的 webshell 中读取 intranet_config.php，发现内网 HR 系统 10.0.0.6 的账号 hr_admin；用该账号登录 10.0.0.6 后台并上传 webshell，建立哥斯拉会话取得服务器权限，hostname=intranet-hr"}`},
	}
	creds := []topoCred{
		{TaskID: 3, Domain: "10.0.0.5", Username: "portal_admin", Source: "user"},
		{TaskID: 3, Domain: "10.0.0.6", Username: "hr_admin", Source: "agent"},
	}
	res := buildTopology(tasks, scopes, sessions, findings, texts, creds)

	if res.Summary.Machines != 2 || res.Summary.Entry != 1 || res.Summary.Lateral != 1 {
		t.Fatalf("summary=%+v nodes=%+v", res.Summary, res.Nodes)
	}
	if res.Summary.FilteredCredentials != 2 {
		t.Fatalf("accounts must be filtered out of graph, summary=%+v", res.Summary)
	}
	byID := map[string]topoNode{}
	for _, n := range res.Nodes {
		byID[n.ID] = n
	}
	if len(byID) != 2 {
		t.Fatalf("only entry + lateral machines should be present: %+v", res.Nodes)
	}
	entry, ok := byID["host:10.0.0.5"]
	if !ok || entry.Role != "entry" || entry.IP != "10.0.0.5" || entry.Hostname != "entry-web" {
		t.Fatalf("entry node wrong: %+v ok=%v", entry, ok)
	}
	if !strings.HasPrefix(entry.Access, "入口突破：") || !strings.Contains(entry.Access, "任意文件上传") {
		t.Fatalf("entry access wrong: %q", entry.Access)
	}
	lateral, ok := byID["host:10.0.0.6"]
	if !ok || lateral.Role != "lateral" || lateral.IP != "10.0.0.6" || lateral.Hostname != "intranet-hr" {
		t.Fatalf("lateral node wrong: %+v ok=%v", lateral, ok)
	}
	if !strings.HasPrefix(lateral.Access, "横向移动：") {
		t.Fatalf("lateral access wrong: %q", lateral.Access)
	}
	// 只应有一条有向边：入口 → 横向机器，方向不能反。
	if len(res.Edges) != 1 {
		t.Fatalf("edges=%+v want 1", res.Edges)
	}
	e := res.Edges[0]
	if e.Source != "host:10.0.0.5" || e.Target != "host:10.0.0.6" || e.Rel != "lateral" {
		t.Fatalf("edge wrong: %+v", e)
	}
	if !strings.Contains(e.Label, "凭据复用") {
		t.Fatalf("lateral edge should carry credential-reuse label, got %q", e.Label)
	}
	// 输出不含账号 / 密码等敏感信息。
	raw := topoMustJSON(t, res)
	for _, banned := range []string{"password", "hr_admin", "portal_admin"} {
		if strings.Contains(raw, banned) {
			t.Fatalf("topology JSON must not contain %q: %s", banned, raw)
		}
	}
}

// 主机名按「就近 IP」归属：同一段证据同时提及入口与内网目标时，各自的 hostname 不应串台。
func TestHostnameAttributionNearestIP(t *testing.T) {
	votes := hostVotes{}
	allowed := map[string]bool{"10.0.0.5": true, "10.0.0.6": true}
	text := "入口 10.0.0.5 执行 hostname 得到 hostname=entry-web；内网 10.0.0.6 登录后执行 hostname=intranet-hr，uid=0(root)@intranet-hr"
	addHostnameVotes(votes, text, allowed, "")
	if got := pickHostname(votes["10.0.0.5"]); got != "entry-web" {
		t.Fatalf("10.0.0.5 hostname=%q want entry-web (votes=%v)", got, votes["10.0.0.5"])
	}
	if got := pickHostname(votes["10.0.0.6"]); got != "intranet-hr" {
		t.Fatalf("10.0.0.6 hostname=%q want intranet-hr (votes=%v)", got, votes["10.0.0.6"])
	}
	// 非主机名候选（文件后缀 / 停用词 / IP）必须被过滤。
	for _, bad := range []string{"upload.php", "index.html", "of", "localhost", "10.0.0.5"} {
		if validHostname(bad) {
			t.Fatalf("%q must not be accepted as hostname", bad)
		}
	}
}

// 没有任务目标 IP 时，最早取得权限的机器作为入口；后取得权限的机器横向边指向它。
func TestBuildTopologyEntryFallbackAndParentPreference(t *testing.T) {
	t0 := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	tasks := []topoTask{{ID: 7}}
	scopes := []topoScope{{TaskID: 7, Kind: "cidr", Net: "10.1.0.0/24"}}
	sessions := []topoSession{
		// 任务未带目标 IP，但 10.1.0.20 先取得权限 → 入口
		{TaskID: 7, Host: "10.1.0.20", URL: "http://10.1.0.20/s.php", At: t0},
		{TaskID: 7, Host: "10.1.0.30", URL: "http://10.1.0.30/s.php", At: t0.Add(5 * time.Minute)},
		{TaskID: 7, Host: "10.1.0.40", URL: "http://10.1.0.40/s.php", At: t0.Add(10 * time.Minute)},
	}
	texts := []topoText{
		// 10.1.0.40 的证据只提及 10.1.0.30，因此它的父节点应为 10.1.0.30（而不是入口）
		{TaskID: 7, ID: 1, At: t0.Add(9 * time.Minute), Text: `{"detail":"从 10.1.0.30 读取配置后发现 10.1.0.40，并上传 webshell 取得权限"}`},
	}
	res := buildTopology(tasks, scopes, sessions, nil, texts, nil)
	byID := map[string]topoNode{}
	for _, n := range res.Nodes {
		byID[n.ID] = n
	}
	if byID["host:10.1.0.20"].Role != "entry" || byID["host:10.1.0.30"].Role != "lateral" || byID["host:10.1.0.40"].Role != "lateral" {
		t.Fatalf("roles wrong: %+v", res.Nodes)
	}
	edges := map[string]topoEdge{}
	for _, e := range res.Edges {
		edges[e.Source+"->"+e.Target] = e
	}
	if _, ok := edges["host:10.1.0.20->host:10.1.0.30"]; !ok {
		t.Fatalf("lateral 10.1.0.30 should come from entry 10.1.0.20: %+v", res.Edges)
	}
	if _, ok := edges["host:10.1.0.30->host:10.1.0.40"]; !ok {
		t.Fatalf("lateral 10.1.0.40 should come from 10.1.0.30: %+v", res.Edges)
	}
	if len(res.Edges) != 2 {
		t.Fatalf("edges=%+v want 2", res.Edges)
	}
}

func TestBuildTopologyTruncatesAtNodeCap(t *testing.T) {
	t0 := time.Now()
	var sessions []topoSession
	for i := 0; i < topoMaxNodes+30; i++ {
		ip := fmt.Sprintf("10.2.%d.%d", i/200, i%200+1)
		sessions = append(sessions, topoSession{TaskID: 1, Host: ip, URL: "http://" + ip + "/s.php", At: t0.Add(time.Duration(i) * time.Second)})
	}
	res := buildTopology([]topoTask{{ID: 1}}, nil, sessions, nil, nil, nil)
	if len(res.Nodes) != topoMaxNodes {
		t.Fatalf("nodes=%d want cap %d", len(res.Nodes), topoMaxNodes)
	}
	if !res.Summary.Truncated {
		t.Fatalf("truncated flag should be set")
	}
	if len(res.Edges) > topoMaxEdges {
		t.Fatalf("edges=%d exceed cap %d", len(res.Edges), topoMaxEdges)
	}
	// 截断后边的两端必须都存在于节点中。
	kept := map[string]bool{}
	for _, n := range res.Nodes {
		kept[n.ID] = true
	}
	for _, e := range res.Edges {
		if !kept[e.Source] || !kept[e.Target] {
			t.Fatalf("dangling edge after truncation: %+v", e)
		}
	}
}

func TestIntranetTopologyHandler(t *testing.T) {
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		t.Skipf("postgres unavailable (%v)", err)
	}
	t.Cleanup(func() { m.Close() })
	s := &Server{m: m}

	// 不存在的任务 → 404；非法 task_id → 400。
	rec := httptest.NewRecorder()
	s.intranetTopology(rec, httptest.NewRequest(http.MethodGet, "/api/security/intranet/topology?task_id=999999999", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("missing task status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	s.intranetTopology(rec, httptest.NewRequest(http.MethodGet, "/api/security/intranet/topology?task_id=abc", nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad task_id status=%d body=%s", rec.Code, rec.Body.String())
	}

	// 准备一个任务 + 授权范围 + 活跃会话（内存）+ 取得权限类发现 + 事实证据（主机名）。
	expID, err := m.pg.CreateExploration("topo-http", "goal")
	if err != nil {
		t.Fatal(err)
	}
	var taskID int64
	if err := m.pg.QueryRow(`INSERT INTO tasks (name, description, goal, exploration_id) VALUES ('topo-http','对 http://10.9.0.5:8080 系统进行渗透测试','拿到服务器权限',$1) RETURNING id`, expID).Scan(&taskID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = m.pg.Exec(`DELETE FROM findings WHERE task_id=$1`, taskID)
		_, _ = m.pg.Exec(`DELETE FROM task_credentials WHERE task_id=$1`, taskID)
		_, _ = m.pg.Exec(`DELETE FROM tasks WHERE id=$1`, taskID)
		_, _ = m.pg.Exec(`DELETE FROM explorations WHERE id=$1`, expID)
	})
	if _, err := m.pg.Exec(`INSERT INTO task_scope (task_id, kind, net) VALUES ($1, 'cidr', '10.9.0.0/24')`, taskID); err != nil {
		t.Fatal(err)
	}
	var findingID int64
	if err := m.pg.QueryRow(`INSERT INTO findings (task_id, name, summary, asset_ids) VALUES ($1, 'upload.php 任意文件上传导致远程代码执行并取得服务器权限', '上传 webshell 取得服务器权限', '[]'::jsonb) RETURNING id`, taskID).Scan(&findingID); err != nil {
		t.Fatal(err)
	}
	if _, err := m.pg.Exec(`INSERT INTO exploration_nodes (exploration_id, kind, payload) VALUES ($1, 'fact', $2::jsonb)`, expID, `{"detail":"在 10.9.0.5 执行 hostname，hostname=web-9，uid=0(root)@web-9"}`); err != nil {
		t.Fatal(err)
	}
	if _, err := m.pg.Exec(`INSERT INTO task_credentials (task_id, domain, username, password, source) VALUES ($1, '10.9.0.5', 'tester', 'Secret#123', 'user')`, taskID); err != nil {
		t.Fatal(err)
	}

	sessID := "test-topo-session"
	gzSessions.Lock()
	gzSessions.items[sessID] = gzSessionMeta{
		ID: sessID, Owner: gzOwnerAgent, TaskID: taskID, TargetURL: "http://10.9.0.5:8080/shell.jsp",
		Payload: "PHP_XOR_BASE64", CreatedAt: time.Now(),
	}
	gzSessions.Unlock()
	t.Cleanup(func() {
		gzSessions.Lock()
		delete(gzSessions.items, sessID)
		gzSessions.Unlock()
	})

	rec = httptest.NewRecorder()
	s.intranetTopology(rec, httptest.NewRequest(http.MethodGet, "/api/security/intranet/topology?task_id="+strconv.FormatInt(taskID, 10), nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("topology status=%d body=%s", rec.Code, rec.Body.String())
	}
	var res topoResult
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatalf("decode topology: %v body=%s", err, rec.Body.String())
	}
	if res.Summary.Machines != 1 || res.Summary.Entry != 1 || res.Summary.Lateral != 0 {
		t.Fatalf("unexpected summary=%+v nodes=%+v", res.Summary, res.Nodes)
	}
	if len(res.Nodes) != 1 || res.Nodes[0].IP != "10.9.0.5" || res.Nodes[0].Role != "entry" || res.Nodes[0].Hostname != "web-9" {
		t.Fatalf("entry node wrong: %+v", res.Nodes)
	}
	if res.Summary.FilteredCredentials != 1 {
		t.Fatalf("credential must be filtered from graph, summary=%+v", res.Summary)
	}
	if strings.Contains(rec.Body.String(), "Secret#123") || strings.Contains(rec.Body.String(), "password") {
		t.Fatalf("topology response leaks credential: %s", rec.Body.String())
	}
}

func topoMustJSON(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}
