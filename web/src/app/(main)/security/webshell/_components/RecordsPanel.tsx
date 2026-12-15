"use client";

import * as React from "react";

import { CheckIcon, Loader2Icon, PencilIcon, PlugZapIcon, RefreshCwIcon, Trash2Icon, XIcon } from "lucide-react";
import { toast } from "sonner";

import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { api } from "@/lib/api";
import type { GodzillaRecord } from "@/lib/types";

type Props = {
  taskId: string;
  /** 重连成功后回调：新会话 ID（父组件刷新会话列表并选中）。 */
  onConnected?: (sessionId: string) => void;
};

/** 连接时间展示：本地时区短格式。 */
function fmtTime(iso: string): string {
  if (!iso) return "-";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  const p = (n: number) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}`;
}

/** 连接记录：对应哥斯拉 GUI 的 shell 管理列表（id/URL/载荷/加密器/编码/代理/备注/时间）。 */
export function RecordsPanel({ taskId, onConnected }: Props) {
  const [records, setRecords] = React.useState<GodzillaRecord[]>([]);
  const [loading, setLoading] = React.useState(false);
  const [connectingId, setConnectingId] = React.useState("");
  const [editingId, setEditingId] = React.useState("");
  const [editingRemark, setEditingRemark] = React.useState("");
  const [savingRemark, setSavingRemark] = React.useState(false);

  const load = React.useCallback(() => {
    if (!taskId) {
      setRecords([]);
      return;
    }
    setLoading(true);
    api
      .godzillaRecords(taskId)
      .then((r) => setRecords(r.records ?? []))
      .catch((e: Error) => toast.error(`加载连接记录失败：${e.message}`))
      .finally(() => setLoading(false));
  }, [taskId]);

  React.useEffect(() => {
    load();
  }, [load]);

  const connect = React.useCallback(
    (record: GodzillaRecord) => {
      setConnectingId(record.id);
      api
        .godzillaRecordConnect(record.id, taskId)
        .then((r) => {
          if (r.connected) {
            toast.success(`重连成功：${r.sessionId}`);
            if (onConnected && r.sessionId) onConnected(r.sessionId);
            load();
          } else {
            toast.error("重连失败：服务端未确认连接");
          }
        })
        .catch((e: Error) => toast.error(`重连失败：${e.message}`))
        .finally(() => setConnectingId(""));
    },
    [taskId, onConnected, load],
  );

  const startEdit = React.useCallback((record: GodzillaRecord) => {
    setEditingId(record.id);
    setEditingRemark(record.remark ?? "");
  }, []);

  const saveRemark = React.useCallback(
    (record: GodzillaRecord) => {
      setSavingRemark(true);
      api
        .godzillaRecordRemark(record.id, taskId, editingRemark)
        .then(() => {
          toast.success("备注已保存");
          setEditingId("");
          load();
        })
        .catch((e: Error) => toast.error(`备注保存失败：${e.message}`))
        .finally(() => setSavingRemark(false));
    },
    [taskId, editingRemark, load],
  );

  const remove = React.useCallback(
    (record: GodzillaRecord) => {
      api
        .godzillaRecordDelete(record.id, taskId)
        .then(() => {
          toast.success("连接记录已删除");
          load();
        })
        .catch((e: Error) => toast.error(`删除失败：${e.message}`));
    },
    [taskId, load],
  );

  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center justify-between">
          <span>连接记录</span>
          <Button variant="outline" size="sm" onClick={load} disabled={loading || !taskId}>
            {loading ? <Loader2Icon className="mr-2 size-4 animate-spin" /> : <RefreshCwIcon className="mr-2 size-4" />}
            刷新
          </Button>
        </CardTitle>
        <CardDescription>
          每次成功建立会话自动保存；支持备注、一键重连与删除。凭据由服务端保管、不回显。
        </CardDescription>
      </CardHeader>
      <CardContent>
        {!taskId ? (
          <p className="text-muted-foreground text-sm">请先激活任务。</p>
        ) : records.length === 0 ? (
          <p className="text-muted-foreground text-sm">暂无连接记录。成功连接一个 webshell 后会自动保存到此处。</p>
        ) : (
          <div className="max-h-96 overflow-auto rounded-md border">
            <table className="w-full min-w-[900px] text-sm">
              <thead className="bg-muted/50 text-muted-foreground">
                <tr className="border-b">
                  <th className="p-2 text-left font-medium">URL</th>
                  <th className="p-2 text-left font-medium">payload</th>
                  <th className="p-2 text-left font-medium">cryption</th>
                  <th className="p-2 text-left font-medium">encoding</th>
                  <th className="p-2 text-left font-medium">proxy</th>
                  <th className="p-2 text-left font-medium">备注</th>
                  <th className="p-2 text-left font-medium">更新时间</th>
                  <th className="p-2 text-right font-medium">操作</th>
                </tr>
              </thead>
              <tbody>
                {records.map((rec) => (
                  <tr key={rec.id} className="border-b last:border-0 hover:bg-muted/40">
                    <td className="max-w-64 truncate p-2 font-mono text-xs" title={rec.url}>
                      {rec.url}
                    </td>
                    <td className="p-2 whitespace-nowrap text-xs">{rec.payload}</td>
                    <td className="p-2 whitespace-nowrap text-xs">{rec.cryption}</td>
                    <td className="p-2 whitespace-nowrap text-xs">{rec.encoding || "UTF-8"}</td>
                    <td className="p-2 whitespace-nowrap text-xs">
                      {rec.proxyType === "HTTP" && rec.proxyHost
                        ? `${rec.proxyHost}:${rec.proxyPort}`
                        : rec.proxyType || "NO_PROXY"}
                    </td>
                    <td className="max-w-48 p-2 text-xs">
                      {editingId === rec.id ? (
                        <div className="flex items-center gap-1">
                          <input
                            className="h-7 w-full min-w-24 rounded border bg-background px-1.5 text-xs"
                            value={editingRemark}
                            maxLength={500}
                            onChange={(e) => setEditingRemark(e.target.value)}
                            onKeyDown={(e) => {
                              if (e.key === "Enter") saveRemark(rec);
                              if (e.key === "Escape") setEditingId("");
                            }}
                          />
                          <Button
                            size="icon"
                            variant="ghost"
                            className="size-6"
                            onClick={() => saveRemark(rec)}
                            disabled={savingRemark}
                          >
                            <CheckIcon className="size-3.5" />
                          </Button>
                          <Button size="icon" variant="ghost" className="size-6" onClick={() => setEditingId("")}>
                            <XIcon className="size-3.5" />
                          </Button>
                        </div>
                      ) : (
                        <span className="block max-w-44 truncate" title={rec.remark || "（无备注）"}>
                          {rec.remark || <span className="text-muted-foreground">（无备注）</span>}
                        </span>
                      )}
                    </td>
                    <td className="p-2 whitespace-nowrap text-xs">{fmtTime(rec.updatedAt)}</td>
                    <td className="p-2 text-right">
                      <div className="flex items-center justify-end gap-1">
                        <Button
                          size="sm"
                          variant="outline"
                          onClick={() => connect(rec)}
                          disabled={connectingId === rec.id}
                        >
                          {connectingId === rec.id ? (
                            <Loader2Icon className="mr-1 size-3.5 animate-spin" />
                          ) : (
                            <PlugZapIcon className="mr-1 size-3.5" />
                          )}
                          连接
                        </Button>
                        <Button
                          size="icon"
                          variant="ghost"
                          className="size-7"
                          title="编辑备注"
                          onClick={() => startEdit(rec)}
                          disabled={editingId === rec.id}
                        >
                          <PencilIcon className="size-3.5" />
                        </Button>
                        <Button
                          size="icon"
                          variant="ghost"
                          className="size-7 text-destructive"
                          title="删除记录"
                          onClick={() => remove(rec)}
                        >
                          <Trash2Icon className="size-3.5" />
                        </Button>
                      </div>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </CardContent>
    </Card>
  );
}
