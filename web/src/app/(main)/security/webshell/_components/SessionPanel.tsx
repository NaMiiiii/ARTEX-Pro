"use client";

import * as React from "react";

import { CheckCircle2Icon, Loader2Icon, PlusIcon, Trash2Icon } from "lucide-react";
import { toast } from "sonner";

import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { api } from "@/lib/api";
import type { Asset, GodzillaOptions, GodzillaSession, GodzillaSessionResult } from "@/lib/types";

type Props = {
  options: GodzillaOptions | null;
  taskId: string;
  sessions: GodzillaSession[];
  activeSessionId: string;
  onSessionsChanged: () => void;
  onSelectSession: (sessionId: string) => void;
};

function assetLabel(a: Asset): string {
  const host = a.url ?? a.domain ?? a.ip ?? `#${a.id}`;
  return a.port ? `${host}:${a.port}` : host;
}

export function SessionPanel({
  options,
  taskId,
  sessions,
  activeSessionId,
  onSessionsChanged,
  onSelectSession,
}: Props) {
  const [assets, setAssets] = React.useState<Asset[]>([]);
  const [assetId, setAssetId] = React.useState("");
  const [payload, setPayload] = React.useState("JavaDynamicPayload");
  const [cryption, setCryption] = React.useState("JAVA_AES_BASE64");
  const [pass, setPass] = React.useState("");
  const [secretKey, setSecretKey] = React.useState("");
  const [headers, setHeaders] = React.useState("");
  const [c2ProfileName, setC2ProfileName] = React.useState("ARTEX_DEFAULT");
  const [connecting, setConnecting] = React.useState(false);
  const [lastResult, setLastResult] = React.useState<GodzillaSessionResult | null>(null);

  const payloads = options?.payloads ?? [];
  const cryptions = options?.cryptions?.[payload] ?? [];
  const c2Profiles = options?.c2Profiles?.[payload] ?? [];
  const isC2 = cryption.includes("C2");

  React.useEffect(() => {
    if (!taskId) {
      setAssets([]);
      setAssetId("");
      return;
    }
    api
      .taskAssets(taskId, "", 100, 0)
      .then((r) => setAssets(r.assets))
      .catch((e: Error) => toast.error(`加载资产失败：${e.message}`));
  }, [taskId]);

  React.useEffect(() => {
    if (payloads.length > 0 && !payloads.includes(payload)) setPayload(payloads[0]);
  }, [payload, payloads]);
  React.useEffect(() => {
    if (cryptions.length > 0 && !cryptions.includes(cryption)) setCryption(cryptions[0]);
  }, [cryption, cryptions]);
  React.useEffect(() => {
    if (c2Profiles.length > 0 && !c2Profiles.includes(c2ProfileName)) setC2ProfileName(c2Profiles[0]);
  }, [c2ProfileName, c2Profiles]);

  const canConnect =
    !!taskId &&
    !!assetId &&
    !!payload &&
    !!cryption &&
    !!pass &&
    !!secretKey &&
    !connecting &&
    (!isC2 || !!c2ProfileName);

  let connectHint = "";
  if (!taskId) connectHint = "请先激活任务";
  else if (!assetId) connectHint = "请选择任务资产";

  const connect = () => {
    if (!canConnect) return;
    setConnecting(true);
    setLastResult(null);
    api
      .godzillaSessionOpen({
        taskId,
        assetId: Number(assetId),
        pass,
        secretKey,
        payload,
        cryption,
        headers: headers || undefined,
        c2ProfileName: isC2 ? c2ProfileName : undefined,
      })
      .then((r) => {
        setLastResult(r);
        toast.success(r.connected ? "会话已建立并连接成功" : "会话已建立，但未连通目标");
        onSessionsChanged();
        onSelectSession(r.sessionId);
      })
      .catch((e: Error) => toast.error(`建立会话失败：${e.message}`))
      .finally(() => setConnecting(false));
  };

  const close = (sessionId: string) => {
    api
      .godzillaSessionClose(sessionId, taskId)
      .then(() => {
        toast.success("会话已关闭");
        if (activeSessionId === sessionId) onSelectSession("");
        onSessionsChanged();
      })
      .catch((e: Error) => toast.error(`关闭会话失败：${e.message}`));
  };

  return (
    <div className="space-y-4">
      <Card>
        <CardHeader>
          <CardTitle>建立会话</CardTitle>
          <CardDescription>
            目标 URL 由所选任务资产的 ID 在服务端解析，前端无法指定任意地址。建会话时会向目标发送一次连通性测试。
          </CardDescription>
        </CardHeader>
        <CardContent className="grid gap-4">
          <div className="space-y-2">
            <Label htmlFor="gz-asset">任务资产</Label>
            <Select value={assetId} onValueChange={setAssetId} disabled={!taskId}>
              <SelectTrigger id="gz-asset">
                <SelectValue placeholder={taskId ? "选择已授权资产" : "请先激活任务"} />
              </SelectTrigger>
              <SelectContent>
                {assets.map((a) => (
                  <SelectItem key={a.id} value={String(a.id)}>
                    {assetLabel(a)}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
          <div className="space-y-2">
            <Label htmlFor="gz-s-payload">载荷类型</Label>
            <Select value={payload} onValueChange={setPayload}>
              <SelectTrigger id="gz-s-payload">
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
            <Label htmlFor="gz-s-cryption">加密器</Label>
            <Select value={cryption} onValueChange={setCryption}>
              <SelectTrigger id="gz-s-cryption">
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
            <Label htmlFor="gz-s-pass">连接密码</Label>
            <Input
              id="gz-s-pass"
              type="password"
              value={pass}
              onChange={(e) => setPass(e.target.value)}
              autoComplete="off"
            />
          </div>
          <div className="space-y-2">
            <Label htmlFor="gz-s-key">连接密钥</Label>
            <Input
              id="gz-s-key"
              type="password"
              value={secretKey}
              onChange={(e) => setSecretKey(e.target.value)}
              autoComplete="off"
            />
          </div>
          <div className="space-y-2">
            <Label htmlFor="gz-s-headers">自定义请求头（可选）</Label>
            <Input
              id="gz-s-headers"
              placeholder="Name: value"
              value={headers}
              onChange={(e) => setHeaders(e.target.value)}
            />
          </div>
          {isC2 ? (
            <div className="space-y-2">
              <Label htmlFor="gz-s-c2">C2Profile</Label>
              <Select value={c2ProfileName} onValueChange={setC2ProfileName}>
                <SelectTrigger id="gz-s-c2">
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
        </CardContent>
      </Card>

      <div className="flex items-center justify-end gap-3">
        <span className="text-muted-foreground text-xs">{connectHint}</span>
        <Button onClick={connect} disabled={!canConnect}>
          {connecting ? <Loader2Icon className="mr-2 size-4 animate-spin" /> : <PlusIcon className="mr-2 size-4" />}
          建立会话
        </Button>
      </div>

      {lastResult ? (
        <Card>
          <CardContent className="flex items-center gap-2 pt-6 text-sm">
            <CheckCircle2Icon className="size-4" />
            <span className="text-muted-foreground">会话 {lastResult.sessionId}</span>
            <span>· {lastResult.connected ? "已连通" : "未连通"}</span>
            {lastResult.basicsInfo ? (
              <span className="truncate text-muted-foreground">· {lastResult.basicsInfo}</span>
            ) : null}
          </CardContent>
        </Card>
      ) : null}

      <Card>
        <CardHeader>
          <CardTitle>活动会话</CardTitle>
          <CardDescription>仅展示当前任务、当前用户建立的会话；关闭或空闲超时后自动释放。</CardDescription>
        </CardHeader>
        <CardContent>
          {sessions.length === 0 ? (
            <p className="text-muted-foreground text-sm">暂无活动会话。</p>
          ) : (
            <div className="space-y-2">
              {sessions.map((s) => (
                <div
                  key={s.sessionId}
                  className={`flex items-center justify-between gap-3 rounded-lg border p-3 text-sm ${activeSessionId === s.sessionId ? "border-primary bg-primary/5" : ""}`}
                >
                  <button
                    type="button"
                    className="min-w-0 flex-1 text-left"
                    onClick={() => onSelectSession(s.sessionId)}
                  >
                    <div className="truncate font-medium">{s.targetUrl}</div>
                    <div className="truncate text-muted-foreground text-xs">
                      {s.payload} / {s.cryption} · 资产 {s.assetId} · {new Date(s.createdAt).toLocaleString()}
                    </div>
                  </button>
                  <Button variant="ghost" size="icon" onClick={() => close(s.sessionId)} aria-label="关闭会话">
                    <Trash2Icon className="size-4" />
                  </Button>
                </div>
              ))}
            </div>
          )}
        </CardContent>
      </Card>
    </div>
  );
}
