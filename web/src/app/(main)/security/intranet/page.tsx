"use client";

import * as React from "react";

import {
  CheckCircle2Icon,
  ChevronDownIcon,
  NetworkIcon,
  RefreshCwIcon,
  ShieldAlertIcon,
  SparklesIcon,
} from "lucide-react";
import { toast } from "sonner";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { api } from "@/lib/api";
import type { GodzillaOptions, GodzillaRecord, GodzillaSession, TaskCredential } from "@/lib/types";

import { GenerateConnectSheet } from "./_components/GenerateConnectSheet";
import { IntranetTopology } from "./_components/IntranetTopology";
import { intranetRowKey, mergeRows, SessionLedger } from "./_components/SessionLedger";
import { WorkbenchSheet } from "./_components/WorkbenchSheet";

export default function IntranetPage() {
  // 右上角任务列表："" = 全部任务（默认，展示所有 shell）；具体 taskId = 仅筛选/切换到该任务
  const [taskFilter, setTaskFilter] = React.useState("");
  const [activeTaskId, setActiveTaskId] = React.useState("");
  const [taskNames, setTaskNames] = React.useState<Record<string, string>>({});
  const [options, setOptions] = React.useState<GodzillaOptions | null>(null);
  const [worker, setWorker] = React.useState<"ok" | "unavailable">("unavailable");
  const [sessions, setSessions] = React.useState<GodzillaSession[]>([]);
  const [records, setRecords] = React.useState<GodzillaRecord[]>([]);
  const [view, setView] = React.useState<"intranet" | "taskDetail">("intranet");
  const [genOpen, setGenOpen] = React.useState(false);
  const [workbenchSessionId, setWorkbenchSessionId] = React.useState("");
  const [refreshing, setRefreshing] = React.useState(false);
  const [credentials, setCredentials] = React.useState<TaskCredential[]>([]);
  const [ledgerVersion, setLedgerVersion] = React.useState(0);

  // 台账始终拉取全部任务（会话/记录接口不传 taskId 即全量）；切换右上角任务列表仅做前端筛选，
  // 保证所选任务与展示内容同步、切换无需等待网络。
  const loadLedger = React.useCallback(() => {
    setRefreshing(true);
    const load = <T,>(p: Promise<T>, label: string, apply: (v: T) => void): Promise<void> =>
      p.then(apply).catch((e: Error) => {
        toast.error(`${label}失败：${e.message}`);
      });
    const loadCreds = api
      .tasks()
      .then((r) => api.taskCredentialsMany(r.tasks.map((t) => String(t.id))))
      .then(setCredentials)
      .catch((e: Error) => {
        toast.error(`加载凭据失败：${e.message}`);
      });
    void Promise.all([
      load(api.godzillaSessions(), "加载活跃会话", (r) => setSessions(r.sessions ?? [])),
      load(api.godzillaRecords(), "加载连接记录", (r) => setRecords(r.records ?? [])),
      loadCreds,
    ]).finally(() => {
      setRefreshing(false);
      setLedgerVersion((v) => v + 1);
    });
  }, []);

  React.useEffect(() => {
    api
      .tasks()
      .then((r) => {
        const names: Record<string, string> = {};
        for (const t of r.tasks) names[String(t.id)] = t.name ?? `任务 #${t.id}`;
        setTaskNames(names);
        setActiveTaskId(r.active);
      })
      .catch((e: Error) => toast.error(`加载任务上下文失败：${e.message}`));
    api
      .godzillaOptions()
      .then(setOptions)
      .catch((e: Error) => toast.error(`加载能力清单失败：${e.message}`));
    api
      .godzillaHealth()
      .then((r) => setWorker(r.worker))
      .catch(() => setWorker("unavailable"));
  }, []);

  React.useEffect(() => {
    loadLedger();
  }, [loadLedger]);

  // 任务下拉选项：优先任务列表；若会话/记录归属未在任务列表中的任务（如已归档）则补充兜底项
  const taskOptions = React.useMemo(() => {
    const extra: Record<string, string> = {};
    for (const s of sessions) {
      if (s.taskId && !(s.taskId in taskNames) && !(s.taskId in extra)) extra[s.taskId] = `任务 #${s.taskId}`;
    }
    for (const r of records) {
      if (r.taskId && !(r.taskId in taskNames) && !(r.taskId in extra)) extra[r.taskId] = `任务 #${r.taskId}`;
    }
    return { ...extra, ...taskNames };
  }, [sessions, records, taskNames]);
  const taskCount = Object.keys(taskOptions).length;

  const resolveTaskLabel = (id: string) => (id ? (taskOptions[id] ?? `任务 #${id}`) : "");
  const filterLabel = taskFilter ? resolveTaskLabel(taskFilter) : "全部任务";
  // 生成/连接需要具体任务归属：优先当前筛选任务，其次后端激活任务
  const genTaskId = taskFilter || activeTaskId;
  const genTaskLabel = resolveTaskLabel(genTaskId);

  // 可见集合：所属任务、状态与数量均基于同一份筛选结果计算，随右上角选择同步更新
  const visibleSessions = React.useMemo(
    () => (taskFilter ? sessions.filter((s) => s.taskId === taskFilter) : sessions),
    [sessions, taskFilter],
  );
  const visibleRecords = React.useMemo(
    () => (taskFilter ? records.filter((r) => r.taskId === taskFilter) : records),
    [records, taskFilter],
  );
  const visibleRows = React.useMemo(
    () => mergeRows(visibleSessions, visibleRecords),
    [visibleSessions, visibleRecords],
  );
  const visibleCreds = React.useMemo(
    () => (taskFilter ? credentials.filter((c) => String(c.task_id) === taskFilter) : credentials),
    [credentials, taskFilter],
  );
  const totalCount = visibleRows.length;
  const liveCount = visibleSessions.length;
  const historyCount = totalCount - liveCount;
  // 生成/连接面板只展示当前上下文任务（筛选任务或激活任务）的记录，避免重连跨任务记录
  const genRecords = React.useMemo(
    () => (genTaskId ? records.filter((r) => r.taskId === genTaskId) : []),
    [records, genTaskId],
  );

  const workbenchSession = sessions.find((s) => s.sessionId === workbenchSessionId) ?? null;
  // 工作台「同时删除连接记录」需要 recordId：按台账同一唯一键（含 taskId）反查
  const workbenchRecord = workbenchSession
    ? records.find(
        (r) =>
          intranetRowKey(r.taskId, r.assetId, r.url, r.payload, r.cryption) ===
          intranetRowKey(
            workbenchSession.taskId,
            workbenchSession.assetId,
            workbenchSession.targetUrl,
            workbenchSession.payload,
            workbenchSession.cryption,
          ),
      )
    : undefined;

  return (
    <div data-content-padding="false" className="mx-auto w-full max-w-[1400px] space-y-4 p-3 lg:p-4">
      {/* 头部：标题 + 徽标 + 生成/连接 + 任务筛选 + 刷新 */}
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex flex-wrap items-center gap-2">
          <h1 className="font-semibold text-2xl">内网作战</h1>
          <Badge variant="secondary" data-testid="shell-total-badge">
            Shell 总数 {totalCount}
          </Badge>
          <Badge variant="secondary">
            活跃 {liveCount} · 历史 {historyCount}
          </Badge>
          <Badge variant="secondary">隧道 0</Badge>
          <Badge variant="secondary" data-testid="credential-total-badge">
            凭据 {visibleCreds.length}
          </Badge>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <Button size="sm" onClick={() => setGenOpen(true)}>
            <SparklesIcon className="mr-1 size-4" />
            生成 Webshell
          </Button>
          <div className="relative">
            <select
              value={taskFilter}
              onChange={(e) => setTaskFilter(e.target.value)}
              className="h-9 max-w-[280px] appearance-none rounded-md border bg-background pr-8 pl-3 text-sm"
              aria-label="筛选任务"
            >
              <option value="">全部任务（{taskCount}）</option>
              {Object.entries(taskOptions).map(([id, name]) => (
                <option key={id} value={id}>
                  #{id} {name}
                </option>
              ))}
            </select>
            <ChevronDownIcon className="pointer-events-none absolute top-1/2 right-2 size-4 -translate-y-1/2 text-muted-foreground" />
          </div>
          <Button size="sm" variant="outline" onClick={loadLedger} disabled={refreshing}>
            <RefreshCwIcon className={`mr-1 size-4 ${refreshing ? "animate-spin" : ""}`} />
            刷新
          </Button>
        </div>
      </div>

      <div className="flex flex-wrap items-center gap-2 text-muted-foreground text-xs">
        <span>
          当前显示：
          <span className="font-medium text-foreground">
            {taskFilter ? filterLabel : `全部任务（${taskCount} 个）`}
          </span>
        </span>
        <span>·</span>
        <span>
          Shell：<span className="font-medium text-foreground">{totalCount}</span>（活跃 {liveCount} / 历史{" "}
          {historyCount}）
        </span>
        <span>·</span>
        <span>
          凭据：<span className="font-medium text-foreground">{visibleCreds.length}</span>
        </span>
        <span>·</span>
        <span>
          生成/连接归属：<span className="font-medium text-foreground">{genTaskLabel || "未激活"}</span>
          {!taskFilter && genTaskId ? "（右上角选择具体任务可切换）" : ""}
        </span>
        <span>·</span>
        <button type="button" className="underline underline-offset-2" onClick={() => setView("intranet")}>
          作战视图
        </button>
        <span>·</span>
        <button type="button" className="underline underline-offset-2" onClick={() => setView("taskDetail")}>
          任务详情 → 待授权网段
        </button>
        <span>·</span>
        <span
          className={`inline-flex items-center gap-1 rounded-full px-2 py-0.5 ${worker === "ok" ? "bg-emerald-500/15 text-emerald-600" : "bg-muted"}`}
        >
          {worker === "ok" ? <CheckCircle2Icon className="size-3" /> : null}
          worker {worker === "ok" ? "在线" : "离线"}
        </span>
      </div>

      {taskCount === 0 ? (
        <div className="rounded-lg border border-sky-500/30 bg-sky-500/10 p-3 text-sky-700 text-sm dark:text-sky-400">
          尚未激活任务：请先在「任务」页面激活一个任务。生成产物、会话与连接记录均归属于该任务。
        </div>
      ) : null}

      {view === "intranet" ? (
        <>
          <IntranetTopology
            key={taskFilter || "all"}
            taskId={taskFilter}
            refreshKey={ledgerVersion}
            taskLabel={taskFilter ? filterLabel : `全部任务（${taskCount} 个）`}
          />

          <Tabs defaultValue="sessions">
            <TabsList>
              <TabsTrigger value="sessions">会话</TabsTrigger>
              <TabsTrigger value="tunnels">隧道</TabsTrigger>
              <TabsTrigger value="creds">凭据</TabsTrigger>
            </TabsList>
            <TabsContent value="sessions" className="mt-4">
              <SessionLedger
                sessions={visibleSessions}
                records={visibleRecords}
                options={options}
                taskNames={taskOptions}
                emptyText={taskFilter ? `任务「${filterLabel}」暂无会话与连接记录。` : "暂无会话与连接记录。"}
                onChanged={loadLedger}
                onOpenWorkbench={setWorkbenchSessionId}
              />
            </TabsContent>
            <TabsContent value="tunnels" className="mt-4">
              <div className="rounded-lg border border-dashed p-8 text-center">
                <p className="text-muted-foreground text-sm">暂无隧道。</p>
                <p className="mt-1 text-muted-foreground text-xs">
                  隧道能力尚未接入内网通道数据源，本页为设计占位，当前无可触发入口。
                </p>
              </div>
            </TabsContent>
            <TabsContent value="creds" className="mt-4">
              {visibleCreds.length === 0 ? (
                <div className="rounded-lg border border-dashed p-8 text-center">
                  <p className="text-muted-foreground text-sm">
                    {taskFilter ? `任务「${filterLabel}」下暂无凭据。` : "暂无凭据。"}
                  </p>
                  <p className="mt-1 text-muted-foreground text-xs">
                    可在任务详情的「凭据」页签添加测试账号，或在创建任务时录入；agent 在目标系统注册账号后也会自动登记。
                  </p>
                </div>
              ) : (
                <div className="overflow-x-auto rounded-lg border">
                  <Table>
                    <TableHeader>
                      <TableRow>
                        <TableHead>所属任务</TableHead>
                        <TableHead>目标域 / 主机</TableHead>
                        <TableHead>用户名</TableHead>
                        <TableHead>密码</TableHead>
                        <TableHead>来源</TableHead>
                        <TableHead>备注</TableHead>
                        <TableHead>更新时间</TableHead>
                      </TableRow>
                    </TableHeader>
                    <TableBody>
                      {visibleCreds.map((c) => (
                        <TableRow key={c.id}>
                          <TableCell className="text-xs">
                            #{c.task_id} {taskOptions[String(c.task_id)] ?? ""}
                          </TableCell>
                          <TableCell className="font-mono text-xs">{c.domain}</TableCell>
                          <TableCell className="font-mono text-xs">{c.username}</TableCell>
                          <TableCell>
                            {c.password ? (
                              <span className="font-mono text-xs break-all select-all" title="明文显示">
                                {c.password}
                              </span>
                            ) : (
                              <span className="text-muted-foreground text-xs">待 agent 注册回填</span>
                            )}
                          </TableCell>
                          <TableCell>
                            <Badge
                              variant={c.source === "agent" ? "default" : "secondary"}
                              title={
                                c.source === "agent"
                                  ? "来源：agent 在目标系统发现/注册账号后通过 save_task_credential 自动登记"
                                  : "来源：用户在创建任务或凭据页签手工录入"
                              }
                            >
                              {c.source === "agent" ? "agent 发现登记" : "用户录入"}
                            </Badge>
                          </TableCell>
                          <TableCell className="max-w-[16rem] truncate text-xs" title={c.note}>
                            {c.note || "—"}
                          </TableCell>
                          <TableCell className="text-muted-foreground text-xs">
                            {c.updated_at ? new Date(c.updated_at).toLocaleString() : "—"}
                          </TableCell>
                        </TableRow>
                      ))}
                    </TableBody>
                  </Table>
                </div>
              )}
            </TabsContent>
          </Tabs>
        </>
      ) : (
        /* 视图二：任务详情 → 待授权网段（设计保留，本期空态） */
        <Card>
          <CardHeader>
            <CardTitle className="flex flex-wrap items-center gap-2 text-lg">
              {taskFilter ? filterLabel : "全部任务"}
              <Badge variant="outline">任务 {taskFilter || "—"}</Badge>
            </CardTitle>
            <CardDescription>概览（待授权网段）</CardDescription>
          </CardHeader>
          <CardContent className="space-y-3">
            <div className="flex items-start gap-3 rounded-lg border border-amber-500/30 bg-amber-500/10 p-3 text-amber-700 text-sm dark:text-amber-400">
              <ShieldAlertIcon className="mt-0.5 size-4 shrink-0" />
              <span>待授权网段：测试范围之外、需单独申请授权后才能操作的内网地址段。</span>
            </div>
            <div className="rounded-lg border border-dashed p-8 text-center">
              <p className="text-muted-foreground text-sm">该任务暂无待授权网段数据。</p>
              <p className="mt-1 text-muted-foreground text-xs">网段数据随内网发现与授权流程接入后展示。</p>
            </div>
          </CardContent>
        </Card>
      )}

      <GenerateConnectSheet
        open={genOpen}
        onOpenChange={setGenOpen}
        options={options}
        taskId={genTaskId}
        taskLabel={genTaskLabel}
        records={genRecords}
        onSessionEstablished={() => loadLedger()}
      />

      <WorkbenchSheet
        session={workbenchSession}
        taskId={workbenchSession?.taskId || genTaskId}
        recordId={workbenchRecord?.id}
        onClose={() => setWorkbenchSessionId("")}
        onChanged={loadLedger}
      />
    </div>
  );
}
