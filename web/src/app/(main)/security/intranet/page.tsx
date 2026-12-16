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
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { api } from "@/lib/api";
import type { GodzillaOptions, GodzillaRecord, GodzillaSession } from "@/lib/types";

import { GenerateConnectSheet } from "./_components/GenerateConnectSheet";
import { SessionLedger } from "./_components/SessionLedger";
import { WorkbenchSheet } from "./_components/WorkbenchSheet";

export default function IntranetPage() {
  const [taskId, setTaskId] = React.useState("");
  const [taskName, setTaskName] = React.useState("");
  const [taskNames, setTaskNames] = React.useState<Record<string, string>>({});
  const [options, setOptions] = React.useState<GodzillaOptions | null>(null);
  const [worker, setWorker] = React.useState<"ok" | "unavailable">("unavailable");
  const [sessions, setSessions] = React.useState<GodzillaSession[]>([]);
  const [records, setRecords] = React.useState<GodzillaRecord[]>([]);
  const [view, setView] = React.useState<"intranet" | "taskDetail">("intranet");
  const [genOpen, setGenOpen] = React.useState(false);
  const [workbenchSessionId, setWorkbenchSessionId] = React.useState("");
  const [refreshing, setRefreshing] = React.useState(false);

  const loadLedger = React.useCallback(() => {
    if (!taskId) {
      setSessions([]);
      setRecords([]);
      return;
    }
    setRefreshing(true);
    const load = <T,>(p: Promise<T>, label: string, apply: (v: T) => void): Promise<void> =>
      p.then(apply).catch((e: Error) => {
        toast.error(`${label}失败：${e.message}`);
      });
    void Promise.all([
      load(api.godzillaSessions(taskId), "加载活跃会话", (r) => setSessions(r.sessions ?? [])),
      load(api.godzillaRecords(taskId), "加载连接记录", (r) => setRecords(r.records ?? [])),
    ]).finally(() => setRefreshing(false));
  }, [taskId]);

  React.useEffect(() => {
    api
      .tasks()
      .then((r) => {
        const names: Record<string, string> = {};
        for (const t of r.tasks) names[String(t.id)] = t.name ?? `任务 #${t.id}`;
        setTaskNames(names);
        setTaskId(r.active);
        setTaskName(names[r.active] ?? "");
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

  const workbenchSession = sessions.find((s) => s.sessionId === workbenchSessionId) ?? null;
  // 工作台「同时删除连接记录」需要 recordId：按台账相同的唯一键反查
  const workbenchRecordId = workbenchSession
    ? records.find(
        (r) =>
          `${r.assetId}|${r.url}|${r.payload}|${r.cryption}` ===
          `${workbenchSession.assetId}|${workbenchSession.targetUrl}|${workbenchSession.payload}|${workbenchSession.cryption}`,
      )?.id
    : undefined;
  const liveCount = sessions.length;
  const historyCount = records.length;

  const switchTask = (id: string) => {
    setTaskId(id);
    setTaskName(taskNames[id] ?? "");
  };

  return (
    <div data-content-padding="false" className="mx-auto w-full max-w-[1400px] space-y-4 p-3 lg:p-4">
      {/* 头部：标题 + 徽标 + 生成/连接 + 任务下拉 + 刷新 */}
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex flex-wrap items-center gap-2">
          <h1 className="font-semibold text-2xl">内网作战</h1>
          <Badge variant="secondary">
            会话 {liveCount}/{historyCount}
          </Badge>
          <Badge variant="secondary">隧道 0</Badge>
          <Badge variant="secondary">凭据 0</Badge>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <Button size="sm" onClick={() => setGenOpen(true)}>
            <SparklesIcon className="mr-1 size-4" />
            生成 Webshell
          </Button>
          <div className="relative">
            <select
              value={taskId}
              onChange={(e) => switchTask(e.target.value)}
              className="h-9 appearance-none rounded-md border bg-background pr-8 pl-3 text-sm"
              aria-label="切换任务"
            >
              {Object.keys(taskNames).length === 0 ? <option value="">（无任务）</option> : null}
              {Object.entries(taskNames).map(([id, name]) => (
                <option key={id} value={id}>
                  {name}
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
          当前任务：<span className="font-medium text-foreground">{taskName || taskId || "未激活"}</span>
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

      {!taskId ? (
        <div className="rounded-lg border border-sky-500/30 bg-sky-500/10 p-3 text-sky-700 text-sm dark:text-sky-400">
          尚未激活任务：请先在「任务」页面激活一个任务。生成产物、会话与连接记录均归属于该任务。
        </div>
      ) : null}

      {view === "intranet" ? (
        <>
          {/* 拓扑占位（本期无拓扑数据源，空态与示意一致） */}
          <Card>
            <CardHeader className="pb-2">
              <CardTitle className="flex items-center gap-2 text-base">
                <NetworkIcon className="size-4" />
                内网拓扑
              </CardTitle>
              <CardDescription>力导向布局（设计保留）；拓扑数据源接入后此处自动点亮。</CardDescription>
            </CardHeader>
            <CardContent>
              <div className="flex h-40 items-center justify-center rounded-lg border border-dashed text-muted-foreground text-sm">
                暂无拓扑数据
              </div>
            </CardContent>
          </Card>

          <Tabs defaultValue="sessions">
            <TabsList>
              <TabsTrigger value="sessions">会话</TabsTrigger>
              <TabsTrigger value="tunnels">隧道</TabsTrigger>
              <TabsTrigger value="creds">凭据</TabsTrigger>
            </TabsList>
            <TabsContent value="sessions" className="mt-4">
              <SessionLedger
                taskId={taskId}
                sessions={sessions}
                records={records}
                onChanged={loadLedger}
                onOpenWorkbench={setWorkbenchSessionId}
              />
            </TabsContent>
            <TabsContent value="tunnels" className="mt-4">
              <div className="rounded-lg border border-dashed p-8 text-center">
                <p className="text-muted-foreground text-sm">暂无隧道。</p>
                <p className="mt-1 text-muted-foreground text-xs">
                  隧道能力随内网通道数据源接入后启用，本期展示设计占位。
                </p>
              </div>
            </TabsContent>
            <TabsContent value="creds" className="mt-4">
              <div className="rounded-lg border border-dashed p-8 text-center">
                <p className="text-muted-foreground text-sm">该任务下暂无凭据。</p>
                <p className="mt-1 text-muted-foreground text-xs">
                  凭据能力随内网通道数据源接入后启用，本期展示设计占位。
                </p>
              </div>
            </TabsContent>
          </Tabs>
        </>
      ) : (
        /* 视图二：任务详情 → 待授权网段（设计保留，本期空态） */
        <Card>
          <CardHeader>
            <CardTitle className="flex flex-wrap items-center gap-2 text-lg">
              {taskName || "任务详情"}
              <Badge variant="outline">任务 {taskId || "—"}</Badge>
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
        taskId={taskId}
        records={records}
        onSessionEstablished={() => loadLedger()}
      />

      <WorkbenchSheet
        session={workbenchSession}
        taskId={taskId}
        recordId={workbenchRecordId}
        onClose={() => setWorkbenchSessionId("")}
        onChanged={loadLedger}
      />
    </div>
  );
}
