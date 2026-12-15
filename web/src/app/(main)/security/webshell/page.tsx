"use client";

import * as React from "react";

import { CheckCircle2Icon, ShieldAlertIcon } from "lucide-react";
import { toast } from "sonner";

import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { api } from "@/lib/api";
import type { GodzillaOptions, GodzillaSession } from "@/lib/types";

import { BasicsPanel } from "./_components/BasicsPanel";
import { ExecPanel } from "./_components/ExecPanel";
import { FileManagerPanel } from "./_components/FileManagerPanel";
import { GeneratePanel } from "./_components/GeneratePanel";
import { PluginsPanel } from "./_components/PluginsPanel";
import { RecordsPanel } from "./_components/RecordsPanel";
import { SessionPanel } from "./_components/SessionPanel";
import { SQLPanel } from "./_components/SQLPanel";

export default function WebshellPage() {
  const [options, setOptions] = React.useState<GodzillaOptions | null>(null);
  const [taskId, setTaskId] = React.useState("");
  const [worker, setWorker] = React.useState<"ok" | "unavailable">("unavailable");
  const [sessions, setSessions] = React.useState<GodzillaSession[]>([]);
  const [activeSessionId, setActiveSessionId] = React.useState("");
  const [pageTab, setPageTab] = React.useState("generate");

  const loadSessions = React.useCallback(() => {
    if (!taskId) {
      setSessions([]);
      setActiveSessionId("");
      return;
    }
    api
      .godzillaSessions(taskId)
      .then((r) => {
        setSessions(r.sessions ?? []);
        setActiveSessionId((prev) => (prev && (r.sessions ?? []).some((s) => s.sessionId === prev) ? prev : ""));
      })
      .catch((e: Error) => toast.error(`加载会话失败：${e.message}`));
  }, [taskId]);

  React.useEffect(() => {
    api
      .tasks()
      .then((r) => setTaskId(r.active))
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
    loadSessions();
  }, [loadSessions]);

  const activeSession = sessions.find((s) => s.sessionId === activeSessionId) ?? null;

  // 记录重连成功：切到管理会话标签、刷新会话列表并直接选中新会话。
  const handleRecordConnected = React.useCallback(
    (sessionId: string) => {
      setPageTab("manage");
      setActiveSessionId(sessionId);
      loadSessions();
    },
    [loadSessions],
  );

  return (
    <div className="mx-auto w-full max-w-[1600px] space-y-4 p-4 lg:p-6">
      <div className="flex items-start justify-between gap-4">
        <div>
          <h1 className="font-semibold text-2xl">webshell 管理</h1>
          <p className="text-muted-foreground text-sm">
            哥斯拉特战版 Web 化 · 生成与会话操作均归属于当前激活任务并受其授权范围约束
          </p>
        </div>
        <div className="flex items-center gap-2">
          <span className="text-muted-foreground text-xs">worker</span>
          <span
            className={`inline-flex items-center gap-1 rounded-full px-2 py-1 text-xs ${worker === "ok" ? "bg-emerald-500/15 text-emerald-600" : "bg-muted text-muted-foreground"}`}
          >
            {worker === "ok" ? <CheckCircle2Icon className="size-3" /> : null}
            {worker === "ok" ? "在线" : "离线"}
          </span>
        </div>
      </div>

      <div className="flex items-start gap-2 rounded-lg border border-amber-500/30 bg-amber-500/10 p-3 text-amber-700 text-sm dark:text-amber-400">
        <ShieldAlertIcon className="mt-0.5 size-4 shrink-0" />
        <span>
          目标地址仅可由当前激活任务的任务资产在服务端解析，前端不能指定任意
          URL。插件调用默认禁用；密码、密钥、命令与回显不会被浏览器持久化，也不写入服务端日志。
        </span>
      </div>

      {!taskId ? (
        <div className="rounded-lg border border-sky-500/30 bg-sky-500/10 p-3 text-sky-700 text-sm dark:text-sky-400">
          尚未激活任务：请先在「任务」页面激活一个任务。生成产物与会话均归属于该任务，未激活时无法操作。
        </div>
      ) : null}

      <Tabs value={pageTab} onValueChange={setPageTab}>
        <TabsList>
          <TabsTrigger value="generate">生成 shell</TabsTrigger>
          <TabsTrigger value="manage">管理会话</TabsTrigger>
        </TabsList>
        <TabsContent value="generate">
          <GeneratePanel options={options} taskId={taskId} />
        </TabsContent>
        <TabsContent value="manage">
          <div className="grid items-start gap-4 xl:grid-cols-[380px_minmax(0,1fr)]">
            {/* 左栏：连接表单 + 活动会话列表（主从布局的导航侧栏） */}
            <SessionPanel
              options={options}
              taskId={taskId}
              sessions={sessions}
              activeSessionId={activeSessionId}
              onSessionsChanged={loadSessions}
              onSelectSession={setActiveSessionId}
            />
            {/* 右栏：当前会话操作区（占满剩余宽度，功能标签一屏展开） */}
            {activeSession ? (
              <Card>
                <CardHeader className="pb-3">
                  <CardTitle className="truncate text-base">{activeSession.targetUrl}</CardTitle>
                  <CardDescription>
                    {activeSession.payload} / {activeSession.cryption} · 会话 {activeSessionId}
                  </CardDescription>
                </CardHeader>
                <CardContent>
                  <Tabs defaultValue="basics">
                    <TabsList className="mb-4 flex-wrap">
                      <TabsTrigger value="basics">基础信息</TabsTrigger>
                      <TabsTrigger value="exec">命令执行</TabsTrigger>
                      <TabsTrigger value="files">文件管理</TabsTrigger>
                      <TabsTrigger value="sql">数据库管理</TabsTrigger>
                      <TabsTrigger value="plugins">插件</TabsTrigger>
                      <TabsTrigger value="records">连接记录</TabsTrigger>
                    </TabsList>
                    <TabsContent value="basics">
                      <BasicsPanel sessionId={activeSessionId} initialBasics={activeSession.basicsInfo} />
                    </TabsContent>
                    <TabsContent value="exec">
                      <ExecPanel sessionId={activeSessionId} />
                    </TabsContent>
                    <TabsContent value="files">
                      <FileManagerPanel sessionId={activeSessionId} taskId={taskId} />
                    </TabsContent>
                    <TabsContent value="sql">
                      <SQLPanel sessionId={activeSessionId} />
                    </TabsContent>
                    <TabsContent value="plugins">
                      <PluginsPanel sessionId={activeSessionId} />
                    </TabsContent>
                    <TabsContent value="records">
                      <RecordsPanel taskId={taskId} onConnected={handleRecordConnected} />
                    </TabsContent>
                  </Tabs>
                </CardContent>
              </Card>
            ) : (
              <div className="space-y-4">
                <RecordsPanel taskId={taskId} onConnected={handleRecordConnected} />
                <Card>
                  <CardContent className="flex items-center gap-3 pt-6">
                    <ShieldAlertIcon className="text-muted-foreground size-4 shrink-0" />
                    <p className="text-muted-foreground text-sm">
                      在左侧建立会话或从连接记录重连后，此处将展示基础信息、命令执行、文件管理、数据库、插件等操作。
                    </p>
                  </CardContent>
                </Card>
              </div>
            )}
          </div>
        </TabsContent>
      </Tabs>
    </div>
  );
}
