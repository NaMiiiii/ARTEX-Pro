package server

// 安全管理 → 内网作战：内网横向拓扑（只读派生视图）。
//
// 展示范围严格限制为「入口机器 + 从入口机器出发、通过横向移动成功拿到服务器权限的机器」：
//  1. 机器必须存在「已取得服务器权限」的证据：该主机上存在成功的哥斯拉 webshell 会话
//     （内存活跃会话或 godzilla_records 历史记录），或经复核的「取得服务器权限 / 命令执行」类发现（findings）；
//  2. 机器必须落在对应任务的授权范围内（task_scope 的 ip / cidr），授权外主机不进入拓扑；
//  3. 仅接受 IPv4 字面量主机（域名型入口如 host.docker.internal 不属于内网机器，不进入拓扑）。
//
// 一切没有服务器权限证据的资产（域名 / 子域 / 端点 / 服务）与任务测试账号（task_credentials）
// 都不生成节点：资产与账号仅在 summary 中体现被过滤的数量，页面不返回任何凭据值。
//
// 节点（机器）：仅 IP、主机名、如何拿到服务器权限（access / access_detail）与证据引用；
// 边（横向路径 / 权限获取关系）：有向 source → target，方向为「已取得权限的机器 → 横向取得权限的机器」。
//
// 拓扑不建表、不依赖外部图库：输入由 handler 从现有表与内存会话注册表只读收集，
// 再交给纯函数 buildTopology 派生（便于单测）。

import (
	"encoding/json"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	topoMaxNodes = 200
	topoMaxEdges = 400
)

type topoNode struct {
	ID           string   `json:"id"`       // host:<ip>
	Type         string   `json:"type"`     // host
	IP           string   `json:"ip"`       // 机器 IP
	Hostname     string   `json:"hostname"` // 主机名（无法从证据解析时为空）
	Role         string   `json:"role"`     // entry（入口机器）| lateral（横向取得权限的机器）
	Access       string   `json:"access"`   // 如何拿到服务器权限
	AccessDetail string   `json:"access_detail,omitempty"`
	TaskID       string   `json:"task_id,omitempty"`
	Evidence     []string `json:"evidence,omitempty"`
}

type topoEdge struct {
	ID     string `json:"id"`
	Source string `json:"source"`
	Target string `json:"target"`
	Rel    string `json:"rel"`   // lateral（横向路径 / 权限获取关系）
	Label  string `json:"label"` // 该次横向移动如何取得服务器权限
}

type topoSummary struct {
	Machines            int  `json:"machines"`
	Entry               int  `json:"entry"`
	Lateral             int  `json:"lateral"`
	FilteredAssets      int  `json:"filtered_assets"`
	FilteredCredentials int  `json:"filtered_credentials"`
	Truncated           bool `json:"truncated"`
}

type topoResult struct {
	Nodes   []topoNode  `json:"nodes"`
	Edges   []topoEdge  `json:"edges"`
	Summary topoSummary `json:"summary"`
}

// 派生输入：先由数据库 / 内存会话收集，再交给纯函数 buildTopology 组装。

type topoScope struct {
	TaskID int64
	Kind   string
	Net    string // CIDR 或单个 IP
	Host   string // 域名范围（内网拓扑不使用，保留结构兼容）
}

type topoSession struct {
	TaskID    int64
	Host      string // 会话目标主机（由 TargetURL 解析）
	URL       string
	Payload   string
	Cryption  string
	SessionID string // 仅活跃内存会话有
	Live      bool
	At        time.Time
}

type topoFinding struct {
	TaskID   int64
	ID       int64
	AssetIPs []string // asset_ids 映射出的资产 IP（可能为空 / 多个）
	Name     string
	Summary  string
	Evidence string
	At       time.Time
}

type topoText struct {
	TaskID int64
	ID     int64
	Text   string // exploration_nodes(kind=fact) 的 payload 文本
	At     time.Time
}

type topoCred struct {
	TaskID   int64
	Domain   string
	Username string
	Source   string
}

type topoTask struct {
	ID        int64
	TargetIPs []string // 任务描述 / 目标中出现的 IP（入口机器候选）
}

// hostOfURL 从会话 / 记录 URL 中提取主机名与端口。
func hostOfURL(raw string) (host string, port int) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return "", 0
	}
	h := u.Hostname()
	if p := u.Port(); p != "" {
		port, _ = strconv.Atoi(p)
	} else if u.Scheme == "https" {
		port = 443
	} else {
		port = 80
	}
	return strings.ToLower(h), port
}

// canonicalIPv4 返回 IPv4 字面量的规范字符串；非 IPv4 返回空串（域名、IPv6 均不算内网机器）。
func canonicalIPv4(raw string) string {
	h := strings.TrimSpace(raw)
	if strings.HasPrefix(h, "[") && strings.HasSuffix(h, "]") {
		h = h[1 : len(h)-1]
	}
	ip := net.ParseIP(h)
	if ip == nil {
		return ""
	}
	v4 := ip.To4()
	if v4 == nil {
		return ""
	}
	return v4.String()
}

