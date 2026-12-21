"use client";

// 会话工作台：命令终端 / 文件管理 / 基础信息 / 数据库 / 插件。
// 命令终端与文件管理按原版形态单独实现（WorkbenchTerminal / WorkbenchFiles）；
// 基础信息/数据库/插件由本目录的 BasicsPanel / SQLPanel / PluginsPanel 提供。

import * as React from "react";

import { Trash2Icon } from "lucide-react";
import { toast } from "sonner";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { api } from "@/lib/api";
import type { GodzillaSession } from "@/lib/types";

import { BasicsPanel } from "./BasicsPanel";
import { PluginsPanel } from "./PluginsPanel";
import { SQLPanel } from "./SQLPanel";
import { WorkbenchFiles } from "./WorkbenchFiles";
import { WorkbenchTerminal } from "./WorkbenchTerminal";

type Props = {
  session: GodzillaSession | null;
  taskId: string;
  /** 该会话对应的连接记录 id（存在时，「同时删除连接记录」可选） */
  recordId?: string;
  onClose: () => void;
  onChanged: () => void;
};

export function WorkbenchSheet({ session, taskId, recordId, onClose, onChanged }: Props) {
  const sessionId = session?.sessionId ?? "";
  const [confirmOpen, setConfirmOpen] = React.useState(false);
  const [alsoDeleteRecord, setAlsoDeleteRecord] = React.useState(false);
  const [deleting, setDeleting] = React.useState(false);

  // 删除会话：DELETE /sessions/{id} 移除内存会话（目标马文件不清除）；
  // 连接记录默认保留供重连，勾选后追加删除。
  const doDelete = () => {
    if (!sessionId || deleting) return;
    setDeleting(true);
    api
      .godzillaSessionClose(sessionId, taskId)
      .then(() => {
        if (alsoDeleteRecord && recordId) {
          return api
            .godzillaRecordDelete(recordId, taskId)
            .then(() => toast.success("会话与连接记录已删除"))
            .catch((e: Error) => {
              toast.warning(`会话已删除，但连接记录删除失败：${e.message}`);
            });
        }
        toast.success("会话已删除（连接记录保留，可重连恢复）");
        return undefined;
      })
      .catch((e: Error) => toast.error(`删除失败：${e.message}`))
      .finally(() => {
        setDeleting(false);
        setConfirmOpen(false);
        setAlsoDeleteRecord(false);
        onClose();
        onChanged();
      });
  };

  return (
    <Dialog
      open={!!session}
      onOpenChange={(v) => {
        if (!v && !confirmOpen) onClose();
      }}
    >
      <DialogContent className="flex h-[85vh] w-[85vw] max-w-5xl flex-col overflow-hidden sm:max-w-5xl">
        <DialogHeader className="shrink-0">
          <DialogTitle className="flex flex-wrap items-center gap-2 font-mono text-base">
            <span className="truncate">{session?.targetUrl}</span>
            <Badge variant="outline" className="text-xs">
              任务 #{session?.taskId ?? "—"}
            </Badge>
            <Badge variant="outline" className="text-xs">
              {session?.payload}
            </Badge>
            <Badge variant="outline" className="text-xs">
              {session?.cryption}
            </Badge>
          </DialogTitle>
          <DialogDescription className="flex items-center justify-between gap-3">
            <span>会话 {sessionId} · 会话内操作仅经此会话发往目标，不回落本地执行</span>
            <Button size="sm" variant="outline" onClick={() => setConfirmOpen(true)}>
              <Trash2Icon className="mr-1 size-3.5" />
              删除会话
            </Button>
          </DialogDescription>
        </DialogHeader>
        {/* 默认打开「基础信息」：能否立即列出目标环境信息即代表 shell 已连接成功；
            key 使切换会话时页签重置回基础信息 */}
        <Tabs key={sessionId} defaultValue="basics" className="flex min-h-0 flex-1 flex-col">
          <TabsList className="shrink-0">
            <TabsTrigger value="basics">基础信息</TabsTrigger>
            <TabsTrigger value="exec">命令终端</TabsTrigger>
            <TabsTrigger value="files">文件管理</TabsTrigger>
            <TabsTrigger value="sql">数据库</TabsTrigger>
            <TabsTrigger value="plugins">插件</TabsTrigger>
          </TabsList>
          {/* 信息型页签内容滚动 */}
          <TabsContent value="basics" className="mt-3 min-h-0 flex-1 overflow-y-auto pr-1">
            {sessionId ? <BasicsPanel key={sessionId} sessionId={sessionId} initialBasics={session?.basicsInfo} /> : null}
          </TabsContent>
          {/* 终端/文件页签占满剩余高度（原版形态），不外层滚动 */}
          <TabsContent value="exec" className="mt-3 flex min-h-0 flex-1 flex-col">
            {sessionId ? <WorkbenchTerminal key={sessionId} sessionId={sessionId} /> : null}
          </TabsContent>
          <TabsContent value="files" className="mt-3 flex min-h-0 flex-1 flex-col">
            {sessionId ? <WorkbenchFiles key={sessionId} sessionId={sessionId} taskId={taskId} /> : null}
          </TabsContent>
          <TabsContent value="sql" className="mt-3 min-h-0 flex-1 overflow-y-auto pr-1">
            {sessionId ? <SQLPanel sessionId={sessionId} /> : null}
          </TabsContent>
          <TabsContent value="plugins" className="mt-3 min-h-0 flex-1 overflow-y-auto pr-1">
            {sessionId ? <PluginsPanel sessionId={sessionId} /> : null}
          </TabsContent>
        </Tabs>
      </DialogContent>

      {/* 删除会话确认（原版语义：断开并移除，目标马文件不清除，不可撤销） */}
      <Dialog open={confirmOpen} onOpenChange={(v) => !deleting && setConfirmOpen(v)}>
        <DialogContent className="max-w-md">
          <DialogHeader>
            <DialogTitle className="text-base">删除会话</DialogTitle>
            <DialogDescription>
              将断开并移除该 webshell 会话（{session?.payload} · 资产 {session?.assetId}），目标上的马文件不会被清除。
              此操作不可撤销。
            </DialogDescription>
          </DialogHeader>
          <label htmlFor="wb-del-record" className="flex items-center gap-2 text-sm">
            <Checkbox
              id="wb-del-record"
              checked={alsoDeleteRecord}
              onCheckedChange={(v) => setAlsoDeleteRecord(v === true)}
              disabled={!recordId}
            />
            <span className={recordId ? "" : "text-muted-foreground"}>
              同时删除连接记录{recordId ? "" : "（未找到对应记录）"}
            </span>
          </label>
          <DialogFooter>
            <Button variant="outline" size="sm" disabled={deleting} onClick={() => setConfirmOpen(false)}>
              取消
            </Button>
            <Button size="sm" variant="destructive" disabled={deleting} onClick={doDelete}>
              {deleting ? "删除中…" : "删除"}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </Dialog>
  );
}
