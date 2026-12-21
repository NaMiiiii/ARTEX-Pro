"use client";

import * as React from "react";

import { NetworkIcon, RefreshCwIcon } from "lucide-react";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { api } from "@/lib/api";
import type { IntranetTopologyResult, IntranetTopoEdge, IntranetTopoNode } from "@/lib/types";

const ROLE_STYLE: Record<string, { fill: string; stroke: string; text: string; label: string }> = {
  entry: {
    fill: "rgba(16,185,129,0.14)",
    stroke: "rgb(16,185,129)",
    text: "rgb(4,120,87)",
    label: "入口",
  },
  lateral: {
    fill: "rgba(99,102,241,0.14)",
    stroke: "rgb(99,102,241)",
    text: "rgb(67,56,202)",
    label: "横向",
  },
};

const ROLE_LABEL: Record<string, string> = {
  entry: "入口机器",
  lateral: "横向取得权限的机器",
};

const NODE_W = 252;
const NODE_H = 76;
const COL_GAP = 84;
const ROW_GAP = 22;
const PAD_X = 16;
const PAD_Y = 16;

type Placed = { node: IntranetTopoNode; x: number; y: number; level: number };

function truncate(text: string, max: number) {
  return text.length > max ? `${text.slice(0, max - 1)}…` : text;
}

// 边上只显示短标签；完整语义放在 <title> 与节点详情里。
function edgeTag(label: string) {
  if (label.includes("凭据")) return "凭据复用";
  if (label.toLowerCase().includes("webshell")) return "webshell";
  return "横向移动";
}

// 分层布局：入口机器在第 0 列，沿横向边（source → target）逐层向右展开。
function layoutTopology(nodes: IntranetTopoNode[], edges: IntranetTopoEdge[]) {
  const nodeIds = new Set(nodes.map((n) => n.id));
  const children = new Map<string, string[]>();
  for (const e of edges) {
    if (!nodeIds.has(e.source) || !nodeIds.has(e.target) || e.source === e.target) continue;
    const list = children.get(e.source) ?? [];
    list.push(e.target);
    children.set(e.source, list);
  }
  const level = new Map<string, number>();
  const roots = nodes.filter((n) => n.role === "entry").map((n) => n.id);
  const rest = nodes.filter((n) => n.role !== "entry").map((n) => n.id);
  for (const start of [...roots, ...rest]) {
    if (level.has(start)) continue;
    level.set(start, 0);
    const queue: string[] = [start];
    while (queue.length > 0) {
      const cur = queue.shift() as string;
      const lv = level.get(cur) ?? 0;
      for (const ch of children.get(cur) ?? []) {
        if (level.has(ch)) continue;
        level.set(ch, lv + 1);
        queue.push(ch);
      }
    }
  }
  const cols = new Map<number, IntranetTopoNode[]>();
  let maxLevel = 0;
  for (const n of nodes) {
    const lv = level.get(n.id) ?? 0;
    maxLevel = Math.max(maxLevel, lv);
    const list = cols.get(lv) ?? [];
    list.push(n);
    cols.set(lv, list);
  }
  let maxRows = 1;
  for (const list of cols.values()) {
    list.sort((a, b) => (a.role === b.role ? a.ip.localeCompare(b.ip) : a.role === "entry" ? -1 : 1));
    maxRows = Math.max(maxRows, list.length);
  }
  const width = Math.max(710, PAD_X * 2 + (maxLevel + 1) * NODE_W + maxLevel * COL_GAP);
  const height = Math.max(140, PAD_Y * 2 + maxRows * NODE_H + (maxRows - 1) * ROW_GAP);
  const placed: Placed[] = [];
  for (const [lv, list] of cols) {
    const x = PAD_X + lv * (NODE_W + COL_GAP);
    const totalH = list.length * NODE_H + (list.length - 1) * ROW_GAP;
    const startY = (height - totalH) / 2;
    list.forEach((node, i) => {
      placed.push({ node, x, y: startY + i * (NODE_H + ROW_GAP), level: lv });
    });
  }
  const posById = new Map(placed.map((p) => [p.node.id, p]));
  return { placed, width, height, posById };
}