func scopeMatchesIP(netSpec, ip string) bool {
	ipv := net.ParseIP(canonicalIPv4(ip))
	if ipv == nil {
		return false
	}
	spec := strings.TrimSpace(netSpec)
	if strings.Contains(spec, "/") {
		_, cidr, err := net.ParseCIDR(spec)
		return err == nil && cidr.Contains(ipv)
	}
	return strings.EqualFold(strings.TrimSpace(spec), canonicalIPv4(ip))
}

// taskAllowsIP 判断 IP 是否落在任务授权范围内：任务存在 ip/cidr 范围时必须命中其一；
// 任务未配置 ip/cidr 范围（如仅有域名范围）时不按 IP 范围限制。
func taskAllowsIP(scopes []topoScope, taskID int64, ip string) bool {
	if canonicalIPv4(ip) == "" {
		return false
	}
	hasIPScope := false
	for _, s := range scopes {
		if s.TaskID != taskID || s.Net == "" {
			continue
		}
		hasIPScope = true
		if scopeMatchesIP(s.Net, ip) {
			return true
		}
	}
	return !hasIPScope
}

func credMatchesHost(domain, host string) bool {
	d := strings.ToLower(strings.TrimSpace(domain))
	if d == "" || host == "" {
		return false
	}
	if strings.Contains(d, "://") {
		if h, _ := hostOfURL(d); h != "" {
			d = h
		}
	}
	if i := strings.IndexByte(d, ':'); i > 0 {
		d = d[:i]
	}
	return host == d || strings.HasSuffix(host, "."+d)
}

// credAppliesToHost 判断任务是否登记过指向该机器的测试账号（用于标注横向边是否凭据复用）。
func credAppliesToHost(creds []topoCred, taskID int64, ip string) bool {
	for _, c := range creds {
		if c.TaskID != taskID {
			continue
		}
		if credMatchesHost(c.Domain, ip) {
			return true
		}
	}
	return false
}

// ---- 证据文本解析：IP 定位、主机名提取 ----

var (
	reIPv4           = regexp.MustCompile(`\b(?:\d{1,3}\.){3}\d{1,3}\b`)
	reHostnameAnchor = regexp.MustCompile(`(?i)hostname`)
	reHostnameTail   = regexp.MustCompile(`^(?:[^a-z0-9'\n]{0,6}(?:输出|结果|为|是)?[^a-z0-9'\n]{0,4})?["']?([a-z0-9][a-z0-9._-]{1,62})`)
	reHostnameAt     = regexp.MustCompile(`\)@([a-z0-9][a-z0-9.-]{1,62})`)
)

var hostnameStopwords = map[string]bool{
	"of": true, "the": true, "is": true, "and": true, "for": true, "to": true, "in": true, "on": true,
	"at": true, "by": true, "as": true, "or": true, "an": true, "be": true, "it": true, "not": true,
	"no": true, "yes": true, "true": true, "false": true, "name": true, "host": true, "hostname": true,
	"box": true, "ip": true, "address": true, "value": true, "result": true, "output": true, "command": true,
	"target": true, "server": true, "machine": true, "node": true, "unknown": true, "null": true,
	"none": true, "localhost": true, "localdomain": true, "cmd": true, "shell": true,
}

var hostnameBadSuffixes = []string{
	".php", ".phtml", ".jsp", ".jspx", ".asp", ".aspx", ".html", ".htm", ".js", ".css", ".txt",
	".json", ".sql", ".go", ".py", ".sh", ".yml", ".yaml", ".conf", ".ini", ".log", ".md",
	".jpg", ".jpeg", ".png", ".gif", ".zip", ".gz", ".tar", ".xml", ".env", ".bak", ".tmp",
	".pdf", ".doc", ".docx", ".xls", ".xlsx", ".csv", ".java", ".class", ".jar", ".c", ".h",
	".cpp", ".rb", ".pl", ".lua",
}

func validHostname(cand string) bool {
	c := strings.ToLower(strings.TrimRight(strings.TrimSpace(cand), "."))
	if len(c) < 2 || len(c) > 63 {
		return false
	}
	if canonicalIPv4(c) != "" || hostnameStopwords[c] {
		return false
	}
	if strings.HasPrefix(c, ".") || strings.HasPrefix(c, "-") || strings.HasSuffix(c, "-") || strings.Contains(c, "..") {
		return false
	}
	for _, suf := range hostnameBadSuffixes {
		if strings.HasSuffix(c, suf) {
			return false
		}
	}
	// 纯数字 / 点分数字（非合法 IP）不当作主机名。
	if strings.Trim(c, "0123456789.-") == "" {
		return false
	}
	return true
}

type ipHit struct {
	ip  string
	pos int
}

func findIPv4(text string) []ipHit {
	var out []ipHit
	for _, m := range reIPv4.FindAllStringIndex(text, -1) {
		raw := text[m[0]:m[1]]
		if c := canonicalIPv4(raw); c != "" && c == raw {
			out = append(out, ipHit{ip: c, pos: m[0]})
		}
	}
	return out
}

type hostnameHit struct {
	value  string
	pos    int
	weight int
}

