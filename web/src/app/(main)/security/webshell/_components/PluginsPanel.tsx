"use client";

import * as React from "react";

import { Loader2Icon, ShieldOffIcon } from "lucide-react";
import { toast } from "sonner";

import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { api } from "@/lib/api";
import type { GodzillaPluginsResult } from "@/lib/types";

type Props = {
  sessionId: string;
};

export function PluginsPanel({ sessionId }: Props) {
  const [result, setResult] = React.useState<GodzillaPluginsResult | null>(null);
  const [loading, setLoading] = React.useState(true);
  const [invoking, setInvoking] = React.useState("");

  React.useEffect(() => {
    setLoading(true);
    setResult(null);
    api
      .godzillaPlugins(sessionId)
      .then(setResult)
      .catch((e: Error) => toast.error(`加载插件列表失败：${e.message}`))
      .finally(() => setLoading(false));
  }, [sessionId]);

  const invoke = (name: string) => {
    setInvoking(name);
    api
      .godzillaPluginInvoke(sessionId, name)
      .then(() => toast.error("插件调用在当前安全策略下不可用"))
      .catch((e: Error) => toast.error(`插件调用失败：${e.message}`))
      .finally(() => setInvoking(""));
  };

  const pluginList = result?.plugins ?? [];
  const pluginsEnabled = result?.enabled === true;

  return (
    <div className="space-y-4">
      <Card>
        <CardHeader>
          <CardTitle>插件</CardTitle>
          <CardDescription>展示当前载荷可用的插件元数据。插件执行默认禁用，需显式放行后方可调用。</CardDescription>
        </CardHeader>
        <CardContent>
          {loading ? (
            <p className="flex items-center gap-2 text-muted-foreground text-sm">
              <Loader2Icon className="size-4 animate-spin" />
              加载中...
            </p>
          ) : null}

          {!loading && !pluginsEnabled ? (
            <div className="flex items-start gap-2 rounded-lg border border-amber-500/30 bg-amber-500/10 p-3 text-amber-700 text-sm dark:text-amber-400">
              <ShieldOffIcon className="mt-0.5 size-4 shrink-0" />
              <span>插件执行当前处于禁用状态。以下仅列出元数据，调用会被服务端拒绝。</span>
            </div>
          ) : null}

          {!loading && pluginList.length > 0 ? (
            <div className="mt-4 space-y-2">
              {pluginList.map((p) => (
                <div
                  key={`${p.payload}-${p.name}`}
                  className="flex items-center justify-between gap-3 rounded-lg border p-3 text-sm"
                >
                  <div className="min-w-0">
                    <div className="truncate font-medium">{p.displayName || p.name}</div>
                    <div className="truncate text-muted-foreground text-xs">
                      {p.payload} · {p.className}
                    </div>
                  </div>
                  <Button
                    variant="outline"
                    size="sm"
                    disabled={!pluginsEnabled || !!invoking}
                    onClick={() => invoke(p.name)}
                  >
                    {invoking === p.name ? <Loader2Icon className="mr-2 size-4 animate-spin" /> : null}
                    调用
                  </Button>
                </div>
              ))}
            </div>
          ) : null}

          {!loading && pluginList.length === 0 ? (
            <p className="mt-4 text-muted-foreground text-sm">当前载荷没有可用插件。</p>
          ) : null}
        </CardContent>
      </Card>
    </div>
  );
}
