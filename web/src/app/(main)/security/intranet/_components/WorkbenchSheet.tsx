"use client";

import { UnplugIcon } from "lucide-react";
import { toast } from "sonner";

// 只读复用 webshell 页的文件管理面板（X3=A：不修改 webshell 页任何文件，仅引用）；
// 命令终端按原版形态单独实现（WorkbenchTerminal），不复用 Card 式 ExecPanel。
import { FileManagerPanel } from "@/app/(main)/security/webshell/_components/FileManagerPanel";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { api } from "@/lib/api";
import type { GodzillaSession } from "@/lib/types";

import { WorkbenchTerminal } from "./WorkbenchTerminal";

type Props = {
  session: GodzillaSession | null;
  taskId: string;
  onClose: () => void;
  onChanged: () => void;
};

export function WorkbenchSheet({ session, taskId, onClose, onChanged }: Props) {
  const sessionId = session?.sessionId ?? "";

  const disconnect = () => {
    if (!sessionId) return;
    api
      .godzillaSessionClose(sessionId, taskId)
      .then(() => {
        toast.success("会话已断开（连接记录保留，可重连恢复）");
        onClose();
        onChanged();
      })
      .catch((e: Error) => toast.error(`断开失败：${e.message}`));
  };

  return (
    <Dialog open={!!session} onOpenChange={(v) => !v && onClose()}>
      <DialogContent className="flex h-[85vh] w-[85vw] max-w-5xl flex-col overflow-hidden sm:max-w-5xl">
        <DialogHeader className="shrink-0">
          <DialogTitle className="flex flex-wrap items-center gap-2 font-mono text-base">
            <span className="truncate">{session?.targetUrl}</span>
            <Badge variant="outline" className="text-xs">
              {session?.payload}
            </Badge>
            <Badge variant="outline" className="text-xs">
              {session?.cryption}
            </Badge>
          </DialogTitle>
          <DialogDescription className="flex items-center justify-between gap-3">
            <span>会话 {sessionId} · 命令与文件操作仅经此会话发往目标，不回落本地执行</span>
            <Button size="sm" variant="outline" onClick={disconnect}>
              <UnplugIcon className="mr-1 size-3.5" />
              断开
            </Button>
          </DialogDescription>
        </DialogHeader>
        <Tabs defaultValue="exec" className="flex min-h-0 flex-1 flex-col">
          <TabsList className="shrink-0">
            <TabsTrigger value="exec">命令终端</TabsTrigger>
            <TabsTrigger value="files">文件管理</TabsTrigger>
          </TabsList>
          {/* 终端页签占满剩余高度（原版形态：黑底回显区 + 底部输入行），不外层滚动；key 使会话切换时状态重置 */}
          <TabsContent value="exec" className="mt-3 flex min-h-0 flex-1 flex-col">
            {sessionId ? <WorkbenchTerminal key={sessionId} sessionId={sessionId} /> : null}
          </TabsContent>
          <TabsContent value="files" className="mt-3 min-h-0 flex-1 overflow-y-auto pr-1">
            {sessionId ? <FileManagerPanel sessionId={sessionId} taskId={taskId} /> : null}
          </TabsContent>
        </Tabs>
      </DialogContent>
    </Dialog>
  );
}