func hostnameHits(text string) []hostnameHit {
	var out []hostnameHit
	// 每个 hostname 锚点独立向后解析候选，避免前一个无效候选吞掉后一个 hostname= 片段。
	for _, m := range reHostnameAnchor.FindAllStringIndex(text, -1) {
		end := m[1] + 64
		if end > len(text) {
			end = len(text)
		}
		tail := text[m[1]:end]
		if sm := reHostnameTail.FindStringSubmatchIndex(tail); len(sm) >= 4 {
			v := strings.ToLower(strings.TrimRight(tail[sm[2]:sm[3]], "."))
			if validHostname(v) {
				out = append(out, hostnameHit{value: v, pos: m[1] + sm[2], weight: 2})
			}
		}
	}
	for _, m := range reHostnameAt.FindAllStringSubmatchIndex(text, -1) {
		if len(m) < 4 {
			continue
		}
		v := strings.ToLower(strings.TrimRight(text[m[2]:m[3]], "."))
		if validHostname(v) {
			out = append(out, hostnameHit{value: v, pos: m[2], weight: 3})
		}
	}
	return out
}

// nearestAllowedIP 把 pos 处提取到的主机名归属到机器：优先取 pos 之前最近的授权内 IP
// （证据通常写作「在 <IP> 上执行 hostname 得到 <主机名>」），没有再取之后最近的 IP；限定最大距离。
func nearestAllowedIP(hits []ipHit, pos int, allowed map[string]bool, maxDist int) string {
	bestBefore, distBefore := "", 0
	bestAfter, distAfter := "", 0
	for _, h := range hits {
		if !allowed[h.ip] {
			continue
		}
		if h.pos <= pos {
			d := pos - h.pos
			if maxDist > 0 && d > maxDist {
				continue
			}
			if bestBefore == "" || d < distBefore {
				bestBefore, distBefore = h.ip, d
			}
		} else {
			d := h.pos - pos
			if maxDist > 0 && d > maxDist {
				continue
			}
			if bestAfter == "" || d < distAfter {
				bestAfter, distAfter = h.ip, d
			}
		}
	}
	if bestBefore != "" {
		return bestBefore
	}
	return bestAfter
}

type hostVotes map[string]map[string]int // ip -> hostname -> 权重

// addHostnameVotes 从证据文本中提取主机名并按「就近 IP」归属到机器；
// 文本中没有可归属的 IP 时回落到 defaultIP（例如只涉及一台机器的任务、或发现已由资产映射到某机器）。
func addHostnameVotes(votes hostVotes, text string, allowed map[string]bool, defaultIP string) {
	hits := hostnameHits(text)
	if len(hits) == 0 {
		return
	}
	ips := findIPv4(text)
	for _, h := range hits {
		ip := nearestAllowedIP(ips, h.pos, allowed, 400)
		if ip == "" {
			ip = defaultIP
		}
		if ip == "" {
			continue
		}
		if votes[ip] == nil {
			votes[ip] = map[string]int{}
		}
		votes[ip][h.value] += h.weight
	}
}

func pickHostname(m map[string]int) string {
	if len(m) == 0 {
		return ""
	}
	type kv struct {
		k string
		v int
	}
	list := make([]kv, 0, len(m))
	for k, v := range m {
		list = append(list, kv{k, v})
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].v != list[j].v {
			return list[i].v > list[j].v
		}
		return list[i].k < list[j].k
	})
	return list[0].k
}

// ---- 权限证据判定 ----

var topoAccessKeywords = []string{
	"服务器权限", "系统权限", "命令执行", "代码执行", "远程执行", "rce",
	"getshell", "webshell", "web shell", "shell 权限", "shell权限",
}

// findingClaimsServerAccess 判断发现是否声明已取得服务器权限（命令执行 / webshell / RCE）。
func findingClaimsServerAccess(f topoFinding) bool {
	s := strings.ToLower(f.Name + " " + f.Summary)
	for _, kw := range topoAccessKeywords {
		if strings.Contains(s, kw) {
			return true
		}
	}
	return false
}

// findingHostIP 解析发现归属的机器 IP：资产映射唯一且在授权范围内时优先采用；
// 否则取发现标题 / 摘要中出现的唯一授权内 IP；多 IP 无法唯一归属时不采用。
func findingHostIP(scopes []topoScope, f topoFinding) string {
	var assetIPs []string
	for _, raw := range f.AssetIPs {
		ip := canonicalIPv4(raw)
		if ip == "" || !taskAllowsIP(scopes, f.TaskID, ip) {
			continue
		}
		if !containsString(assetIPs, ip) {
			assetIPs = append(assetIPs, ip)
		}
	}
	if len(assetIPs) == 1 {
		return assetIPs[0]
	}
	seen := map[string]bool{}
	var textIPs []string
	for _, hit := range findIPv4(f.Name + "\n" + f.Summary) {
		if !taskAllowsIP(scopes, f.TaskID, hit.ip) || seen[hit.ip] {
			continue
		}
		seen[hit.ip] = true
		textIPs = append(textIPs, hit.ip)
	}
	if len(textIPs) == 1 {
		return textIPs[0]
	}
	return ""
}

// ---- 拓扑派生（纯函数） ----

type topoHostAcc struct {
	ip       string
	taskID   int64
	firstAt  time.Time
	live     bool
	sessions []topoSession
	seenURL  map[string]bool
	findings []topoFinding
	hostname string
}

type topoHostKey struct {
	taskID int64
	ip     string
}

