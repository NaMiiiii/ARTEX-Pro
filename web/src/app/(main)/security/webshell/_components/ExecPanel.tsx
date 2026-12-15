"use client";

import * as React from "react";

import { Loader2Icon, PlayIcon } from "lucide-react";
import { toast } from "sonner";

import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Label } from "@/components/ui/label";
import { Textarea } from "@/components/ui/textarea";
import { api } from "@/lib/api";

type Props = {
  sessionId: string;
};

export function ExecPanel({ sessionId }: Props) {
  const [command, setCommand] = React.useState("");
  const [output, setOutput] = React.useState("");
  const [running, setRunning] = React.useState(false);

  const run = () => {
    if (!command.trim() || running) return;
    setRunning(true);
    setOutput("");
    api
      .godzillaExec(sessionId, command)
      .then((r) => setOutput(r.output ?? ""))
      .catch((e: Error) => toast.error(`执行失败：${e.message}`))
      .finally(() => setRunning(false));
  };

  return (
    <div className="space-y-4">
      <Card>
        <CardHeader>
          <CardTitle>命令执行</CardTitle>
          <CardDescription>在所选会话上执行命令。命令与回显不会写入服务端日志，仅在当前页面展示。</CardDescription>
        </CardHeader>
        <CardContent className="space-y-4">
          <div className="space-y-2">
            <Label htmlFor="gz-cmd">命令</Label>
            <Textarea
              id="gz-cmd"
              value={command}
              onChange={(e) => setCommand(e.target.value)}
              onKeyDown={(e) => {
                if ((e.metaKey || e.ctrlKey) && e.key === "Enter") run();
              }}
              placeholder="输入命令，Ctrl/⌘ + Enter 执行"
              rows={3}
              className="font-mono"
            />
          </div>
          <div className="flex justify-end">
            <Button onClick={run} disabled={!command.trim() || running}>
              {running ? <Loader2Icon className="mr-2 size-4 animate-spin" /> : <PlayIcon className="mr-2 size-4" />}
              执行
            </Button>
          </div>
          <div className="space-y-2">
            <Label>输出</Label>
            <pre className="max-h-96 min-h-24 overflow-auto whitespace-pre-wrap break-all rounded-lg bg-muted/40 p-3 text-xs">
              {output || "(无输出)"}
            </pre>
          </div>
        </CardContent>
      </Card>
    </div>
  );
}
