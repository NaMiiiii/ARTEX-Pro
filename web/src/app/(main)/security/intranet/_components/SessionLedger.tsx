"use client";

import * as React from "react";

import { ActivityIcon, PencilIcon, PlayIcon, RefreshCwIcon, Trash2Icon, UnplugIcon } from "lucide-react";
import { toast } from "sonner";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { api } from "@/lib/api";
import type { GodzillaOptions, GodzillaRecord, GodzillaSession, IntranetSessionRow } from "@/lib/types";

import { RecordEditDialog } from "./RecordEditDialog";

type Props = {
  sessions: GodzillaSession[];
  records: GodzillaRecord[];
  /** 载荷/加密器选项，供编辑弹窗下拉复用 */
  options: GodzillaOptions | null;
  /** taskId → 任务名，用于「所属任务」列展示 */
  taskNames: Record<string, string>;
  /** 台账为空时的提示文案（按当前筛选范围区分） */
  emptyText?: string;
  onChanged: () => void;
  onOpenWorkbench: (sessionId: string) => void;
};

type EditTarget = {
  recordId: string;
  taskId: string;
  /** 活跃行对应的会话；保存并重连成功后先断开旧会话 */
  activeSessionId?: string;
};

/** 台账唯一键：同一任务内的同一目标 + 载荷 + 加密器视为同一 shell；跨任务不合并。 */
export function intranetRowKey(
  taskId: string,
  assetId: number,
  url: string,
  payload: string,
  cryption: string,
): string {
  return `${taskId}|${assetId}|${url}|${payload}|${cryption}`;
}

/** 合并活跃会话与历史记录为台账行：活跃在前；记录若已被同键活跃会话覆盖则不重复展示。 */
export function mergeRows(sessions: GodzillaSession[], records: GodzillaRecord[]): IntranetSessionRow[] {
  const liveKeys = new Set(
    sessions.map((s) => intranetRowKey(s.taskId, s.assetId, s.targetUrl, s.payload, s.cryption)),
  );
  const rows: IntranetSessionRow[] = sessions.map((s) => ({
    active: true,
    taskId: s.taskId,
    sessionId: s.sessionId,
    owner: s.owner,
    assetId: s.assetId,
    targetUrl: s.targetUrl,
    payload: s.payload,
    cryption: s.cryption,
    createdAt: s.createdAt,
  }));
  for (const r of records) {
    if (liveKeys.has(intranetRowKey(r.taskId, r.assetId, r.url, r.payload, r.cryption))) continue;
    rows.push({
      active: false,
      taskId: r.taskId,
      recordId: r.id,
      assetId: r.assetId,
      targetUrl: r.url,
      payload: r.payload,
      cryption: r.cryption,
      remark: r.remark,
      createdAt: r.updatedAt,
    });
  }
  return rows;
}