// buildTopology 派生内网横向拓扑：
//   - 机器 = 取得服务器权限证据（会话 / 发现）且落在任务授权范围内的 IPv4 主机；
//   - 入口机器 = 任务目标中的授权内 IP（已取得权限）否则最早取得权限的机器；
//   - 其余机器 = 横向取得权限的机器，边 parent → machine 表示横向路径 / 权限获取关系；
//   - 其余资产（域名 / 服务 / 端点）与账号一律不进入图，只在 summary 里计数。
func buildTopology(tasks []topoTask, scopes []topoScope, sessions []topoSession, findings []topoFinding, texts []topoText, creds []topoCred) topoResult {
	res := topoResult{Nodes: []topoNode{}, Edges: []topoEdge{}}
	taskByID := map[int64]topoTask{}
	for _, t := range tasks {
		if t.ID > 0 {
			taskByID[t.ID] = t
		}
	}
	if len(taskByID) == 0 {
		return res
	}

	hosts := map[topoHostKey]*topoHostAcc{}
	hostFor := func(taskID int64, ip string) *topoHostAcc {
		k := topoHostKey{taskID, ip}
		if acc, ok := hosts[k]; ok {
			return acc
		}
		acc := &topoHostAcc{ip: ip, taskID: taskID, seenURL: map[string]bool{}}
		hosts[k] = acc
		return acc
	}
	noteTime := func(acc *topoHostAcc, at time.Time) {
		if at.IsZero() {
			return
		}
		if acc.firstAt.IsZero() || at.Before(acc.firstAt) {
			acc.firstAt = at
		}
	}

	// 1) 会话证据：成功的哥斯拉 webshell 会话（活跃内存 + 历史记录）→ 已取得服务器权限。
	for _, ss := range sessions {
		if _, ok := taskByID[ss.TaskID]; !ok {
			continue
		}
		h := strings.TrimSpace(ss.Host)
		if h == "" {
			h, _ = hostOfURL(ss.URL)
		}
		ip := canonicalIPv4(h)
		if ip == "" || !taskAllowsIP(scopes, ss.TaskID, ip) {
			continue
		}
		acc := hostFor(ss.TaskID, ip)
		if ss.Live {
			acc.live = true
		}
		noteTime(acc, ss.At)
		key := strings.ToLower(strings.TrimSpace(ss.URL))
		if !acc.seenURL[key] {
			acc.seenURL[key] = true
			acc.sessions = append(acc.sessions, ss)
		}
	}

	// 2) 发现证据：经复核声称取得服务器权限 / 命令执行的 finding。
	for _, f := range findings {
		if _, ok := taskByID[f.TaskID]; !ok {
			continue
		}
		if !findingClaimsServerAccess(f) {
			continue
		}
		ip := findingHostIP(scopes, f)
		if ip == "" {
			continue
		}
		acc := hostFor(f.TaskID, ip)
		noteTime(acc, f.At)
		acc.findings = append(acc.findings, f)
	}

	if len(hosts) == 0 {
		res.Summary.FilteredCredentials = len(creds)
		return res
	}

	// 3) 每个任务的机器集合（按取得权限时间升序）与入口机器。
	taskHosts := map[int64][]*topoHostAcc{}
	for _, acc := range hosts {
		taskHosts[acc.taskID] = append(taskHosts[acc.taskID], acc)
	}
	taskIDs := make([]int64, 0, len(taskHosts))
	for tid := range taskHosts {
		taskIDs = append(taskIDs, tid)
	}
	sort.Slice(taskIDs, func(i, j int) bool { return taskIDs[i] < taskIDs[j] })

	entryByTask := map[int64]string{}
	for _, tid := range taskIDs {
		list := taskHosts[tid]
		sort.Slice(list, func(i, j int) bool {
			if !list[i].firstAt.Equal(list[j].firstAt) {
				return list[i].firstAt.Before(list[j].firstAt)
			}
			return list[i].ip < list[j].ip
		})
		taskHosts[tid] = list
		entry := ""
		for _, tip := range taskByID[tid].TargetIPs {
			ip := canonicalIPv4(tip)
			if ip == "" {
				continue
			}
			for _, acc := range list {
				if acc.ip == ip {
					entry = ip
					break
				}
			}
			if entry != "" {
				break
			}
		}
		if entry == "" && len(list) > 0 {
			entry = list[0].ip
		}
		entryByTask[tid] = entry
	}

	// 4) 主机名：从该任务的发现与事实证据里提取，按就近 IP 归属到机器。
	votes := hostVotes{}
	for _, tid := range taskIDs {
		allowed := map[string]bool{}
		for _, acc := range taskHosts[tid] {
			allowed[acc.ip] = true
		}
		single := ""
		if len(allowed) == 1 {
			single = taskHosts[tid][0].ip
		}
		for _, tx := range texts {
			if tx.TaskID != tid || tx.Text == "" {
				continue
			}
			addHostnameVotes(votes, tx.Text, allowed, single)
		}
		for _, f := range findings {
			if f.TaskID != tid {
				continue
			}
			full := f.Name + "\n" + f.Summary + "\n" + f.Evidence
			if strings.TrimSpace(full) == "" {
				continue
			}
			def := single
			if ip := findingHostIP(scopes, f); ip != "" && allowed[ip] {
				def = ip
			}
			addHostnameVotes(votes, full, allowed, def)
		}
	}
	for _, tid := range taskIDs {
		for _, acc := range taskHosts[tid] {
			acc.hostname = pickHostname(votes[acc.ip])
		}
	}

	// 5) 节点：按 IP 合并（跨任务同机器合并证据，入口角色优先）。
	nodeByIP := map[string]*topoNode{}
	var nodeOrder []string
	truncated := false
	for _, tid := range taskIDs {
		entryIP := entryByTask[tid]
		for _, acc := range taskHosts[tid] {
			role := "lateral"
			if acc.ip == entryIP {
				role = "entry"
			}
			access, detail := hostAccessText(role, acc)
			evidence := hostEvidence(acc)
			if cur, ok := nodeByIP[acc.ip]; ok {
				if role == "entry" && cur.Role != "entry" {
					cur.Role = "entry"
					cur.Access = access
					cur.AccessDetail = detail
				}
				if cur.Hostname == "" && acc.hostname != "" {
					cur.Hostname = acc.hostname
				}
				for _, ev := range evidence {
					if !containsString(cur.Evidence, ev) {
						cur.Evidence = append(cur.Evidence, ev)
					}
				}
				continue
			}
			if len(nodeByIP) >= topoMaxNodes {
				truncated = true
				continue
			}
			n := &topoNode{
				ID: "host:" + acc.ip, Type: "host", IP: acc.ip, Hostname: acc.hostname,
				Role: role, Access: access, AccessDetail: detail,
				TaskID: strconv.FormatInt(tid, 10), Evidence: evidence,
			}
			nodeByIP[acc.ip] = n
			nodeOrder = append(nodeOrder, acc.ip)
		}
	}
	nodes := make([]topoNode, 0, len(nodeOrder))
	for _, ip := range nodeOrder {
		nodes = append(nodes, *nodeByIP[ip])
	}
	// 入口机器在前，其余按 IP 排序，保证输出确定。
	sort.SliceStable(nodes, func(i, j int) bool {
		if nodes[i].Role != nodes[j].Role {
			return nodes[i].Role == "entry"
		}
		return nodes[i].IP < nodes[j].IP
	})

	// 6) 边：入口 / 祖先机器 → 横向取得权限的机器。
	type edgeKey struct{ src, dst string }
	seenEdge := map[edgeKey]bool{}
	edges := make([]topoEdge, 0)
	addEdge := func(src, dst, label string) {
		if src == "" || dst == "" || src == dst {
			return
		}
		k := edgeKey{src, dst}
		if seenEdge[k] {
			return
		}
		if len(edges) >= topoMaxEdges {
			truncated = true
			return
		}
		seenEdge[k] = true
		edges = append(edges, topoEdge{
			ID: "lat:" + src + "->" + dst, Source: "host:" + src, Target: "host:" + dst, Rel: "lateral", Label: label,
		})
	}
	for _, tid := range taskIDs {
		allowed := map[string]bool{}
		for _, acc := range taskHosts[tid] {
			allowed[acc.ip] = true
		}
		entryIP := entryByTask[tid]
		for _, acc := range taskHosts[tid] {
			if acc.ip == entryIP {
				continue
			}
			parent, unit := lateralParent(acc, taskHosts[tid], entryIP, texts, findings, allowed)
			if parent == "" {
				parent = entryIP
			}
			if parent == "" || parent == acc.ip {
				continue
			}
			addEdge(parent, acc.ip, lateralEdgeLabel(unit, credAppliesToHost(creds, tid, acc.ip)))
		}
	}

	// 截断后仅保留两端节点都在图中的边。
	kept := map[string]bool{}
	for _, n := range nodes {
		kept[n.ID] = true
	}
	finalEdges := make([]topoEdge, 0, len(edges))
	for _, e := range edges {
		if kept[e.Source] && kept[e.Target] {
			finalEdges = append(finalEdges, e)
		}
	}

	res.Nodes = nodes
	res.Edges = finalEdges
	res.Summary.Machines = len(nodes)
	for _, n := range nodes {
		if n.Role == "entry" {
			res.Summary.Entry++
		} else {
			res.Summary.Lateral++
		}
	}
	res.Summary.FilteredCredentials = len(creds)
	res.Summary.Truncated = truncated
	return res
}

