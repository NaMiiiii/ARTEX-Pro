"use client";

import * as React from "react";

import { Loader2Icon, RefreshCwIcon } from "lucide-react";
import { toast } from "sonner";

import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { api } from "@/lib/api";

type Props = {
  sessionId: string;
  initialBasics?: string;
};

/** 哥斯拉 basicsInfo 为 "key : value" 多行文本；宽松解析，缺分隔符的行整体作为 key 展示。 */
function parseBasics(basics: string): { key: string; value: string }[] {
  return basics
    .split("\n")
    .map((line) => line.trim())
    .filter((line) => line.length > 0)
    .map((line) => {
      const idx = line.indexOf(":");
      if (idx <= 0) return { key: line, value: "" };
      return { key: line.slice(0, idx).trim(), value: line.slice(idx + 1).trim() };
    });
}

export function BasicsPanel({ sessionId, initialBasics }: Props) {
  const [basics, setBasics] = React.useState(initialBasics ?? "");
  const [loading, setLoading] = React.useState(false);

  const refresh = React.useCallback(() => {
    setLoading(true);
    api
      .godzillaBasics(sessionId)
      .then((r) => setBasics(r.basicsInfo ?? ""))
      .catch((e: Error) => toast.error(`获取基础信息失败：${e.message}`))
      .finally(() => setLoading(false));
  }, [sessionId]);

  // 会话建立/切换后自动拉取基础信息：无需手动点击刷新。
  // 建会话响应自带 basicsInfo 时直接展示，否则立即向后端请求一次。
  React.useEffect(() => {
    setBasics(initialBasics ?? "");
    if (!initialBasics) refresh();
  }, [initialBasics, refresh]);

  const rows = React.useMemo(() => parseBasics(basics), [basics]);

  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center justify-between">
          <span>基础信息</span>
          <Button variant="outline" size="sm" onClick={refresh} disabled={loading}>
            {loading ? <Loader2Icon className="mr-2 size-4 animate-spin" /> : <RefreshCwIcon className="mr-2 size-4" />}
            刷新
          </Button>
        </CardTitle>
        <CardDescription>目标系统环境信息，对应哥斯拉基础信息页签。</CardDescription>
      </CardHeader>
      <CardContent>
        {rows.length === 0 ? (
          <p className="text-muted-foreground text-sm">{loading ? "正在获取基础信息..." : "暂无基础信息。"}</p>
        ) : (
          <div className="max-h-80 overflow-auto rounded-md border">
            <table className="w-full text-sm">
              <tbody>
                {rows.map((row) => (
                  <tr key={row.key} className="border-b last:border-0">
                    <td className="w-48 shrink-0 whitespace-nowrap p-2 align-top text-muted-foreground">{row.key}</td>
                    <td className="break-all p-2 font-mono text-xs">{row.value}</td>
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
