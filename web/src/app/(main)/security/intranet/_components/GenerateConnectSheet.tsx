"use client";

import * as React from "react";

import { DownloadIcon, Loader2Icon, RefreshCwIcon } from "lucide-react";
import { toast } from "sonner";

import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { api } from "@/lib/api";
import type { GodzillaGenerateResult, GodzillaOptions, GodzillaRecord } from "@/lib/types";

type Props = {
  open: boolean;
  onOpenChange: (v: boolean) => void;
  options: GodzillaOptions | null;
  taskId: string;
  /** 当前任务上下文展示名（全部任务视图下为激活任务） */
  taskLabel?: string;
  records: GodzillaRecord[];
  onSessionEstablished: (sessionId: string, connected: boolean) => void;
};

function assetLabelOf(a: { id: number; url?: string; domain?: string; ip?: string; port?: number }): string {
  const host = a.url ?? a.domain ?? a.ip ?? `#${a.id}`;
  return a.port && !a.url ? `${host}:${a.port}` : host;
}

/** 资产可被 gzResolveAssetURL 解析：有 url，或有 domain/ip。 */
function resolvable(a: { url?: string; domain?: string; ip?: string }): boolean {
  return Boolean(a.url ?? a.domain ?? a.ip);
}

const randomKey = (len: number) => {
  const chars = "abcdefghijklmnopqrstuvwxyz0123456789";
  let out = "";
  const buf = new Uint32Array(len);
  crypto.getRandomValues(buf);
  for (let i = 0; i < len; i++) out += chars[buf[i] % chars.length];
  return out;
};