// lateralParent 判定横向移动的来源机器：取最早一条同时提及该机器与另一台已取得权限机器的证据
// （事实 / 发现）；同现多台已取得权限机器时，优先入口机器，其次取得权限时间最早者；
// 无同现证据时回落到入口机器（由调用方兜底）。unit 为该条证据文本，用于推断横向方式。
func lateralParent(acc *topoHostAcc, siblings []*topoHostAcc, entryIP string, texts []topoText, findings []topoFinding, allowed map[string]bool) (parent string, unit string) {
	type cand struct {
		at   time.Time
		id   int64
		text string
	}
	var cands []cand
	for _, tx := range texts {
		if tx.TaskID != acc.taskID || tx.Text == "" || !strings.Contains(tx.Text, acc.ip) {
			continue
		}
		cands = append(cands, cand{tx.At, tx.ID, tx.Text})
	}
	for _, f := range findings {
		if f.TaskID != acc.taskID {
			continue
		}
		full := f.Name + "\n" + f.Summary
		if strings.Contains(full, acc.ip) || strings.Contains(f.Evidence, acc.ip) {
			cands = append(cands, cand{f.At, f.ID, full + "\n" + f.Evidence})
		}
	}
	sort.SliceStable(cands, func(i, j int) bool {
		if !cands[i].at.Equal(cands[j].at) {
			return cands[i].at.Before(cands[j].at)
		}
		return cands[i].id < cands[j].id
	})
	sibFirstAt := map[string]time.Time{}
	for _, s := range siblings {
		sibFirstAt[s.ip] = s.firstAt
	}
	for _, c := range cands {
		found := map[string]bool{}
		for _, hit := range findIPv4(c.text) {
			if hit.ip == acc.ip || !allowed[hit.ip] {
				continue
			}
			ft, ok := sibFirstAt[hit.ip]
			// 父节点必须早于（或不晚于）该机器取得权限，避免把后取得权限的机器当成来源。
			if ok && (acc.firstAt.IsZero() || ft.IsZero() || !ft.After(acc.firstAt)) {
				found[hit.ip] = true
			}
		}
		if len(found) == 0 {
			continue
		}
		best := ""
		for ip := range found {
			if best == "" {
				best = ip
				continue
			}
			if betterParent(ip, best, entryIP, sibFirstAt) {
				best = ip
			}
		}
		return best, c.text
	}
	return "", ""
}