// 内网横向拓扑：由后端只读派生，只包含入口机器与通过横向移动成功拿到服务器权限的机器。
// 节点仅标注机器 IP、主机名与权限获取方式；带箭头连线表示横向路径 / 权限获取关系。
export function IntranetTopology({
  taskId,
  refreshKey,
  taskLabel,
}: {
  taskId: string;
  refreshKey: number;
  taskLabel: string;
}) {
  const [data, setData] = React.useState<IntranetTopologyResult | null>(null);
  const [loading, setLoading] = React.useState(false);
  const [error, setError] = React.useState("");
  const [selectedId, setSelectedId] = React.useState("");
  const [tick, setTick] = React.useState(0);

  React.useEffect(() => {
    // refreshKey / tick 是外部刷新信号：仅用于触发重新拉取。
    void refreshKey;
    void tick;
    let disposed = false;
    setLoading(true);
    api
      .intranetTopology(taskId)
      .then((res) => {
        if (disposed) return;
        setData(res);
        setError("");
        setSelectedId("");
      })
      .catch((e: Error) => {
        if (!disposed) setError(e.message);
      })
      .finally(() => {
        if (!disposed) setLoading(false);
      });
    return () => {
      disposed = true;
    };
  }, [taskId, refreshKey, tick]);

  const nodes = data?.nodes ?? [];
  const edges = data?.edges ?? [];
  const summary = data?.summary;

  const { placed, width, height, posById } = React.useMemo(() => layoutTopology(nodes, edges), [nodes, edges]);

  const visibleEdges = React.useMemo(
    () => edges.filter((e) => posById.has(e.source) && posById.has(e.target)),
    [edges, posById],
  );

  const nodeById = React.useMemo(() => new Map(nodes.map((n) => [n.id, n])), [nodes]);

  const selected = selectedId ? nodeById.get(selectedId) ?? null : null;
  const selectedIncoming = React.useMemo(
    () => (selected ? edges.filter((e) => e.target === selected.id) : []),
    [edges, selected],
  );

  return (
    <Card data-testid="intranet-topology">
      <CardHeader className="pb-2">
        <CardTitle className="flex flex-wrap items-center gap-2 text-base">
          <NetworkIcon className="size-4" />
          内网横向拓扑
          <span className="font-normal text-muted-foreground text-xs">当前视图：{taskLabel}</span>
        </CardTitle>
        <CardDescription>
          只读派生视图：仅包含入口机器与从入口机器出发、通过横向移动成功拿到服务器权限的机器。节点标注机器 IP、主机名与权限获取方式，
          带箭头连线表示横向路径或权限获取关系；无关资产、服务与账号已过滤，不包含任何密码。
        </CardDescription>
      </CardHeader>
      <CardContent className="space-y-3">
        {error ? (
          <div className="rounded-lg border border-destructive/40 bg-destructive/10 p-3 text-destructive text-sm">
            加载拓扑失败：{error}
            <Button variant="outline" size="sm" className="ml-2" onClick={() => setTick((n) => n + 1)}>
              重试
            </Button>
          </div>
        ) : null}

        {summary ? (
          <div className="flex flex-wrap items-center gap-2 text-xs">
            <Badge variant="secondary">机器 {summary.machines}</Badge>
            <Badge variant="secondary">入口 {summary.entry}</Badge>
            <Badge variant="secondary">横向 {summary.lateral}</Badge>
            <Badge variant="secondary">已过滤资产 {summary.filtered_assets}</Badge>
            <Badge variant="secondary">已过滤账号 {summary.filtered_credentials}</Badge>
            {summary.truncated ? <Badge variant="destructive">已截断（超过节点上限）</Badge> : null}
            <span className="ml-auto flex items-center gap-2">
              <Button
                type="button"
                size="sm"
                variant="outline"
                disabled={loading}
                onClick={() => setTick((n) => n + 1)}
              >
                <RefreshCwIcon className={`mr-1 size-4 ${loading ? "animate-spin" : ""}`} />
                刷新拓扑
              </Button>
            </span>
          </div>
        ) : null}

        {!data && loading ? (
          <div className="flex h-40 items-center justify-center rounded-lg border border-dashed text-muted-foreground text-sm">
            拓扑加载中…
          </div>
        ) : null}

        {data && nodes.length === 0 ? (
          <div className="flex h-40 flex-col items-center justify-center gap-1 rounded-lg border border-dashed text-center text-muted-foreground text-sm">
            <span>暂无内网横向拓扑数据</span>
            <span className="text-xs">
              当任务在授权范围内的内网机器上取得服务器权限（例如上传 webshell 并建立哥斯拉会话）后，这里会显示入口机器与通过横向移动取得权限的机器。
            </span>
          </div>
        ) : null}

        {data && nodes.length > 0 ? (
          <div className="grid items-start gap-3 lg:grid-cols-[minmax(0,1fr)_268px]">
            <div className="max-h-[480px] overflow-auto rounded-lg border bg-muted/20">
              <svg
                viewBox={`0 0 ${width} ${height}`}
                width={width}
                height={height}
                role="img"
                aria-label={`内网横向拓扑图：${nodes.length} 台机器，${visibleEdges.length} 条横向路径`}
                className="block"
              >
                {visibleEdges.map((e) => {
                  const a = posById.get(e.source);
                  const b = posById.get(e.target);
                  if (!a || !b) return null;
                  const x1 = a.x + NODE_W;
                  const y1 = a.y + NODE_H / 2;
                  const x2 = b.x;
                  const y2 = b.y + NODE_H / 2;
                  const forward = x2 - 12 > x1 + 4;
                  let d: string;
                  let tagX: number;
                  let tagY: number;
                  if (forward) {
                    const mx = (x1 + x2) / 2;
                    d = `M ${x1} ${y1} C ${mx} ${y1}, ${mx} ${y2}, ${x2 - 10} ${y2}`;
                    tagX = mx;
                    tagY = (y1 + y2) / 2 - 6;
                  } else {
                    // 同列或回指：向右绕行后指向目标左侧边缘
                    d = `M ${x1} ${y1} C ${x1 + 52} ${y1}, ${x2 - 52} ${y2}, ${x2 - 10} ${y2}`;
                    tagX = x1 + 56;
                    tagY = Math.min(y1, y2) - 8;
                  }
                  const arrow = `${x2},${y2} ${x2 - 11},${y2 - 4.5} ${x2 - 11},${y2 + 4.5}`;
                  return (
                    <g key={e.id} data-testid="topo-edge" data-source={e.source} data-target={e.target}>
                      <title>{e.label}</title>
                      <path d={d} fill="none" stroke="currentColor" className="text-muted-foreground/70" strokeWidth={1.6} />
                      <polygon points={arrow} className="fill-muted-foreground" />
                      <text
                        x={tagX}
                        y={tagY}
                        textAnchor="middle"
                        className="fill-muted-foreground text-[10px]"
                      >
                        {edgeTag(e.label)}
                      </text>
                    </g>
                  );
                })}
                {placed.map(({ node, x, y }) => {
                  const style = ROLE_STYLE[node.role] ?? ROLE_STYLE.lateral;
                  const isSelected = node.id === selectedId;
                  return (
                    <g key={node.id} transform={`translate(${x}, ${y})`}>
                      <foreignObject x={0} y={0} width={NODE_W} height={NODE_H}>
                        <button
                          type="button"
                          data-testid={`topo-node-${node.ip}`}
                          data-role={node.role}
                          data-hostname={node.hostname}
                          data-access={node.access}
                          title={`${node.ip}${node.hostname ? ` · ${node.hostname}` : ""}\n${node.access}`}
                          aria-pressed={isSelected}
                          onClick={() => setSelectedId(node.id === selectedId ? "" : node.id)}
                          className="flex h-full w-full flex-col justify-center gap-0.5 rounded-lg border px-2.5 py-1.5 text-left leading-tight"
                          style={{
                            background: style.fill,
                            borderColor: style.stroke,
                            color: style.text,
                            borderWidth: isSelected ? 2 : 1,
                            outline: isSelected ? `2px solid ${style.stroke}` : "none",
                            outlineOffset: 1,
                          }}
                        >
                          <span className="flex items-center gap-1.5 text-[12px] font-semibold">
                            <span className="truncate font-mono">{node.ip}</span>
                            <span
                              className="ml-auto shrink-0 rounded px-1 py-0.5 font-medium text-[10px]"
                              style={{ background: "rgba(255,255,255,0.55)" }}
                            >
                              {style.label}
                            </span>
                          </span>
                          <span className="truncate text-[11px] opacity-85">
                            主机名：{node.hostname || "未知"}
                          </span>
                          <span className="truncate text-[10px] opacity-90">权限获取：{truncate(node.access, 26)}</span>
                        </button>
                      </foreignObject>
                    </g>
                  );
                })}
              </svg>
            </div>
            <div className="rounded-lg border p-3 text-xs">
              <div className="mb-2 flex items-center justify-between">
                <span className="font-medium text-sm">节点详情</span>
                {selected ? (
                  <button type="button" className="text-muted-foreground underline" onClick={() => setSelectedId("")}>
                    清除
                  </button>
                ) : null}
              </div>
              {!selected ? (
                <p className="text-muted-foreground">
                  点击左侧任意机器查看 IP、主机名、权限获取方式与横向路径；连线箭头表示「已取得权限的机器 → 横向取得权限的机器」。
                </p>
              ) : (
                <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-2 gap-y-1.5">
                  <dt className="text-muted-foreground">机器 IP</dt>
                  <dd className="break-all font-mono">{selected.ip}</dd>
                  <dt className="text-muted-foreground">主机名</dt>
                  <dd className="break-all font-mono">{selected.hostname || "未知"}</dd>
                  <dt className="text-muted-foreground">角色</dt>
                  <dd>{ROLE_LABEL[selected.role] ?? selected.role}</dd>
                  <dt className="text-muted-foreground">权限获取方式</dt>
                  <dd className="break-all">{selected.access}</dd>
                  {selected.access_detail ? (
                    <>
                      <dt className="text-muted-foreground">详情</dt>
                      <dd className="break-all text-muted-foreground">{selected.access_detail}</dd>
                    </>
                  ) : null}
                  {selectedIncoming.length > 0 ? (
                    <>
                      <dt className="text-muted-foreground">横向路径</dt>
                      <dd className="space-y-1">
                        {selectedIncoming.map((e) => {
                          const src = nodeById.get(e.source);
                          return (
                            <div key={e.id} className="break-all">
                              {src?.ip ?? e.source} → {selected.ip}：{e.label}
                            </div>
                          );
                        })}
                      </dd>
                    </>
                  ) : null}
                  {selected.task_id ? (
                    <>
                      <dt className="text-muted-foreground">所属任务</dt>
                      <dd>#{selected.task_id}</dd>
                    </>
                  ) : null}
                  {selected.evidence && selected.evidence.length > 0 ? (
                    <>
                      <dt className="text-muted-foreground">证据</dt>
                      <dd className="space-y-1">
                        {selected.evidence.map((ev, i) => (
                          <div key={i} className="break-all text-muted-foreground">
                            {ev}
                          </div>
                        ))}
                      </dd>
                    </>
                  ) : null}
                </dl>
              )}
              <div className="mt-3 flex flex-wrap items-center gap-2 border-t pt-2 text-[11px] text-muted-foreground">
                <span className="inline-flex items-center gap-1">
                  <span className="inline-block size-2.5 rounded-sm bg-emerald-500/70" />
                  入口机器
                </span>
                <span className="inline-flex items-center gap-1">
                  <span className="inline-block size-2.5 rounded-sm bg-indigo-500/70" />
                  横向取得权限的机器
                </span>
                <span className="inline-flex items-center gap-1">→ 横向路径 / 权限获取关系</span>
              </div>
            </div>
          </div>
        ) : null}
      </CardContent>
    </Card>
  );
}