export function GenerateConnectSheet({
  open,
  onOpenChange,
  options,
  taskId,
  taskLabel,
  records,
  onSessionEstablished,
}: Props) {
  const [tab, setTab] = React.useState("generate");
  const [worker, setWorker] = React.useState<"ok" | "unavailable">("unavailable");
  const [assets, setAssets] = React.useState<
    Array<{ id: number; url?: string; domain?: string; ip?: string; port?: number }>
  >([]);

  // ---- 生成表单状态 ----
  const [payload, setPayload] = React.useState("JavaDynamicPayload");
  const [cryption, setCryption] = React.useState("JAVA_AES_BASE64");
  const [pass, setPass] = React.useState("");
  const [secretKey, setSecretKey] = React.useState("");
  const [suffix, setSuffix] = React.useState("");
  const [c2ProfileName, setC2ProfileName] = React.useState("ARTEX_DEFAULT");
  const [generating, setGenerating] = React.useState(false);
  const [result, setResult] = React.useState<GodzillaGenerateResult | null>(null);

  // ---- 连接表单状态 ----
  const [assetId, setAssetId] = React.useState("");
  const [cPass, setCPass] = React.useState("");
  const [cSecretKey, setCSecretKey] = React.useState("");
  const [cHeaders, setCHeaders] = React.useState("");
  const [cEncoding, setCEncoding] = React.useState("UTF-8");
  const [advanced, setAdvanced] = React.useState(false);
  const [reconnectMode, setReconnectMode] = React.useState(false);
  const [reconnectId, setReconnectId] = React.useState("");
  const [connecting, setConnecting] = React.useState(false);

  const payloads = options?.payloads ?? [];
  const cryptions = options?.cryptions?.[payload] ?? [];
  const c2Profiles = options?.c2Profiles?.[payload] ?? [];
  const isC2 = cryption.includes("C2");

  // 抽屉打开：worker 探活 + 资产列表（三要素之「已挂载任务」由后端 taskAssets 语义保证）
  React.useEffect(() => {
    if (!open) return;
    setTab("generate");
    api
      .godzillaHealth()
      .then((r) => setWorker(r.worker))
      .catch(() => setWorker("unavailable"));
    if (taskId) {
      api
        .taskAssets(taskId, "", 200, 0)
        .then((r) => setAssets(r.assets.filter(resolvable)))
        .catch((e: Error) => toast.error(`加载任务资产失败：${e.message}`));
    }
  }, [open, taskId]);

  React.useEffect(() => {
    if (payloads.length > 0 && !payloads.includes(payload)) setPayload(payloads[0]);
  }, [payload, payloads]);
  React.useEffect(() => {
    if (cryptions.length > 0 && !cryptions.includes(cryption)) setCryption(cryptions[0]);
  }, [cryption, cryptions]);
  React.useEffect(() => {
    if (c2Profiles.length > 0 && !c2Profiles.includes(c2ProfileName)) setC2ProfileName(c2Profiles[0]);
  }, [c2ProfileName, c2Profiles]);

  const canGenerate =
    worker === "ok" &&
    !!taskId &&
    !!payload &&
    !!cryption &&
    !!pass &&
    !!secretKey &&
    !generating &&
    (!isC2 || !!c2ProfileName);

  const generate = () => {
    if (!canGenerate) return;
    setGenerating(true);
    setResult(null);
    api
      .godzillaGenerate({
        taskId,
        payload,
        cryption,
        pass,
        secretKey,
        suffix: suffix || undefined,
        c2ProfileName: isC2 ? c2ProfileName : undefined,
      })
      .then(setResult)
      .then(() => toast.success("Shell 生成成功，产物已落盘到任务目录"))
      .catch((e: Error) => toast.error(`生成失败：${e.message}`))
      .finally(() => setGenerating(false));
  };

  const download = () => {
    if (!result?.artifactId) return;
    api
      .godzillaDownloadArtifact(result.artifactId, taskId, result.filename || "shell.bin")
      .catch((e: Error) => toast.error(`下载失败：${e.message}`));
  };

  const selectedAsset = assets.find((a) => String(a.id) === assetId) ?? null;
  const canConnect =
    worker === "ok" &&
    !!taskId &&
    !!assetId &&
    !!payload &&
    !!cryption &&
    !!cPass &&
    !!cSecretKey &&
    !connecting &&
    (!isC2 || !!c2ProfileName);

  const connectHintOf = (): string => {
    if (worker !== "ok") return "服务暂不可用（哥斯拉 worker 未就绪）";
    if (!taskId) return "请先激活任务";
    if (!assetId) return "请选择任务范围内且可解析 URL 的资产";
    return "";
  };
  const connectHint = connectHintOf();

  const connect = () => {
    if (!canConnect) return;
    setConnecting(true);
    api
      .godzillaSessionOpen({
        taskId,
        assetId: Number(assetId),
        pass: cPass,
        secretKey: cSecretKey,
        payload,
        cryption,
        headers: cHeaders || undefined,
        encoding: cEncoding || undefined,
        c2ProfileName: isC2 ? c2ProfileName : undefined,
      })
      .then((r) => {
        toast.success(r.connected ? "会话已建立并连通目标" : "会话已建立，但未连通目标");
        onSessionEstablished(r.sessionId, r.connected);
        onOpenChange(false);
      })
      .catch((e: Error) => toast.error(`建立会话失败：${e.message}`))
      .finally(() => setConnecting(false));
  };

  const reconnect = () => {
    if (!reconnectId || !taskId) return;
    setConnecting(true);
    api
      .godzillaRecordConnect(reconnectId, taskId)
      .then((r) => {
        toast.success("记录重连成功");
        onSessionEstablished(r.sessionId, r.connected ?? true);
        onOpenChange(false);
      })
      .catch((e: Error) => toast.error(`重连失败：${e.message}`))
      .finally(() => setConnecting(false));
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="flex max-h-[85vh] w-[80vw] max-w-4xl sm:max-w-4xl flex-col overflow-hidden">
        <DialogHeader className="shrink-0">
          <DialogTitle>Webshell 通道</DialogTitle>
          <DialogDescription>
            生成与连接均复用哥斯拉能力；连接必须选择任务授权范围内的资产，目标 URL 由服务端解析。
            {taskLabel ? ` 当前任务：${taskLabel}。` : ""}
          </DialogDescription>
        </DialogHeader>
        <Tabs value={tab} onValueChange={setTab} className="flex min-h-0 flex-1 flex-col">
          <TabsList className="shrink-0">
            <TabsTrigger value="generate">生成马体</TabsTrigger>
            <TabsTrigger value="connect">连接已有马</TabsTrigger>
          </TabsList>

          <div className="min-h-0 flex-1 overflow-y-auto pr-1">
            <TabsContent value="generate" className="mt-4">
              {worker !== "ok" ? (
                <div className="mb-4 rounded-lg border border-amber-500/30 bg-amber-500/10 p-3 text-amber-700 text-sm dark:text-amber-400">
                  服务暂不可用（哥斯拉 worker 未就绪），生成已禁用。
                </div>
              ) : null}
              <div className="grid gap-4 md:grid-cols-2">
                <div className="space-y-2">
                  <Label>载荷类型</Label>
                  <Select value={payload} onValueChange={setPayload} disabled={worker !== "ok"}>
                    <SelectTrigger>
                      <SelectValue placeholder="选择 payload" />
                    </SelectTrigger>
                    <SelectContent>
                      {payloads.map((v) => (
                        <SelectItem key={v} value={v}>
                          {v}
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                </div>
                <div className="space-y-2">
                  <Label>加密器</Label>
                  <Select value={cryption} onValueChange={setCryption} disabled={worker !== "ok"}>
                    <SelectTrigger>
                      <SelectValue placeholder="选择 cryption" />
                    </SelectTrigger>
                    <SelectContent>
                      {cryptions.map((v) => (
                        <SelectItem key={v} value={v}>
                          {v}
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                </div>
                <div className="space-y-2">
                  <Label>连接密码</Label>
                  <div className="flex gap-2">
                    <Input type="password" value={pass} onChange={(e) => setPass(e.target.value)} autoComplete="off" />
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      className="shrink-0"
                      onClick={() => setPass(randomKey(8))}
                    >
                      随机
                    </Button>
                  </div>
                </div>
                <div className="space-y-2">
                  <Label>连接密钥</Label>
                  <div className="flex gap-2">
                    <Input
                      type="password"
                      value={secretKey}
                      onChange={(e) => setSecretKey(e.target.value)}
                      autoComplete="off"
                    />
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      className="shrink-0"
                      onClick={() => setSecretKey(randomKey(8))}
                    >
                      随机
                    </Button>
                  </div>
                </div>
                <div className="space-y-2">
                  <Label>后缀（可选）</Label>
                  <Input placeholder="jsp / php / aspx" value={suffix} onChange={(e) => setSuffix(e.target.value)} />
                </div>
                {isC2 ? (
                  <div className="space-y-2">
                    <Label>C2Profile</Label>
                    <Select value={c2ProfileName} onValueChange={setC2ProfileName}>
                      <SelectTrigger>
                        <SelectValue placeholder="选择 profile" />
                      </SelectTrigger>
                      <SelectContent>
                        {c2Profiles.map((v) => (
                          <SelectItem key={v} value={v}>
                            {v}
                          </SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                  </div>
                ) : null}
              </div>
              <div className="mt-4 flex items-center justify-end gap-3">
                <span className="text-muted-foreground text-xs">{!taskId ? "请先激活任务" : ""}</span>
                <Button onClick={generate} disabled={!canGenerate}>
                  {generating ? <Loader2Icon className="mr-2 size-4 animate-spin" /> : null}
                  生成
                </Button>
              </div>
              {result ? (
                <div className="mt-4 rounded-lg border p-4">
                  <div className="flex items-center justify-between">
                    <div className="font-medium text-sm">{result.filename}</div>
                    {result.artifactId ? (
                      <Button size="sm" variant="outline" onClick={download}>
                        <DownloadIcon className="mr-2 size-4" />
                        下载
                      </Button>
                    ) : null}
                  </div>
                  <div className="mt-1 text-muted-foreground text-xs">
                    {result.bytes} 字节 · {result.format} · {result.payload} / {result.cryption}
                    {result.artifactId ? ` · 产物 ${result.artifactId}` : ""}
                  </div>
                </div>
              ) : null}
            </TabsContent>

            <TabsContent value="connect" className="mt-4">
              {worker !== "ok" ? (
                <div className="mb-4 rounded-lg border border-amber-500/30 bg-amber-500/10 p-3 text-amber-700 text-sm dark:text-amber-400">
                  服务暂不可用（哥斯拉 worker 未就绪），连接已禁用。
                </div>
              ) : null}
              <div className="mb-4 flex items-center gap-2">
                <Button
                  type="button"
                  size="sm"
                  variant={!reconnectMode ? "default" : "outline"}
                  onClick={() => setReconnectMode(false)}
                >
                  按资产连接
                </Button>
                <Button
                  type="button"
                  size="sm"
                  variant={reconnectMode ? "default" : "outline"}
                  onClick={() => setReconnectMode(true)}
                >
                  从连接记录选择
                </Button>
              </div>

              {reconnectMode ? (
                <div className="space-y-3">
                  {records.length === 0 ? (
                    <p className="text-muted-foreground text-sm">
                      当前任务暂无连接记录。先通过「按资产连接」建立会话，成功后会自动生成连接记录。
                    </p>
                  ) : (
                    <div className="space-y-2">
                      {records.map((r) => (
                        <div
                          key={r.id}
                          className={`flex items-center justify-between gap-3 rounded-lg border p-3 text-sm ${reconnectId === r.id ? "border-primary bg-primary/5" : ""}`}
                        >
                          <button
                            type="button"
                            className="min-w-0 flex-1 text-left"
                            onClick={() => setReconnectId(r.id)}
                          >
                            <div className="truncate font-medium">{r.url}</div>
                            <div className="truncate text-muted-foreground text-xs">
                              {r.payload} / {r.cryption}
                              {r.remark ? ` · ${r.remark}` : ""} · 更新于 {new Date(r.updatedAt).toLocaleString()}
                            </div>
                          </button>
                          <Button size="sm" onClick={reconnect} disabled={reconnectId !== r.id || connecting}>
                            {connecting && reconnectId === r.id ? (
                              <RefreshCwIcon className="mr-2 size-4 animate-spin" />
                            ) : null}
                            重连
                          </Button>
                        </div>
                      ))}
                    </div>
                  )}
                </div>
              ) : (
                <div className="grid gap-4 md:grid-cols-2">
                  <div className="space-y-2 md:col-span-2">
                    <Label>任务资产（必选）</Label>
                    <Select value={assetId} onValueChange={setAssetId} disabled={worker !== "ok" || !taskId}>
                      <SelectTrigger>
                        <SelectValue placeholder={taskId ? "选择已授权资产" : "请先激活任务"} />
                      </SelectTrigger>
                      <SelectContent>
                        {assets.length === 0 ? (
                          <div className="px-3 py-2 text-muted-foreground text-sm">
                            当前任务暂无可解析 URL 的资产，请先在任务中添加（资产须已挂载任务且任务范围覆盖其地址）。
                          </div>
                        ) : (
                          assets.map((a) => (
                            <SelectItem key={a.id} value={String(a.id)}>
                              {assetLabelOf(a)}
                            </SelectItem>
                          ))
                        )}
                      </SelectContent>
                    </Select>
                    {selectedAsset ? (
                      <p className="text-muted-foreground text-xs">
                        连接目标：{assetLabelOf(selectedAsset)}（由服务端解析，前端不提交 URL）
                      </p>
                    ) : null}
                  </div>
                  <div className="space-y-2">
                    <Label>载荷类型</Label>
                    <Select value={payload} onValueChange={setPayload} disabled={worker !== "ok"}>
                      <SelectTrigger>
                        <SelectValue placeholder="选择 payload" />
                      </SelectTrigger>
                      <SelectContent>
                        {payloads.map((v) => (
                          <SelectItem key={v} value={v}>
                            {v}
                          </SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                  </div>
                  <div className="space-y-2">
                    <Label>加密器</Label>
                    <Select value={cryption} onValueChange={setCryption} disabled={worker !== "ok"}>
                      <SelectTrigger>
                        <SelectValue placeholder="选择 cryption" />
                      </SelectTrigger>
                      <SelectContent>
                        {cryptions.map((v) => (
                          <SelectItem key={v} value={v}>
                            {v}
                          </SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                  </div>
                  <div className="space-y-2">
                    <Label>连接密码</Label>
                    <Input
                      type="password"
                      value={cPass}
                      onChange={(e) => setCPass(e.target.value)}
                      autoComplete="off"
                    />
                  </div>
                  <div className="space-y-2">
                    <Label>连接密钥</Label>
                    <Input
                      type="password"
                      value={cSecretKey}
                      onChange={(e) => setCSecretKey(e.target.value)}
                      autoComplete="off"
                    />
                  </div>
                  <div className="md:col-span-2">
                    <button
                      type="button"
                      className="text-muted-foreground text-xs underline underline-offset-2"
                      onClick={() => setAdvanced((v) => !v)}
                    >
                      {advanced ? "收起高级选项" : "展开高级选项（请求头 / 编码）"}
                    </button>
                  </div>
                  {advanced ? (
                    <>
                      <div className="space-y-2">
                        <Label>自定义请求头（可选）</Label>
                        <Input
                          placeholder="Name: value"
                          value={cHeaders}
                          onChange={(e) => setCHeaders(e.target.value)}
                        />
                      </div>
                      <div className="space-y-2">
                        <Label>编码</Label>
                        <Select value={cEncoding} onValueChange={setCEncoding}>
                          <SelectTrigger>
                            <SelectValue />
                          </SelectTrigger>
                          <SelectContent>
                            {["UTF-8", "GBK", "GB2312"].map((v) => (
                              <SelectItem key={v} value={v}>
                                {v}
                              </SelectItem>
                            ))}
                          </SelectContent>
                        </Select>
                      </div>
                    </>
                  ) : null}
                  <div className="flex items-center justify-end gap-3 md:col-span-2">
                    <span className="text-muted-foreground text-xs">{connectHint}</span>
                    <Button onClick={connect} disabled={!canConnect}>
                      {connecting ? <Loader2Icon className="mr-2 size-4 animate-spin" /> : null}
                      建立会话
                    </Button>
                  </div>
                </div>
              )}
            </TabsContent>
          </div>
        </Tabs>
      </DialogContent>
    </Dialog>
  );
}