func betterParent(a, b, entryIP string, firstAt map[string]time.Time) bool {
	if a == b {
		return false
	}
	if a == entryIP {
		return true
	}
	if b == entryIP {
		return false
	}
	at, bt := firstAt[a], firstAt[b]
	if !at.Equal(bt) {
		if at.IsZero() {
			return false
		}
		if bt.IsZero() {
			return true
		}
		return at.Before(bt)
	}
	return a < b
}

// lateralEdgeLabel 根据横向证据推断边的语义：凭据复用 / 横向渗透 webshell / 通用横向移动。
func lateralEdgeLabel(unit string, hasCred bool) string {
	low := strings.ToLower(unit)
	mentionsCred := hasCred || containsAny(low, []string{"凭据", "账号", "口令", "密码", "登录", "login", "credential", "password", "passwd"})
	mentionsShell := containsAny(low, []string{"webshell", "web shell", "哥斯拉", "godzilla", "会话", "上传", "shell", "木马", "后门"})
	switch {
	case mentionsCred && mentionsShell:
		return "凭据复用登录 → webshell 取得权限"
	case mentionsCred:
		return "凭据复用 → 横向取得服务器权限"
	case mentionsShell:
		return "横向渗透 → webshell 取得权限"
	default:
		return "横向移动 → 取得服务器权限"
	}
}

// hostAccessText 生成「如何拿到服务器权限」标注与详情。
func hostAccessText(role string, acc *topoHostAcc) (access, detail string) {
	prefix := "入口突破："
	if role != "entry" {
		prefix = "横向移动："
	}
	method, det := "", ""
	var pick topoFinding
	for _, f := range acc.findings {
		if strings.TrimSpace(f.Name) == "" {
			continue
		}
		low := strings.ToLower(f.Name + " " + f.Summary)
		if strings.Contains(low, "服务器权限") || strings.Contains(low, "系统权限") ||
			strings.Contains(low, "getshell") || strings.Contains(low, "rce") ||
			strings.Contains(low, "webshell") {
			if pick.ID == 0 || f.At.Before(pick.At) {
				pick = f
			}
		}
	}
	if pick.ID == 0 && len(acc.findings) > 0 {
		pick = acc.findings[0]
	}
	if pick.ID != 0 {
		method = truncateRunes(cleanSpaces(pick.Name), 64)
		if method == "" {
			method = truncateRunes(cleanSpaces(pick.Summary), 64)
		}
		det = truncateRunes(cleanSpaces(pick.Summary), 200)
	}
	if method == "" && len(acc.sessions) > 0 {
		ss := acc.sessions[0]
		method = "哥斯拉 webshell 会话取得服务器权限"
		if p := strings.TrimSpace(ss.Payload); p != "" {
			method = "哥斯拉 webshell 会话（" + p + "）取得服务器权限"
		}
		det = strings.TrimSpace(ss.URL)
	}
	if method == "" {
		method = "取得服务器权限"
	}
	return prefix + method, det
}

func hostEvidence(acc *topoHostAcc) []string {
	var out []string
	for _, ss := range acc.sessions {
		if len(out) >= 4 {
			break
		}
		state := "历史记录"
		if ss.Live {
			state = "活跃"
		}
		line := "哥斯拉会话 " + state
		if sid := strings.TrimSpace(ss.SessionID); sid != "" {
			line += " " + sid
		}
		if u := strings.TrimSpace(ss.URL); u != "" {
			line += " · " + u
		}
		if !containsString(out, line) {
			out = append(out, line)
		}
	}
	for _, f := range acc.findings {
		if len(out) >= 6 {
			break
		}
		name := truncateRunes(cleanSpaces(f.Name), 60)
		if name == "" {
			name = truncateRunes(cleanSpaces(f.Summary), 60)
		}
		line := "发现 #" + strconv.FormatInt(f.ID, 10) + " " + name
		if !containsString(out, line) {
			out = append(out, line)
		}
	}
	return out
}