export function SessionLedger({ sessions, records, options, taskNames, emptyText, onChanged, onOpenWorkbench }: Props) {
  const [busy, setBusy] = React.useState("");
  const [editTarget, setEditTarget] = React.useState<EditTarget | null>(null);
  const [deleteTarget, setDeleteTarget] = React.useState<IntranetSessionRow | null>(null);
  // 探活结果仅存页面态（与原版一致，不落库）；失败/超时一律按「失连」展示，不弹错误打断
  const [probeState, setProbeState] = React.useState<Record<string, "alive" | "lost">>({});
  const [probing, setProbing] = React.useState("");
  const rows = mergeRows(sessions, records);
  const taskNameOf = (id: string) => taskNames[id] ?? `任务 #${id}`;

  // 活跃会话的完整配置保存在同键连接记录里（建会话成功后由服务端异步 upsert），编辑入口复用该记录。
  const recordIdOf = (row: IntranetSessionRow): string => {
    if (row.recordId) return row.recordId;
    const key = intranetRowKey(row.taskId, row.assetId, row.targetUrl, row.payload, row.cryption);
    return records.find((r) => intranetRowKey(r.taskId, r.assetId, r.url, r.payload, r.cryption) === key)?.id ?? "";
  };

  // 探活：basics 是只读打到目标的请求，即天然无害探针；10s 前端超时
  const probe = (row: IntranetSessionRow) => {
    const sid = row.sessionId;
    if (!sid || probing) return;
    setProbing(sid);
    const controller = new AbortController();
    const timer = window.setTimeout(() => controller.abort(), 10_000);
    api
      .godzillaBasics(sid, controller.signal)
      .then(() => setProbeState((prev) => ({ ...prev, [sid]: "alive" })))
      .catch(() => {
        setProbeState((prev) => ({ ...prev, [sid]: "lost" }));
        // 失连通常意味着 worker 侧已回收会话（如目标服务停止），
        // 服务端会同步清理会话表，这里刷新台账让幽灵活跃行消失。
        onChanged();
      })
      .finally(() => {
        window.clearTimeout(timer);
        setProbing("");
      });
  };

  const disconnect = (row: IntranetSessionRow) => {
    if (!row.sessionId) return;
    setBusy(row.sessionId);
    api
      .godzillaSessionClose(row.sessionId, row.taskId)
      .then(() => {
        toast.success("会话已断开（连接记录保留，可重连恢复）");
        onChanged();
      })
      .catch((e: Error) => toast.error(`断开失败：${e.message}`))
      .finally(() => setBusy(""));
  };

  const reconnect = (row: IntranetSessionRow) => {
    if (!row.recordId) return;
    setBusy(row.recordId);
    api
      .godzillaRecordConnect(row.recordId, row.taskId)
      .then((r) => {
        toast.success(`重连成功：${r.sessionId}`);
        onChanged();
        onOpenWorkbench(r.sessionId);
      })
      .catch((e: Error) => toast.error(`重连失败：${e.message}`))
      .finally(() => setBusy(""));
  };

  const openEdit = (row: IntranetSessionRow) => {
    const recordId = recordIdOf(row);
    if (!recordId) {
      toast.error("连接记录尚未生成，请稍后刷新后再编辑");
      return;
    }
    setEditTarget({
      recordId,
      taskId: row.taskId,
      activeSessionId: row.active ? row.sessionId : undefined,
    });
  };

  const doDelete = () => {
    if (!deleteTarget?.recordId) return;
    api
      .godzillaRecordDelete(deleteTarget.recordId, deleteTarget.taskId)
      .then(() => {
        toast.success("连接记录已删除（生成的产物文件按任务目录保留）");
        setDeleteTarget(null);
        onChanged();
      })
      .catch((e: Error) => toast.error(`删除失败：${e.message}`));
  };

  if (rows.length === 0) {
    return (
      <div className="rounded-lg border border-dashed p-8 text-center">
        <p className="text-muted-foreground text-sm">{emptyText ?? "暂无会话与连接记录。"}</p>
        <p className="mt-1 text-muted-foreground text-xs">
          通过右上角「生成 Webshell」生成马体并部署后，在此连接；或先在任务中添加可解析 URL
          的资产（须已挂载任务且任务范围覆盖其地址）。
        </p>
      </div>
    );
  }

  return (
    <div className="space-y-2">
      <div className="overflow-x-auto rounded-lg border">
        <table className="w-full min-w-[1040px] text-sm">
          <thead>
            <tr className="border-b bg-muted/40 text-left text-muted-foreground text-xs">
              <th className="px-3 py-2 font-medium">状态</th>
              <th className="px-3 py-2 font-medium">所属任务</th>
              <th className="px-3 py-2 font-medium">目标 / 资产</th>
              <th className="px-3 py-2 font-medium">payload / cryption</th>
              <th className="px-3 py-2 font-medium">备注</th>
              <th className="px-3 py-2 font-medium">时间</th>
              <th className="px-3 py-2 text-right font-medium">操作</th>
            </tr>
          </thead>
          <tbody>
            {rows.map((row) => (
              <tr
                key={row.active ? `s-${row.sessionId}` : `r-${row.recordId}`}
                className="border-b last:border-b-0"
              >
                <td className="px-3 py-2">
                  {row.active ? (
                    <div className="flex flex-wrap items-center gap-1">
                      <Badge className="bg-emerald-500/15 text-emerald-600" variant="secondary">
                        活跃
                      </Badge>
                      {row.owner === "agent" ? (
                        <Badge variant="outline" className="text-xs">
                          Agent
                        </Badge>
                      ) : null}
                      {probeState[row.sessionId ?? ""] === "alive" ? (
                        <Badge className="bg-emerald-500/15 text-emerald-600" variant="secondary">
                          存活
                        </Badge>
                      ) : null}
                      {probeState[row.sessionId ?? ""] === "lost" ? <Badge variant="secondary">失连</Badge> : null}
                    </div>
                  ) : (
                    <Badge variant="secondary">历史</Badge>
                  )}
                </td>
                <td className="px-3 py-2">
                  <div className="font-medium">#{row.taskId}</div>
                  <div className="max-w-[160px] truncate text-muted-foreground text-xs">
                    {taskNameOf(row.taskId)}
                  </div>
                </td>
                <td className="max-w-[280px] px-3 py-2">
                  <div className="truncate font-mono">{row.targetUrl}</div>
                  <div className="text-muted-foreground text-xs">资产 {row.assetId}</div>
                </td>
                <td className="px-3 py-2">
                  <div className="flex flex-wrap gap-1">
                    <Badge variant="outline" className="text-xs">
                      {row.payload}
                    </Badge>
                    <Badge variant="outline" className="text-xs">
                      {row.cryption}
                    </Badge>
                  </div>
                </td>
                <td className="max-w-[160px] truncate px-3 py-2 text-muted-foreground text-xs">{row.remark || "—"}</td>
                <td className="px-3 py-2 text-muted-foreground text-xs">{new Date(row.createdAt).toLocaleString()}</td>
                <td className="px-3 py-2">
                  <div className="flex justify-end gap-1">
                    {row.active ? (
                      <>
                        <Button size="sm" variant="outline" onClick={() => onOpenWorkbench(row.sessionId ?? "")}>
                          <PlayIcon className="mr-1 size-3.5" />
                          工作台
                        </Button>
                        <Button
                          size="sm"
                          variant="outline"
                          disabled={probing === row.sessionId}
                          onClick={() => probe(row)}
                          title="对目标发无害探针，校验会话存活"
                        >
                          <ActivityIcon
                            className={`mr-1 size-3.5 ${probing === row.sessionId ? "animate-pulse" : ""}`}
                          />
                          探活
                        </Button>
                        <Button
                          size="sm"
                          variant="ghost"
                          disabled={!recordIdOf(row)}
                          onClick={() => openEdit(row)}
                          aria-label="编辑连接配置"
                          title={
                            recordIdOf(row) ? "编辑连接配置（同哥斯拉 shell 编辑）" : "连接记录尚未生成，请稍后刷新"
                          }
                        >
                          <PencilIcon className="size-4" />
                        </Button>
                        <Button
                          size="sm"
                          variant="ghost"
                          disabled={busy === row.sessionId}
                          onClick={() => disconnect(row)}
                          aria-label="断开会话"
                        >
                          <UnplugIcon className="size-4" />
                        </Button>
                      </>
                    ) : (
                      <>
                        <Button
                          size="sm"
                          variant="outline"
                          disabled={busy === row.recordId}
                          onClick={() => reconnect(row)}
                        >
                          <RefreshCwIcon className="mr-1 size-3.5" />
                          重连
                        </Button>
                        <Button
                          size="sm"
                          variant="ghost"
                          onClick={() => openEdit(row)}
                          aria-label="编辑连接配置"
                          title="编辑连接配置（同哥斯拉 shell 编辑）"
                        >
                          <PencilIcon className="size-4" />
                        </Button>
                        <Button size="sm" variant="ghost" onClick={() => setDeleteTarget(row)} aria-label="删除记录">
                          <Trash2Icon className="size-4" />
                        </Button>
                      </>
                    )}
                  </div>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>

      {/* 编辑连接配置（哥斯拉风格 shell 编辑） */}
      <RecordEditDialog
        open={!!editTarget}
        onOpenChange={(v) => !v && setEditTarget(null)}
        recordId={editTarget?.recordId ?? ""}
        taskId={editTarget?.taskId ?? ""}
        activeSessionId={editTarget?.activeSessionId}
        options={options}
        onSaved={onChanged}
      />

      {/* 删除确认 */}
      <Dialog open={!!deleteTarget} onOpenChange={(v) => !v && setDeleteTarget(null)}>
        <DialogContent className="max-w-md">
          <DialogHeader>
            <DialogTitle className="text-base">删除连接记录</DialogTitle>
          </DialogHeader>
          <p className="text-muted-foreground text-sm">
            确定删除 {deleteTarget?.targetUrl} 的连接记录？该操作不可恢复；已生成的产物文件按任务目录保留。
          </p>
          <DialogFooter>
            <Button variant="outline" size="sm" onClick={() => setDeleteTarget(null)}>
              取消
            </Button>
            <Button size="sm" variant="destructive" onClick={doDelete}>
              删除
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  );
}