// ---- handler ----

// intranetTopology 处理 GET /api/security/intranet/topology?task_id=（task_id 空=全部任务）。
func (s *Server) intranetTopology(w http.ResponseWriter, r *http.Request) {
	raw := strings.TrimSpace(r.URL.Query().Get("task_id"))
	var onlyTask int64
	if raw != "" {
		v, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || v <= 0 {
			writeErr(w, http.StatusBadRequest, "task_id 无效")
			return
		}
		if !gzTaskExists(s, v) {
			writeErr(w, http.StatusNotFound, "task not found")
			return
		}
		onlyTask = v
	}
	ctx := r.Context()
	pg := s.m.PG()

	// 先以 worker 实际会话清单清理幽灵条目，避免拓扑把已回收会话当活跃会话展示。
	gzPruneDeadSessions(ctx)

	// 1) 会话证据：活跃内存会话 + 历史连接记录。
	var sessions []topoSession
	taskSet := map[int64]bool{}
	if onlyTask > 0 {
		taskSet[onlyTask] = true
	}
	gzSessions.RLock()
	for _, m := range gzSessions.items {
		if m.Owner != gzOwnerUI && m.Owner != gzOwnerAgent {
			continue
		}
		if onlyTask > 0 && m.TaskID != onlyTask {
			continue
		}
		if m.TaskID <= 0 {
			continue
		}
		h, _ := hostOfURL(m.TargetURL)
		sessions = append(sessions, topoSession{
			TaskID: m.TaskID, Host: h, URL: m.TargetURL, Payload: m.Payload, Cryption: m.Cryption,
			SessionID: m.ID, Live: true, At: m.CreatedAt,
		})
		taskSet[m.TaskID] = true
	}
	gzSessions.RUnlock()

	records, err := pg.ListAllGodzillaRecords(ctx, 2000)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	for _, rec := range records {
		if onlyTask > 0 && rec.TaskID != onlyTask {
			continue
		}
		if rec.TaskID <= 0 {
			continue
		}
		h, _ := hostOfURL(rec.URL)
		sessions = append(sessions, topoSession{
			TaskID: rec.TaskID, Host: h, URL: rec.URL, Payload: rec.Payload, Cryption: rec.Cryption,
			At: rec.CreatedAt,
		})
		taskSet[rec.TaskID] = true
	}

	// 全部任务视图：补充「无会话但已有取得权限类发现」的任务。
	if onlyTask == 0 {
		rows, qerr := pg.QueryContext(ctx, `
SELECT DISTINCT task_id FROM findings
WHERE task_id IS NOT NULL
  AND (name ILIKE '%服务器权限%' OR name ILIKE '%命令执行%' OR name ILIKE '%代码执行%'
       OR name ILIKE '%RCE%' OR name ILIKE '%webshell%' OR name ILIKE '%getshell%')
ORDER BY task_id DESC LIMIT 200`)
		if qerr == nil {
			for rows.Next() {
				var tid int64
				if err := rows.Scan(&tid); err == nil && tid > 0 {
					taskSet[tid] = true
				}
			}
			rows.Close()
		}
	}
	if len(taskSet) == 0 {
		res := topoResult{Nodes: []topoNode{}, Edges: []topoEdge{}}
		writeJSON(w, 200, res)
		return
	}
	taskIDs := make([]int64, 0, len(taskSet))
	for tid := range taskSet {
		taskIDs = append(taskIDs, tid)
	}
	sort.Slice(taskIDs, func(i, j int) bool { return taskIDs[i] < taskIDs[j] })

	// 2) 任务：描述 / 目标（入口候选 IP）。
	var tasks []topoTask
	trows, err := pg.QueryContext(ctx, `SELECT id, COALESCE(description,''), COALESCE(goal,'') FROM tasks WHERE id = ANY($1::bigint[])`, taskIDs)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	for trows.Next() {
		var t topoTask
		var desc, goal string
		if err := trows.Scan(&t.ID, &desc, &goal); err != nil {
			trows.Close()
			writeErr(w, 500, err.Error())
			return
		}
		seen := map[string]bool{}
		for _, hit := range findIPv4(desc + "\n" + goal) {
			if !seen[hit.ip] {
				seen[hit.ip] = true
				t.TargetIPs = append(t.TargetIPs, hit.ip)
			}
		}
		tasks = append(tasks, t)
	}
	trows.Close()
	if err := trows.Err(); err != nil {
		writeErr(w, 500, err.Error())
		return
	}

	// 3) 授权范围（仅 ip / cidr 参与内网机器范围判定）。
	var scopes []topoScope
	srows, err := pg.QueryContext(ctx, `
SELECT task_id, kind, COALESCE(net::text,''), COALESCE(domain,'')
FROM task_scope
WHERE task_id = ANY($1::bigint[]) AND kind IN ('ip','cidr','subdomain','root_domain')
ORDER BY id`, taskIDs)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	for srows.Next() {
		var sc topoScope
		if err := srows.Scan(&sc.TaskID, &sc.Kind, &sc.Net, &sc.Host); err != nil {
			srows.Close()
			writeErr(w, 500, err.Error())
			return
		}
		scopes = append(scopes, sc)
	}
	srows.Close()
	if err := srows.Err(); err != nil {
		writeErr(w, 500, err.Error())
		return
	}

	// 4) 发现（findings）：权限证据 + 主机名 / 横向关系文本来源。
	type rawFinding struct {
		f         topoFinding
		assetIDs  []int64
		assetJSON string
	}
	var rawFindings []rawFinding
	assetIDSet := map[int64]bool{}
	frows, err := pg.QueryContext(ctx, `
SELECT id, COALESCE(task_id,0), COALESCE(name,''), COALESCE(summary,''), COALESCE(evidence,''),
       COALESCE(asset_ids::text,'[]'), created_at
FROM findings
WHERE task_id = ANY($1::bigint[])
ORDER BY id
LIMIT 3000`, taskIDs)
	if err == nil {
		for frows.Next() {
			var rf rawFinding
			var aidJSON string
			if err := frows.Scan(&rf.f.ID, &rf.f.TaskID, &rf.f.Name, &rf.f.Summary, &rf.f.Evidence, &aidJSON, &rf.f.At); err != nil {
				break
			}
			rf.assetJSON = aidJSON
			var ids []int64
			if e := json.Unmarshal([]byte(aidJSON), &ids); e == nil {
				for _, id := range ids {
					if id > 0 {
						assetIDSet[id] = true
					}
				}
				rf.assetIDs = ids
			}
			rawFindings = append(rawFindings, rf)
		}
		frows.Close()
	}

	// 5) 资产映射（finding.asset_ids → assets.ip）。
	assetIPByID := map[int64]string{}
	if len(assetIDSet) > 0 {
		ids := make([]int64, 0, len(assetIDSet))
		for id := range assetIDSet {
			ids = append(ids, id)
		}
		arows, aerr := pg.QueryContext(ctx, `SELECT id, COALESCE(ip,'') FROM assets WHERE id = ANY($1::bigint[])`, ids)
		if aerr == nil {
			for arows.Next() {
				var id int64
				var ip string
				if err := arows.Scan(&id, &ip); err == nil {
					assetIPByID[id] = ip
				}
			}
			arows.Close()
		}
	}
	findings := make([]topoFinding, 0, len(rawFindings))
	for _, rf := range rawFindings {
		f := rf.f
		for _, id := range rf.assetIDs {
			if ip := strings.TrimSpace(assetIPByID[id]); ip != "" {
				f.AssetIPs = append(f.AssetIPs, ip)
			}
		}
		findings = append(findings, f)
	}

	// 6) 事实证据（exploration_nodes kind=fact）：主机名与横向路径文本来源。
	var texts []topoText
	txRows, txErr := pg.QueryContext(ctx, `
SELECT n.id, t.id, n.payload::text, n.created_at
FROM exploration_nodes n
JOIN tasks t ON t.exploration_id = n.exploration_id
WHERE t.id = ANY($1::bigint[]) AND n.kind = 'fact'
ORDER BY n.id
LIMIT 3000`, taskIDs)
	if txErr == nil {
		for txRows.Next() {
			var tx topoText
			if err := txRows.Scan(&tx.ID, &tx.TaskID, &tx.Text, &tx.At); err != nil {
				break
			}
			texts = append(texts, tx)
		}
		txRows.Close()
	}

	// 7) 任务测试账号（全部过滤，不进图，只计数；不读取任何密码）。
	var creds []topoCred
	crows, cerr := pg.QueryContext(ctx, `
SELECT task_id, COALESCE(domain,''), COALESCE(username,''), COALESCE(source,'')
FROM task_credentials WHERE task_id = ANY($1::bigint[])`, taskIDs)
	if cerr == nil {
		for crows.Next() {
			var c topoCred
			if err := crows.Scan(&c.TaskID, &c.Domain, &c.Username, &c.Source); err == nil {
				creds = append(creds, c)
			}
		}
		crows.Close()
	}

	res := buildTopology(tasks, scopes, sessions, findings, texts, creds)

	// 8) 被过滤的无关资产计数：未成为拓扑节点的资产（域名 / 服务 / 端点等）。
	var assetIPs []string
	paRows, paErr := pg.QueryContext(ctx, `SELECT COALESCE(ip,'') FROM assets WHERE task_ids && $1::bigint[]`, taskIDs)
	if paErr == nil {
		for paRows.Next() {
			var ip string
			if err := paRows.Scan(&ip); err == nil {
				assetIPs = append(assetIPs, ip)
			}
		}
		paRows.Close()
	}
	nodeIPs := map[string]bool{}
	for _, n := range res.Nodes {
		nodeIPs[n.IP] = true
	}
	filteredAssets := 0
	for _, rawIP := range assetIPs {
		ip := canonicalIPv4(rawIP)
		if ip == "" || !nodeIPs[ip] {
			filteredAssets++
		}
	}
	res.Summary.FilteredAssets = filteredAssets

	writeJSON(w, 200, res)
}

// ---- 小工具 ----

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func containsAny(s string, subs []string) bool {
	for _, sub := range subs {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

func cleanSpaces(s string) string {
	return strings.Join(strings.Fields(strings.TrimSpace(s)), " ")
}

func truncateRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max-1]) + "…"
}
